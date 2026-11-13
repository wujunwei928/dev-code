package repl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/compact"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

// newTestREPL 构造一个用 fake model(无工具)驱动 agent 的 REPL,返回它和输出缓冲。
// agent 无工具时退化为单轮,行为等价于直接调模型。
func newTestREPL(model llm.LanguageModel, sess *session.Session, input string) (*REPL, *bytes.Buffer) {
	out := &bytes.Buffer{}
	a := agent.New(agent.Config{Model: model})
	r := New(Config{
		Agent:   a,
		Session: sess,
		In:      NewInput(strings.NewReader(input)),
		Out:     out,
	})
	return r, out
}

// 行为:单轮——用户输入后,模型回复被流式写入输出,历史记录 user+assistant。
func TestSingleTurnStreamsReply(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(llmtest.TextResponse("你好,我是 dev-code"))
	r, out := newTestREPL(model, sess, "你好\n/exit\n")

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 不应报错: %v", err)
	}
	if !strings.Contains(out.String(), "你好,我是 dev-code") {
		t.Errorf("输出应含模型回复,实际:\n%s", out.String())
	}
	if sess.Len() != 2 {
		t.Errorf("历史应有 user+assistant 共 2 条,实际 %d", sess.Len())
	}
	if model.Calls() != 1 {
		t.Errorf("模型应被调用 1 次,实际 %d", model.Calls())
	}
}

// 行为:多轮——第二轮请求携带第一轮历史(user1, assistant1, user2)。
func TestMultipleTurnsCarryHistory(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.TextResponse("回复一"),
		llmtest.TextResponse("回复二"),
	)
	r, out := newTestREPL(model, sess, "第一轮\n第二轮\n/exit\n")

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 不应报错: %v", err)
	}
	if model.Calls() != 2 {
		t.Fatalf("模型应被调用 2 次,实际 %d", model.Calls())
	}
	recv := model.Received()
	if got := len(recv[1].Messages); got != 3 {
		t.Fatalf("第二次调用历史应含 3 条消息(user1,assistant1,user2),实际 %d", got)
	}
	if !strings.Contains(out.String(), "回复一") || !strings.Contains(out.String(), "回复二") {
		t.Errorf("输出应含两轮回复,实际:\n%s", out.String())
	}
}

// 行为:/exit 命令直接退出,不触发模型调用。
func TestExitCommandStopsLoop(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel() // 无响应;若被调用会报错
	r, _ := newTestREPL(model, sess, "/exit\n")

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 不应报错: %v", err)
	}
	if model.Calls() != 0 {
		t.Errorf("/exit 应直接退出,不应调用模型,实际调用 %d 次", model.Calls())
	}
}

// 行为:API 调用失败时输出错误信息,REPL 不崩溃,继续处理后续输入。
func TestErrorDoesNotCrash(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(errors.New("鉴权失败")),
		llmtest.TextResponse("恢复后的回复"),
	)
	r, out := newTestREPL(model, sess, "第一条\n第二条\n/exit\n")

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 不应因模型错误而中断: %v", err)
	}
	if !strings.Contains(out.String(), "鉴权失败") {
		t.Errorf("输出应含错误信息,实际:\n%s", out.String())
	}
	if model.Calls() != 2 {
		t.Errorf("失败后应继续到第二次调用,实际 %d 次", model.Calls())
	}
	if !strings.Contains(out.String(), "恢复后的回复") {
		t.Errorf("错误后应继续处理后续输入,实际:\n%s", out.String())
	}
	// 失败的那一轮不应写入历史,所以最终历史应只有成功那一轮的 2 条。
	if sess.Len() != 2 {
		t.Errorf("失败轮不写入历史,最终应 2 条,实际 %d", sess.Len())
	}
}

// 行为:输入流 EOF(Ctrl+D 风格)时,已读到的最后一行被处理,然后正常退出。
func TestEOFExitsCleanly(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(llmtest.TextResponse("收到"))
	r, out := newTestREPL(model, sess, "嗨") // 末尾无换行,直接 EOF

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("EOF 应正常退出,实际报错: %v", err)
	}
	if model.Calls() != 1 {
		t.Errorf("EOF 前应处理 '嗨' 这一行,实际调用 %d 次", model.Calls())
	}
	if !strings.Contains(out.String(), "收到") {
		t.Errorf("应渲染模型回复,实际:\n%s", out.String())
	}
}

// 行为:ctx 取消时 Run 返回(不忽略取消信号)。
func TestContextCancelExits(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(llmtest.TextResponse("x"))
	r, _ := newTestREPL(model, sess, "你好\n/exit\n")

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 预先取消
	if err := r.Run(ctx); err == nil {
		t.Fatal("ctx 已取消时 Run 应返回错误,实际返回 nil")
	}
	if model.Calls() != 0 {
		t.Errorf("ctx 取消后不应调用模型,实际 %d 次", model.Calls())
	}
}

// 行为:/mode 切换权限模式;无参数时显示当前模式。
func TestModeCommand(t *testing.T) {
	sess := session.New()
	gate := permission.NewGate(permission.Trust, nil)
	a := agent.New(agent.Config{Model: llmtest.NewScriptedModel(llmtest.TextResponse("ok"))})
	out := &bytes.Buffer{}
	r := New(Config{
		Agent:   a,
		Session: sess,
		Gate:    gate,
		In:      NewInput(strings.NewReader("/mode\n/mode ask\n/exit\n")),
		Out:     out,
	})

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	s := out.String()
	if !strings.Contains(s, "trust") {
		t.Errorf("/mode 应显示当前模式 trust,实际 %q", s)
	}
	if gate.Mode() != permission.Ask {
		t.Errorf("/mode ask 应切换为 ask,实际 %q", gate.Mode())
	}
}

// 行为:未知斜杠命令给出提示,不影响后续输入。
func TestUnknownSlashCommand(t *testing.T) {
	sess := session.New()
	a := agent.New(agent.Config{Model: llmtest.NewScriptedModel(llmtest.TextResponse("ok"))})
	out := &bytes.Buffer{}
	r := New(Config{Agent: a, Session: sess, In: NewInput(strings.NewReader("/bogus\n/exit\n")), Out: out})
	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if !strings.Contains(out.String(), "未知命令") {
		t.Errorf("未知命令应给出提示,实际 %q", out.String())
	}
}

// blockingModel 是一个在 Stream 中阻塞直至 ctx 取消的 fake,用于测试中断。
type blockingModel struct {
	ready chan struct{}
	once  sync.Once
}

func (m *blockingModel) Stream(ctx context.Context, _ llm.Call, _ llm.EventHandler) (anthropic.Message, error) {
	m.once.Do(func() { close(m.ready) })
	<-ctx.Done()
	return anthropic.Message{}, ctx.Err()
}

// 行为:Agent 执行中中断当前 Turn,取消进行中的请求并回到提示符。
func TestInterruptTurnReturnsToPrompt(t *testing.T) {
	sess := session.New()
	m := &blockingModel{ready: make(chan struct{})}
	a := agent.New(agent.Config{Model: m})
	out := &bytes.Buffer{}
	inR, inW := io.Pipe()
	r := New(Config{Agent: a, Session: sess, In: NewInput(inR), Out: out})

	done := make(chan error, 1)
	go func() { done <- r.Run(context.Background()) }()

	go func() { _, _ = inW.Write([]byte("开始\n")) }()
	<-m.ready // 等 Turn 进入 Stream
	r.InterruptCurrentTurn()

	go func() {
		_, _ = inW.Write([]byte("/exit\n"))
		_ = inW.Close()
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run 应正常退出,实际 %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run 未在超时内退出(可能中断后未回到提示符)")
	}
	if !strings.Contains(out.String(), "已中断") {
		t.Errorf("中断后应提示'已中断',实际 %q", out.String())
	}
}

// 行为:token 超限时给出明确提示而非崩溃。
func TestContextLengthExceededHint(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(llm.ErrContextLengthExceeded),
		llmtest.TextResponse("ok"),
	)
	a := agent.New(agent.Config{Model: model})
	out := &bytes.Buffer{}
	r := New(Config{Agent: a, Session: sess, In: NewInput(strings.NewReader("hi\n/exit\n")), Out: out})

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if !strings.Contains(out.String(), "上下文") {
		t.Errorf("超限应提示上下文超限,实际 %q", out.String())
	}
}

func seedCompactHistory(sess *session.Session) {
	for range 10 {
		sess.AppendUser("保留现有修改")
		sess.Append(anthropic.NewAssistantMessage(anthropic.NewTextBlock(strings.Repeat("已完成的事实 ", 100))))
	}
}

func TestCompactCommandContinuesSameSession(t *testing.T) {
	sess := session.New()
	seedCompactHistory(sess)
	model := llmtest.NewScriptedModel(llmtest.TextResponse("保留修改，继续验证"), llmtest.TextResponse("继续成功"))
	a := agent.New(agent.Config{Model: model, Compactor: compact.New(t.TempDir(), compact.DefaultMaxBytes)})
	out := &bytes.Buffer{}
	r := New(Config{Agent: a, Session: sess, In: NewInput(strings.NewReader("/compact\n继续验证\n/exit\n")), Out: out})
	if err := r.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(sess.Messages())
	if strings.Contains(string(data), "/compact") || !strings.Contains(string(data), "reference-only") || !strings.Contains(out.String(), "继续成功") || model.Calls() != 2 {
		t.Fatalf("手动压缩未在原 Session 继续：%s", out.String())
	}
	if strings.Contains(out.String(), "保留修改，继续验证") {
		t.Fatal("不应将摘要流式输出为模型回复")
	}
}

func TestInterruptCompactPreservesHistory(t *testing.T) {
	sess := session.New()
	seedCompactHistory(sess)
	original, _ := json.Marshal(sess.Messages())
	m := &blockingModel{ready: make(chan struct{})}
	a := agent.New(agent.Config{Model: m, Compactor: compact.New(t.TempDir(), compact.DefaultMaxBytes)})
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	out := &bytes.Buffer{}
	r := New(Config{Agent: a, Session: sess, In: NewInput(reader), Out: out})
	done := make(chan error, 1)
	go func() { done <- r.Run(context.Background()) }()
	go func() { _, _ = writer.Write([]byte("/compact\n")) }()
	select {
	case <-m.ready:
	case <-time.After(3 * time.Second):
		t.Fatal("压缩摘要未开始")
	}
	r.InterruptCurrentTurn()
	go func() { _, _ = writer.Write([]byte("/exit\n")) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("取消压缩没有返回提示符")
	}
	after, _ := json.Marshal(sess.Messages())
	if !bytes.Equal(original, after) || !strings.Contains(out.String(), "已中断") {
		t.Fatal("取消压缩修改了历史或未报告中断")
	}
}

func TestInterruptApprovalKeepsHistoryAndReturnsToInput(t *testing.T) {
	dir := t.TempDir()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	in := NewInput(reader)
	ready := make(chan struct{})
	gate := permission.NewGate(permission.Ask, permission.AskeeFunc(func(ctx context.Context, _ string, _ json.RawMessage) bool {
		close(ready)
		line, err := in.ReadLine(ctx)
		return err == nil && line == "yes"
	}))
	model := llmtest.NewScriptedModel(llmtest.ToolUseResponse("write", "Write", map[string]any{"path": "unexpected.txt", "content": "bad"}))
	a := agent.New(agent.Config{Model: model, Tools: tool.NewRegistry(tool.NewWrite(dir)), Gate: gate})
	sess := session.New()
	out := &bytes.Buffer{}
	r := New(Config{Agent: a, Session: sess, Gate: gate, In: in, Out: out})
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() { done <- r.Run(ctx) }()
	go func() { _, _ = io.WriteString(writer, "write\n") }()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal("approval did not start")
	}
	if !r.InterruptCurrentTurn() {
		t.Fatal("approval should be in an active Turn")
	}
	go func() { _, _ = io.WriteString(writer, "/exit\n") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("REPL did not recover from cancelled approval: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("cancelled approval stole the next input")
	}
	if _, err := os.Stat(filepath.Join(dir, "unexpected.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled approval wrote a file: %v", err)
	}
	if sess.Len() != 3 || !sess.Messages()[2].Content[0].OfToolResult.IsError.Value {
		t.Fatal("cancelled Tool Use and its error result must remain in history")
	}
	if model.Calls() != 1 || !strings.Contains(out.String(), "已中断") {
		t.Fatal("interruption must stop the Turn and return to the prompt")
	}
}
