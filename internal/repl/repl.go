// Package repl 实现终端交互层:读取用户输入、驱动 agent 完成一个回合、流式渲染输出,
// 并处理斜杠命令(/mode 切换权限、/exit 退出)。后续可在此层套 TUI,不动 agent 核心。
package repl

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
)

// REPL 是终端交互循环。
type REPL struct {
	agent   *agent.Agent
	session *session.Session
	gate    *permission.Gate
	in      *bufio.Reader
	out     io.Writer
	prompt  string
}

// Config 用于构造 REPL。
type Config struct {
	Agent   *agent.Agent // agent loop(持有 model + tools + system)
	Session *session.Session
	Gate    *permission.Gate // 用于 /mode 切换;可为 nil
	In      io.Reader        // 用户输入流
	Out     io.Writer        // 输出流
	Prompt  string           // 提示符,留空用 "> "
}

// New 构造 REPL。
func New(cfg Config) *REPL {
	if cfg.Prompt == "" {
		cfg.Prompt = "> "
	}
	// 若传入的已是 *bufio.Reader(如与终端 askee 共享 stdin),直接复用避免双重缓冲。
	in, ok := cfg.In.(*bufio.Reader)
	if !ok {
		in = bufio.NewReader(cfg.In)
	}
	return &REPL{
		agent:   cfg.Agent,
		session: cfg.Session,
		gate:    cfg.Gate,
		in:      in,
		out:     cfg.Out,
		prompt:  cfg.Prompt,
	}
}

// Run 运行 REPL 主循环,直到遇到 /exit、输入结束(EOF)或 ctx 取消。
func (r *REPL) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprint(r.out, r.prompt)
		line, err := r.readLine()
		if err == io.EOF {
			fmt.Fprintln(r.out)
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if isExitCommand(line) {
			return nil
		}
		if r.handleSlashCommand(line) {
			continue
		}
		if err := r.handleTurn(ctx, line); err != nil {
			if ctx.Err() != nil {
				return ctx.Err() // ctx 取消(如 Ctrl+C):直接退出,不打印错误
			}
			// 失败由 agent 回滚历史;REPL 仅打印错误,回到提示符。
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
	default:
		fmt.Fprintf(r.out, "未知命令 %q(可用: /mode, /exit)\n", parts[0])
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

// handleTurn 驱动 agent 完成一个回合(可能含多轮工具调用),流式渲染文本增量。
func (r *REPL) handleTurn(ctx context.Context, input string) error {
	if err := r.agent.Run(ctx, r.session, input, func(e llm.Event) {
		if e.Type == llm.EventTextDelta {
			fmt.Fprint(r.out, e.TextDelta)
		}
	}); err != nil {
		return err
	}
	fmt.Fprintln(r.out)
	return nil
}

// readLine 读取一行输入,去除末尾换行。
// 仅当未读到任何内容就遇到 EOF 时返回 io.EOF。
func (r *REPL) readLine() (string, error) {
	line, err := r.in.ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	if err == nil {
		return line, nil
	}
	if err == io.EOF && line != "" {
		return line, nil // 有内容伴随 EOF,先返回内容
	}
	return "", err // 纯 EOF 或其他错误
}

// isExitCommand 报告输入是否为退出命令。
func isExitCommand(line string) bool {
	return line == "/exit" || line == "/quit"
}
