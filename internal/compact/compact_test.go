package compact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/tool"
)

func noSummary(t *testing.T) Summarize {
	t.Helper()
	return func(context.Context, llm.Call) (anthropic.Message, error) {
		t.Fatal("确定性精简不应调用摘要模型")
		return anthropic.Message{}, nil
	}
}

func longCall() llm.Call {
	messages := []anthropic.MessageParam{}
	for i := range 12 {
		messages = append(messages,
			anthropic.NewUserMessage(anthropic.NewTextBlock(fmt.Sprintf("旧任务 %d 的约束", i))),
			anthropic.NewAssistantMessage(anthropic.NewTextBlock(strings.Repeat("facts ", 100))),
		)
	}
	messages = append(messages, anthropic.NewUserMessage(anthropic.NewTextBlock("当前请求：继续修复，保留用户修改")))
	for i := range 4 {
		id := fmt.Sprintf("use_%d", i)
		messages = append(messages,
			llmtest.ToolUseResponse(id, "Read", map[string]any{"path": "app.go"}).Message.ToParam(),
			anthropic.NewUserMessage(anthropic.NewToolResultBlock(id, "file contents", false)),
		)
	}
	return llm.Call{System: []anthropic.TextBlockParam{{Text: strings.Repeat("policy ", 300)}}, Messages: messages}
}

func encoded(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLargeResultArchivedBeforePreviewWithoutMutatingOriginal(t *testing.T) {
	dir := t.TempDir()
	output := strings.Repeat("中文日志\n", 3000)
	call := llm.Call{Messages: []anthropic.MessageParam{
		anthropic.NewUserMessage(anthropic.NewTextBlock("执行测试")),
		llmtest.ToolUseResponse("same-id", "Bash", map[string]any{"command": "test"}).Message.ToParam(),
		anthropic.NewUserMessage(anthropic.NewToolResultBlock("same-id", output, true)),
	}}
	original := encoded(t, call)
	c := New(dir, 5000)
	messages, err := c.Prepare(context.Background(), call, "执行测试", false, noSummary(t))
	if err != nil {
		t.Fatal(err)
	}
	if encoded(t, call) != original {
		t.Fatal("精简修改了原历史的嵌套内容")
	}
	result := messages[2].Content[0].OfToolResult
	preview := result.Content[0].OfText.Text
	if result.ToolUseID != "same-id" || !result.IsError.Value || !strings.Contains(preview, "预览") || !utf8.ValidString(preview) {
		t.Fatalf("配对、错误状态或 UTF-8 预览丢失：%+v", result)
	}
	paths, _ := filepath.Glob(filepath.Join(c.dir, "result-*.txt"))
	if len(paths) != 1 {
		t.Fatalf("完整结果未落盘：%v", paths)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || string(data) != output || !strings.Contains(preview, paths[0]) {
		t.Fatalf("原文或引用错误：%v", err)
	}
	limit := 1
	input, _ := json.Marshal(tool.ReadInput{Path: paths[0], Limit: &limit})
	read, err := tool.NewRead(dir).Run(context.Background(), input)
	if err != nil || read.IsError || !strings.Contains(read.Text, "中文日志") {
		t.Fatalf("原文不能通过 Read 读取：%v %+v", err, read)
	}
	archives, _ := filepath.Glob(filepath.Join(c.dir, "history-*.jsonl"))
	if len(archives) != 1 {
		t.Fatalf("历史归档缺失：%v", archives)
	}
	data, _ = os.ReadFile(archives[0])
	if !strings.Contains(string(data), "中文日志") {
		t.Fatal("历史归档没有保留原始结果")
	}
	ignore, err := os.ReadFile(filepath.Join(c.dir, ".gitignore"))
	if err != nil || string(ignore) != "*\n" {
		t.Fatal("归档目录必须自带 Git 忽略规则")
	}
	// 同一个 tool_use_id 再次出现也不能覆盖先前的原文。
	if _, err := c.Prepare(context.Background(), call, "执行测试", false, noSummary(t)); err != nil {
		t.Fatal(err)
	}
	paths, _ = filepath.Glob(filepath.Join(c.dir, "result-*.txt"))
	if len(paths) != 2 {
		t.Fatal("归档文件发生覆盖")
	}
}

func TestAutoSummaryPreservesRequestAndRecentToolPairs(t *testing.T) {
	call := longCall()
	before, _ := InputBytes(call)
	c := New(t.TempDir(), before-300)
	summaryCalls := 0
	messages, err := c.Prepare(context.Background(), call, "当前请求：继续修复，保留用户修改", false, func(_ context.Context, summary llm.Call) (anthropic.Message, error) {
		summaryCalls++
		if len(summary.Tools) != 0 || summary.MaxTokens != 2000 || !strings.Contains(summary.System[0].Text, "不执行任务") {
			t.Fatal("摘要应为有限输出、无工具的事实整理请求")
		}
		if !strings.Contains(summary.Messages[0].Content[0].OfText.Text, "旧任务 0") {
			t.Fatal("摘要输入丢失早期约束")
		}
		return llmtest.TextResponse("已检查旧文件；继续修复并保留用户修改。").Message, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if summaryCalls != 1 || !containsRequest(messages, "当前请求：继续修复，保留用户修改") || !strings.Contains(messages[0].Content[0].OfText.Text, "reference-only") {
		t.Fatal("摘要次数、请求或资料标识错误")
	}
	if encoded(t, messages[len(messages)-6:]) != encoded(t, call.Messages[len(call.Messages)-6:]) {
		t.Fatal("最近完整工具交互未原样保留")
	}
	assertPairs(t, messages)
	call.Messages = messages
	if n, _ := InputBytes(call); n > c.maxBytes || n >= before {
		t.Fatalf("压缩未缩小到预算内：%d", n)
	}
}

func assertPairs(t *testing.T, messages []anthropic.MessageParam) {
	t.Helper()
	for i, message := range messages {
		for _, block := range message.Content {
			if block.OfToolResult == nil {
				continue
			}
			found := false
			if i > 0 {
				for _, use := range messages[i-1].Content {
					if use.OfToolUse != nil && use.OfToolUse.ID == block.OfToolResult.ToolUseID {
						found = true
					}
				}
			}
			if !found {
				t.Fatalf("孤立 Tool Result：%s", block.OfToolResult.ToolUseID)
			}
		}
	}
}

func TestSummaryFailuresLeaveOriginalUnchanged(t *testing.T) {
	for _, failure := range []string{"error", "cancel", "empty", "tool_use", "truncated"} {
		t.Run(failure, func(t *testing.T) {
			call := longCall()
			original := encoded(t, call)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, err := New(t.TempDir(), DefaultMaxBytes).Prepare(ctx, call, "当前请求", true, func(context.Context, llm.Call) (anthropic.Message, error) {
				switch failure {
				case "error":
					return anthropic.Message{}, errors.New("模型故障")
				case "cancel":
					cancel()
					return llmtest.TextResponse("取消后的摘要").Message, nil
				case "empty":
					return llmtest.TextResponse(" ").Message, nil
				case "tool_use":
					return llmtest.ToolUseResponse("unexpected", "Write", map[string]any{}).Message, nil
				default:
					msg := llmtest.TextResponse("被截断").Message
					msg.StopReason = "max_tokens"
					return msg, nil
				}
			})
			if err == nil || original != encoded(t, call) {
				t.Fatalf("失败没有保护原历史：%v", err)
			}
			if failure == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("取消原因丢失：%v", err)
			}
		})
	}
}

func TestArchiveFailureDoesNotSummarizeOrChangeHistory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".devcode"), []byte("占用路径"), 0o600); err != nil {
		t.Fatal(err)
	}
	call := longCall()
	original := encoded(t, call)
	_, err := New(dir, DefaultMaxBytes).Prepare(context.Background(), call, "当前请求", true, noSummary(t))
	if err == nil || !strings.Contains(err.Error(), "归档失败") || encoded(t, call) != original {
		t.Fatalf("归档失败未保护原历史：%v", err)
	}
}

func TestBudgetIncludesSystemToolsAndCurrentRequest(t *testing.T) {
	for _, source := range []string{"system", "tools", "request"} {
		t.Run(source, func(t *testing.T) {
			call := llm.Call{}
			request := "current"
			switch source {
			case "system":
				call.System = []anthropic.TextBlockParam{{Text: strings.Repeat("p", 3000)}}
			case "tools":
				call.Tools = []anthropic.ToolUnionParam{{OfTool: &anthropic.ToolParam{Name: strings.Repeat("t", 3000)}}}
			default:
				request = strings.Repeat("用户", 3000)
			}
			call.Messages = []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(request))}
			_, err := New(t.TempDir(), 2000).Prepare(context.Background(), call, request, false, noSummary(t))
			if !errors.Is(err, ErrCannotFit) {
				t.Fatalf("固定输入过大应明确停止：%v", err)
			}
		})
	}
}

func TestUnderBudgetDoesNotCreateArchive(t *testing.T) {
	dir := t.TempDir()
	call := llm.Call{Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock("small"))}}
	messages, err := New(dir, DefaultMaxBytes).Prepare(context.Background(), call, "small", false, noSummary(t))
	if err != nil || !reflect.DeepEqual(messages, call.Messages) {
		t.Fatalf("预算内不应改变历史：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".devcode")); !os.IsNotExist(err) {
		t.Fatalf("预算内不应写磁盘：%v", err)
	}
}

func TestRecentBoundaryDoesNotSplitMultiToolBatch(t *testing.T) {
	call := longCall()
	use := llmtest.ToolUseResponse("batch-extra", "Read", map[string]any{"path": "other.go"}).Message.ToParam()
	call.Messages[27].Content = append(call.Messages[27].Content, use.Content...)
	call.Messages[28].Content = append(call.Messages[28].Content, anthropic.NewToolResultBlock("batch-extra", "other contents", false))
	// 末尾再加一条回复，让默认切点恰好落在 Tool Result 上。
	call.Messages = append(call.Messages, anthropic.NewAssistantMessage(anthropic.NewTextBlock("done")))
	cut := recentStart(call.Messages)
	if call.Messages[cut].Role != "assistant" || call.Messages[cut].Content[0].OfToolUse == nil {
		t.Fatal("切点应回退到对应的 Tool Use")
	}
	assertPairs(t, call.Messages[cut:])
}
