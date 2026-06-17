package session

import (
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
)

// 行为:新建的 Session 没有任何历史消息。
func TestNewIsEmpty(t *testing.T) {
	s := New()
	if got := s.Len(); got != 0 {
		t.Fatalf("新会话应为空,实际有 %d 条消息", got)
	}
	if got := len(s.Messages()); got != 0 {
		t.Fatalf("新会话 Messages() 应为空,实际 %d 条", got)
	}
}

// 行为:user 与 assistant 消息按追加顺序保留,角色与文本正确。
func TestAppendUserAndAssistantInOrder(t *testing.T) {
	s := New()
	s.AppendUser("你好")
	s.Append(anthropic.NewAssistantMessage(anthropic.NewTextBlock("你好,我是 dev-code")))

	msgs := s.Messages()
	if len(msgs) != 2 {
		t.Fatalf("期望 2 条消息,实际 %d 条", len(msgs))
	}
	if msgs[0].Role != anthropic.MessageParamRoleUser {
		t.Errorf("第 1 条角色应为 user,实际 %q", msgs[0].Role)
	}
	if msgs[1].Role != anthropic.MessageParamRoleAssistant {
		t.Errorf("第 2 条角色应为 assistant,实际 %q", msgs[1].Role)
	}
	if got := msgs[0].Content[0].OfText.Text; got != "你好" {
		t.Errorf("第 1 条文本期望 %q,实际 %q", "你好", got)
	}
	if got := msgs[1].Content[0].OfText.Text; got != "你好,我是 dev-code" {
		t.Errorf("第 2 条文本期望 %q,实际 %q", "你好,我是 dev-code", got)
	}
}

// 行为:多轮历史保持完整顺序(基于上下文迭代任务)。
func TestMultipleTurnsPreserveOrder(t *testing.T) {
	s := New()
	s.AppendUser("第一轮")
	s.Append(anthropic.NewAssistantMessage(anthropic.NewTextBlock("回复一")))
	s.AppendUser("第二轮")
	s.Append(anthropic.NewAssistantMessage(anthropic.NewTextBlock("回复二")))

	msgs := s.Messages()
	if len(msgs) != 4 {
		t.Fatalf("期望 4 条消息,实际 %d 条", len(msgs))
	}
	want := []anthropic.MessageParamRole{
		anthropic.MessageParamRoleUser,
		anthropic.MessageParamRoleAssistant,
		anthropic.MessageParamRoleUser,
		anthropic.MessageParamRoleAssistant,
	}
	for i, w := range want {
		if msgs[i].Role != w {
			t.Errorf("第 %d 条角色期望 %q,实际 %q", i+1, w, msgs[i].Role)
		}
	}
}

// 行为:Messages() 返回独立的 slice,对其追加不影响 Session 内部历史。
func TestMessagesReturnsIndependentSlice(t *testing.T) {
	s := New()
	s.AppendUser("原始")

	got := s.Messages()
	got = append(got, anthropic.NewUserMessage(anthropic.NewTextBlock("注入")))

	if s.Len() != 1 {
		t.Fatalf("对返回 slice 追加不应影响内部历史,内部 Len=%d", s.Len())
	}
	if got[0].Content[0].OfText.Text != "原始" {
		t.Fatalf("返回 slice 首条文本应仍为 %q,实际 %q", "原始", got[0].Content[0].OfText.Text)
	}
}

// 行为:Truncate 截断历史,越界不 panic。
func TestTruncate(t *testing.T) {
	s := New()
	s.AppendUser("a")
	s.Append(anthropic.NewAssistantMessage(anthropic.NewTextBlock("b")))
	s.AppendUser("c")

	s.Truncate(2)
	if s.Len() != 2 {
		t.Fatalf("Truncate(2) 后应剩 2 条,实际 %d", s.Len())
	}
	s.Truncate(10) // 越界不 panic
	if s.Len() != 2 {
		t.Fatalf("越界 Truncate 不应改变长度,实际 %d", s.Len())
	}
	s.Truncate(0)
	if s.Len() != 0 {
		t.Fatalf("Truncate(0) 后应为空,实际 %d", s.Len())
	}
}
