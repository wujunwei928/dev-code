// Command devcode 启动 dev-code 编程 Agent 的 REPL。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/compact"
	"github.com/wujunwei928/dev-code/internal/config"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/prompt"
	"github.com/wujunwei928/dev-code/internal/repl"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/todo"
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

	// 单一输入读取者供 REPL 与审批共享，取消审批不会留下竞争下一条输入的读取者。
	stdin := repl.NewInput(os.Stdin)
	gate := permission.NewGate(permission.Mode(cfg.PermissionMode), &terminalAskee{in: stdin, out: os.Stdout})

	// RetryClient 装饰 Provider:429/5xx/网络错误指数退避重试;
	// 配置了 DEV_CODE_FALLBACK_MODEL 时主模型重试链耗尽后自动切换备用模型。
	model := llm.NewRetryClient(
		llm.NewAnthropicClient(cfg.APIKey, cfg.BaseURL, cfg.Model, cfg.MaxTokens),
		cfg.FallbackModel,
		llm.RetryOptions{},
	)
	system := prompt.System(cfg.Workdir)
	// 任务清单:工具与 reminder 注入共享同一个内存态管理器。
	todos := todo.New()
	tools := tool.NewRegistry(
		tool.NewRead(cfg.Workdir),
		tool.NewWrite(cfg.Workdir),
		tool.NewEdit(cfg.Workdir),
		tool.NewBash(cfg.Workdir),
		tool.NewGrep(cfg.Workdir),
		tool.NewGlob(cfg.Workdir),
		tool.NewTodoWrite(todos),
	)
	ag := agent.New(agent.Config{
		Model: model, Tools: tools, System: system, Gate: gate,
		Todos:     todos,
		Compactor: compact.New(cfg.Workdir, cfg.ContextMaxBytes),
	})
	sess := session.New()

	// SIGTERM 触发 ctx 取消退出程序;SIGINT 交由 REPL 处理(中断当前回合回提示符)。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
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
	in  *repl.Input
	out io.Writer
}

// Confirm 实现 permission.Askee。
func (a *terminalAskee) Confirm(ctx context.Context, name string, params json.RawMessage) bool {
	if ctx.Err() != nil {
		return false
	}
	fmt.Fprintf(a.out, "\n⚠ 即将执行 %s,参数: %s\n允许执行? [y/N] ", name, string(params))
	line, err := a.in.ReadLine(ctx)
	if err != nil || ctx.Err() != nil {
		return false
	}
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes"
}
