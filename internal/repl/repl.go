// Package repl 实现终端交互层:读取用户输入、驱动 agent 完成一个回合、流式渲染输出,
// 并处理斜杠命令(/mode 切换权限、/exit 退出)。每个回合运行在独立的 turnCtx 中,
// 可被 SIGINT 中断并回到提示符。后续可在此层套 TUI,不动 agent 核心。
package repl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"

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

	mu            sync.Mutex
	currentCancel context.CancelFunc // 当前 Turn 的取消函数;nil 表示空闲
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
	return &REPL{agent: cfg.Agent, session: cfg.Session, gate: cfg.Gate, in: in, out: cfg.Out, prompt: cfg.Prompt}
}

// Run 运行 REPL 主循环。
// SIGINT:Turn 执行中则中断当前回合并回到提示符;空闲时则退出整个 REPL。
func (r *REPL) Run(ctx context.Context) error {
	ctx, cancelProgram := context.WithCancel(ctx)
	defer cancelProgram()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)
	go func() {
		for range sigCh {
			if !r.InterruptCurrentTurn() {
				cancelProgram() // 空闲时 Ctrl+C 退出
			}
		}
	}()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		fmt.Fprint(r.out, r.prompt)
		line, err := r.readLine(ctx)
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
		if r.handleSlashCommand(line) {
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
				fmt.Fprintln(r.out, "\n⚠ 会话过长,超出模型上下文上限;请新开会话(MVP 不自动压缩)")
				continue
			}
			// 其余失败由 agent 回滚历史;REPL 仅打印错误,回到提示符。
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

// handleTurn 在独立 turnCtx 中驱动 agent;turnCtx 可被 InterruptCurrentTurn 取消。
func (r *REPL) handleTurn(ctx context.Context, input string) error {
	turnCtx, cancel := context.WithCancel(ctx)
	r.setCurrentCancel(cancel)
	defer r.setCurrentCancel(nil)
	if err := r.agent.Run(turnCtx, r.session, input, func(e llm.Event) {
		if e.Type == llm.EventTextDelta {
			fmt.Fprint(r.out, e.TextDelta)
		}
	}); err != nil {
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

// readLine 读取一行输入并响应 ctx(空闲时 SIGINT 经 cancelProgram 取消 ctx 使其返回)。
// 注:ctx 取消时读取 goroutine 仍会阻塞在底层 Read 上直至输入到达或流关闭(MVP 接受)。
func (r *REPL) readLine(ctx context.Context) (string, error) {
	type result struct {
		line string
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := r.in.ReadString('\n')
		ch <- result{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-ch:
		line := strings.TrimRight(res.line, "\r\n")
		if res.err == nil {
			return line, nil
		}
		if res.err == io.EOF && line != "" {
			return line, nil
		}
		return "", res.err
	}
}

// isExitCommand 报告输入是否为退出命令。
func isExitCommand(line string) bool {
	return line == "/exit" || line == "/quit"
}
