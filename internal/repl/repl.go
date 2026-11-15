// Package repl 实现终端交互层:读取用户输入、驱动 agent 完成一个回合、流式渲染输出,
// 并处理斜杠命令(/mode 切换权限、/config 查看生效配置、/compact 压缩上下文、/exit 退出)。
// 每个回合运行在独立的 turnCtx 中,可被 SIGINT 中断并回到提示符。后续可在此层套 TUI,不动 agent 核心。
package repl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/config"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
)

// REPL 是终端交互循环。
type REPL struct {
	agent   *agent.Agent
	session *session.Session
	gate    *permission.Gate
	eff     *config.Effective
	in      *Input
	out     io.Writer
	prompt  string

	mu            sync.Mutex
	currentCancel context.CancelFunc // 当前 Turn 的取消函数;nil 表示空闲
}

// Config 用于构造 REPL。
type Config struct {
	Agent   *agent.Agent // agent loop(持有 model + tools + system)
	Session *session.Session
	Gate    *permission.Gate  // 用于 /mode 切换;可为 nil
	Eff     *config.Effective // 生效配置与来源标记,供 /config 展示;可为 nil
	In      *Input            // 与权限确认共享的输入
	Out     io.Writer         // 输出流
	Prompt  string            // 提示符,留空用 "> "
}

// New 构造 REPL。
func New(cfg Config) *REPL {
	if cfg.Prompt == "" {
		cfg.Prompt = "> "
	}
	return &REPL{agent: cfg.Agent, session: cfg.Session, gate: cfg.Gate, eff: cfg.Eff, in: cfg.In, out: cfg.Out, prompt: cfg.Prompt}
}

// Run 运行 REPL 主循环。
// SIGINT:Turn 执行中则中断当前回合并回到提示符;空闲时则退出整个 REPL。
func (r *REPL) Run(ctx context.Context) error {
	ctx, cancelProgram := context.WithCancel(ctx)
	defer cancelProgram()
	defer r.in.Close()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-sigCh:
				if !r.InterruptCurrentTurn() {
					cancelProgram() // 空闲时 Ctrl+C 退出
				}
			}
		}
	}()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprint(r.out, r.prompt)
		line, err := r.in.ReadLine(ctx)
		if err == io.EOF {
			fmt.Fprintln(r.out)
			return nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if isExitCommand(line) {
			return nil
		}
		if line != "/compact" && r.handleSlashCommand(line) {
			continue
		}
		if err := r.handleTurn(ctx, line); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, context.Canceled) {
				// Turn 被中断(如 Ctrl+C):回到提示符。
				fmt.Fprintln(r.out, "\n(已中断当前回合)")
				continue
			}
			if llm.IsContextLengthExceeded(err) {
				fmt.Fprintln(r.out, "\n⚠ 模型仍拒绝当前上下文；请缩小输入，或调整 DEV_CODE_CONTEXT_MAX_BYTES 后重试")
				continue
			}
			// 已执行工具的记录由 agent 保留；REPL 打印错误后回到提示符。
			fmt.Fprintf(r.out, "⚠ %v\n", err)
		}
	}
}

// handleSlashCommand 处理斜杠命令;返回 true 表示已处理(不作为用户输入送 agent)。
func (r *REPL) handleSlashCommand(line string) bool {
	if !strings.HasPrefix(line, "/") {
		return false
	}
	parts := strings.Fields(line)
	switch parts[0] {
	case "/mode":
		r.handleMode(parts)
	case "/config":
		r.handleConfig()
	default:
		fmt.Fprintf(r.out, "未知命令 %q(可用: /mode, /config, /compact, /exit)\n", parts[0])
	}
	return true
}

// handleMode 处理 /mode [trust|ask]:无参数显示当前模式。
func (r *REPL) handleMode(parts []string) {
	if r.gate == nil {
		fmt.Fprintln(r.out, "未启用权限安全闸")
		return
	}
	if len(parts) < 2 {
		fmt.Fprintf(r.out, "当前权限模式: %s\n用法: /mode trust|ask\n", r.gate.Mode())
		return
	}
	switch permission.Mode(parts[1]) {
	case permission.Trust, permission.Ask:
		r.gate.SetMode(permission.Mode(parts[1]))
		fmt.Fprintf(r.out, "权限模式已切换为: %s\n", parts[1])
	default:
		fmt.Fprintf(r.out, "未知模式 %q,可用: trust | ask\n", parts[1])
	}
}

// handleConfig 处理 /config:输出「字段 | 生效值 | 来源」三列表格,只呈现生效态——
// 被覆盖的落选值不在生效配置里,自然不会出现在表格中。
func (r *REPL) handleConfig() {
	if r.eff == nil {
		fmt.Fprintln(r.out, "未注入生效配置")
		return
	}
	headers := [3]string{"字段", "生效值", "来源"}
	fmt.Fprint(r.out, renderTable(headers, r.configRows()))
}

// sourceLabels 把来源标记映射为 /config 表格的中文展示文案;
// Source 常量只作标识,面向用户的文案在本包解耦,不直接复用标识串。
var sourceLabels = map[config.Source]string{
	config.SourceEnv:     "env",
	config.SourceProject: "项目",
	config.SourceGlobal:  "全局",
	config.SourceCwd:     "当前目录",
	config.SourceDefault: "默认",
}

// configRows 汇总 /config 表格的行:7 个可配置键 + workdir,
// 值取生效配置(空字段显示 (未设置)),来源取来源标记;api_key 遮盖后再展示。
func (r *REPL) configRows() [][3]string {
	cfg, src := r.eff.Config, r.eff.Sources
	source := func(key string) string { return sourceLabels[src[key]] }
	display := func(key, val string) string {
		if val == "" {
			return "(未设置)"
		}
		if key == config.KeyAPIKey {
			return maskSecret(val)
		}
		return val
	}
	row := func(key, val string) [3]string { return [3]string{key, display(key, val), source(key)} }
	return [][3]string{
		row(config.KeyAPIKey, cfg.APIKey),
		row(config.KeyBaseURL, cfg.BaseURL),
		row(config.KeyModel, cfg.Model),
		row(config.KeyMaxTokens, strconv.FormatInt(cfg.MaxTokens, 10)),
		row(config.KeyFallback, cfg.FallbackModel),
		row(config.KeyPermission, cfg.PermissionMode),
		row(config.KeyContextMax, strconv.Itoa(cfg.ContextMaxBytes)),
		row(config.KeyWorkdir, cfg.Workdir),
	}
}

// renderTable 把表头与行渲染为按显示宽度对齐的三列表格(单元格间留两个空格)。
func renderTable(headers [3]string, rows [][3]string) string {
	widths := [3]int{}
	for i, h := range headers {
		widths[i] = displayWidth(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if w := displayWidth(cell); w > widths[i] {
				widths[i] = w
			}
		}
	}
	writeRow := func(cells [3]string) string {
		line := ""
		for i, c := range cells {
			line += c + strings.Repeat(" ", widths[i]-displayWidth(c)+2)
		}
		return strings.TrimRight(line, " ") + "\n"
	}
	table := writeRow(headers)
	for _, row := range rows {
		table += writeRow(row)
	}
	return table
}

// maskSecret 遮盖密钥:只保留末 4 位,过短(不超过 4 位)则全遮,避免泄露。
func maskSecret(key string) string {
	runes := []rune(key)
	if len(runes) <= 4 {
		return "****"
	}
	return "****" + string(runes[len(runes)-4:])
}

// runeWidth 返回单个字符的终端显示宽度:常用 CJK 全宽字符按 2 列,其余按 1 列。
func runeWidth(r rune) int {
	switch {
	case r >= 0x1100 && r <= 0x115F, // Hangul Jamo
		r >= 0x2E80 && r <= 0xA4CF,   // CJK 部首、汉字、假名等
		r >= 0xAC00 && r <= 0xD7A3,   // Hangul 音节
		r >= 0xF900 && r <= 0xFAFF,   // CJK 兼容表意文字
		r >= 0xFE30 && r <= 0xFE4F,   // CJK 兼容形式
		r >= 0xFF00 && r <= 0xFF60,   // 全角形式
		r >= 0xFFE0 && r <= 0xFFE6,   // 全角符号
		r >= 0x20000 && r <= 0x3FFFD: // CJK 扩展
		return 2
	default:
		return 1
	}
}

// displayWidth 估算字符串的终端显示宽度,供表格按视觉对齐。
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeWidth(r)
	}
	return w
}

// handleTurn 在独立 turnCtx 中驱动 agent;turnCtx 可被 InterruptCurrentTurn 取消。
func (r *REPL) handleTurn(ctx context.Context, input string) error {
	turnCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.setCurrentCancel(cancel)
	defer r.setCurrentCancel(nil)
	onEvent := func(e llm.Event) {
		if e.Type == llm.EventTextDelta || e.Type == llm.EventStatus {
			fmt.Fprint(r.out, e.TextDelta)
		}
	}
	if input == "/compact" {
		if err := r.agent.Compact(turnCtx, r.session, onEvent); err != nil {
			return err
		}
		fmt.Fprintln(r.out, "(上下文整理完成)")
		return nil
	}
	if err := r.agent.Run(turnCtx, r.session, input, onEvent); err != nil {
		return err
	}
	fmt.Fprintln(r.out)
	return nil
}

func (r *REPL) setCurrentCancel(c context.CancelFunc) {
	r.mu.Lock()
	r.currentCancel = c
	r.mu.Unlock()
}

// InterruptCurrentTurn 取消当前正在执行的回合;返回是否确有回合被中断。
func (r *REPL) InterruptCurrentTurn() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.currentCancel != nil {
		r.currentCancel()
		return true
	}
	return false
}

// isExitCommand 报告输入是否为退出命令。
func isExitCommand(line string) bool {
	return line == "/exit" || line == "/quit"
}
