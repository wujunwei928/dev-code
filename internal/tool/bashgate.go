package tool

// bashgate.go 实现 Bash 命令闸门(参照 learn-claude-code s03 三道闸门中的前两道):
//   - 硬拒绝表:灾难级命令在任何权限模式下都不执行;
//   - 只读分级:安全命令 ask 模式免确认,未识别按非只读处理(保守侧)。
//
// 已知限制:分级是审批便利而非安全边界,不完整解析引号与命令替换;
// 未识别形态(含 env 前缀执行、带值长选项组合)一律按非只读处理或保持
// 需确认(保守方向)。硬拒绝按规范化形态子串匹配,覆盖 rm/remove-item
// 的盘根与系统目录常见变体(短/长选项、引号、Windows 反斜杠路径)。

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// bashHardDenies 是硬拒绝表:命中即拒绝且不启动进程,原因回灌为 Tool Result。
// 旗标组 --?[\w][\w-]* 认 -rf 与 --recursive 两种形态;匹配前命令已经
// normalizeForDeny 规范化,带引号与 Windows 反斜杠路径不会绕过。
var bashHardDenies = []struct {
	reason string
	re     *regexp.Regexp
}{
	{"删除盘根目录", regexp.MustCompile(`(?i)\b(rm|remove-item)\s+(--?[\w][\w-]*\s+)*(/|[a-z]:/)(\s|$)`)},
	{"删除系统目录", regexp.MustCompile(`(?i)\b(rm|remove-item)\s+(--?[\w][\w-]*\s+)*([a-z]:)?/(etc|usr|var|home|boot|bin|sbin|lib|opt|root|srv|windows|system32)(/|\s|$)`)},
	{"格式化文件系统(mkfs)", regexp.MustCompile(`(?i)\bmkfs(\.\w+)?(\s|$)`)},
	{"dd 直写磁盘设备", regexp.MustCompile(`(?i)\bdd\b[^\n]*\bof=/dev/(sd|hd|nvme|disk|mmcblk)`)},
	{"关机/重启", regexp.MustCompile(`(?i)\b(shutdown|reboot|halt|poweroff)\b`)},
	{"格式化盘符(format)", regexp.MustCompile(`(?i)\bformat(\.com)?\s+[a-z]:`)},
}

// bashHardDenyReason 命中硬拒绝表时返回原因,否则返回空串。
func bashHardDenyReason(command string) string {
	normalized := normalizeForDeny(command)
	for _, d := range bashHardDenies {
		if d.re.MatchString(normalized) {
			return d.reason
		}
	}
	return ""
}

// normalizeForDeny 为硬拒绝匹配规范化命令:去引号、反斜杠统一为正斜杠、
// shell 连接符(;、&&、||、|、&)替换为空格——否则目标路径紧接连接符时
// (`rm -rf /etc; echo done`)不满足正则的终止符,复合命令会漏过。
func normalizeForDeny(cmd string) string {
	r := strings.NewReplacer(
		`"`, "", `'`, "", `\`, "/",
		";", " ", "&&", " ", "||", " ", "|", " ", "&", " ")
	return r.Replace(cmd)
}

// bashSafeFirstWords 是安全词表:子命令首词命中即视为只读(ask 模式免确认)。
// env 不在表内:它可以前缀执行任意命令(env GIT=1 git push),无法静态判定只读。
var bashSafeFirstWords = map[string]bool{
	"ls": true, "dir": true, "cat": true, "type": true, "pwd": true,
	"echo": true, "cd": true, "rg": true, "grep": true, "find": true,
	"where": true, "whoami": true,
}

// gitSafeSubcommands 是 git 下视为只读的子命令。
var gitSafeSubcommands = map[string]bool{
	"status": true, "diff": true, "log": true, "show": true, "branch": true,
}

// IsReadOnly 实现命令分级:按 shell 连接符拆分子命令,全部命中安全词表才只读;
// 任一子命令未识别或危险即非只读(保守侧)。
func (*BashTool) IsReadOnly(params json.RawMessage) bool {
	var in BashInput
	if err := json.Unmarshal(params, &in); err != nil {
		return false // 参数无法解析时按非只读处理(保守侧)
	}
	for _, seg := range splitShellSegments(in.Command) {
		if !bashSegmentReadOnly(seg) {
			return false
		}
	}
	return true
}

// bashSegmentReadOnly 判定单个子命令是否只读:取首词(剥离路径前缀与 .exe 后缀)
// 查安全词表;含重定向符(<、>,覆盖 >> 与 2>)即写文件,不视为只读;
// git 仅限只读子命令且分支子命令带删除/改名旗标时不视为只读;
// find 含破坏性标志时不视为只读。
func bashSegmentReadOnly(seg string) bool {
	fields := strings.Fields(seg)
	if len(fields) == 0 {
		return true // 空段(连续分隔符)不算危险
	}
	if strings.ContainsAny(seg, "<>") {
		return false // 重定向让安全首词命令产生写副作用
	}
	lower := strings.ToLower(seg)
	switch cmd := commandWord(fields[0]); cmd {
	case "git":
		if len(fields) < 2 || !gitSafeSubcommands[fields[1]] {
			return false
		}
		args := fields[2:]
		if gitWriteFlag(args) {
			return false
		}
		if fields[1] != "branch" {
			return true
		}
		// git branch 免审仅限明确的查询形态:无参数,或参数全部是查询旗标
		// 白名单里的项。位置参数(创建/移动分支)、-d/-m/-u、--edit-description
		// 等任何写旗标与未识别旗标一律非只读——写形态层出不穷,白名单比
		// 黑名单可收敛。
		for _, a := range args {
			if !strings.HasPrefix(a, "-") {
				return false // 位置参数:创建/移动分支(写)
			}
			if !gitBranchQueryFlags[strings.ToLower(a)] {
				return false
			}
		}
		return true
	case "rg":
		// --pre 指定按文件执行的预处理命令,等于注入任意执行,不视为只读。
		// 按 token 判等,制表符等空白分隔的形态也能命中。
		for _, a := range fields[1:] {
			if a == "--pre" || strings.HasPrefix(a, "--pre=") {
				return false
			}
		}
		return true
	case "find":
		return !strings.Contains(lower, "-exec") &&
			!strings.Contains(lower, "-delete") &&
			!strings.Contains(lower, "-fprint")
	default:
		return bashSafeFirstWords[cmd]
	}
}

// gitBranchQueryFlags 是 git branch 免审的查询旗标白名单;不在此列的旗标
// (含 --edit-description、-d/-m/-u 等写形态与未识别旗标)一律非只读。
var gitBranchQueryFlags = map[string]bool{
	"-v": true, "-vv": true, "-vvv": true, "--verbose": true,
	"-a": true, "--all": true, "-r": true, "--remotes": true,
	"-l": true, "--list": true, "--show-current": true,
	"--no-color": true, "--color": true,
}

// gitWriteFlagPrefixes 是安全子命令参数中的写副作用旗标:--output= 把
// diff/log/show 的输出写文件,--set-upstream-to/--unset-upstream 改写分支
// 配置,--ext-diff 调用外部差异驱动(任意程序)。
var gitWriteFlagPrefixes = []string{"--output", "--set-upstream-to", "--unset-upstream", "--ext-diff"}

// gitWriteFlag 检查 git 安全子命令的参数是否带写副作用旗标。
func gitWriteFlag(args []string) bool {
	for _, a := range args {
		a = strings.ToLower(a)
		for _, p := range gitWriteFlagPrefixes {
			if strings.HasPrefix(a, p) {
				return true
			}
		}
	}
	return false
}

// commandWord 从命令首词中剥离路径前缀与 .exe 后缀,返回小写规范命令名。
func commandWord(token string) string {
	if i := strings.LastIndexAny(token, `/\`); i >= 0 {
		token = token[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(token), ".exe")
}

// splitShellSegments 按 shell 连接符(&&、||、;、|)与换行拆分命令为子命令段
// ——多行命令 shell 会逐行执行,任一行危险即整体危险。
func splitShellSegments(cmd string) []string {
	r := strings.NewReplacer("&&", "\x00", "||", "\x00", ";", "\x00", "|", "\x00",
		"\n", "\x00", "\r", "\x00")
	return strings.Split(r.Replace(cmd), "\x00")
}

// formatBashHardDeny 构造硬拒绝的回灌文案。
func formatBashHardDeny(reason, command string) string {
	return fmt.Sprintf("硬拒绝:%s。命令 %q 在任何权限模式下都不会执行;如确有需要,请用户手动执行", reason, command)
}
