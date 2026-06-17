package tool

import (
	"context"
	"encoding/json"
	"testing"
)

// echoTool 是仅供测试的 dummy,验证 Tool 接口可被实现。
type echoTool struct{}

func (echoTool) Name() string                    { return "echo" }
func (echoTool) Description() string             { return "回显输入" }
func (echoTool) InputSchema() json.RawMessage    { return json.RawMessage(`{"type":"object"}`) }
func (echoTool) IsReadOnly(json.RawMessage) bool { return true }
func (echoTool) Run(_ context.Context, params json.RawMessage) (Result, error) {
	return TextResult(string(params)), nil
}

// 行为:Tool 接口可被实现(编译期契约)。
func TestEchoToolSatisfiesInterface(t *testing.T) {
	var _ Tool = echoTool{} //nolint:exhaustive
}

// 行为:TextResult 标记为正常结果。
func TestTextResult(t *testing.T) {
	r := TextResult("ok")
	if r.Text != "ok" || r.IsError {
		t.Errorf("TextResult 期望 {Text:ok, IsError:false},实际 %+v", r)
	}
}

// 行为:ErrorResult 标记为业务错误。
func TestErrorResult(t *testing.T) {
	r := ErrorResult("文件不存在")
	if r.Text != "文件不存在" || !r.IsError {
		t.Errorf("ErrorResult 期望 {Text:文件不存在, IsError:true},实际 %+v", r)
	}
}
