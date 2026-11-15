package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
)

// testTiming 测试用时间参数:全部压到 1ms,被调度出的命令即使真实运行也不等待;
// 节推进与时长约束由假消息驱动状态断言,不经真终端、不真实等待(PRD:接缝 2)。
func testTiming() timing {
	return timing{
		lineInterval:   time.Millisecond,
		statusInterval: time.Millisecond,
		minDisplay:     time.Millisecond,
		maxDuration:    time.Millisecond,
		spinnerDelay:   time.Millisecond,
		frameHold:      time.Millisecond,
	}
}

// revealData 构造动画状态机测试的信息载体:会话行与警告由并行恢复异步填充,初始不带,
// 与生产装配一致(splash 路径下 openSession 与动画并行)。
func revealData() Data {
	d := testData()
	d.Session = ""
	d.Warning = ""
	return d
}

// firstLines 渲染定格帧前 n 行(含行尾换行),作为 reveal 中间态的期望值来源。
func firstLines(d Data, width, n int) string {
	lines := strings.Split(strings.TrimSuffix(RenderFrame(d, width), "\n"), "\n")
	return strings.Join(lines[:n], "\n") + "\n"
}

// drive 依次投递消息并返回最终模型(Update 返回 tea.Model 接口,统一在此断言回具体类型)。
func drive(m splashModel, msgs ...tea.Msg) splashModel {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		m = next.(splashModel)
	}
	return m
}

// send 投递一条消息并返回其命令(调度断言用)。
func send(m splashModel, msg tea.Msg) (splashModel, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(splashModel), cmd
}

// ticks 构造 n 个假 reveal 节拍消息。
func ticks(n int) []tea.Msg {
	msgs := make([]tea.Msg, n)
	for i := range msgs {
		msgs[i] = revealTickMsg{}
	}
	return msgs
}

// totalLines 完整定格帧的行数。
func totalLines(d Data, width int) int {
	return len(strings.Split(strings.TrimSuffix(RenderFrame(d, width), "\n"), "\n"))
}

// 行为:reveal 节推进——宽度未知前画面为空;宽度消息后浮现首行,此后每收到一次
// 假 tick 多浮现一行,行序与定格帧一致;reveal 完成后画面与 RenderFrame 逐字节一致,
// 多余的 tick 不再改变画面。
func TestRevealProgression(t *testing.T) {
	d := revealData()
	m := newSplashModel(d, nil, testTiming())
	if m.View() != "" {
		t.Fatalf("宽度未知前画面应为空,实际 %q", m.View())
	}
	m = drive(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	total := totalLines(d, 100)
	for shown := 1; shown <= total; shown++ {
		if got, want := m.View(), firstLines(d, 100, shown); got != want {
			t.Fatalf("应浮现 %d 行:\n期望 %q\n实际 %q", shown, want, got)
		}
		if shown < total {
			m = drive(m, revealTickMsg{})
		}
	}
	if got, want := m.View(), RenderFrame(d, 100); got != want {
		t.Fatalf("reveal 完成后应与定格帧逐字节一致:\n%q\n%q", got, want)
	}
	m2 := drive(m, revealTickMsg{})
	if m2.View() != m.View() {
		t.Fatal("reveal 完成后的多余 tick 不应改变画面")
	}
}

// 行为:reveal 节拍链——reveal 进行中每个节拍调度下一节拍;完成前的节拍不调度退出
// (退出滞留只在定格条件满足后出现)。
func TestRevealSchedulesNextTick(t *testing.T) {
	d := revealData()
	m := drive(newSplashModel(d, nil, testTiming()), tea.WindowSizeMsg{Width: 100, Height: 30})
	total := totalLines(d, 100)
	for i := 0; i < total-2; i++ {
		var cmd tea.Cmd
		m, cmd = send(m, revealTickMsg{})
		if cmd == nil {
			t.Fatalf("第 %d 次节拍应调度下一节拍", i+1)
		}
		if _, ok := cmd().(revealTickMsg); !ok {
			t.Fatalf("reveal 进行中应调度下一节拍,实际 %T", cmd())
		}
	}
	// 最后一次节拍完成 reveal:不再调度节拍;最短展示未到也不调度退出。
	var cmd tea.Cmd
	m, cmd = send(m, revealTickMsg{})
	if cmd != nil {
		t.Fatalf("reveal 完成且最短展示未到不应调度命令,实际 %T", cmd())
	}
	_ = m
}

// 行为:任意键立即定格——reveal 中途按键后画面即为完整定格帧,后续假 tick 不再推进
// (不再继续 reveal);跳过绕过最短展示,恢复已完成时按键当次即调度退出滞留,滞留结束
// 触发退出命令。
func TestRevealSkip(t *testing.T) {
	d := revealData()
	m := drive(newSplashModel(d, nil, testTiming()), tea.WindowSizeMsg{Width: 100, Height: 30})
	m = drive(m, revealTickMsg{}) // 仅浮现 2 行时按键
	m, cmd := send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if got, want := m.View(), RenderFrame(d, 100); got != want {
		t.Fatalf("按键后应立即定格完整帧:\n%q\n%q", got, want)
	}
	// 跳过绕过最短展示:恢复视为已完成(nil 管道),当次调度退出滞留。
	if cmd == nil {
		t.Fatal("跳过后应调度退出滞留")
	}
	if _, ok := cmd().(holdQuitMsg); !ok {
		t.Fatalf("应调度退出滞留,实际 %T", cmd())
	}
	// 定格后假 tick 不再改变画面。
	m2 := drive(m, revealTickMsg{}, revealTickMsg{})
	if m2.View() != m.View() {
		t.Fatal("定格后的假 tick 不应改变画面")
	}
	// 滞留结束消息触发退出命令。
	var quit tea.Cmd
	m2, quit = send(m2, holdQuitMsg{})
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("滞留结束应产生退出命令,实际 %T", quit())
	}
}

// 行为:宽度未知时按键同样定格——随后到达的宽度消息直接呈现完整帧并调度退出。
func TestSkipBeforeWidth(t *testing.T) {
	d := revealData()
	m := drive(newSplashModel(d, nil, testTiming()), tea.KeyMsg{Type: tea.KeySpace})
	m, cmd := send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	if got, want := m.View(), RenderFrame(d, 100); got != want {
		t.Fatalf("宽度消息后应呈现完整定格帧:\n%q\n%q", got, want)
	}
	if cmd == nil {
		t.Fatal("已跳过时应调度退出滞留")
	}
	if _, ok := cmd().(holdQuitMsg); !ok {
		t.Fatalf("应调度退出滞留,实际 %T", cmd())
	}
}

// 行为:最短展示门槛——reveal 完成、恢复已完成,但最短展示消息未到时不调度退出;
// 最短展示到达后调度退出滞留,滞留结束触发退出命令。
func TestMinDisplayGate(t *testing.T) {
	d := revealData()
	m := drive(newSplashModel(d, nil, testTiming()), tea.WindowSizeMsg{Width: 100, Height: 30})
	m = drive(m, ticks(totalLines(d, 100)-1)...) // reveal 完成
	var cmd tea.Cmd
	m, cmd = send(m, tea.MouseMsg{}) // 无关消息试探:最短展示未到不应调度退出
	if cmd != nil {
		t.Fatalf("最短展示未到不应调度退出,实际 %T", cmd())
	}
	m, cmd = send(m, minDisplayMsg{})
	if cmd == nil {
		t.Fatal("最短展示到达应调度退出滞留")
	}
	if _, ok := cmd().(holdQuitMsg); !ok {
		t.Fatalf("应调度退出滞留,实际 %T", cmd())
	}
	var quit tea.Cmd
	_, quit = send(m, holdQuitMsg{})
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("滞留结束应产生退出命令,实际 %T", quit())
	}
}

// 行为:硬上限——恢复未完成、reveal 未完成时,上限消息到点即调度退出(上限优先,
// 保证动画不被拖慢);滞留结束触发退出命令。
func TestHardCapForcesQuit(t *testing.T) {
	ch := make(chan RestoreInfo, 1) // 无值:恢复未完成
	m := drive(newSplashModel(revealData(), ch, testTiming()),
		tea.WindowSizeMsg{Width: 100, Height: 30})
	m, cmd := send(m, maxDurationMsg{})
	if cmd == nil {
		t.Fatal("硬上限到点应调度退出滞留")
	}
	if _, ok := cmd().(holdQuitMsg); !ok {
		t.Fatalf("应调度退出滞留,实际 %T", cmd())
	}
	var quit tea.Cmd
	_, quit = send(m, holdQuitMsg{})
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("滞留结束应产生退出命令,实际 %T", quit())
	}
}

// 行为:并行恢复的管道接缝——waitRestore 把有值的管道接进事件循环,命令运行即得到
// 恢复消息;Init 恒调度硬上限到点命令(动画被卡死时兜底退出),有恢复管道时合并等待命令。
func TestRestoreChannel(t *testing.T) {
	d := revealData()
	ch := make(chan RestoreInfo, 1)
	ch <- RestoreInfo{Session: "s1", Warning: "w1"}
	msg, ok := waitRestore(ch)().(restoreMsg)
	if !ok || msg.info.Session != "s1" || msg.info.Warning != "w1" {
		t.Fatalf("等待命令应产生恢复消息,实际 %T %+v", msg, msg)
	}
	// Init 恒非 nil:无恢复管道时仅硬上限命令,运行后到点产生上限消息。
	m := newSplashModel(d, nil, testTiming())
	initCmd := m.Init()
	if initCmd == nil {
		t.Fatal("Init 应调度硬上限到点命令")
	}
	if _, ok := initCmd().(maxDurationMsg); !ok {
		t.Fatalf("硬上限命令应产生上限消息,实际 %T", initCmd())
	}
	// 有恢复管道时 Init 合并等待命令(经 tea.Batch 并发,顺序不保证,不断言其消息)。
	if newSplashModel(d, ch, testTiming()).Init() == nil {
		t.Fatal("有恢复管道时 Init 应返回命令")
	}
}

// 行为:并行恢复异步填充——恢复先到(前沿未及会话行位)时会话行按位浮现,最终帧与
// 完整定格帧逐字节一致;恢复后到(前沿已越过会话行位)时会话行与警告立即出现,
// 已浮现行不消失、reveal 不回退,继续推进后仍收敛到完整定格帧。
func TestRestoreAsyncFill(t *testing.T) {
	d := revealData()
	full := testData()
	const width = 100
	total := totalLines(full, width)

	// 恢复先到:前沿仅 2 行,会话行位尚未浮现。
	m := drive(newSplashModel(d, nil, testTiming()), tea.WindowSizeMsg{Width: width, Height: 30})
	m = drive(m, revealTickMsg{})
	m = drive(m, restoreMsg{info: RestoreInfo{Session: full.Session, Warning: full.Warning}})
	if strings.Contains(m.View(), "session:") {
		t.Fatal("前沿未及会话行位时会话行应按位浮现而非立即出现")
	}
	m = drive(m, ticks(total-2)...)
	if got, want := m.View(), RenderFrame(full, width); got != want {
		t.Fatalf("恢复先到应收敛到完整定格帧:\n%q\n%q", got, want)
	}

	// 恢复后到:前沿越过会话行位后再完成恢复。
	m = drive(newSplashModel(d, nil, testTiming()), tea.WindowSizeMsg{Width: width, Height: 30})
	m = drive(m, ticks(sessionSlotIndex(d, width))...) // 前沿推进到会话行位之后
	m = drive(m, restoreMsg{info: RestoreInfo{Session: full.Session, Warning: full.Warning}})
	view := m.View()
	if !strings.Contains(view, "session:  "+full.Session) || !strings.Contains(view, "⚠ "+full.Warning) {
		t.Fatalf("恢复完成后应异步填充会话行与警告:\n%s", view)
	}
	m = drive(m, ticks(total)...)
	if got, want := m.View(), RenderFrame(full, width); got != want {
		t.Fatalf("恢复后到也应收敛到完整定格帧:\n%q\n%q", got, want)
	}
}

// 行为:spinner 延迟浮现——恢复未完成时延迟消息在会话行位浮现 spinner 行并启动其
// 动画(前沿已越过该行位时立即可见);恢复完成后被会话行替换;恢复先完成再收到
// 延迟消息则不浮现(快恢复无残影);spinner 节拍只在其可见时推进画面。
func TestSpinnerDelay(t *testing.T) {
	d := revealData()
	ch := make(chan RestoreInfo, 1) // 无值:恢复未完成
	m := drive(newSplashModel(d, ch, testTiming()), tea.WindowSizeMsg{Width: 100, Height: 30})
	m = drive(m, ticks(sessionSlotIndex(d, 100))...) // 前沿推进到会话行位之后
	var cmd tea.Cmd
	m, cmd = send(m, spinnerDelayMsg{})
	view := m.View()
	lines := strings.Split(strings.TrimSuffix(view, "\n"), "\n")
	idx := sessionSlotIndex(d, 100)
	if idx >= len(lines) || !strings.HasPrefix(lines[idx], "session:  ") || !strings.Contains(view, "正在恢复会话") {
		t.Fatalf("延迟到点应在会话行位浮现 spinner 行:\n%s", view)
	}
	if cmd == nil {
		t.Fatal("spinner 浮现应启动其动画命令")
	}
	// 恢复完成 → 替换为会话行。
	m = drive(m, restoreMsg{info: RestoreInfo{Session: "已恢复 abc123"}})
	if strings.Contains(m.View(), "正在恢复会话") {
		t.Fatal("恢复完成后 spinner 行应被会话行替换")
	}
	if !strings.Contains(m.View(), "session:  已恢复 abc123") {
		t.Fatalf("恢复完成后应显示会话行:\n%s", m.View())
	}

	// 快恢复:先完成再收到延迟消息 → 不浮现 spinner 残影。
	ch2 := make(chan RestoreInfo, 1)
	ch2 <- RestoreInfo{Session: "s"}
	m2 := drive(newSplashModel(d, ch2, testTiming()), tea.WindowSizeMsg{Width: 100, Height: 30})
	m2 = drive(m2, restoreMsg{info: RestoreInfo{Session: "s"}}, spinnerDelayMsg{})
	if strings.Contains(m2.View(), "正在恢复会话") {
		t.Fatal("快恢复不应浮现 spinner 残影")
	}
	// spinner 节拍:不可见时不产生后续动画命令。
	var spinCmd tea.Cmd
	_, spinCmd = send(m2, spinner.TickMsg{ID: m2.spin.ID()})
	if spinCmd != nil {
		t.Fatal("spinner 不可见时不应继续调度动画")
	}
}

// 行为:Model 契约——假 WindowSizeMsg 上报窄宽度后画面即为完整降级帧(静态,不逐行
// 浮现),reveal tick 不改变它。
func TestSplashModelContract(t *testing.T) {
	d := revealData()
	m := drive(newSplashModel(d, nil, testTiming()), tea.WindowSizeMsg{Width: 20, Height: 10})
	if got, want := m.View(), RenderFrame(d, 20); got != want {
		t.Fatalf("窄宽度应立即呈现完整降级帧:\n%q\n%q", got, want)
	}
	m2 := drive(m, revealTickMsg{})
	if m2.View() != m.View() {
		t.Fatal("静态模式不应响应 reveal tick")
	}
}

// 行为:静态模式退出与加载反馈——窄终端下延迟消息不浮现 spinner(不构造动画);
// 滞留结束但恢复未完成时不退出;恢复完成后当次更新即调度退出滞留,滞留结束触发
// 退出命令。
func TestStaticModeQuit(t *testing.T) {
	d := revealData()
	ch := make(chan RestoreInfo, 1) // 恢复未完成
	m := drive(newSplashModel(d, ch, testTiming()), tea.WindowSizeMsg{Width: 20, Height: 10})
	m = drive(m, spinnerDelayMsg{})
	if strings.Contains(m.View(), "正在恢复会话") {
		t.Fatal("静态模式不应浮现 spinner")
	}
	var cmd tea.Cmd
	m, cmd = send(m, staticHoldMsg{})
	if cmd != nil {
		t.Fatalf("恢复未完成时静态滞留结束不应调度退出,实际 %T", cmd())
	}
	m, cmd = send(m, restoreMsg{info: RestoreInfo{Session: "s"}})
	if cmd == nil {
		t.Fatal("滞留已结束、恢复完成后应调度退出滞留")
	}
	if _, ok := cmd().(holdQuitMsg); !ok {
		t.Fatalf("应调度退出滞留,实际 %T", cmd())
	}
	var quit tea.Cmd
	_, quit = send(m, holdQuitMsg{})
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("滞留结束应产生退出命令,实际 %T", quit())
	}
}
