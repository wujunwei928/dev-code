package tool

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wujunwei928/dev-code/internal/todo"
)

// todoParams 构造 TodoWrite 的入参 JSON。
func todoParams(t *testing.T, items ...todo.Item) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{"todos": items})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// 行为:合法整表替换返回渲染清单;第二次调用完全覆盖第一次。
func TestTodoWrite_ReplacesAndRenders(t *testing.T) {
	m := todo.New()
	tw := NewTodoWrite(m)

	res, err := tw.Run(context.Background(), todoParams(t,
		todo.Item{Content: "设计接口", Status: todo.StatusInProgress},
		todo.Item{Content: "写单测", Status: todo.StatusPending},
	))
	if err != nil || res.IsError {
		t.Fatalf("合法清单应成功: res=%+v err=%v", res, err)
	}
	if !strings.Contains(res.Text, "[进行中] 设计接口") || !strings.Contains(res.Text, "[待办] 写单测") {
		t.Errorf("应返回渲染清单,实际 %q", res.Text)
	}

	res, err = tw.Run(context.Background(), todoParams(t,
		todo.Item{Content: "收尾", Status: todo.StatusCompleted},
	))
	if err != nil || res.IsError {
		t.Fatalf("第二次替换应成功: res=%+v err=%v", res, err)
	}
	if strings.Contains(res.Text, "设计接口") || !strings.Contains(res.Text, "[已完成] 收尾") {
		t.Errorf("第二次应完全覆盖第一次,实际 %q", res.Text)
	}
}

// 行为:非法清单返回业务错误并指出违反的约束,清单保持不变。
func TestTodoWrite_RejectsInvalid(t *testing.T) {
	m := todo.New()
	tw := NewTodoWrite(m)
	if _, err := tw.Run(context.Background(), todoParams(t,
		todo.Item{Content: "旧项", Status: todo.StatusPending},
	)); err != nil {
		t.Fatal(err)
	}

	res, err := tw.Run(context.Background(), todoParams(t,
		todo.Item{Content: "A", Status: todo.StatusInProgress},
		todo.Item{Content: "B", Status: todo.StatusInProgress},
	))
	if err != nil {
		t.Fatalf("Run 不应返回 error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Text, "in_progress 项超过 1 个") {
		t.Errorf("应报指出违反项的业务错误,实际 %+v", res)
	}
	if !m.HasPending() || !strings.Contains(m.Render(), "旧项") {
		t.Error("拒绝后清单应保持不变")
	}
}

// 行为:只读判定恒 true(清单是内存态,不触发权限确认);schema 自动生成含 todos 数组定义。
func TestTodoWrite_SchemaAndReadOnly(t *testing.T) {
	m := todo.New()
	tw := NewTodoWrite(m)
	if !tw.IsReadOnly(json.RawMessage(`{}`)) {
		t.Error("TodoWrite 应判定为只读")
	}

	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(tw.InputSchema(), &s); err != nil {
		t.Fatalf("schema 应为合法 JSON: %v", err)
	}
	if len(s.Required) != 1 || s.Required[0] != "todos" {
		t.Errorf("todos 应为必填,实际 required=%v", s.Required)
	}
	if !strings.Contains(string(s.Properties["todos"]), `"content"`) ||
		!strings.Contains(string(s.Properties["todos"]), `"status"`) {
		t.Errorf("todos 数组项应含 content/status 字段,实际 %s", s.Properties["todos"])
	}

	// 注册表导出定义无异常。
	defs := NewRegistry(tw).Definitions()
	if len(defs) != 1 || defs[0].OfTool.Name != "TodoWrite" {
		t.Errorf("注册表应导出 TodoWrite 定义,实际 %+v", defs)
	}
}
