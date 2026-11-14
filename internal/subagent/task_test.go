package subagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

// stubTool 是直接构造的测试工具(既有测试缝),按名字参与子代理工具过滤。
type stubTool struct {
	name string
	ro   bool
}

func (s stubTool) Name() string              { return s.name }
func (s stubTool) Description() string       { return "stub " + s.name }
func (s stubTool) InputSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (s stubTool) IsReadOnly(json.RawMessage) bool { return s.ro }
func (s stubTool) Run(context.Context, json.RawMessage) (tool.Result, error) {
	return tool.TextResult(s.name + " ok"), nil
}

// newTestTask 构造绑定脚本化模型的 Task 工具;mutate 允许覆盖 Config 字段。
func newTestTask(t *testing.T, model llm.LanguageModel, mutate func(*Config)) *TaskTool {
	t.Helper()
	cfg := Config{
		Model: model,
		Gate:  permission.NewGate(permission.Trust, nil),
		Tools: []tool.Tool{
			stubTool{name: "Read", ro: true},
			stubTool{name: "Grep", ro: true},
			stubTool{name: "Glob", ro: true},
			stubTool{name: "Write", ro: false},
		},
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return NewTaskTool(cfg)
}

func runTask(t *testing.T, task *TaskTool, params string) tool.Result {
	t.Helper()
	res, err := task.Run(context.Background(), json.RawMessage(params))
	if err != nil {
		t.Fatalf("Task.Run 意外返回 error: %v", err)
	}
	return res
}

func toolNames(call llm.Call) []string {
	names := make([]string, 0, len(call.Tools))
	for _, def := range call.Tools {
		if def.OfTool != nil {
			names = append(names, def.OfTool.Name)
		}
	}
	return names
}

func TestExploreFiltersToolsAndFreshSession(t *testing.T) {
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Read", map[string]any{"path": "a.go"}),
		llmtest.TextResponse("结论：3 处调用"),
	)
	task := newTestTask(t, model, nil)
	res := runTask(t, task, `{"prompt":"找出 foo() 的全部调用点","agent_type":"explore"}`)
	if res.IsError {
		t.Fatalf("explore 委派失败: %s", res.Text)
	}
	if res.Text != "结论：3 处调用" {
		t.Fatalf("最终文本不符: %q", res.Text)
	}
	calls := model.Received()
	if len(calls) < 2 {
		t.Fatalf("子代理模型调用次数 %d < 2", len(calls))
	}
	// explore 只拿只读工具:不含 Write/TodoWrite,更不含 Task(单层委派)。
	want := []string{"Read", "Grep", "Glob"}
	if got := toolNames(calls[0]); !equalStrings(got, want) {
		t.Fatalf("explore 工具集 = %v, want %v", got, want)
	}
	// 全新会话:子代理首轮请求只含委派 prompt 一条 user 消息。
	msgs := calls[0].Messages
	if len(msgs) != 1 || msgs[0].Role != "user" {
		t.Fatalf("子代理首轮消息 = %d 条,首条 role=%s, want 1 条 user", len(msgs), msgs[0].Role)
	}
	if b := msgs[0].Content[0].OfText; b == nil || b.Text != "找出 foo() 的全部调用点" {
		t.Fatalf("子代理首轮消息不是委派 prompt: %+v", msgs[0].Content[0])
	}
}

func TestGeneralDefaultGetsAllToolsAndOwnTodos(t *testing.T) {
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Write", map[string]any{"path": "a.go"}),
		llmtest.TextResponse("已改完"),
	)
	task := newTestTask(t, model, nil)
	// 不传 agent_type,默认 general。
	res := runTask(t, task, `{"prompt":"把 a.go 的 foo 改名为 bar"}`)
	if res.IsError {
		t.Fatalf("general 委派失败: %s", res.Text)
	}
	want := []string{"Read", "Grep", "Glob", "Write", "TodoWrite"}
	if got := toolNames(model.Received()[0]); !equalStrings(got, want) {
		t.Fatalf("general 工具集 = %v, want %v", got, want)
	}
}

func TestValidation(t *testing.T) {
	task := newTestTask(t, llmtest.NewScriptedModel(llmtest.TextResponse("x")), nil)

	res := runTask(t, task, `{"prompt":"   "}`)
	if !res.IsError || !strings.Contains(res.Text, "prompt") {
		t.Fatalf("空 prompt 应报错: %+v", res)
	}
	res = runTask(t, task, `{"prompt":"x","agent_type":"hacker"}`)
	if !res.IsError || !strings.Contains(res.Text, "explore") {
		t.Fatalf("未知类型应列出可用类型: %+v", res)
	}
	res, err := task.Run(context.Background(), json.RawMessage(`{not json`))
	if err != nil || !res.IsError {
		t.Fatalf("参数解析失败应回灌错误结果: res=%+v err=%v", res, err)
	}
}

func TestFailureConvertedToErrorResult(t *testing.T) {
	model := llmtest.NewScriptedModel(llmtest.ErrorResponse(errors.New("boom")))
	task := newTestTask(t, model, nil)
	res := runTask(t, task, `{"prompt":"x"}`)
	if !res.IsError || !strings.Contains(res.Text, "子代理失败") {
		t.Fatalf("模型失败应转为错误结果: %+v", res)
	}
}

func TestEmptyFinalText(t *testing.T) {
	model := llmtest.NewScriptedModel(llmtest.TextResponse(""))
	task := newTestTask(t, model, nil)
	res := runTask(t, task, `{"prompt":"x"}`)
	if !res.IsError || !strings.Contains(res.Text, "未输出任何文本") {
		t.Fatalf("空最终文本应报错: %+v", res)
	}
}

func TestInterruptedSubagent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var once sync.Once
	// ask 模式确认 Write 时取消 ctx:子代理随后的循环以 ctx 取消失败。
	askee := permission.AskeeFunc(func(context.Context, string, json.RawMessage) bool {
		once.Do(cancel)
		return true
	})
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Write", map[string]any{"path": "a.go"}),
		llmtest.TextResponse("不会到达"),
	)
	task := newTestTask(t, model, func(cfg *Config) {
		cfg.Gate = permission.NewGate(permission.Ask, askee)
		cfg.Askee = askee
	})
	res, err := task.Run(ctx, json.RawMessage(`{"prompt":"改文件"}`))
	if err != nil {
		t.Fatalf("中断应转为错误结果而非 error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Text, "子代理被中断") {
		t.Fatalf("中断语义不符: %+v", res)
	}
}

func TestAskConfirmationCarriesPrefix(t *testing.T) {
	var mu sync.Mutex
	var confirmed []string
	askee := permission.AskeeFunc(func(_ context.Context, name string, _ json.RawMessage) bool {
		mu.Lock()
		confirmed = append(confirmed, name)
		mu.Unlock()
		return true
	})
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Write", map[string]any{"path": "a.go"}),
		llmtest.TextResponse("done"),
	)
	task := newTestTask(t, model, func(cfg *Config) {
		cfg.Gate = permission.NewGate(permission.Ask, askee)
		cfg.Askee = askee
	})
	res := runTask(t, task, `{"prompt":"改文件"}`)
	if res.IsError {
		t.Fatalf("ask 放行后仍失败: %s", res.Text)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(confirmed) != 1 || confirmed[0] != "[task:general] Write" {
		t.Fatalf("确认提示应带子代理来源前缀: %v", confirmed)
	}
}

func TestTruncatedResult(t *testing.T) {
	model := llmtest.NewScriptedModel(llmtest.TextResponse(strings.Repeat("好", 10_000)))
	task := newTestTask(t, model, nil)
	res := runTask(t, task, `{"prompt":"x"}`)
	if res.IsError {
		t.Fatalf("截断不应报错: %s", res.Text)
	}
	if len(res.Text) > maxResultBytes+200 {
		t.Fatalf("截断后仍超长: %d 字节", len(res.Text))
	}
	if !strings.Contains(res.Text, "截断") {
		t.Fatal("截断结果缺少提示")
	}
}

func TestStartNotice(t *testing.T) {
	var out bytes.Buffer
	task := newTestTask(t, llmtest.NewScriptedModel(llmtest.TextResponse("ok")), func(cfg *Config) {
		cfg.Out = &out
	})
	runTask(t, task, `{"prompt":"梳理调用链","agent_type":"explore"}`)
	notice := out.String()
	if !strings.Contains(notice, "▶ 子代理 explore：梳理调用链") {
		t.Fatalf("启动提示不符: %q", notice)
	}
}

func TestSchemaAndReadOnly(t *testing.T) {
	task := newTestTask(t, llmtest.NewScriptedModel(), nil)
	var schema struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	if err := json.Unmarshal(task.InputSchema(), &schema); err != nil {
		t.Fatalf("schema 非法: %v", err)
	}
	if _, ok := schema.Properties["prompt"]; !ok {
		t.Fatalf("schema 缺少 prompt: %v", schema.Properties)
	}
	if _, ok := schema.Properties["agent_type"]; !ok {
		t.Fatalf("schema 缺少 agent_type: %v", schema.Properties)
	}
	if len(schema.Required) != 1 || schema.Required[0] != "prompt" {
		t.Fatalf("required 应为 [prompt]: %v", schema.Required)
	}
	if task.IsReadOnly(nil) {
		t.Fatal("Task 恒为非只读(走权限确认与串行执行)")
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestParentAgentDelegates 走父 agent 主循环全链路:Task 作为非只读工具串行执行,
// 子代理最终文本按 tool_use_id 配对回灌父会话(ADR-0002)。
func TestParentAgentDelegates(t *testing.T) {
	// 脚本顺序:父(请求 Task) → 子(最终文本) → 父(收尾)。
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("p1", "Task", map[string]any{
			"prompt": "梳理调用链", "agent_type": "explore",
		}),
		llmtest.TextResponse("侦察结论：入口在 main.go"),
		llmtest.TextResponse("已完成梳理"),
	)
	task := newTestTask(t, model, nil)
	parent := agent.New(agent.Config{
		Model: model,
		Tools: tool.NewRegistry(task),
		Gate:  permission.NewGate(permission.Trust, nil),
	})
	sess := session.New()
	if err := parent.Run(context.Background(), sess, "帮我梳理", nil); err != nil {
		t.Fatalf("父回合失败: %v", err)
	}
	msgs := sess.Messages()
	if len(msgs) != 4 {
		t.Fatalf("父会话应 4 条(user/assistant(tool_use)/user(tool_result)/assistant),实际 %d", len(msgs))
	}
	tr := msgs[2].Content[0].OfToolResult
	if tr == nil || tr.ToolUseID != "p1" {
		t.Fatalf("配对不符: %+v", msgs[2].Content[0])
	}
	if tr.Content[0].OfText == nil || tr.Content[0].OfText.Text != "侦察结论：入口在 main.go" {
		t.Fatalf("子代理最终文本未回灌: %+v", tr.Content[0])
	}
	if b := msgs[3].Content[0].OfText; b == nil || b.Text != "已完成梳理" {
		t.Fatalf("父回合未正常收尾: %+v", msgs[3].Content[0])
	}
}
