package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/wujunwei928/dev-code/internal/compact"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

func seedHistory(sess *session.Session) {
	for range 10 {
		sess.AppendUser("先前要求：保留用户修改")
		sess.Append(anthropic.NewAssistantMessage(anthropic.NewTextBlock(strings.Repeat("旧事实 ", 100))))
	}
}

func historyJSON(t *testing.T, sess *session.Session) string {
	t.Helper()
	data, err := json.Marshal(sess.Messages())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type countedTool struct {
	tool.Tool
	runs *int
}

func (t countedTool) Run(ctx context.Context, input json.RawMessage) (tool.Result, error) {
	*t.runs++
	return t.Tool.Run(ctx, input)
}

func TestRun_ContextRetryPreservesWriteWithoutReplay(t *testing.T) {
	dir := t.TempDir()
	sess := session.New()
	seedHistory(sess)
	runs := 0
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("write", "Write", map[string]any{"path": "done.txt", "content": "done"}),
		llmtest.ErrorResponse(llm.ErrContextLengthExceeded),
		llmtest.TextResponse("已完成文件写入，下一步验证，保留用户修改。"),
		llmtest.TextResponse("验证完成"),
		llmtest.TextResponse("后续请求继续"),
	)
	a := New(Config{Model: model, Tools: tool.NewRegistry(countedTool{Tool: tool.NewWrite(dir), runs: &runs}), Compactor: compact.New(dir, compact.DefaultMaxBytes)})
	var output strings.Builder
	if err := a.Run(context.Background(), sess, "写入后验证", func(event llm.Event) {
		if event.Type == llm.EventTextDelta {
			output.WriteString(event.TextDelta)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if runs != 1 || model.Calls() != 4 {
		t.Fatalf("工具被重放或重试次数错误：工具 %d，模型 %d", runs, model.Calls())
	}
	data, err := os.ReadFile(filepath.Join(dir, "done.txt"))
	if err != nil || string(data) != "done" {
		t.Fatalf("文件副作用丢失：%v", err)
	}
	received := model.Received()
	if len(received[2].Tools) != 0 || len(received[3].Tools) != 1 {
		t.Fatal("摘要调用应无工具，重试时应恢复正常工具定义")
	}
	lastResult := received[3].Messages[len(received[3].Messages)-1].Content[0].OfToolResult
	if lastResult == nil || lastResult.ToolUseID != "write" {
		t.Fatal("重试丢失已写入文件的配对结果")
	}
	if strings.Contains(output.String(), "下一步验证") {
		t.Fatal("后台摘要不应作为正常回复输出")
	}
	if err := a.Run(context.Background(), sess, "继续下一任务", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(historyJSON(t, sess), "reference-only") {
		t.Fatal("下一 Turn 丢失上下文摘要")
	}
}

func TestRun_RepeatedContextRejectionStopsAndRestoresHistory(t *testing.T) {
	sess := session.New()
	seedHistory(sess)
	original := historyJSON(t, sess)
	model := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(llm.ErrContextLengthExceeded),
		llmtest.TextResponse("历史摘要"),
		llmtest.ErrorResponse(llm.ErrContextLengthExceeded),
	)
	a := New(Config{Model: model, Compactor: compact.New(t.TempDir(), compact.DefaultMaxBytes)})
	if err := a.Run(context.Background(), sess, "继续", nil); !llm.IsContextLengthExceeded(err) {
		t.Fatalf("应保留第二次拒绝原因：%v", err)
	}
	if model.Calls() != 3 || historyJSON(t, sess) != original {
		t.Fatal("补救重试应限一次，失败应恢复原始历史")
	}
}

func TestRun_SummaryAndRetryShareModelCallLimit(t *testing.T) {
	for _, limit := range []int{1, 2} {
		t.Run(string(rune('0'+limit)), func(t *testing.T) {
			sess := session.New()
			seedHistory(sess)
			original := historyJSON(t, sess)
			model := llmtest.NewScriptedModel(
				llmtest.ErrorResponse(llm.ErrContextLengthExceeded),
				llmtest.TextResponse("状态摘要"),
				llmtest.TextResponse("不应调用"),
			)
			a := New(Config{Model: model, MaxTurns: limit, Compactor: compact.New(t.TempDir(), compact.DefaultMaxBytes)})
			err := a.Run(context.Background(), sess, "继续", nil)
			if err == nil || !strings.Contains(err.Error(), "模型调用次数上限") || model.Calls() != limit || historyJSON(t, sess) != original {
				t.Fatalf("摘要或重试绕过调用上限：%v，调用 %d", err, model.Calls())
			}
		})
	}
}

func TestRun_SummaryFailureAfterWriteKeepsRawToolHistory(t *testing.T) {
	dir := t.TempDir()
	sess := session.New()
	seedHistory(sess)
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("write", "Write", map[string]any{"path": "done.txt", "content": "done"}),
		llmtest.ErrorResponse(llm.ErrContextLengthExceeded),
		llmtest.ErrorResponse(errors.New("摘要失败")),
	)
	a := New(Config{Model: model, Tools: tool.NewRegistry(tool.NewWrite(dir)), Compactor: compact.New(dir, compact.DefaultMaxBytes)})
	if err := a.Run(context.Background(), sess, "写入", nil); err == nil {
		t.Fatal("预期摘要失败")
	}
	messages := sess.Messages()
	result := messages[len(messages)-1].Content[0].OfToolResult
	if len(messages) != 23 || result == nil || result.ToolUseID != "write" || strings.Contains(historyJSON(t, sess), "reference-only") {
		t.Fatal("失败后应保留全部原始工具历史")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "done.txt")); err != nil || string(data) != "done" {
		t.Fatal("写入副作用不应被回滚")
	}
}

func TestManualCompactFailureLeavesSessionUntouched(t *testing.T) {
	sess := session.New()
	seedHistory(sess)
	original := historyJSON(t, sess)
	model := llmtest.NewScriptedModel(llmtest.ErrorResponse(errors.New("摘要不可用")))
	a := New(Config{Model: model, Compactor: compact.New(t.TempDir(), compact.DefaultMaxBytes)})
	if err := a.Compact(context.Background(), sess, nil); err == nil || original != historyJSON(t, sess) {
		t.Fatalf("手动压缩失败修改了 Session：%v", err)
	}
}
