package agent

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

// syncTool 是可编排执行同步的自定义工具(测试缝:直接构造工具),
// 通过 run 回调精确控制启动/完成顺序,证明并发语义而不依赖计时。
type syncTool struct {
	name string
	ro   bool
	run  func(ctx context.Context) tool.Result
}

func (t *syncTool) Name() string                                        { return t.name }
func (*syncTool) Description() string                                   { return "测试用可编排工具" }
func (*syncTool) InputSchema() json.RawMessage                          { return tool.SchemaFrom(struct{}{}) }
func (t *syncTool) IsReadOnly(json.RawMessage) bool                     { return t.ro }
func (t *syncTool) Run(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
	return t.run(ctx), nil
}

// 行为:同轮获批的只读工具并行执行——Waiter 启动后等 Signer 发来的信号才返回,
// 串行执行会死锁(以 ctx 超时暴露),并行则两者都完成。
func TestRun_ReadOnlyToolsRunInParallel(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	waitAndRelease := func(ctx context.Context) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	model := llmtest.NewScriptedModel(
		llmtest.ToolUsesResponse(
			llmtest.ToolUse{ID: "w", Name: "Waiter", Input: map[string]any{}},
			llmtest.ToolUse{ID: "s", Name: "Signer", Input: map[string]any{}},
		),
		llmtest.TextResponse("完成"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(
			&syncTool{name: "Waiter", ro: true, run: func(ctx context.Context) tool.Result {
				close(started)
				if err := waitAndRelease(ctx); err != nil {
					return tool.ErrorResult("Waiter 被取消: " + err.Error())
				}
				return tool.TextResult("Waiter 完成")
			}},
			&syncTool{name: "Signer", ro: true, run: func(ctx context.Context) tool.Result {
				select {
				case <-started: // Waiter 已进入执行,发出放行信号
				case <-ctx.Done():
					return tool.ErrorResult("Signer 被取消: " + ctx.Err().Error())
				}
				close(release)
				return tool.TextResult("Signer 完成")
			}},
		),
	})
	// 超时兜底:若实现退化为串行,Waiter 先独占执行、永远等不到 release,以超时失败。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sess := session.New()
	if err := a.Run(ctx, sess, "并行任务", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	for _, id := range []string{"w", "s"} {
		text, isErr := resultByText(sess, id)
		if isErr || !strings.Contains(text, "完成") {
			t.Errorf("工具 %s 应成功完成,实际(isError=%v): %s", id, isErr, text)
		}
	}
}

// 行为:tool_result 一律按 tool_use 原序回灌,与完成顺序无关——
// 三个只读工具完成顺序为 t2 → t3 → t1,回灌顺序仍为 t1, t2, t3。
func TestRun_ToolResultsPreserveUseOrder(t *testing.T) {
	t2Done := make(chan struct{})
	t3Done := make(chan struct{})
	// mkChain 构造一个可选等待上游信号、可选向下游发完成信号的工具。
	mkChain := func(name, id string, wait <-chan struct{}, next chan<- struct{}) *syncTool {
		return &syncTool{name: name, ro: true, run: func(ctx context.Context) tool.Result {
			if wait != nil {
				select {
				case <-wait:
				case <-ctx.Done():
					return tool.ErrorResult("被取消")
				}
			}
			if next != nil {
				close(next)
			}
			return tool.TextResult(id + " 完成")
		}}
	}
	model := llmtest.NewScriptedModel(
		llmtest.ToolUsesResponse(
			llmtest.ToolUse{ID: "t1", Name: "LastDone", Input: map[string]any{}},
			llmtest.ToolUse{ID: "t2", Name: "FirstDone", Input: map[string]any{}},
			llmtest.ToolUse{ID: "t3", Name: "SecondDone", Input: map[string]any{}},
		),
		llmtest.TextResponse("完成"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(
			mkChain("LastDone", "t1", t3Done, nil),     // 最后完成
			mkChain("FirstDone", "t2", nil, t2Done),    // 最先完成
			mkChain("SecondDone", "t3", t2Done, t3Done),// 第二个完成
		),
	})

	sess := session.New()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.Run(ctx, sess, "乱序完成", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	// 第二次调用回灌的 tool_result 消息:三个块的 ToolUseID 应保持 uses 原序。
	trMsg := model.Received()[1].Messages[2]
	if trMsg.Role != "user" {
		t.Fatalf("回灌消息应为 user,实际 %q", trMsg.Role)
	}
	wantOrder := []string{"t1", "t2", "t3"}
	if len(trMsg.Content) != len(wantOrder) {
		t.Fatalf("应回灌 %d 个 tool_result,实际 %d", len(wantOrder), len(trMsg.Content))
	}
	for i, want := range wantOrder {
		tr := trMsg.Content[i].OfToolResult
		if tr == nil || tr.ToolUseID != want {
			t.Errorf("第 %d 个 tool_result 应配对 %s,实际 %+v", i, want, tr)
		}
	}
}

// 行为:非只读工具按 tool_use 原序串行执行——W2 执行时 W1 已落盘标记。
func TestRun_WriteToolsRunSequentiallyInOrder(t *testing.T) {
	dir := t.TempDir()
	marker := dir + "/marker.txt"
	model := llmtest.NewScriptedModel(
		llmtest.ToolUsesResponse(
			llmtest.ToolUse{ID: "w1", Name: "WriteMark", Input: map[string]any{}},
			llmtest.ToolUse{ID: "w2", Name: "CheckMark", Input: map[string]any{}},
		),
		llmtest.TextResponse("完成"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(
			&syncTool{name: "WriteMark", ro: false, run: func(context.Context) tool.Result {
				if err := os.WriteFile(marker, []byte("ok"), 0o644); err != nil {
					return tool.ErrorResult("写入失败: " + err.Error())
				}
				return tool.TextResult("已落标记")
			}},
			&syncTool{name: "CheckMark", ro: false, run: func(context.Context) tool.Result {
				if _, err := os.Stat(marker); err != nil {
					return tool.ErrorResult("标记不存在——W2 先于 W1 执行了")
				}
				return tool.TextResult("标记已存在")
			}},
		),
	})

	sess := session.New()
	if err := a.Run(context.Background(), sess, "串行写入", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if text, isErr := resultByText(sess, "w2"); isErr || !strings.Contains(text, "标记已存在") {
		t.Errorf("W2 应在 W1 之后看到标记,实际(isError=%v): %s", isErr, text)
	}
}

// 行为:ask 模式拒绝非只读工具时,同轮只读工具照常执行,被拒项回灌"用户拒绝"。
func TestRun_DeniedToolCoexistsWithReadOnly(t *testing.T) {
	model := llmtest.NewScriptedModel(
		llmtest.ToolUsesResponse(
			llmtest.ToolUse{ID: "r", Name: "SafeRead", Input: map[string]any{}},
			llmtest.ToolUse{ID: "d", Name: "RiskyWrite", Input: map[string]any{}},
		),
		llmtest.TextResponse("完成"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(
			&syncTool{name: "SafeRead", ro: true, run: func(context.Context) tool.Result {
				return tool.TextResult("读到了")
			}},
			&syncTool{name: "RiskyWrite", ro: false, run: func(context.Context) tool.Result {
				return tool.TextResult("不该执行到这里")
			}},
		),
		Gate: permission.NewGate(permission.Ask, permission.AskeeFunc(
			func(context.Context, string, json.RawMessage) bool { return false },
		)),
	})

	sess := session.New()
	if err := a.Run(context.Background(), sess, "混合轮", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if text, isErr := resultByText(sess, "r"); isErr || !strings.Contains(text, "读到了") {
		t.Errorf("只读工具应照常执行,实际(isError=%v): %s", isErr, text)
	}
	if text, isErr := resultByText(sess, "d"); !isErr || !strings.Contains(text, "用户拒绝") {
		t.Errorf("被拒工具应回灌用户拒绝,实际(isError=%v): %s", isErr, text)
	}
}

// resultByText 从会话历史中找出指定 tool_use_id 的 tool_result 文本与 is_error 标记。
func resultByText(sess *session.Session, useID string) (text string, isErr bool) {
	for _, m := range sess.Messages() {
		for _, c := range m.Content {
			tr := c.OfToolResult
			if tr == nil || tr.ToolUseID != useID || len(tr.Content) == 0 || tr.Content[0].OfText == nil {
				continue
			}
			return tr.Content[0].OfText.Text, tr.IsError.Value
		}
	}
	return "", false
}
