package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// 行为:splashModel 契约——Init 返回滞留 tick(非 nil);假 WindowSizeMsg 记录终端宽度
// 并即时反映到 View;滞留结束消息触发退出命令且帧保持定格。全程不经真终端驱动,
// 与 bubbletea 官方测试姿势一致(PRD:接缝 2)。
func TestSplashModelContract(t *testing.T) {
	d := Data{Version: "1.2.3", Provider: "p", Model: "m", Mode: "ask"}
	m := newSplashModel(d)

	if m.Init() == nil {
		t.Fatal("Init 应返回滞留 tick 命令")
	}

	// 假 WindowSizeMsg:宽终端,宽度被记录并反映到 View。
	m2, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if cmd != nil {
		t.Fatal("WindowSizeMsg 不应产生命令")
	}
	sm := m2.(splashModel)
	if sm.width != 100 {
		t.Fatalf("宽度应记录为 100,实际 %d", sm.width)
	}
	if got, want := sm.View(), RenderFrame(d, 100); got != want {
		t.Fatalf("View 应与 RenderFrame(d,100) 一致:\n%q\n%q", got, want)
	}

	// 滞留结束 → 退出命令;帧文本保持定格(静态画面不随消息变化)。
	m3, quitCmd := m2.Update(holdDoneMsg{})
	if quitCmd == nil {
		t.Fatal("滞留结束应产生退出命令")
	}
	if m3.View() != m2.View() {
		t.Fatal("退出前后帧应保持定格不变")
	}

	// 无关消息不产生命令、不改变帧。
	m4, other := m3.Update(tea.MouseMsg{})
	if other != nil || m4.View() != m3.View() {
		t.Fatal("无关消息不应改变帧或产生命令")
	}
}

// 行为:假 WindowSizeMsg 上报窄宽度时,Model 的 View 走单行降级(与 RenderFrame 一致)。
func TestSplashModelNarrow(t *testing.T) {
	d := Data{Version: "1.2.3", Provider: "p", Model: "m", Mode: "ask"}
	m := newSplashModel(d)
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 20, Height: 10})
	if got, want := m2.View(), RenderFrame(d, 20); got != want {
		t.Fatalf("窄宽度 View 应与 RenderFrame(d,20) 一致:\n%q\n%q", got, want)
	}
	if lines := strings.Split(strings.TrimSuffix(m2.View(), "\n"), "\n"); len(lines) != 5 || lines[0] != "devcode v1.2.3" {
		t.Fatalf("窄宽度应单行降级,实际:\n%s", m2.View())
	}
}
