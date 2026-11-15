package ui

import (
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// frameHold 是定格帧的最短滞留时长:本张为静态帧(直接完整显示,无动画),
// 滞留仅保证 bubbletea 渲染器(约 60fps 刷新)在退出前把整帧写到终端;
// 动画节奏与跳过机制由工单 03 在此基础上接管。
const frameHold = 150 * time.Millisecond

// holdDoneMsg 滞留结束消息:触发退出,控制权交还 REPL 装配流程。
type holdDoneMsg struct{}

// splashModel 承载欢迎定格帧:静态画面,按 WindowSizeMsg 上报的宽度渲染,
// 滞留 frameHold 后退出。不进备用屏幕,退出后帧保留在终端上(REPL 提示符在其下方)。
type splashModel struct {
	data  Data
	width int // 终端宽度;0 表示未知(按窄终端降级)
}

// newSplashModel 构造定格帧 Model;渲染经 lipgloss 默认渲染器(绑定 stdout,
// 色彩能力由样式库按终端自动降级,本包不做手工环境变量判断)。
func newSplashModel(d Data) splashModel {
	return splashModel{data: d}
}

// Init 启动滞留 tick:到时后退出,保证渲染器至少完整 flush 一帧定格画面。
func (m splashModel) Init() tea.Cmd {
	return tea.Tick(frameHold, func(time.Time) tea.Msg { return holdDoneMsg{} })
}

// Update 记录终端宽度(运行时终端查询的结果,bubbletea 经 ttyOutput 取得)并在滞留结束时退出。
func (m splashModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		return m, nil
	case holdDoneMsg:
		return m, tea.Quit
	default:
		return m, nil
	}
}

// View 渲染定格帧;帧尾 \n 保证 bubbletea 退出时的整行擦除只落在帧下方空行上。
func (m splashModel) View() string {
	return RenderFrame(m.data, m.width)
}

// ShowSplash 在 TTY 输出上运行定格帧:阻塞约 frameHold 后返回。输入显式置 nil——
// 完全不读 stdin、不改其模式,REPL 随后的行读取不受影响;输出必须是终端
// (由调用方经 UseSplash 分流保证),否则拿不到宽度、渲染可能为空。
func ShowSplash(d Data, out *os.File) error {
	p := tea.NewProgram(newSplashModel(d), tea.WithOutput(out), tea.WithInput(nil))
	_, err := p.Run()
	return err
}
