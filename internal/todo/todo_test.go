package todo

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// 行为:合法整表替换后 Render 输出带状态符号的清单;再次替换完全覆盖旧表。
func TestReplace_ValidUpdatesAndRenders(t *testing.T) {
	m := New()
	if err := m.Replace([]Item{
		{Content: "设计接口", Status: StatusCompleted},
		{Content: "实现工具", Status: StatusInProgress},
		{Content: "写单测", Status: StatusPending},
	}); err != nil {
		t.Fatalf("合法清单应通过: %v", err)
	}
	got := m.Render()
	for _, want := range []string{"1. [已完成] 设计接口", "2. [进行中] 实现工具", "3. [待办] 写单测"} {
		if !strings.Contains(got, want) {
			t.Errorf("渲染应含 %q,实际:\n%s", want, got)
		}
	}
	if !m.HasPending() {
		t.Error("存在未完成项时 HasPending 应为 true")
	}

	// 第二次替换完全覆盖第一次。
	if err := m.Replace([]Item{{Content: "收尾", Status: StatusPending}}); err != nil {
		t.Fatalf("第二次替换应通过: %v", err)
	}
	if got := m.Render(); strings.Contains(got, "实现工具") {
		t.Errorf("旧表项应被完全覆盖,实际:\n%s", got)
	}
}

// 行为:替换为空清单即清空,HasPending 为 false。
func TestReplace_EmptyClears(t *testing.T) {
	m := New()
	if err := m.Replace([]Item{{Content: "A", Status: StatusPending}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Replace(nil); err != nil {
		t.Fatalf("空清单应允许(清空): %v", err)
	}
	if m.HasPending() {
		t.Error("清空后 HasPending 应为 false")
	}
	if got := m.Render(); got != "(清单为空)" {
		t.Errorf("空清单渲染应为占位提示,实际 %q", got)
	}
}

// 行为:全部完成时 HasPending 为 false。
func TestHasPending_AllCompleted(t *testing.T) {
	m := New()
	if err := m.Replace([]Item{{Content: "A", Status: StatusCompleted}}); err != nil {
		t.Fatal(err)
	}
	if m.HasPending() {
		t.Error("全部完成后 HasPending 应为 false")
	}
}

// 行为:非法清单(超上限/content 空/多 in_progress/非法 status)被拒且清单不变。
func TestReplace_RejectsInvalidAndKeepsOld(t *testing.T) {	m := New()
	valid := []Item{{Content: "旧项", Status: StatusPending}}
	if err := m.Replace(valid); err != nil {
		t.Fatal(err)
	}

	tooMany := make([]Item, MaxItems+1)
	for i := range tooMany {
		tooMany[i] = Item{Content: "x", Status: StatusPending}
	}
	cases := []struct {
		name  string
		items []Item
		want  string // 错误信息应包含的约束说明
	}{
		{"超上限", tooMany, "上限"},
		{"content 空", []Item{{Content: "  ", Status: StatusPending}}, "第 1 项 content 为空"},
		{"多个 in_progress", []Item{
			{Content: "A", Status: StatusInProgress},
			{Content: "B", Status: StatusInProgress},
		}, "in_progress 项超过 1 个"},
		{"非法 status", []Item{{Content: "A", Status: "done"}}, "status 非法"},
	}
	for _, tc := range cases {
		err := m.Replace(tc.items)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: 应报含 %q 的错误,实际 %v", tc.name, tc.want, err)
		}
		if got := m.Render(); !strings.Contains(got, "旧项") {
			t.Errorf("%s: 拒绝后清单应保持不变,实际:\n%s", tc.name, got)
		}
	}
}

// 行为:并发 Replace/Render 安全(TodoWrite 属 agent 并行只读工具集合,-race 下无竞争),
// 终态为某一次完整替换的结果。
func TestReplace_ConcurrentSafe(t *testing.T) {
	m := New()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = m.Replace([]Item{
				{Content: fmt.Sprintf("清单%d-A", i), Status: StatusPending},
				{Content: fmt.Sprintf("清单%d-B", i), Status: StatusInProgress},
			})
			_ = m.Render()
			_ = m.HasPending()
		}(i)
	}
	wg.Wait()
	got := m.Render()
	if !strings.Contains(got, "清单") || !strings.Contains(got, "-B") {
		t.Errorf("终态应为某次完整替换的结果,实际:\n%s", got)
	}
}
