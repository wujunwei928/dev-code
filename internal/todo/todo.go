// Package todo 提供会话内存态任务清单(TodoWrite 工具的后端)。
//
// 清单以整表替换方式维护:每次更新提交完整列表,校验通过才落地,
// 校验失败清单保持不变。状态机 pending → in_progress → completed,
// 同时至多一个 in_progress,保证推进焦点唯一。清单只在内存中存在,
// 不落盘(跨会话持久化后置)。
package todo

import (
	"fmt"
	"strings"
	"sync"
)

// 任务状态常量。
const (
	StatusPending    = "pending"
	StatusInProgress = "in_progress"
	StatusCompleted  = "completed"
)

// MaxItems 是清单项数上限(参照 learn-claude-code s05)。
const MaxItems = 20

// Item 是清单中的一项。
type Item struct {
	Content string `json:"content" jsonschema:"description=任务内容,required"`
	Status  string `json:"status" jsonschema:"description=状态:pending|in_progress|completed,required"`
}

// Manager 是内存态任务清单。零值可用。
// TodoWrite 属 agent 的只读工具集合,同轮多个调用会并行执行,故内部加锁。
type Manager struct {
	mu    sync.Mutex
	items []Item
}

// New 构造空清单。
func New() *Manager { return &Manager{} }

// Replace 校验并整表替换清单;校验失败返回指出违反项的错误,清单保持不变。
func (m *Manager) Replace(items []Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(items) > MaxItems {
		return fmt.Errorf("清单超过 %d 项上限(实际 %d 项)", MaxItems, len(items))
	}
	inProgress := 0
	for i, it := range items {
		if strings.TrimSpace(it.Content) == "" {
			return fmt.Errorf("第 %d 项 content 为空", i+1)
		}
		switch it.Status {
		case StatusPending, StatusInProgress, StatusCompleted:
		default:
			return fmt.Errorf("第 %d 项 status 非法 %q(仅允许 pending/in_progress/completed)", i+1, it.Status)
		}
		if it.Status == StatusInProgress {
			inProgress++
		}
	}
	if inProgress > 1 {
		return fmt.Errorf("in_progress 项超过 1 个(实际 %d 个)", inProgress)
	}
	m.items = append(m.items[:0:0], items...)
	return nil
}

// HasPending 报告是否存在未完成项。
func (m *Manager) HasPending() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, it := range m.items {
		if it.Status != StatusCompleted {
			return true
		}
	}
	return false
}

// Render 渲染带状态符号的中文清单。
func (m *Manager) Render() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.items) == 0 {
		return "(清单为空)"
	}
	symbols := map[string]string{
		StatusPending:    "待办",
		StatusInProgress: "进行中",
		StatusCompleted:  "已完成",
	}
	var b strings.Builder
	for i, it := range m.items {
		fmt.Fprintf(&b, "%d. [%s] %s\n", i+1, symbols[it.Status], it.Content)
	}
	return strings.TrimSuffix(b.String(), "\n")
}
