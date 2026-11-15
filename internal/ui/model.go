package ui

import (
	"math"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// frameHold 退出前的定格滞留:保证 bubbletea 渲染器把最后一帧完整写到终端再交还
// 控制权(工单 02 引入;03 起作为所有退出路径的统一滞留保留)。
const frameHold = 150 * time.Millisecond

// revealedAll 是 reveal 前沿的哨兵值:全部行已浮现(按键定格/静态模式)。
const revealedAll = math.MaxInt32

// timing 汇集动画时间参数:均为注入值,生产用 defaultTiming;测试以假消息驱动
// 状态机断言节奏语义,不经真终端、不真实等待(PRD:接缝 2)。
type timing struct {
	lineInterval   time.Duration // logo 每行浮现间隔
	statusInterval time.Duration // 状态行错落出现间隔
	minDisplay     time.Duration // 最短展示时长(自然完成的下限,跳过不等待它)
	maxDuration    time.Duration // 硬上限(到点即退出,即便恢复未完成)
	spinnerDelay   time.Duration // 恢复超过该时长才浮现 spinner
	frameHold      time.Duration // 退出前滞留(渲染器 flush)
}

// defaultTiming 生产节奏:logo 每行 80ms、状态行错落 150ms,reveal 约 1.1–1.5s,
// 与最短展示 1.2s、硬上限 2.5s 一起落在 PRD 的总时长带(约 1.2–1.8s)内。
var defaultTiming = timing{
	lineInterval:   80 * time.Millisecond,
	statusInterval: 150 * time.Millisecond,
	minDisplay:     1200 * time.Millisecond,
	maxDuration:    2500 * time.Millisecond,
	spinnerDelay:   300 * time.Millisecond,
	frameHold:      frameHold,
}

// RestoreInfo 并行会话恢复的值级结果:会话行与工作目录不一致警告。由 cmd 层从
// openSession 结果装配,本包不依赖 config/session,保持 TUI 层独立。
type RestoreInfo struct {
	Session string // 会话行文案(id / 已恢复 / 内存降级);空串省略该行
	Warning string // 工作目录不一致警告;空串省略该行
}

// restoreMsg 并行恢复完成:会话行异步填充进画面(不重播动画)。
type restoreMsg struct{ info RestoreInfo }

// waitRestore 把恢复结果管道接进 bubbletea 事件循环:管道有值时以 restoreMsg 呈现。
// 管道须带缓冲,恢复方在动画已退出时发送也不阻塞。
func waitRestore(ch <-chan RestoreInfo) tea.Cmd {
	return func() tea.Msg { return restoreMsg{info: <-ch} }
}

// 状态机的自产消息:reveal 节拍、最短展示/硬上限/spinner 延迟/静态滞留到点、退出滞留结束。
type (
	revealTickMsg   struct{}
	minDisplayMsg   struct{}
	maxDurationMsg  struct{}
	spinnerDelayMsg struct{}
	staticHoldMsg   struct{}
	holdQuitMsg     struct{}
)

// splashModel 承载欢迎动画的 staged reveal 状态机:宽度已知后逐行浮现(logo 每行
// 约 80ms、状态行错落出现),并行会话恢复完成后会话行异步填充;窄终端为静态模式,
// 完整降级帧立即呈现、不构造动画。不进备用屏幕,退出后帧保留在终端上(REPL 提示符
// 在其下方)。
type splashModel struct {
	data    Data
	timing  timing
	restore <-chan RestoreInfo // 并行会话恢复管道;nil 表示无恢复
	spin    spinner.Model      // 恢复进行中的加载指示(bubbles 组件)

	width          int    // 终端宽度;0 表示未知(按窄终端降级)
	awaitingWidth  bool   // 是否等待首个 WindowSizeMsg(动画在其后启动,静态/动画在此分流)
	static         bool   // 窄终端静态模式:完整降级帧立即呈现,不逐行浮现、不转 spinner
	revealed       int    // 已浮现的行数(reveal 前沿)
	skip           bool   // 任意键已定格(绕过最短展示)
	minReached     bool   // 最短展示时长已到
	capped         bool   // 硬上限已到(到点即退出)
	staticHoldDone bool   // 静态模式滞留已结束
	restored       bool   // 并行恢复已完成(无恢复管道时为 true)
	session        string // 恢复完成后的会话行文案
	warning        string // 恢复完成后的工作目录警告
	spinVisible    bool   // spinner 行已浮现(浮现期间驱动其动画,恢复完成后消失并停转)
	quitScheduled  bool   // 退出滞留已调度(只调度一次)
}

// newSplashModel 构造动画 Model;渲染经 lipgloss 默认渲染器(绑定 stdout,
// 色彩能力由样式库按终端自动降级,本包不做手工环境变量判断)。
func newSplashModel(d Data, restore <-chan RestoreInfo, t timing) splashModel {
	return splashModel{
		data:          d,
		timing:        t,
		restore:       restore,
		spin:          spinner.New(spinner.WithSpinner(spinner.Dot)),
		awaitingWidth: true,
		restored:      restore == nil,
	}
}

// Init 调度硬上限到点命令(自程序启动计,动画被卡死时兜底退出)并把并行恢复管道
// 接进事件循环;宽度由 bubbletea 启动时经 WindowSizeMsg 上报,reveal 在其后启动。
func (m splashModel) Init() tea.Cmd {
	cmds := []tea.Cmd{after(m.timing.maxDuration, maxDurationMsg{})}
	if m.restore != nil {
		cmds = append(cmds, waitRestore(m.restore))
	}
	return batchCmds(cmds)
}

// Update 驱动状态机:宽度消息分流静态/动画,假节拍推进浮现前沿,任意键定格,
// 时长到点与恢复完成共同决定退出;每次更新末尾统一检查退出条件。
func (m splashModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.awaitingWidth = false
		if m.width < logoWidth {
			// 窄终端:静态模式,完整降级帧立即呈现(PRD:窄终端降级,不构造动画),
			// 仅以 frameHold 滞留(硬上限已由 Init 调度,恢复慢时不无限挂起)。
			m.static = true
			m.revealed = revealedAll
			cmds = append(cmds, after(m.timing.frameHold, staticHoldMsg{}))
			break
		}
		if m.skip { // 宽度未知时已按键:直接定格,不再逐行浮现
			m.revealed = revealedAll
			break
		}
		// 动画起点:最短展示与 spinner 延迟自此计时。
		m.revealed = 1
		cmds = append(cmds, m.nextRevealTick(),
			after(m.timing.minDisplay, minDisplayMsg{}),
			after(m.timing.spinnerDelay, spinnerDelayMsg{}))
	case revealTickMsg:
		if m.revealActive() && m.revealed < len(m.frameLines()) {
			m.revealed++
			cmds = append(cmds, m.nextRevealTick())
		}
	case tea.KeyMsg:
		// 任意键定格:宽度未知时也记录(宽度到达后直接定格),静态模式无动画可跳。
		// 已浮现的 spinner 一并冻结(定格后画面完全静止),恢复完成后会话行仍异步填充。
		if m.static || m.skip {
			break
		}
		m.skip = true
		m.spinVisible = false
		if !m.awaitingWidth {
			m.revealed = revealedAll
		}
	case restoreMsg:
		before := len(m.frameLines())
		m.restored = true
		m.session = msg.info.Session
		m.warning = msg.info.Warning
		m.spinVisible = false
		// 恢复行插入位已被浮现前沿越过时同步推进前沿:填充行立即出现,
		// 且已浮现的行不因插入而后移出画面(异步填充,不重播动画)。
		if m.revealed > sessionSlotIndex(m.data, m.width) {
			m.revealed += len(m.frameLines()) - before
		}
	case spinnerDelayMsg:
		if !m.revealActive() || m.restored {
			break
		}
		m.spinVisible = true
		if m.revealed > sessionSlotIndex(m.data, m.width) {
			m.revealed++
		}
		cmds = append(cmds, m.spin.Tick)
	case spinner.TickMsg:
		if !m.spinVisible {
			break
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		cmds = append(cmds, cmd)
	case minDisplayMsg:
		m.minReached = true
	case maxDurationMsg:
		m.capped = true
	case staticHoldMsg:
		m.staticHoldDone = true
	case holdQuitMsg:
		return m, tea.Quit
	}
	if cmd := m.checkQuit(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return m, batchCmds(cmds)
}

// revealActive 报告逐行浮现是否仍在进行(非静态、宽度已知、未跳过、未到硬上限)。
func (m splashModel) revealActive() bool {
	return !m.static && !m.awaitingWidth && !m.skip && !m.capped
}

// checkQuit 在退出条件满足时调度退出滞留(quitScheduled 保证只调度一次):
// 硬上限到点立即退出,即便恢复未完成(上限兜底,动画不被拖慢);动画路径要求
// 定格完成且(已跳过或最短展示已到)且恢复完成;静态路径要求滞留结束且恢复完成。
func (m *splashModel) checkQuit() tea.Cmd {
	if m.quitScheduled {
		return nil
	}
	eligible := m.capped ||
		(m.static && m.staticHoldDone && m.restored) ||
		(!m.static && !m.awaitingWidth && m.settled() && (m.skip || m.minReached) && m.restored)
	if !eligible {
		return nil
	}
	m.quitScheduled = true
	return after(m.timing.frameHold, holdQuitMsg{})
}

// settled 报告画面是否定格完成(按键跳过或前沿覆盖全部行)。
func (m splashModel) settled() bool {
	return m.skip || m.revealed >= len(m.frameLines())
}

// nextRevealTick 在仍有未浮现行时调度下一节拍;下一行尚属 logo(行号 0..3)用行间隔,
// 版本行及之后的状态行用错落间隔。
func (m splashModel) nextRevealTick() tea.Cmd {
	if m.revealed >= len(m.frameLines()) {
		return nil
	}
	d := m.timing.statusInterval
	if m.revealed < len(logoLines) {
		d = m.timing.lineInterval
	}
	return after(d, revealTickMsg{})
}

// after 在 d 时长后投递 msg 的命令;状态机对时间参数的唯一消费点。
func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// batchCmds 合并命令,过滤 nil。
func batchCmds(cmds []tea.Cmd) tea.Cmd {
	var live []tea.Cmd
	for _, c := range cmds {
		if c != nil {
			live = append(live, c)
		}
	}
	switch len(live) {
	case 0:
		return nil
	case 1:
		return live[0]
	default:
		return tea.Batch(live...)
	}
}

// frameLines 当前画面行列表:基础信息 + 已完成的并行恢复填充 + 恢复进行中的
// spinner 行(浮现后占会话行位)。
func (m splashModel) frameLines() []string {
	pending := ""
	if m.spinVisible && !m.restored {
		pending = "session:  " + m.spin.View() + " 正在恢复会话…"
	}
	d := m.data
	d.Session = m.session
	d.Warning = m.warning
	return frameLines(d, m.width, lipgloss.DefaultRenderer(), pending)
}

// View 渲染当前已浮现的前沿行;每行以 \n 结尾——bubbletea 退出时的整行擦除只落在
// 帧下方空行上。宽度未知时返回空串(等待首个 WindowSizeMsg)。
func (m splashModel) View() string {
	if m.awaitingWidth {
		return ""
	}
	lines := m.frameLines()
	n := min(m.revealed, len(lines))
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	for _, line := range lines[:n] {
		b.WriteString(line + "\n")
	}
	return b.String()
}

// ShowSplash 在 TTY 上播放欢迎动画并阻塞到退出:out 输出画面,in 供任意键跳过
// (bubbletea 原始模式读取,退出时恢复终端状态;动画期间的按键被消费,不泄漏给 REPL)。
// restore 为并行会话恢复结果管道(nil 表示无恢复):完成前会话行位置按延迟浮现
// spinner,完成后会话行异步填充进定格帧。
func ShowSplash(d Data, restore <-chan RestoreInfo, in, out *os.File) error {
	p := tea.NewProgram(newSplashModel(d, restore, defaultTiming),
		tea.WithOutput(out), tea.WithInput(in))
	_, err := p.Run()
	return err
}
