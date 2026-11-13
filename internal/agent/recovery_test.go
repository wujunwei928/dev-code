package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

func TestRun_WriteThenFailurePreservesHistory(t *testing.T) {
	for _, failure := range []string{"model_error", "turn_limit"} {
		t.Run(failure, func(t *testing.T) {
			dir := t.TempDir()
			model := llmtest.NewScriptedModel(
				llmtest.ToolUseResponse("write", "Write", map[string]any{"path": "done.txt", "content": "done"}),
				llmtest.ErrorResponse(errors.New("network failed")),
				llmtest.TextResponse("continued"),
			)
			cfg := Config{Model: model, Tools: tool.NewRegistry(tool.NewWrite(dir))}
			if failure == "turn_limit" {
				cfg.MaxTurns = 1
			}
			a := New(cfg)
			sess := session.New()
			if err := a.Run(context.Background(), sess, "write", nil); err == nil {
				t.Fatal("expected interrupted execution")
			}
			if got, err := os.ReadFile(filepath.Join(dir, "done.txt")); err != nil || string(got) != "done" {
				t.Fatalf("write did not complete: %q, %v", got, err)
			}
			assertToolResults(t, sess, "write")
			if failure == "model_error" {
				if err := a.Run(context.Background(), sess, "continue", nil); err != nil {
					t.Fatal(err)
				}
				if len(model.Received()[2].Messages) < 4 {
					t.Fatal("next input lost the previous write and result")
				}
			}
		})
	}
}

// A tool may ignore context; the loop must not start the next tool after cancellation.
type cancellingTool struct {
	tool.Tool
	cancel context.CancelFunc
}

func (t cancellingTool) Run(context.Context, json.RawMessage) (tool.Result, error) {
	t.cancel()
	return tool.TextResult("first action completed"), nil
}

func TestRun_CancelToolBatchPreservesPairsAndSkipsWrite(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := llmtest.ToolUseResponse("first", "Read", map[string]any{})
	second := llmtest.ToolUseResponse("second", "Write", map[string]any{"path": "unexpected.txt", "content": "bad"})
	first.Message.Content = append(first.Message.Content, second.Message.Content...)
	model := llmtest.NewScriptedModel(first)
	a := New(Config{Model: model, Tools: tool.NewRegistry(cancellingTool{Tool: tool.NewRead(dir), cancel: cancel}, tool.NewWrite(dir))})
	sess := session.New()
	if err := a.Run(ctx, sess, "run tools", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("want cancellation, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "unexpected.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled batch executed a later write: %v", err)
	}
	assertToolResults(t, sess, "first", "second")
	results := sess.Messages()[2].Content
	if results[0].OfToolResult.IsError.Value || !results[1].OfToolResult.IsError.Value {
		t.Fatal("completed result must survive, skipped tool must be an error result")
	}
}

func TestRun_CancelDuringApprovalSkipsWrite(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Even an approval implementation returning yes after cancellation cannot authorize a write.
	gate := permission.NewGate(permission.Ask, permission.AskeeFunc(func(context.Context, string, json.RawMessage) bool {
		cancel()
		return true
	}))
	model := llmtest.NewScriptedModel(llmtest.ToolUseResponse("write", "Write", map[string]any{"path": "unexpected.txt", "content": "bad"}))
	a := New(Config{Model: model, Tools: tool.NewRegistry(tool.NewWrite(dir)), Gate: gate})
	sess := session.New()
	if err := a.Run(ctx, sess, "write", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("want cancellation, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "unexpected.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write ran after cancelled approval: %v", err)
	}
	assertToolResults(t, sess, "write")
}

type cancelResponseModel struct{ cancel context.CancelFunc }

func (m cancelResponseModel) Stream(context.Context, llm.Call, llm.EventHandler) (anthropic.Message, error) {
	m.cancel()
	return llmtest.ToolUseResponse("write", "Write", map[string]any{"path": "unexpected.txt", "content": "bad"}).Message, nil
}

func TestRun_CancelAfterModelResponseSkipsTools(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := New(Config{Model: cancelResponseModel{cancel}, Tools: tool.NewRegistry(tool.NewWrite(dir))})
	sess := session.New()
	if err := a.Run(ctx, sess, "write", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("want cancellation, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "unexpected.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write ran after model cancellation: %v", err)
	}
	assertToolResults(t, sess, "write")
}

func assertToolResults(t *testing.T, sess *session.Session, ids ...string) {
	t.Helper()
	msgs := sess.Messages()
	if len(msgs) < 3 {
		t.Fatalf("execution history lost: got %d messages", len(msgs))
	}
	results := msgs[2].Content
	if len(results) != len(ids) {
		t.Fatalf("want %d tool results, got %d", len(ids), len(results))
	}
	for i, id := range ids {
		if results[i].OfToolResult == nil || results[i].OfToolResult.ToolUseID != id {
			t.Fatalf("missing paired result for %s", id)
		}
	}
}
