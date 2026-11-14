// Package session 维护一次连续 agent 交互的有序 Message 历史。
//
// 历史以 Anthropic Messages API 的请求格式(anthropic.MessageParam)存储,
// 回灌给模型时可直接使用。assistant 响应可通过 SDK 的 Message.ToParam()
// 直接写回,无需在请求/响应格式间手工转换。
//
// Session 可选挂接 Store 做落盘持久化(NewPersisted/Resume);默认纯内存,
// 挂接后写盘失败自动降级为纯内存并告警一次,不中断对话。
package session

import (
	"fmt"
	"os"

	"github.com/anthropics/anthropic-sdk-go"
)

// Session 持有一段连续会话的有序消息历史。
type Session struct {
	messages []anthropic.MessageParam
	store    *Store // 可选持久化句柄;写盘失败时降级为 nil
}

// New 创建一个空的纯内存 Session。
func New() *Session {
	return &Session{}
}

// NewPersisted 创建一个落盘到新会话文件的 Session(dir 通常是 SessionsDir 的结果)。
func NewPersisted(dir, model, workdir string) (*Session, *Store, error) {
	store, err := CreateStore(dir, model, workdir)
	if err != nil {
		return nil, nil, err
	}
	return &Session{store: store}, store, nil
}

// Resume 从既有会话文件恢复 Session:消息历史来自文件(尾部不完整回合已修剪),
// 后续继续在同一文件上追加。
func Resume(path string) (*Session, *Store, error) {
	store, messages, err := OpenStore(path)
	if err != nil {
		return nil, nil, err
	}
	return &Session{messages: messages, store: store}, store, nil
}

// Append 追加一条任意角色的消息(user/assistant)。
// 典型用法:agent loop 把模型返回的 Message 经 ToParam() 写回历史。
// 挂接了 Store 时先写盘再改内存(write-ahead),崩溃时文件是内存的超集。
func (s *Session) Append(m anthropic.MessageParam) {
	if s.store != nil {
		if err := s.store.AppendMessage(m); err != nil {
			s.degrade(err)
		}
	}
	s.messages = append(s.messages, m)
}

// Replace 提交成功压缩的历史，或恢复执行检查点。嵌套数据由调用者保持只读。
func (s *Session) Replace(messages []anthropic.MessageParam) {
	if s.store != nil {
		if err := s.store.Rewrite(messages); err != nil {
			s.degrade(err)
		}
	}
	s.messages = append([]anthropic.MessageParam(nil), messages...)
}

// AppendUser 追加一条 user 角色的文本消息(REPL 输入便捷方法)。
func (s *Session) AppendUser(text string) {
	s.Append(anthropic.NewUserMessage(anthropic.NewTextBlock(text)))
}

// Messages 返回历史消息的独立 slice(顺序与追加顺序一致)。
// 返回 slice 与内部历史相互独立;但其元素的嵌套数据共享底层,调用方应视为只读视图。
func (s *Session) Messages() []anthropic.MessageParam {
	out := make([]anthropic.MessageParam, len(s.messages))
	copy(out, s.messages)
	return out
}

// Len 返回历史消息条数。
func (s *Session) Len() int {
	return len(s.messages)
}

// Truncate 截断历史至前 n 条(n 越界按边界处理)。用于丢弃尚未完成的消息尾部。
func (s *Session) Truncate(n int) {
	if n < 0 {
		n = 0
	}
	if n > len(s.messages) {
		n = len(s.messages)
	}
	if n != len(s.messages) && s.store != nil {
		if err := s.store.Rewrite(s.messages[:n]); err != nil {
			s.degrade(err)
		}
	}
	s.messages = s.messages[:n]
}

// degrade 持久化失败时降级为纯内存会话:告警一次并关闭句柄,不中断对话。
func (s *Session) degrade(err error) {
	fmt.Fprintf(os.Stderr, "⚠ 会话持久化失败,已降级为内存会话: %v\n", err)
	s.store.Close()
	s.store = nil
}
