// Package permission 实现工具执行的最小权限安全闸。
//
// PermissionMode 为 trust(默认放行,不打断)或 ask(危险工具执行前逐个确认)。
// 只读工具(Read/Grep)不触发确认;危险工具(Bash/Write/Edit)在 ask 模式下
// 经 Askee 向用户确认,被拒则以"用户拒绝"作为 Tool Result 回灌给 Agent。
package permission

import (
	"context"
	"encoding/json"
)

// Mode 是权限模式。
type Mode string

const (
	Trust Mode = "trust" // 默认放行,不打断
	Ask   Mode = "ask"   // 危险工具执行前逐个确认
)

// Askee 在 ask 模式下向用户确认一次危险工具调用,返回是否允许执行。
type Askee interface {
	Confirm(ctx context.Context, toolName string, params json.RawMessage) bool
}

// AskeeFunc 是 Askee 的函数适配,便于测试注入自动 yes/no。
type AskeeFunc func(ctx context.Context, toolName string, params json.RawMessage) bool

// Confirm 实现 Askee。
func (f AskeeFunc) Confirm(ctx context.Context, name string, params json.RawMessage) bool {
	return f(ctx, name, params)
}

// Gate 是权限安全闸。
type Gate struct {
	mode  Mode
	askee Askee
}

// NewGate 构造权限闸。askee 在 ask 模式下用于向用户确认;可为 nil(此时危险工具默认拒绝)。
func NewGate(mode Mode, askee Askee) *Gate {
	return &Gate{mode: mode, askee: askee}
}

// Mode 返回当前模式(nil gate 视为 trust)。
func (g *Gate) Mode() Mode {
	if g == nil {
		return Trust
	}
	return g.mode
}

// SetMode 切换模式。
func (g *Gate) SetMode(m Mode) {
	if g == nil {
		return
	}
	g.mode = m
}

// Approve 决定一次工具调用是否放行。
//   - nil gate 或 trust 模式:放行;
//   - ask 模式 + 只读工具:放行;
//   - ask 模式 + 危险工具:询问 askee;无 askee 时默认拒绝(安全)。
func (g *Gate) Approve(ctx context.Context, isReadOnly bool, name string, params json.RawMessage) bool {
	if ctx.Err() != nil {
		return false
	}
	if g == nil || g.mode == Trust {
		return true
	}
	if isReadOnly {
		return true
	}
	if g.askee == nil {
		return false
	}
	approved := g.askee.Confirm(ctx, name, params)
	return approved && ctx.Err() == nil
}
