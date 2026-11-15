// Command devcode 启动 dev-code 编程 Agent 的 REPL。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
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
	"github.com/wujunwei928/dev-code/internal/subagent"
	"github.com/wujunwei928/dev-code/internal/todo"
	"github.com/wujunwei928/dev-code/internal/tool"
)

func main() {
	var (
		continueLatest = flag.Bool("c", false, "恢复最近一次会话")
		resumeID        = flag.String("r", "", "恢复指定 id 的会话(id 见启动横幅)")
	)
	flag.Parse()
	// 配置加载:全局 TOML(~/.devcode/config.toml)、项目 TOML(<workdir>/.devcode/config.toml,
	// 跟随 DEV_CODE_WORKDIR 解析出的工作目录)与环境变量合并;文件严格校验,出错即退出。
	globalPath := globalConfigPath()
	projectPath := projectConfigPath(workdirFromEnv())
	// 首次引导(B2):全局配置文件缺席时写入全注释模板;项目配置不自动生成(入库是用户显式意愿)。
	// 生成失败不致命:打一行 ⚠ 后照常启动(对齐会话持久化的降级惯例)。
	if err := config.EnsureTemplate(globalPath); err != nil {
		fmt.Fprintf(os.Stderr, "⚠ 全局配置模板生成失败,已跳过引导: %v\n", err)
	}
	eff, err := config.Load(globalPath, projectPath)
	if err != nil {
		// 错误文案自带出错文件的路径与原因(config 包提供)。
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		os.Exit(1)
	}
	cfg := eff.Config

	// 查看当前生效的 Provider、模型与权限模式;配置文件至少一个存在时追加 config 行。
	fmt.Printf("dev-code | provider: %s\n          | model:    %s\n          | mode:     %s\n",
		cfg.BaseURL, cfg.Model, cfg.PermissionMode)
	if line := configBannerLine(fileExists(globalPath), fileExists(projectPath)); line != "" {
		fmt.Println(line)
	}
	if cfg.APIKey == "" {
		fmt.Fprintln(os.Stderr, "✗ 未设置 API key,请设置环境变量 DEV_CODE_API_KEY(或 ANTHROPIC_API_KEY)")
		os.Exit(1)
	}
	if *resumeID != "" && *continueLatest {
		fmt.Fprintln(os.Stderr, "✗ -c 与 -r 不能同时使用")
		os.Exit(1)
	}

	// 会话持久化:默认新会话;-c 恢复最近,-r 恢复指定 id(ADR-0004)。
	sess, store, resumed := openSession(cfg, *resumeID, *continueLatest)
	if store != nil {
		defer store.Close()
	}
	if resumed {
		meta := store.Meta()
		fmt.Printf("          | session:  已恢复 %s（%d 条消息，创建于 %s）\n",
			meta.ID, sess.Len(), meta.CreatedAt.Format("2006-01-02 15:04:05"))
		if warn := workdirWarning(cfg.Workdir, meta.Workdir); warn != "" {
			fmt.Printf("          ⚠ %s\n", warn)
		}
	} else if store != nil {
		fmt.Printf("          | session:  %s\n", store.Meta().ID)
	} else {
		fmt.Println("          | session:  内存会话（持久化不可用）")
	}

	// 单一输入读取者供 REPL 与审批共享，取消审批不会留下竞争下一条输入的读取者。
	stdin := repl.NewInput(os.Stdin)
	askee := &terminalAskee{in: stdin, out: os.Stdout}
	gate := permission.NewGate(permission.Mode(cfg.PermissionMode), askee)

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
	// 基础工具无会话状态,父会话与子代理共享实例;Task/TodoWrite 不在其中。
	baseTools := []tool.Tool{
		tool.NewRead(cfg.Workdir),
		tool.NewWrite(cfg.Workdir),
		tool.NewEdit(cfg.Workdir),
		tool.NewBash(cfg.Workdir),
		tool.NewGrep(cfg.Workdir),
		tool.NewGlob(cfg.Workdir),
	}
	// Task 工具:委派一次性子代理——全新会话、共享权限闸,见 internal/subagent。
	task := subagent.NewTaskTool(subagent.Config{
		Model:   model,
		Gate:    gate,
		Askee:   askee,
		Workdir: cfg.Workdir,
		Tools:   baseTools,
		Out:     os.Stdout,
	})
	tools := tool.NewRegistry(append(
		append([]tool.Tool{}, baseTools...),
		tool.NewTodoWrite(todos),
		task,
	)...)
	ag := agent.New(agent.Config{
		Model: model, Tools: tools, System: system, Gate: gate,
		Todos:     todos,
		Compactor: compact.New(cfg.Workdir, cfg.ContextMaxBytes),
	})

	// SIGTERM 触发 ctx 取消退出程序;SIGINT 交由 REPL 处理(中断当前回合回提示符)。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	r := repl.New(repl.Config{
		Agent:   ag,
		Session: sess,
		Gate:    gate,
		Eff:     &eff, // 生效配置与来源标记,供 /config 展示
		In:      stdin,
		Out:     os.Stdout,
	})
	if err := r.Run(ctx); err != nil && err != context.Canceled {
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		os.Exit(1)
	}
}

// globalConfigPath 返回全局配置文件路径 ~/.devcode/config.toml;
// 主目录不可知时返回空串,Load 将跳过文件层,行为退回纯环境变量。
func globalConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".devcode", "config.toml")
}

// workdirFromEnv 解析工作目录:DEV_CODE_WORKDIR 优先,否则当前目录 "."
// (与 config 包的 workdir 语义一致,项目配置的发现位置跟随它)。
func workdirFromEnv() string {
	if wd := os.Getenv("DEV_CODE_WORKDIR"); wd != "" {
		return wd
	}
	return "."
}

// projectConfigPath 返回项目配置文件路径 <workdir>/.devcode/config.toml;
// 只查该目录一层,不向上遍历目录树,找不到就当没有。
func projectConfigPath(workdir string) string {
	return filepath.Join(workdir, ".devcode", "config.toml")
}

// openSession 按旗标解析会话:默认新建;-c 恢复最近;-r 恢复指定 id;失败时退出。
func openSession(cfg config.Config, resumeID string, continueLatest bool) (*session.Session, *session.Store, bool) {
	dir := session.SessionsDir(cfg.Workdir)
	path, err := resolveResumePath(dir, resumeID, continueLatest)
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ %v\n", err)
		os.Exit(1)
	}
	if path == "" {
		sess, store, err := session.NewPersisted(dir, cfg.Model, cfg.Workdir)
		if err != nil {
			// 创建失败不炸会话:降级为内存会话并告警(同运行中写盘失败的降级语义)。
			fmt.Fprintf(os.Stderr, "⚠ 创建会话文件失败,已降级为内存会话: %v\n", err)
			return session.New(), nil, false
		}
		return sess, store, false
	}
	sess, store, err := session.Resume(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ 恢复会话失败: %v\n", err)
		os.Exit(1)
	}
	return sess, store, true
}

// resolveResumePath 决定要恢复的会话文件路径;空路径表示新建会话。
func resolveResumePath(dir, resumeID string, continueLatest bool) (string, error) {
	switch {
	case resumeID != "":
		path := filepath.Join(dir, resumeID+".jsonl")
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("未找到会话 %s;可用会话: %s", resumeID, strings.Join(session.ListIDs(dir), ", "))
		}
		return path, nil
	case continueLatest:
		id, ok := session.LatestID(dir)
		if !ok {
			return "", errors.New("没有可恢复的会话")
		}
		return filepath.Join(dir, id+".jsonl"), nil
	}
	return "", nil
}

// configBannerLine 拼装启动横幅的 config 行:至少一个配置文件存在时报告加载情况
// (全局 + 项目 / 仅其一);都不存在返回空串,调用方不追加该行。
// 语义是「文件已进入加载链」——B2 首次引导后全局文件恒存在,横幅恒显示「全局」属预期,
// 逐项来源以 /config 为准。
func configBannerLine(global, project bool) string {
	switch {
	case global && project:
		return "          | config:  全局 + 项目"
	case global:
		return "          | config:  全局"
	case project:
		return "          | config:  项目"
	default:
		return ""
	}
}

// fileExists 报告路径处的文件是否已存在;空路径(主目录不可知)按不存在处理。
func fileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// workdirWarning 会话记录的工作目录与当前目录不一致时给出提示;一致返回空串。
func workdirWarning(current, recorded string) string {
	abs, err := filepath.Abs(current)
	if err != nil || abs == recorded {
		return ""
	}
	return fmt.Sprintf("会话记录的工作目录是 %s,与当前 %s 不一致;路径相关的历史结论可能不适用", recorded, abs)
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
