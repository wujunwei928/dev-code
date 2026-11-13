package permission

import (
	"context"
	"encoding/json"
	"testing"
)

// 行为:trust 模式放行所有工具(含危险工具)。
func TestApprove_TrustAllowsAll(t *testing.T) {
	g := NewGate(Trust, nil)
	if !g.Approve(context.Background(), false, "Bash", nil) {
		t.Error("trust 模式应放行危险工具")
	}
	if !g.Approve(context.Background(), true, "Read", nil) {
		t.Error("trust 模式应放行只读工具")
	}
}

// 行为:ask 模式下只读工具放行且不触发确认。
func TestApprove_AskReadOnlyAllowed(t *testing.T) {
	g := NewGate(Ask, AskeeFunc(func(context.Context, string, json.RawMessage) bool {
		t.Error("只读工具不应触发确认")
		return false
	}))
	if !g.Approve(context.Background(), true, "Read", nil) {
		t.Error("ask 模式应放行只读工具")
	}
}

// 行为:ask 模式下危险工具经 askee 确认。
func TestApprove_AskDangerousAsks(t *testing.T) {
	called := false
	g := NewGate(Ask, AskeeFunc(func(_ context.Context, name string, _ json.RawMessage) bool {
		called = true
		return name == "Bash"
	}))
	if !g.Approve(context.Background(), false, "Bash", nil) || !called {
		t.Error("Bash 应经确认并放行")
	}
	called = false
	if g.Approve(context.Background(), false, "Write", nil) || !called {
		t.Error("Write 应经确认并被拒绝")
	}
}

// 行为:ask 模式无 askee 时危险工具默认拒绝(安全)。
func TestApprove_AskNoAskeeDenies(t *testing.T) {
	g := NewGate(Ask, nil)
	if g.Approve(context.Background(), false, "Bash", nil) {
		t.Error("ask 模式无 askee 应默认拒绝危险工具")
	}
}

// 行为:nil gate 放行一切。
func TestNilGateAllowsAll(t *testing.T) {
	var g *Gate
	if !g.Approve(context.Background(), false, "Bash", nil) {
		t.Error("nil gate 应放行")
	}
	if g.Mode() != Trust {
		t.Error("nil gate 的 Mode 应为 trust")
	}
}

// 行为:SetMode 切换模式。
func TestSetMode(t *testing.T) {
	g := NewGate(Trust, AskeeFunc(func(context.Context, string, json.RawMessage) bool { return false }))
	if !g.Approve(context.Background(), false, "Bash", nil) {
		t.Error("trust 应放行")
	}
	g.SetMode(Ask)
	if g.Mode() != Ask {
		t.Error("Mode 应为 ask")
	}
	if g.Approve(context.Background(), false, "Bash", nil) {
		t.Error("ask + 拒绝型 askee 应拒绝")
	}
}

func TestApprove_CancellationDeniesEveryMode(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, gate := range []*Gate{nil, NewGate(Trust, nil), NewGate(Ask, AskeeFunc(func(context.Context, string, json.RawMessage) bool {
		t.Fatal("cancelled gate must not ask")
		return true
	}))} {
		if gate.Approve(ctx, false, "Write", nil) || gate.Approve(ctx, true, "Read", nil) {
			t.Fatal("cancelled context must not approve tools")
		}
	}
}

func TestApprove_CancelledConfirmationCannotAuthorize(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate := NewGate(Ask, AskeeFunc(func(context.Context, string, json.RawMessage) bool {
		cancel()
		return true
	}))
	if gate.Approve(ctx, false, "Write", nil) {
		t.Fatal("confirmation completed after cancellation")
	}
}
