// Command devcode 启动 dev-code 编程 Agent 的 REPL。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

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
	"github.com/wujunwei928/dev-code/internal/ui"
)

// 版本三要素之版本号与提交哈希:构建时经 -ldflags "-X main.Version=... -X main.Commit=..." 注入,
// 本地源码构建保持默认 dev/none。
var (
	Version = "dev"
	Commit  = "none"
)

// runOptions 汇集根命令旗标解析结果;后续工单在此结构上挂新旗标并消费其值。
type runOptions struct {
	continueLatest bool   // -c:恢复最近一次会话
	resumeID       string // -r:恢复指定 id 的会话
	noLogo         bool   // --no-logo:跳过欢迎动画,经 ui.UseSplash 消费后走纯文本横幅路径
}

// rootDeps 汇集根命令工厂的外部依赖:CLI 层输出与默认路径的 REPL 启动函数。
// 生产装配 os.Stdout/os.Stderr/startREPL;测试注入字节缓冲与 stub。
type rootDeps struct {
	stdout  io.Writer
	stderr  io.Writer
	runREPL func(runOptions) error
}

// newRootCommand 构造 cobra 根命令:无参数进 REPL,-c/-r 恢复会话,version 输出版本信息。
func newRootCommand(deps rootDeps) *cobra.Command {
	opts := &runOptions{}
	cmd := &cobra.Command{
		Use:           "devcode",
		Short:         "dev-code 编程 Agent 的终端 REPL",
		SilenceErrors: true, // 错误统一经 executeCommand 以 ✗ 前缀写入 stderr,保持迁移前文案
		SilenceUsage:  true,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			// -c/-r 互斥校验,文案与迁移前一致(校验从 REPL 装配前置到旗标解析后)。
			if opts.resumeID != "" && opts.continueLatest {
				return errors.New("-c 与 -r 不能同时使用")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return deps.runREPL(*opts)
		},
	}
	cmd.Flags().BoolVarP(&opts.continueLatest, "continue", "c", false, "恢复最近一次会话")
	cmd.Flags().StringVarP(&opts.resumeID, "resume", "r", "", "恢复指定 id 的会话(id 见启动横幅)")
	cmd.Flags().BoolVar(&opts.noLogo, "no-logo", false, "跳过欢迎动画")
	cmd.SetOut(deps.stdout)
	cmd.SetErr(deps.stderr)
	// completion 脚本生成器不在 spec 内,不暴露为子命令。
	cmd.CompletionOptions.DisableDefaultCmd = true
	cmd.AddCommand(newVersionCommand())
	return cmd
}

// newVersionCommand 构造 version 子命令:输出版本三要素,不播横幅、不进 REPL。
func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "输出版本号与构建信息",
		RunE: func(cmd *cobra.Command, args []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "devcode v%s (%s, %s)\n", Version, Commit, runtime.Version())
			return nil
		},
	}
}

// executeCommand 执行根命令并返回进程退出码:失败时错误以迁移前的 ✗ 前缀格式写入 stderr。
func executeCommand(cmd *cobra.Command, stderr io.Writer) int {
	if err := cmd.Execute(); err != nil {
		fmt.Fprintf(stderr, "✗ %v\n", err)
		return 1
	}
	return 0
}

func main() {
	deps := rootDeps{stdout: os.Stdout, stderr: os.Stderr, runREPL: startREPL}
	os.Exit(executeCommand(newRootCommand(deps), deps.stderr))
}

// startREPL 承载根命令默认路径的全部装配与启动:
// 硬错误段(模板生成 → 配置校验 → api_key)在任何画面之前同步执行,
// 失败走纯文本 stderr + 非零退出、完全不构造 bubbletea;随后按 TTY 分流——
// stdout/stdin 皆为终端且未指定 --no-logo 时播欢迎动画(internal/ui),会话恢复与动画
// 并行执行(恢复超过约 300ms 浮现 spinner,完成后会话行异步填充,硬上限 2.5s 兜底);
// 其余(管道/重定向/CI、--no-logo)保持迁移前行为:会话恢复同步完成后打纯文本横幅。
// 错误交由 executeCommand 统一以 ✗ 前缀输出。
func startREPL(opts runOptions) error {
	// 配置加载:全局 TOML(~/.devcode/config.toml)、项目 TOML(<workdir>/.devcode/config.toml,
	// 跟随 DEV_CODE_WORKDIR 解析出的工作目录)与环境变量合并;文件严格校验,出错即退出。
	globalPath := globalConfigPath()
	projectPath := projectConfigPath(config.WorkdirFromEnv())
	// 首次引导(B2):全局配置文件缺席时写入全注释模板;项目配置不自动生成(入库是用户显式意愿)。
	// 生成失败不致命:打一行 ⚠ 后照常启动(对齐会话持久化的降级惯例)。
	firstRun := globalPath != "" && !fileExists(globalPath)
	if err := config.EnsureTemplate(globalPath); err != nil {
		fmt.Fprintf(os.Stderr, "⚠ 全局配置模板生成失败,已跳过引导: %v\n", err)
		firstRun = false
	}
	eff, err := config.Load(globalPath, projectPath)
	if err != nil {
		// 错误文案自带出错文件的路径与原因(config 包提供)。
		return err
	}
	cfg := eff.Config
	if cfg.APIKey == "" {
		return errors.New("未设置 API key,请设置环境变量 DEV_CODE_API_KEY(或 ANTHROPIC_API_KEY)")
	}

	// 欢迎画面信息与迁移前横幅同源:纯文本横幅与动画帧共用一套值级装配。
	// 会话行与警告由并行恢复异步填充(动画路径)或在同步恢复后填充(纯文本路径)。
	data := ui.Data{
		Version:  Version,
		Provider: cfg.BaseURL,
		Model:    cfg.Model,
		Mode:     cfg.PermissionMode,
		Config:   configSources(fileExists(globalPath), fileExists(projectPath)),
	}
	if firstRun {
		data.FirstRun = "首次运行:已生成全局配置模板 " + globalPath
	}

	var (
		sess    *session.Session
		store   *session.Store
		resumed bool
	)
	splash := ui.UseSplash(ui.IsTTY(os.Stdout), ui.IsTTY(os.Stdin), opts.noLogo)
	if splash {
		// 会话恢复与动画并行(PRD 加载时序):恢复结果走两条带缓冲通道——
		// 值级行给画面异步填充,完整会话(或硬错误)在动画退出后交给本 goroutine。
		// 硬错误(如 -r 指定不存在的 id)统一在动画退出、终端恢复后以 ✗ 输出。
		resultCh := make(chan splashRestore, 1)
		lineCh := make(chan ui.RestoreInfo, 1)
		go func() {
			r := splashRestore{}
			r.sess, r.store, r.resumed, r.err = openSession(cfg, opts.resumeID, opts.continueLatest)
			line := ui.RestoreInfo{}
			if r.err == nil {
				line = restoreInfo(r.resumed, r.store, r.sess, cfg.Workdir)
			}
			lineCh <- line
			resultCh <- r
		}()
		splashErr := ui.ShowSplash(data, lineCh, os.Stdin, os.Stdout)
		// 兜底等待恢复完成:REPL 需要会话;回退横幅也要求会话行完整。
		r := <-resultCh
		if r.err != nil {
			// 硬错误语义与迁移前一致:✗ 前缀 + 非零退出(经 executeCommand)。
			return r.err
		}
		if r.store != nil {
			defer r.store.Close()
		}
		sess, store, resumed = r.sess, r.store, r.resumed
		fillRestoreData(&data, restoreInfo(resumed, store, sess, cfg.Workdir))
		if splashErr != nil {
			// 画面异常不阻断 REPL:告警后回退纯文本横幅(同首次引导的降级惯例)。
			fmt.Fprintf(os.Stderr, "⚠ 欢迎画面异常,已回退纯文本横幅: %v\n", splashErr)
			fmt.Fprint(os.Stdout, ui.PlainBanner(data))
		}
	} else {
		// 会话持久化:默认新会话;-c 恢复最近,-r 恢复指定 id(ADR-0004)。
		// 恢复失败是硬错误,在画面之前完成,横幅带上会话行。
		var err error
		sess, store, resumed, err = openSession(cfg, opts.resumeID, opts.continueLatest)
		if err != nil {
			return err
		}
		if store != nil {
			defer store.Close()
		}
		fillRestoreData(&data, restoreInfo(resumed, store, sess, cfg.Workdir))
		fmt.Fprint(os.Stdout, ui.PlainBanner(data))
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
		return err
	}
	return nil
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

// projectConfigPath 返回项目配置文件路径 <workdir>/.devcode/config.toml;
// 只查该目录一层,不向上遍历目录树,找不到就当没有。
func projectConfigPath(workdir string) string {
	return filepath.Join(workdir, ".devcode", "config.toml")
}

// openSession 按旗标解析会话:默认新建;-c 恢复最近;-r 恢复指定 id。
// 解析/恢复失败是硬错误,返回错误由调用方以 ✗ + 非零退出处理(不在此直接退出:
// 动画路径的恢复在 goroutine 中执行,退出须发生在 bubbletea 交还终端之后)。
// 持久化创建失败不炸会话:降级为内存会话并告警(同运行中写盘失败的降级语义)。
func openSession(cfg config.Config, resumeID string, continueLatest bool) (*session.Session, *session.Store, bool, error) {
	dir := session.SessionsDir(cfg.Workdir)
	path, err := resolveResumePath(dir, resumeID, continueLatest)
	if err != nil {
		return nil, nil, false, err
	}
	if path == "" {
		sess, store, err := session.NewPersisted(dir, cfg.Model, cfg.Workdir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "⚠ 创建会话文件失败,已降级为内存会话: %v\n", err)
			return session.New(), nil, false, nil
		}
		return sess, store, false, nil
	}
	sess, store, err := session.Resume(path)
	if err != nil {
		return nil, nil, false, fmt.Errorf("恢复会话失败: %v", err)
	}
	return sess, store, true, nil
}

// splashRestore 汇集并行会话恢复的完整结果:动画退出后交给 REPL 装配;
// err 为恢复硬错误(非 nil 时其余字段为零值,调用方以 ✗ + 非零退出处理)。
type splashRestore struct {
	sess    *session.Session
	store   *session.Store
	resumed bool
	err     error
}

// restoreInfo 把会话恢复结果装配成画面文案(会话行与工作目录不一致警告):
// 「恢复结果 → 会话行/警告」的统一单点——动画路径在并行恢复 goroutine 中装配并经
// 管道异步送达画面,纯文本路径在同步恢复后装配,两处共用。
func restoreInfo(resumed bool, store *session.Store, sess *session.Session, workdir string) ui.RestoreInfo {
	info := ui.RestoreInfo{Session: sessionLine(resumed, store, sess)}
	if resumed {
		info.Warning = workdirWarning(workdir, store.Meta().Workdir)
	}
	return info
}

// fillRestoreData 把恢复结果文案填进欢迎画面信息;info 经 restoreInfo 装配。
// 纯文本横幅路径在同步恢复后填充,动画路径在并行恢复完成后填充(会话行异步出现)。
func fillRestoreData(data *ui.Data, info ui.RestoreInfo) {
	data.Session = info.Session
	data.Warning = info.Warning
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

// configSources 拼装配置加载情况的值级文案:至少一个配置文件存在时报告加载情况
// (全局 + 项目 / 仅其一);都不存在返回空串,该行不显示。
// 语义是「文件已进入加载链」——B2 首次引导后全局文件恒存在,横幅恒显示「全局」属预期,
// 逐项来源以 /config 为准。横幅对齐前缀由 internal/ui 的渲染函数负责。
func configSources(global, project bool) string {
	switch {
	case global && project:
		return "全局 + 项目"
	case global:
		return "全局"
	case project:
		return "项目"
	default:
		return ""
	}
}

// sessionLine 拼装会话状态行的值级文案:恢复会话、新建持久会话、内存降级三态,
// 文案与迁移前横幅逐字一致;纯文本横幅与定格帧共用此装配。
func sessionLine(resumed bool, store *session.Store, sess *session.Session) string {
	switch {
	case resumed:
		meta := store.Meta()
		return fmt.Sprintf("已恢复 %s（%d 条消息，创建于 %s）",
			meta.ID, sess.Len(), meta.CreatedAt.Format("2006-01-02 15:04:05"))
	case store != nil:
		return store.Meta().ID
	default:
		return "内存会话（持久化不可用）"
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
