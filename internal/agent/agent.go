// Package agent 实现薄 agent loop。
//
// 一个 Turn = 调模型 → 收集 assistant 消息中的 Tool Use → 执行工具 → 把每个
// Tool Result 按 tool_use_id 配对、组装成 user 消息回灌 → 再调模型。续跑判据:
// 本 Turn 累积到任何 tool_use 即续跑;无 tool_use 即 Turn 结束(不依赖 stop_reason)。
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
	MaxTurns int                        // 单次 Run 最大回合数,<=0 用默认值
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

// Run 执行一个 Turn:处理 userInput,自主调用工具直到无 tool_use、达到回合上限或 ctx 取消。
// onEvent 透传模型流式事件(文本增量等),可为 nil。
//
// 失败(模型错误、ctx 取消、回合超限)时回滚历史到调用前状态,使调用方可干净重试。
func (a *Agent) Run(ctx context.Context, sess *session.Session, userInput string, onEvent llm.EventHandler) error {
	initial := sess.Len()
	sess.AppendUser(userInput)
	for turn := 0; turn < a.maxTurns; turn++ {
		if err := ctx.Err(); err != nil {
			sess.Truncate(initial)
			return err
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
			sess.Truncate(initial)
			return err
		}
		sess.Append(msg.ToParam())

		// 续跑判据:本回合出现 tool_use 即续跑,否则 Turn 结束。
		uses := extractToolUses(msg)
		if len(uses) == 0 {
			return nil
		}
		sess.Append(anthropic.NewUserMessage(a.executeTools(ctx, uses)...))
	}
	sess.Truncate(initial)
	return fmt.Errorf("agent: 超过最大回合数 %d,可能陷入循环", a.maxTurns)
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
	if a.tools == nil {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("未知工具: %s", u.Name)))
	}
	t, ok := a.tools.Get(u.Name)
	if !ok {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("未知工具: %s", u.Name)))
	}
	// 权限安全闸:危险工具在 ask 模式下需确认;被拒以"用户拒绝"回灌。
	if !a.gate.Approve(t.IsReadOnly(u.Input), u.Name, u.Input) {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("用户拒绝了工具调用 %s", u.Name)))
	}
	res, err := t.Run(ctx, u.Input)
	if err != nil {
		res = tool.ErrorResult(fmt.Sprintf("工具 %s 执行异常: %v", u.Name, err))
	}
	return toolResult(u.ID, res)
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
