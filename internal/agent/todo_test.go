package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/todo"
	"github.com/wujunwei928/dev-code/internal/tool"
)

// todoAgent 构造带任务清单的 agent(Read + TodoWrite 工具)。
func todoAgent(model llm.LanguageModel, workdir string, todos *todo.Manager) *Agent {
	return New(Config{
		Model: model,
		Tools: tool.NewRegistry(tool.NewRead(workdir), tool.NewTodoWrite(todos)),
		Todos: todos,
	})
}

// countReminders 统计会话历史 tool_result 文本中出现的提醒次数。
func countReminders(sess *session.Session) int {
	n := 0
	for _, m := range sess.Messages() {
		for _, c := range m.Content {
			if tr := c.OfToolResult; tr != nil {
				for _, cc := range tr.Content {
					if cc.OfText != nil && strings.Contains(cc.OfText.Text, "<reminder>") {
						n++
					}
				}
			}
		}
	}
	return n
}

// countPairing 统计会话历史中 tool_use 与 tool_result 的块数,用于验证配对完整。
func countPairing(sess *session.Session) (uses, results int) {
	for _, m := range sess.Messages() {
		for _, c := range m.Content {
			switch {
			case c.OfToolUse != nil:
				uses++
			case c.OfToolResult != nil:
				results++
			}
		}
	}
	return uses, results
}

// 行为:连续 3 个工具轮次不更新清单且仍有未完成项时,第 3 轮最后一个 tool_result
// 尾部注入提醒;调用 TodoWrite 后计数清零,后续 2 轮不再注入。
func TestRun_TodoReminderInjectedAndReset(t *testing.T) {
	dir := t.TempDir()
	todos := todo.New()
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "TodoWrite", map[string]any{"todos": []map[string]string{
			{"content": "步骤A", "status": "in_progress"},
			{"content": "步骤B", "status": "pending"},
		}}),
		llmtest.ToolUseResponse("t2", "Read", map[string]any{"path": "x1"}), // 闲置 1
		llmtest.ToolUseResponse("t3", "Read", map[string]any{"path": "x2"}), // 闲置 2
		llmtest.ToolUseResponse("t4", "Read", map[string]any{"path": "x3"}), // 闲置 3 → 注入
		llmtest.ToolUseResponse("t5", "TodoWrite", map[string]any{"todos": []map[string]string{
			{"content": "步骤A", "status": "completed"},
			{"content": "步骤B", "status": "completed"},
		}}), // 计数清零
		llmtest.ToolUseResponse("t6", "Read", map[string]any{"path": "x4"}), // 闲置 1,不注入
		llmtest.ToolUseResponse("t7", "Read", map[string]any{"path": "x5"}), // 闲置 2,不注入
		llmtest.TextResponse("完成"),
	)
	a := todoAgent(model, dir, todos)

	if err := a.Run(context.Background(), sess, "多步任务", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if model.Calls() != 8 {
		t.Fatalf("应调用 8 次,实际 %d", model.Calls())
	}
	if n := countReminders(sess); n != 1 {
		t.Errorf("全程应恰好注入 1 次提醒,实际 %d 次", n)
	}
	// 提醒应出现在第 4 轮(t4)的 tool_result 文本尾部。
	tr := model.Received()[4].Messages[8].Content[0].OfToolResult // 第 5 次调用历史中的最后一条 tool_result
	if tr == nil || !strings.Contains(tr.Content[0].OfText.Text, "已连续 3 轮未更新") {
		t.Errorf("第 3 个闲置轮次的 tool_result 应含提醒,实际 %+v", tr)
	}
	// 配对完整:7 个 tool_use 对 7 个 tool_result。
	uses, results := countPairing(sess)
	if uses != 7 || results != 7 {
		t.Errorf("tool_use/tool_result 应配对 7:7,实际 %d:%d", uses, results)
	}
}

// 行为:清单无未完成项时不注入提醒。
func TestRun_TodoReminderSkippedWhenNoPending(t *testing.T) {
	dir := t.TempDir()
	todos := todo.New()
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "TodoWrite", map[string]any{"todos": []map[string]string{
			{"content": "唯一的活", "status": "completed"},
		}}),
		llmtest.ToolUseResponse("t2", "Read", map[string]any{"path": "x1"}),
		llmtest.ToolUseResponse("t3", "Read", map[string]any{"path": "x2"}),
		llmtest.ToolUseResponse("t4", "Read", map[string]any{"path": "x3"}),
		llmtest.TextResponse("完成"),
	)
	a := todoAgent(model, dir, todos)

	if err := a.Run(context.Background(), sess, "任务", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if n := countReminders(sess); n != 0 {
		t.Errorf("无未完成项不应注入提醒,实际 %d 次", n)
	}
}

// 行为:appendReminder 原地追加到最后一个 tool_result,不影响前面的块。
func TestAppendReminder_LastToolResultOnly(t *testing.T) {
	mk := func(id, text string) anthropic.ContentBlockParamUnion {
		return toolResult(id, tool.TextResult(text))
	}
	results := []anthropic.ContentBlockParamUnion{mk("t1", "结果一"), mk("t2", "结果二")}

	appendReminder(results, "<reminder>提醒</reminder>")

	first := results[0].OfToolResult.Content[0].OfText.Text
	last := results[1].OfToolResult.Content[0].OfText.Text
	if strings.Contains(first, "提醒") {
		t.Errorf("第一个 tool_result 不应被修改,实际 %q", first)
	}
	if !strings.HasSuffix(last, "\n<reminder>提醒</reminder>") {
		t.Errorf("最后一个 tool_result 应以提醒结尾,实际 %q", last)
	}
}
