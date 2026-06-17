package llmtest

import (
	"context"
	"errors"
	"testing"

	"github.com/wujunwei928/dev-code/internal/llm"
)

// 行为:按预设顺序依次返回响应,并推送对应事件。
func TestReturnsResponsesInOrder(t *testing.T) {
	m := NewScriptedModel(TextResponse("你好"), TextResponse("世界"))

	var deltas []string
	collect := func(e llm.Event) {
		if e.Type == llm.EventTextDelta {
			deltas = append(deltas, e.TextDelta)
		}
	}

	msg1, err := m.Stream(context.Background(), llm.Call{}, collect)
	if err != nil {
		t.Fatalf("第一次调用不应报错: %v", err)
	}
	if got := msg1.Content[0].Text; got != "你好" {
		t.Fatalf("第一次返回文本期望 %q,实际 %q", "你好", got)
	}
	if len(deltas) != 1 || deltas[0] != "你好" {
		t.Fatalf("期望推送文本增量 %q,实际 %v", "你好", deltas)
	}

	deltas = nil
	msg2, _ := m.Stream(context.Background(), llm.Call{}, collect)
	if got := msg2.Content[0].Text; got != "世界" {
		t.Fatalf("第二次返回文本期望 %q,实际 %q", "世界", got)
	}
}

// 行为:记录每一次收到的 Call,可断言回灌历史。
func TestRecordsCalls(t *testing.T) {
	m := NewScriptedModel(TextResponse("a"), TextResponse("b"))
	_, _ = m.Stream(context.Background(), llm.Call{MaxTokens: 100}, nil)
	_, _ = m.Stream(context.Background(), llm.Call{MaxTokens: 200}, nil)

	if got := m.Calls(); got != 2 {
		t.Fatalf("期望调用 2 次,实际 %d", got)
	}
	recv := m.Received()
	if len(recv) != 2 {
		t.Fatalf("期望记录 2 次 Call,实际 %d", len(recv))
	}
	if recv[0].MaxTokens != 100 || recv[1].MaxTokens != 200 {
		t.Fatalf("MaxTokens 期望 [100,200],实际 [%d,%d]", recv[0].MaxTokens, recv[1].MaxTokens)
	}
}

// 行为:预设错误时直接返回。
func TestReturnsError(t *testing.T) {
	sentinel := errors.New("鉴权失败")
	m := NewScriptedModel(ErrorResponse(sentinel))
	_, err := m.Stream(context.Background(), llm.Call{}, nil)
	if !errors.Is(err, sentinel) {
		t.Fatalf("期望返回 sentinel 错误,实际 %v", err)
	}
}

// 行为:超出预设次数时报错。
func TestExhaustedErrors(t *testing.T) {
	m := NewScriptedModel(TextResponse("仅一次"))
	_, _ = m.Stream(context.Background(), llm.Call{}, nil)
	_, err := m.Stream(context.Background(), llm.Call{}, nil)
	if err == nil {
		t.Fatal("超出预设次数应报错")
	}
}

// 行为:构造的 Message 可被 ToParam() 正确转换(回灌历史时需要),角色为 assistant。
func TestTextResponseProducesRoundTrippableMessage(t *testing.T) {
	resp := TextResponse("hello world")
	if got := resp.Message.Content[0].Text; got != "hello world" {
		t.Fatalf("block 文本期望 %q,实际 %q", "hello world", got)
	}
	param := resp.Message.ToParam()
	if param.Role != "assistant" {
		t.Fatalf("ToParam 角色应为 assistant,实际 %q", param.Role)
	}
	if got := param.Content[0].OfText.Text; got != "hello world" {
		t.Fatalf("ToParam 文本期望 %q,实际 %q", "hello world", got)
	}
}
