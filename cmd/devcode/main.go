// Command devcode 启动 dev-code 编程 Agent 的 REPL。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/config"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/prompt"
	"github.com/wujunwei928/dev-code/internal/repl"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

func main() {
	cfg := config.FromEnv()

	// 查看当前生效的 Provider、模型与权限模式。
	fmt.Printf("dev-code | provider: %s\n          | model:    %s\n          | mode:     %s\n",
		cfg.BaseURL, cfg.Model, cfg.PermissionMode)
	if cfg.APIKey == "" {
		fmt.Fprintln(os.Stderr, "✗ 未设置 API key,请设置环境变量 DEV_CODE_API_KEY(或 ANTHROPIC_API_KEY)")
		os.Exit(1)
	}

	// stdin 由 REPL 与 ask 模式的终端确认器共享(同一 bufio.Reader,避免双重缓冲)。
	stdin := bufio.NewReader(os.Stdin)
	gate := permission.NewGate(permission.Mode(cfg.PermissionMode), &terminalAskee{in: stdin, out: os.Stdout})

	model := llm.NewAnthropicClient(cfg.APIKey, cfg.BaseURL, cfg.Model, cfg.MaxTokens)
	system := prompt.System(cfg.Workdir)
	tools := tool.NewRegistry(
		tool.NewRead(cfg.Workdir),
		tool.NewWrite(cfg.Workdir),
		tool.NewEdit(cfg.Workdir),
		tool.NewBash(cfg.Workdir),
		tool.NewGrep(cfg.Workdir),
	)
	ag := agent.New(agent.Config{Model: model, Tools: tools, System: system, Gate: gate})
	sess := session.New()

	// Ctrl+C / SIGTERM 触发 ctx 取消,REPL 退出当前回合并结束。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r := repl.New(repl.Config{
		Agent:   ag,
		Session: sess,
		Gate:    gate,
		In:      stdin,
		Out:     os.Stdout,
	})
	if err := r.Run(ctx); err != nil && err != context.Canceled {
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		os.Exit(1)
	}
}

// terminalAskee 在 ask 模式下向用户确认一次危险工具调用(输入 y/yes 放行,其余拒绝)。
type terminalAskee struct {
	in  *bufio.Reader
	out io.Writer
}

// Confirm 实现 permission.Askee。
func (a *terminalAskee) Confirm(name string, params json.RawMessage) bool {
	fmt.Fprintf(a.out, "\n⚠ 即将执行 %s,参数: %s\n允许执行? [y/N] ", name, string(params))
	line, _ := a.in.ReadString('\n')
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes"
}
