// Package llmtest 提供用于测试的脚本化 LanguageModel 实现。
//
// ScriptedModel 按预设序列依次返回响应,并记录收到的每一次 Call,
// 让上层(agent loop / REPL)的测试能在不真调 API 的前提下验证编排逻辑。
package llmtest

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
	"github.com/wujunwei928/dev-code/internal/llm"
)

// Response 描述 ScriptedModel 对单次 Stream 调用的预设应答。
type Response struct {
	Message anthropic.Message // 返回的完整 assistant 消息
	Events  []llm.Event       // 流式期间依次推送的事件(如文本增量)
	Err     error             // 非空时 Stream 直接返回该错误
}

// ScriptedModel 实现 llm.LanguageModel,按预设序列依次返回 Response。
type ScriptedModel struct {
	mu        sync.Mutex
	responses []Response
	received  []llm.Call
	calls     int
}

// NewScriptedModel 用给定响应序列构造脚本化模型。
func NewScriptedModel(responses ...Response) *ScriptedModel {
	return &ScriptedModel{responses: responses}
}

// Stream 实现 llm.LanguageModel。
func (m *ScriptedModel) Stream(ctx context.Context, call llm.Call, onEvent llm.EventHandler) (anthropic.Message, error) {
	m.mu.Lock()
	if m.calls >= len(m.responses) {
		n := m.calls + 1
		m.mu.Unlock()
		return anthropic.Message{}, fmt.Errorf("llmtest: 调用次数 %d 超出预设响应数 %d", n, len(m.responses))
	}
	resp := m.responses[m.calls]
	m.received = append(m.received, call)
	m.calls++
	m.mu.Unlock()

	// Err 非空时先推送预设事件再返回错误——可模拟"流中途断开"。
	if resp.Err != nil {
		if onEvent != nil {
			for _, e := range resp.Events {
				onEvent(e)
			}
		}
		return anthropic.Message{}, resp.Err
	}
	if onEvent != nil {
		for _, e := range resp.Events {
			onEvent(e)
		}
	}
	return resp.Message, nil
}

// Calls 返回已被调用的次数。
func (m *ScriptedModel) Calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// Received 返回迄今收到的 Call 副本(顺序与调用一致),用于断言回灌的历史。
func (m *ScriptedModel) Received() []llm.Call {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]llm.Call, len(m.received))
	copy(out, m.received)
	return out
}

// ---- 响应构造辅助 ----

// blockFromJSON 由 JSON 文本构造一个合法的 ContentBlockUnion(带 JSON.raw,
// 使其 AsAny()/ToParam() 等方法在测试中行为正确)。
func blockFromJSON(s string) anthropic.ContentBlockUnion {
	var b anthropic.ContentBlockUnion
	if err := json.Unmarshal([]byte(s), &b); err != nil {
		panic(fmt.Sprintf("llmtest: 无效的 content block JSON %q: %v", s, err))
	}
	return b
}

// assistantMessage 组装一条 role=assistant、含给定 blocks 的 Message。
func assistantMessage(blocks ...anthropic.ContentBlockUnion) anthropic.Message {
	return anthropic.Message{
		Role:    constant.Assistant("assistant"),
		Content: blocks,
	}
}

// TextResponse 构造一个纯文本响应:推送一条文本增量事件,并返回仅含该文本的消息。
func TextResponse(text string) Response {
	raw, _ := json.Marshal(text)
	return Response{
		Message: assistantMessage(blockFromJSON(`{"type":"text","text":` + string(raw) + `}`)),
		Events:  []llm.Event{{Type: llm.EventTextDelta, TextDelta: text}},
	}
}

// ErrorResponse 构造一个始终返回 err 的响应。
func ErrorResponse(err error) Response {
	return Response{Err: err}
}

// MidStreamErrorResponse 构造"已推送一条文本增量后失败"的响应,模拟流中途断开
// (此时重试装饰器不应自动重试,以免重复渲染半截文本)。
func MidStreamErrorResponse(err error, textDelta string) Response {
	return Response{
		Err:    err,
		Events: []llm.Event{{Type: llm.EventTextDelta, TextDelta: textDelta}},
	}
}

// jsonString 把字符串序列化为合法 JSON 字符串字面量(含引号与转义)。
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ToolUseResponse 构造一个 tool_use 响应:模型请求调用 name 工具,
// input 序列化为 tool_use 的输入(模型据此触发工具执行)。
func ToolUseResponse(id, name string, input any) Response {
	return ToolUsesResponse(ToolUse{ID: id, Name: name, Input: input})
}

// ToolUse 描述一次脚本化的工具调用请求。
type ToolUse struct {
	ID    string
	Name  string
	Input any
}

// ToolUsesResponse 构造一个含多个 tool_use 块的响应:模型在同轮请求多个工具,
// 用于触发 agent 的并发执行路径。
func ToolUsesResponse(uses ...ToolUse) Response {
	blocks := make([]anthropic.ContentBlockUnion, 0, len(uses))
	for _, u := range uses {
		inputJSON, _ := json.Marshal(u.Input)
		blocks = append(blocks, blockFromJSON(
			`{"type":"tool_use","id":` + jsonString(u.ID) + `,"name":` + jsonString(u.Name) + `,"input":` + string(inputJSON) + `}`))
	}
	return Response{Message: assistantMessage(blocks...)}
}
