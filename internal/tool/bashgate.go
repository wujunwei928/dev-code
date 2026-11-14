package tool

// bashgate.go 实现 Bash 命令闸门(参照 learn-claude-code s03 三道闸门中的前两道):
//   - 硬拒绝表:灾难级命令在任何权限模式下都不执行;
//   - 只读分级:安全命令 ask 模式免确认,未识别按非只读处理(保守侧)。
//
// 已知限制:分级是审批便利而非安全边界,不完整解析引号与命令替换;
// 拆分不感知引号只会导致误判为非只读(保守方向),不会漏判危险。

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// bashHardDenies 是硬拒绝表:命中即拒绝且不启动进程,原因回灌为 Tool Result。
var bashHardDenies = []struct {
	reason string
	re     *regexp.Regexp
}{
	{"删除盘根目录", regexp.MustCompile(`(?i)\b(rm|remove-item)\s+(-\w+\s+)*(/|[a-z]:\\)(\s|$)`)},
	{"删除系统目录", regexp.MustCompile(`(?i)\b(rm|remove-item)\s+(-\w+\s+)*(/(etc|usr|var|home|boot|bin|sbin|lib|opt|root|srv|windows|system32))(/|\s|$)`)},
	{"格式化文件系统(mkfs)", regexp.MustCompile(`(?i)\bmkfs(\.\w+)?(\s|$)`)},
	{"dd 直写磁盘设备", regexp.MustCompile(`(?i)\bdd\b[^\n]*\bof=/dev/(sd|hd|nvme|disk|mmcblk)`)},
	{"关机/重启", regexp.MustCompile(`(?i)\b(shutdown|reboot|halt|poweroff)\b`)},
	{"格式化盘符(format)", regexp.MustCompile(`(?i)\bformat(\.com)?\s+[a-z]:`)},
}

// bashHardDenyReason 命中硬拒绝表时返回原因,否则返回空串。
func bashHardDenyReason(command string) string {
	for _, d := range bashHardDenies {
		if d.re.MatchString(command) {
			return d.reason
		}
	}
	return ""
}

// bashSafeFirstWords 是安全词表:子命令首词命中即视为只读(ask 模式免确认)。
var bashSafeFirstWords = map[string]bool{
	"ls": true, "dir": true, "cat": true, "type": true, "pwd": true,
	"echo": true, "cd": true, "rg": true, "grep": true, "find": true,
	"where": true, "whoami": true, "env": true,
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
// 查安全词表;git 仅限只读子命令;find 含破坏性标志时不视为只读。
func bashSegmentReadOnly(seg string) bool {
	fields := strings.Fields(seg)
	if len(fields) == 0 {
		return true // 空段(连续分隔符)不算危险
	}
	lower := strings.ToLower(seg)
	switch cmd := commandWord(fields[0]); cmd {
	case "git":
		return len(fields) >= 2 && gitSafeSubcommands[fields[1]]
	case "find":
		return !strings.Contains(lower, "-exec") &&
			!strings.Contains(lower, "-delete") &&
			!strings.Contains(lower, "-fprint")
	default:
		return bashSafeFirstWords[cmd]
	}
}

// commandWord 从命令首词中剥离路径前缀与 .exe 后缀,返回小写规范命令名。
func commandWord(token string) string {
	if i := strings.LastIndexAny(token, `/\`); i >= 0 {
		token = token[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(token), ".exe")
}

// splitShellSegments 按 shell 连接符(&&、||、;、|)拆分命令为子命令段。
func splitShellSegments(cmd string) []string {
	r := strings.NewReplacer("&&", "\x00", "||", "\x00", ";", "\x00", "|", "\x00")
	return strings.Split(r.Replace(cmd), "\x00")
}

// formatBashHardDeny 构造硬拒绝的回灌文案。
func formatBashHardDeny(reason, command string) string {
	return fmt.Sprintf("硬拒绝:%s。命令 %q 在任何权限模式下都不会执行;如确有需要,请用户手动执行", reason, command)
}
