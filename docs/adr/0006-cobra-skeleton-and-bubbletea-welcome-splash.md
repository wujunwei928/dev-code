# 引入 cobra 与 bubbletea：CLI 骨架与欢迎 TUI 层

状态：accepted。

REPL 刻意朴素是既有隐性决策：交互层长期只有 `>` 提示符与流式文本，CLI 入口停留在标准库 `flag` 的两个旗标（`-c`/`-r`），没有子命令、没有版本查询，启动横幅是一段 `fmt.Printf` 纯文本。这并非疏漏——repl.go 顶部注释早有「后续可在此层套 TUI，不动 agent 核心」的预留，朴素是当时的阶段性选择而非终局。本决策把这一隐性预留显式化：CLI 骨架迁移到 cobra，并在不动 REPL 主体的前提下引入 bubbletea 承载启动欢迎画面。

决策分三层。CLI 层：入口改为 `newRootCommand(deps)` 工厂，依赖注入 REPL 启动函数与 stdout/stderr，`main()` 只剩装配与 `Execute`；根命令无参数默认进 REPL，`-c`/`-r` 原样保留为根命令局部旗标（互斥校验前置到旗标解析，报错文案与退出码不变），新增 `version` 子命令（版本号经 ldflags 注入，默认 `dev`/`none`）与 `--no-logo` 旗标。画面层：新包 `internal/ui` 以 bubbletea 承载 splash-only 欢迎画面——logo 渐变逐行浮现、状态行错落出现，动画结束定格帧留在 REPL 提示符上方、不清屏，任意键跳过、总时长约 2.5 秒硬上限；非 TTY（管道/重定向/CI）自动降级为迁移前格式的纯文本横幅，完全不启动 bubbletea。依赖层：引入 cobra 与 bubbletea/lipgloss/bubbles 三件套，go-isatty 由间接转直接依赖（运行时终端查询，不做环境变量猜测）。

权衡一：splash-only 而非整体 TUI 化。整体 TUI 化（输入框、流式输出渲染、权限确认 UI）会推翻 REPL 的行式交互模型，牵动输入读取、审批共享与 SIGINT 语义等既有约定，本期收益只有观感；splash-only 把 TUI 收敛在启动一瞬，动画退出即交还终端，`internal/repl` 零改动。`internal/ui` 不依赖 config/session（信息由 cmd 层装配成值结构传入），TUI 层与 agent/REPL 互不侵入——未来整体 TUI 化时无需重写核心。权衡二：依赖重量 vs 启动体验。为一个启动画面引入四个直接依赖，换来的是框架已解决的脏活——终端检测、真彩色到单色的自动降级、原始模式按键读取与 Windows Terminal 适配；自写同等能力成本更高且难以测试，而动画状态机与 CLI 解析都可不依赖真终端做单元测试，代价可控。

后续边界：REPL 整体 TUI 化（输入框、流式渲染、权限确认 UI）不在本期，若做另立 feature；动画风格与开关不进配置文件（本期只有 `--no-logo` 旗标）；`config show`、`resume` 等子命令收编与主题系统暂不做；bubbletea 对 Windows 旧版 conhost 不做特殊适配，色彩依赖 termenv 自动降级。
