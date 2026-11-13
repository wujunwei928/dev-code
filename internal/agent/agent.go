// Package agent 实现薄 agent loop。
//
// 一个 Turn 从一次用户输入开始，可包含多次模型调用和工具执行。
// 出现 Tool Use 即执行工具、按 tool_use_id 配对回灌并续跑；无 Tool Use 时结束。
package agent

import (
	"context"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/tool"
)

// defaultMaxTurns 防止 agent 陷入无限工具调用循环的安全上限。
const defaultMaxTurns = 50

// Agent 是薄 agent loop。
type Agent struct {
	model    llm.LanguageModel
	tools    *tool.Registry
	system   []anthropic.TextBlockParam
	gate     *permission.Gate
	maxTurns int
}

// Config 用于构造 Agent。
type Config struct {
	Model    llm.LanguageModel          // Provider
	Tools    *tool.Registry             // 工具注册表;可为 nil(纯文本模式)
	System   []anthropic.TextBlockParam // System Prompt
	Gate     *permission.Gate           // 权限安全闸;可为 nil(等同 trust)
	MaxTurns int                        // 单次 Run 最大模型调用次数,<=0 用默认值
}

// New 构造 Agent。
func New(cfg Config) *Agent {
	max := cfg.MaxTurns
	if max <= 0 {
		max = defaultMaxTurns
	}
	return &Agent{
		model:    cfg.Model,
		tools:    cfg.Tools,
		system:   cfg.System,
		gate:     cfg.Gate,
		maxTurns: max,
	}
}

// Run 执行一个 Turn:处理 userInput,自主调用工具直到无 tool_use、达到模型调用上限或 ctx 取消。
// onEvent 透传模型流式事件(文本增量等),可为 nil。
//
// 失败时仅丢弃尚未形成完整 Tool Use/Tool Result 的历史尾部。
// 已执行工具及其结果会保留；工具副作用不会回滚，也不会自动重放。
func (a *Agent) Run(ctx context.Context, sess *session.Session, userInput string, onEvent llm.EventHandler) error {
	checkpoint := sess.Len()
	fail := func(err error) error {
		sess.Truncate(checkpoint)
		return err
	}
	sess.AppendUser(userInput)
	for turn := 0; turn < a.maxTurns; turn++ {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		call := llm.Call{
			System:   a.system,
			Messages: sess.Messages(),
		}
		if a.tools != nil {
			call.Tools = a.tools.Definitions()
		}
		msg, err := a.model.Stream(ctx, call, onEvent)
		if err != nil {
			return fail(err)
		}
		sess.Append(msg.ToParam())

		// 续跑判据:本次模型响应出现 tool_use 即续跑,否则 Turn 结束。
		uses := extractToolUses(msg)
		if len(uses) == 0 {
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
			return nil
		}
		sess.Append(anthropic.NewUserMessage(a.executeTools(ctx, uses)...))
		checkpoint = sess.Len()
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
	}
	return fail(fmt.Errorf("agent: 超过模型调用次数上限 %d,可能陷入循环", a.maxTurns))
}

// extractToolUses 从 assistant 消息中提取所有 tool_use 块。
func extractToolUses(msg anthropic.Message) []anthropic.ToolUseBlock {
	var uses []anthropic.ToolUseBlock
	for _, b := range msg.Content {
		if b.Type == "tool_use" {
			uses = append(uses, b.AsToolUse())
		}
	}
	return uses
}

// executeTools 逐一(串行)执行 tool_use,返回配对 tool_use_id 的 tool_result 内容块。
// MVP 串行执行:保持 tool_result 顺序、简化权限确认;并行执行后置。
func (a *Agent) executeTools(ctx context.Context, uses []anthropic.ToolUseBlock) []anthropic.ContentBlockParamUnion {
	results := make([]anthropic.ContentBlockParamUnion, 0, len(uses))
	for _, u := range uses {
		results = append(results, a.executeOne(ctx, u))
	}
	return results
}

// executeOne 执行单个 tool_use;未知工具与执行异常都转成 error tool_result 回灌。
func (a *Agent) executeOne(ctx context.Context, u anthropic.ToolUseBlock) anthropic.ContentBlockParamUnion {
	if err := ctx.Err(); err != nil {
		return cancelledToolResult(u, err)
	}
	if a.tools == nil {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("未知工具: %s", u.Name)))
	}
	t, ok := a.tools.Get(u.Name)
	if !ok {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("未知工具: %s", u.Name)))
	}
	// 权限安全闸:危险工具在 ask 模式下需确认;被拒以"用户拒绝"回灌。
	approved := a.gate.Approve(ctx, t.IsReadOnly(u.Input), u.Name, u.Input)
	if err := ctx.Err(); err != nil {
		return cancelledToolResult(u, err)
	}
	if !approved {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("用户拒绝了工具调用 %s", u.Name)))
	}
	res, err := t.Run(ctx, u.Input)
	if err != nil {
		res = tool.ErrorResult(fmt.Sprintf("工具 %s 执行异常: %v", u.Name, err))
	}
	return toolResult(u.ID, res)
}

func cancelledToolResult(u anthropic.ToolUseBlock, err error) anthropic.ContentBlockParamUnion {
	return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("工具调用 %s 已取消，未执行: %v", u.Name, err)))
}

// toolResult 把 tool.Result 转成 Anthropic ToolResultBlockParam,配对 tool_use_id。
func toolResult(useID string, r tool.Result) anthropic.ContentBlockParamUnion {
	p := anthropic.ToolResultBlockParam{
		ToolUseID: useID,
		Content: []anthropic.ToolResultBlockParamContentUnion{{
			OfText: &anthropic.TextBlockParam{Text: r.Text},
		}},
	}
	if r.IsError {
		p.IsError = param.NewOpt(true)
	}
	return anthropic.ContentBlockParamUnion{OfToolResult: &p}
}
