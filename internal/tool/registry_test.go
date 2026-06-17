package tool

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRegistry_Get(t *testing.T) {
	r := NewRegistry(NewRead("."))
	got, ok := r.Get("Read")
	if !ok || got.Name() != "Read" {
		t.Errorf("Get(Read) 失败: ok=%v", ok)
	}
	if _, ok := r.Get("不存在"); ok {
		t.Error("未注册工具应返回 ok=false")
	}
}

func TestRegistry_DefinitionsExportSchema(t *testing.T) {
	r := NewRegistry(NewRead("."))
	defs := r.Definitions()
	if len(defs) != 1 {
		t.Fatalf("期望 1 个工具定义,实际 %d", len(defs))
	}
	tp := defs[0].OfTool
	if tp == nil || tp.Name != "Read" {
		t.Fatalf("工具定义应为 Read")
	}
	// 序列化后应含 input_schema 且 schema 含 path(验证 Override 注入生效)。
	b, _ := json.Marshal(defs[0])
	s := string(b)
	if !strings.Contains(s, "input_schema") {
		t.Errorf("工具定义应含 input_schema,实际 %s", s)
	}
	if !strings.Contains(s, `"path"`) {
		t.Errorf("input_schema 应含 path,实际 %s", s)
	}
}

func TestRegistry_NamesPreserveOrder(t *testing.T) {
	r := NewRegistry()
	r.Register(echoTool{})
	if got := r.Names(); len(got) != 1 || got[0] != "echo" {
		t.Errorf("Names 期望 [echo],实际 %v", got)
	}
}
