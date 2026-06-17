// Command devcode 启动 dev-code 编程 Agent 的 REPL。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/config"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/prompt"
	"github.com/wujunwei928/dev-code/internal/repl"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

func main() {
	cfg := config.FromEnv()

	// 查看当前生效的 Provider 与模型。
	fmt.Printf("dev-code | provider: %s\n          | model:    %s\n", cfg.BaseURL, cfg.Model)
	if cfg.APIKey == "" {
		fmt.Fprintln(os.Stderr, "✗ 未设置 API key,请设置环境变量 DEV_CODE_API_KEY(或 ANTHROPIC_API_KEY)")
		os.Exit(1)
	}

	model := llm.NewAnthropicClient(cfg.APIKey, cfg.BaseURL, cfg.Model, cfg.MaxTokens)
	system := prompt.System(cfg.Workdir)
	tools := tool.NewRegistry(
		tool.NewRead(cfg.Workdir),
		tool.NewWrite(cfg.Workdir),
		tool.NewEdit(cfg.Workdir),
		tool.NewBash(cfg.Workdir),
		tool.NewGrep(cfg.Workdir),
	)
	ag := agent.New(agent.Config{Model: model, Tools: tools, System: system})
	sess := session.New()

	// Ctrl+C / SIGTERM 触发 ctx 取消,REPL 退出当前回合并结束。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	r := repl.New(repl.Config{
		Agent:   ag,
		Session: sess,
		In:      os.Stdin,
		Out:     os.Stdout,
	})
	if err := r.Run(ctx); err != nil && err != context.Canceled {
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		os.Exit(1)
	}
}
