package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

func agentWith(model llm.LanguageModel, workdir string) *Agent {
	return New(Config{
		Model: model,
		Tools: tool.NewRegistry(tool.NewRead(workdir)),
	})
}

// 行为:模型不发起工具调用时,Turn 在一次调用后自然结束,无续跑。
func TestRun_NoToolUseEndsTurn(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(llmtest.TextResponse("纯文本回复"))
	a := agentWith(model, t.TempDir())

	if err := a.Run(context.Background(), sess, "你好", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if model.Calls() != 1 {
		t.Errorf("无工具时应只调用 1 次,实际 %d", model.Calls())
	}
	if sess.Len() != 2 {
		t.Errorf("历史应为 user+assistant 共 2 条,实际 %d", sess.Len())
	}
}

// 行为:模型发起 Read → 执行 → tool_result 按 tool_use_id 配对回灌 → 续跑 → 文本结束。
// 真实 Read 在 t.TempDir() 上读取真实文件,验证端到端编排。
func TestRun_ReadToolFedBackAndContinues(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "note.txt"), []byte("文件内容 ABC"), 0o644)

	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("toolu_1", "Read", map[string]any{"path": "note.txt"}),
		llmtest.TextResponse("已读取文件"),
	)
	a := agentWith(model, dir)

	if err := a.Run(context.Background(), sess, "读 note.txt", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if model.Calls() != 2 {
		t.Fatalf("应调用 2 次(工具+续跑),实际 %d", model.Calls())
	}
	// 第二次调用的 messages 应含 [user, assistant(tool_use), user(tool_result)]。
	recv := model.Received()
	toolResultMsg := recv[1].Messages[2]
	if toolResultMsg.Role != "user" {
		t.Fatalf("第 3 条应为 user(tool_result),实际角色 %q", toolResultMsg.Role)
	}
	tr := toolResultMsg.Content[0].OfToolResult
	if tr == nil {
		t.Fatal("应含 tool_result block")
	}
	if tr.ToolUseID != "toolu_1" {
		t.Errorf("tool_use_id 应配对为 toolu_1,实际 %q", tr.ToolUseID)
	}
	if got := tr.Content[0].OfText.Text; !strings.Contains(got, "文件内容 ABC") {
		t.Errorf("tool_result 应含真实文件内容,实际 %q", got)
	}
}

// 行为:工具报错(文件不存在)作为 is_error tool_result 回灌,Agent 续跑自愈。
func TestRun_ToolErrorFedBack(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("toolu_1", "Read", map[string]any{"path": "不存在.txt"}),
		llmtest.TextResponse("文件不存在,换个思路"),
	)
	a := agentWith(model, t.TempDir())

	if err := a.Run(context.Background(), sess, "读 不存在.txt", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	tr := model.Received()[1].Messages[2].Content[0].OfToolResult
	if tr == nil {
		t.Fatal("应有 tool_result")
	}
	if !tr.IsError.Value {
		t.Error("工具错误回灌应标记 is_error")
	}
	if got := tr.Content[0].OfText.Text; !strings.Contains(got, "不存在") {
		t.Errorf("错误信息应回灌,实际 %q", got)
	}
}

// 行为:未知工具名回灌 is_error tool_result,Agent 续跑。
func TestRun_UnknownToolFedBack(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("toolu_1", "Bogus", map[string]any{}),
		llmtest.TextResponse("收到未知工具错误"),
	)
	a := agentWith(model, t.TempDir())

	if err := a.Run(context.Background(), sess, "x", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	tr := model.Received()[1].Messages[2].Content[0].OfToolResult
	if !tr.IsError.Value {
		t.Error("未知工具应回灌 is_error")
	}
	if got := tr.Content[0].OfText.Text; !strings.Contains(got, "Bogus") {
		t.Errorf("错误信息应含工具名,实际 %q", got)
	}
}

// 行为:持续 tool_use 不收敛时,达到模型调用次数上限报错(防失控循环)。
func TestRun_MaxTurnsGuard(t *testing.T) {
	sess := session.New()
	responses := make([]llmtest.Response, 0, 60)
	for range 60 {
		responses = append(responses, llmtest.ToolUseResponse("toolu_loop", "Read", map[string]any{"path": "x"}))
	}
	model := llmtest.NewScriptedModel(responses...)
	a := agentWith(model, t.TempDir())

	err := a.Run(context.Background(), sess, "x", nil)
	if err == nil {
		t.Fatal("应因超出模型调用次数上限报错")
	}
	if !strings.Contains(err.Error(), "模型调用次数上限") {
		t.Errorf("错误应提及模型调用次数上限,实际 %v", err)
	}
}

// 行为:ctx 取消时 Run 返回,不继续循环。
func TestRun_ContextCancel(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(llmtest.TextResponse("x"))
	a := agentWith(model, t.TempDir())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := a.Run(ctx, sess, "你好", nil); err == nil {
		t.Fatal("ctx 取消时 Run 应返回错误")
	}
}

// 行为:首次模型调用失败、尚无工具执行记录时,历史回到调用前;后续可干净重试。
func TestRun_StreamErrorRollsBack(t *testing.T) {
	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(errors.New("网络错误")),
		llmtest.TextResponse("重试成功"),
	)
	a := agentWith(model, t.TempDir())

	if err := a.Run(context.Background(), sess, "第一句", nil); err == nil {
		t.Fatal("第一次应返回错误")
	}
	if sess.Len() != 0 {
		t.Errorf("失败应回滚,历史应为空,实际 %d", sess.Len())
	}
	if err := a.Run(context.Background(), sess, "第二句", nil); err != nil {
		t.Fatalf("第二次应成功: %v", err)
	}
	if sess.Len() != 2 {
		t.Errorf("第二次成功后历史应 2 条,实际 %d", sess.Len())
	}
}

// 行为:Read → Edit → Bash 链式调用端到端(真实文件系统)。
// 验证多工具依次执行、历史正确累积、副作用真实生效。
func TestRun_ChainReadEditBash(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.txt"), []byte("v1"), 0o644)

	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Read", map[string]any{"path": "app.txt"}),
		llmtest.ToolUseResponse("t2", "Edit", map[string]any{"path": "app.txt", "old_string": "v1", "new_string": "v2"}),
		llmtest.ToolUseResponse("t3", "Bash", map[string]any{"command": "cat app.txt"}),
		llmtest.TextResponse("已读取、修改并验证"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(tool.NewRead(dir), tool.NewEdit(dir), tool.NewBash(dir)),
	})

	if err := a.Run(context.Background(), sess, "读取并修改 app.txt", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if model.Calls() != 4 {
		t.Fatalf("应调用 4 次(3 工具+总结),实际 %d", model.Calls())
	}
	// Edit 真实生效:文件内容变为 v2。
	got, _ := os.ReadFile(filepath.Join(dir, "app.txt"))
	if string(got) != "v2" {
		t.Errorf("Edit 后文件应为 v2,实际 %q", string(got))
	}
	// 链式:Bash 读到的应是 Edit 后的 v2(遍历最后一次调用历史取最后的 tool_result)。
	recv := model.Received()
	var lastToolResult string
	for _, m := range recv[3].Messages {
		for _, c := range m.Content {
			if tr := c.OfToolResult; tr != nil && len(tr.Content) > 0 && tr.Content[0].OfText != nil {
				lastToolResult = tr.Content[0].OfText.Text
			}
		}
	}
	if !strings.Contains(lastToolResult, "v2") {
		t.Errorf("Bash 的 tool_result 应含 Edit 后的 v2,实际 %q", lastToolResult)
	}
}

// 行为:ask 模式下只读工具放行、危险工具经确认;拒绝以"用户拒绝"回灌。
func TestRun_AskGateApprovesReadOnlyDeniesDanger(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("内容"), 0o644)

	confirmCalls := 0
	gate := permission.NewGate(permission.Ask, permission.AskeeFunc(func(_ context.Context, name string, _ json.RawMessage) bool {
		confirmCalls++
		return false // 一律拒绝危险工具
	}))

	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Read", map[string]any{"path": "f.txt"}),     // 只读,放行
		llmtest.ToolUseResponse("t2", "Bash", map[string]any{"command": "rm foo.txt"}), // 危险(未识别词),拒绝
		llmtest.TextResponse("收到拒绝"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(tool.NewRead(dir), tool.NewBash(dir)),
		Gate:  gate,
	})

	if err := a.Run(context.Background(), sess, "读 f.txt 再跑命令", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	// 只读 Read 不触发确认;Bash 触发 1 次且被拒。
	if confirmCalls != 1 {
		t.Errorf("应仅对 Bash 触发 1 次确认,实际 %d", confirmCalls)
	}
	// 历史中应存在"用户拒绝"的 is_error tool_result。
	var denied bool
	for _, m := range model.Received()[2].Messages {
		for _, c := range m.Content {
			if r := c.OfToolResult; r != nil && r.IsError.Value && strings.Contains(r.Content[0].OfText.Text, "拒绝") {
				denied = true
			}
		}
	}
	if !denied {
		t.Error("Bash 拒绝应回灌 is_error tool_result 含'拒绝'")
	}
}

// 行为:工具报错后 Agent 换路径自愈——错路径 Read 失败 → 换对路径 Read 成功 → 总结。
func TestRun_ErrorRecovery(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "real.txt"), []byte("正确内容"), 0o644)

	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Read", map[string]any{"path": "wrong.txt"}), // 错路径,报错
		llmtest.ToolUseResponse("t2", "Read", map[string]any{"path": "real.txt"}),  // 对路径,成功
		llmtest.TextResponse("已找到正确文件并读取"),
	)
	a := agentWith(model, dir)

	if err := a.Run(context.Background(), sess, "读 real.txt", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if model.Calls() != 3 {
		t.Fatalf("应调用 3 次(错路径→对路径→总结),实际 %d", model.Calls())
	}
	// 第二次 Read(对路径)的 tool_result 应含正确内容。
	recv := model.Received()
	var lastResult string
	for _, m := range recv[2].Messages {
		for _, c := range m.Content {
			if tr := c.OfToolResult; tr != nil && len(tr.Content) > 0 && tr.Content[0].OfText != nil {
				lastResult = tr.Content[0].OfText.Text
			}
		}
	}
	if !strings.Contains(lastResult, "正确内容") {
		t.Errorf("对路径 Read 应读到正确内容,实际 %q", lastResult)
	}
}

// 行为:ask 模式下 Read 工作目录外的绝对路径触发用户确认,界内路径免审。
func TestRun_AskGateConfirmsReadOutsideWorkdir(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(filepath.Dir(dir), "outside.txt")
	os.WriteFile(outside, []byte("外部内容"), 0o644)

	confirmCalls := 0
	gate := permission.NewGate(permission.Ask, permission.AskeeFunc(func(_ context.Context, _ string, _ json.RawMessage) bool {
		confirmCalls++
		return true
	}))

	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Read", map[string]any{"path": outside}),
		llmtest.ToolUseResponse("t2", "Read", map[string]any{"path": "f.txt"}),
		llmtest.TextResponse("完成"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(tool.NewRead(dir)),
		Gate:  gate,
	})

	if err := a.Run(context.Background(), sess, "读两个文件", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	if confirmCalls != 1 {
		t.Errorf("应仅对越界 Read 触发 1 次确认,实际 %d", confirmCalls)
	}
}

// 行为:trust 模式(不设 Gate)下 Write 越界仍被路径边界拒绝——跨模式硬边界。
func TestRun_WriteOutsideWorkdirRejectedEvenInTrust(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(filepath.Dir(dir), "pwned.txt")

	sess := session.New()
	model := llmtest.NewScriptedModel(
		llmtest.ToolUseResponse("t1", "Write", map[string]any{"path": outside, "content": "x"}),
		llmtest.TextResponse("写入被拒"),
	)
	a := New(Config{
		Model: model,
		Tools: tool.NewRegistry(tool.NewWrite(dir)),
	})

	if err := a.Run(context.Background(), sess, "写外部文件", nil); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	tr := model.Received()[1].Messages[2].Content[0].OfToolResult
	if tr == nil || !tr.IsError.Value || !strings.Contains(tr.Content[0].OfText.Text, "工作目录之外") {
		t.Fatalf("越界写入应回灌 is_error 且说明边界,实际 %+v", tr)
	}
	if _, statErr := os.Stat(outside); !os.IsNotExist(statErr) {
		t.Error("外部文件不应被创建")
	}
}
