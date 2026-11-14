// Package agent 实现薄 agent loop。
//
// 一个 Turn 从一次用户输入开始，可包含多次模型调用和工具执行。
// 出现 Tool Use 即执行工具、按 tool_use_id 配对回灌并续跑；无 Tool Use 时结束。
package agent

import (
	"context"
	"fmt"
	"sync"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
	"github.com/wujunwei928/dev-code/internal/compact"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/todo"
	"github.com/wujunwei928/dev-code/internal/tool"
)

// defaultMaxTurns 防止 agent 陷入无限工具调用循环的安全上限。
const defaultMaxTurns = 50

// todoReminderTurns 是触发任务清单提醒的闲置轮数阈值(参照 learn-claude-code s05):
// 连续这么多个含工具调用的轮次未调用 TodoWrite 且仍有未完成项时注入提醒。
const todoReminderTurns = 3

// todoReminderFormat 是注入在 tool_result 文本尾部的提醒标记格式。
const todoReminderFormat = "<reminder>任务清单已连续 %d 轮未更新,可能已过时,请用 TodoWrite 更新。</reminder>"

// Agent 是薄 agent loop。
type Agent struct {
	model     llm.LanguageModel
	tools     *tool.Registry
	system    []anthropic.TextBlockParam
	gate      *permission.Gate
	maxTurns  int
	compactor *compact.Compactor
	todos     *todo.Manager
	todoTurns int // 自上次 TodoWrite 以来的含工具调用轮次
}

// Config 用于构造 Agent。
type Config struct {
	Model     llm.LanguageModel          // Provider
	Tools     *tool.Registry             // 工具注册表;可为 nil(纯文本模式)
	System    []anthropic.TextBlockParam // System Prompt
	Gate      *permission.Gate           // 权限安全闸;可为 nil(等同 trust)
	MaxTurns  int                        // 单次 Run 最大模型调用次数（含摘要与补救）,<=0 用默认值
	Compactor *compact.Compactor         // 可选；与一个 Session 配套的上下文管理器
	Todos     *todo.Manager              // 可选；任务清单后端,nil 时完全不注入提醒
}

// New 构造 Agent。
func New(cfg Config) *Agent {
	max := cfg.MaxTurns
	if max <= 0 {
		max = defaultMaxTurns
	}
	return &Agent{
		model:     cfg.Model,
		tools:     cfg.Tools,
		system:    cfg.System,
		gate:      cfg.Gate,
		maxTurns:  max,
		compactor: cfg.Compactor,
		todos:     cfg.Todos,
	}
}

// Run 执行一个 Turn:处理 userInput,自主调用工具直到无 tool_use、达到模型调用上限或 ctx 取消。
// onEvent 透传模型流式事件(文本增量等),可为 nil。
//
// 失败时仅丢弃尚未形成完整 Tool Use/Tool Result 的历史尾部。
// 已执行工具及其结果会保留；工具副作用不会回滚，也不会自动重放。
func (a *Agent) Run(ctx context.Context, sess *session.Session, userInput string, onEvent llm.EventHandler) error {
	checkpoint := sess.Messages()
	fail := func(err error) error {
		sess.Replace(checkpoint)
		return err
	}
	stream := a.boundedStream()
	sess.AppendUser(userInput)
	for {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		call := a.call(sess)
		if err := a.prepare(ctx, &call, userInput, false, stream, onEvent); err != nil {
			return fail(err)
		}
		msg, err := stream(ctx, call, onEvent)
		if err != nil && llm.IsContextLengthExceeded(err) && a.compactor != nil && ctx.Err() == nil {
			// 只重试请求；已经执行的 Tool 不会再次进入执行入口。
			if compactErr := a.prepare(ctx, &call, userInput, true, stream, onEvent); compactErr != nil {
				return fail(compactErr)
			}
			msg, err = stream(ctx, call, onEvent)
		}
		if err != nil {
			return fail(err)
		}
		// 先成功获得响应，再提交压缩历史；失败仍能恢复到原始检查点。
		sess.Replace(call.Messages)
		sess.Append(msg.ToParam())

		// 续跑判据:本次模型响应出现 tool_use 即续跑,否则 Turn 结束。
		uses := extractToolUses(msg)
		if len(uses) == 0 {
			if err := ctx.Err(); err != nil {
				return fail(err)
			}
			return nil
		}
		results := a.executeTools(ctx, uses)
		a.trackTodos(uses, results)
		sess.Append(anthropic.NewUserMessage(results...))
		checkpoint = sess.Messages()
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
	}
}

type streamFunc func(context.Context, llm.Call, llm.EventHandler) (anthropic.Message, error)

// boundedStream 同时约束正常请求、摘要和超限补救的总调用次数。
func (a *Agent) boundedStream() streamFunc {
	calls := 0
	return func(ctx context.Context, call llm.Call, onEvent llm.EventHandler) (anthropic.Message, error) {
		if err := ctx.Err(); err != nil {
			return anthropic.Message{}, err
		}
		if calls >= a.maxTurns {
			return anthropic.Message{}, fmt.Errorf("agent: 超过模型调用次数上限 %d,可能陷入循环", a.maxTurns)
		}
		calls++
		return a.model.Stream(ctx, call, onEvent)
	}
}

func (a *Agent) call(sess *session.Session) llm.Call {
	call := llm.Call{System: a.system, Messages: sess.Messages()}
	if a.tools != nil {
		call.Tools = a.tools.Definitions()
	}
	return call
}

func (a *Agent) prepare(ctx context.Context, call *llm.Call, request string, force bool, stream streamFunc, onEvent llm.EventHandler) error {
	if a.compactor == nil {
		return nil
	}
	messages, err := a.compactor.Prepare(ctx, *call, request, force, func(ctx context.Context, summary llm.Call) (anthropic.Message, error) {
		if onEvent != nil {
			onEvent(llm.Event{Type: llm.EventStatus, TextDelta: "\n(正在生成上下文摘要…)\n"})
		}
		return stream(ctx, summary, nil)
	})
	if err == nil {
		call.Messages = messages
	}
	return err
}

// Compact 在空闲时手动压缩；只有全部成功且未取消时才替换 Session。
func (a *Agent) Compact(ctx context.Context, sess *session.Session, onEvent llm.EventHandler) error {
	if a.compactor == nil {
		return fmt.Errorf("未启用上下文管理")
	}
	call := a.call(sess)
	request := ""
	for i := len(call.Messages) - 1; i >= 0; i-- {
		message := call.Messages[i]
		if message.Role == "user" && len(message.Content) == 1 && message.Content[0].OfText != nil {
			request = message.Content[0].OfText.Text
			break
		}
	}
	if err := a.prepare(ctx, &call, request, true, a.boundedStream(), onEvent); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	sess.Replace(call.Messages)
	return nil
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

// execution 是通过授权、待执行的工具调用。
type execution struct {
	idx int                        // 在本轮 uses 中的下标(tool_result 回填位置)
	t   tool.Tool
	u   anthropic.ToolUseBlock
	ro  bool
}

// executeTools 两阶段执行本轮 tool_use,返回配对 tool_use_id 的 tool_result 内容块:
// 先逐个授权(串行——ask 模式的终端确认不交错),再执行——获批的只读工具并行
// Run,全部完成后非只读工具按原序串行 Run(避免同轮读写同一文件交错)。
// tool_result 一律按 tool_use 原序回灌,Turn 语义与串行时一致。
func (a *Agent) executeTools(ctx context.Context, uses []anthropic.ToolUseBlock) []anthropic.ContentBlockParamUnion {
	results := make([]anthropic.ContentBlockParamUnion, len(uses))
	var pending []execution
	for i, u := range uses {
		r, e, ok := a.authorizeTool(ctx, u, i)
		if !ok {
			results[i] = r
			continue
		}
		pending = append(pending, e)
	}
	// 只读批:并行执行,结果按下标写入互不冲突。
	var wg sync.WaitGroup
	for _, e := range pending {
		if !e.ro {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[e.idx] = a.runTool(ctx, e.t, e.u)
		}()
	}
	wg.Wait()
	// 写批:按原序串行。
	for _, e := range pending {
		if e.ro {
			continue
		}
		results[e.idx] = a.runTool(ctx, e.t, e.u)
	}
	return results
}

// authorizeTool 做执行前检查:ctx 取消、未知工具、权限确认。
// 通过返回待执行项;否则返回立即回灌的 error tool_result。
func (a *Agent) authorizeTool(ctx context.Context, u anthropic.ToolUseBlock, idx int) (anthropic.ContentBlockParamUnion, execution, bool) {
	if err := ctx.Err(); err != nil {
		return cancelledToolResult(u, err), execution{}, false
	}
	if a.tools == nil {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("未知工具: %s", u.Name))), execution{}, false
	}
	t, ok := a.tools.Get(u.Name)
	if !ok {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("未知工具: %s", u.Name))), execution{}, false
	}
	// 权限安全闸:危险工具在 ask 模式下需确认;被拒以"用户拒绝"回灌。
	ro := t.IsReadOnly(u.Input)
	approved := a.gate.Approve(ctx, ro, u.Name, u.Input)
	if err := ctx.Err(); err != nil {
		return cancelledToolResult(u, err), execution{}, false
	}
	if !approved {
		return toolResult(u.ID, tool.ErrorResult(fmt.Sprintf("用户拒绝了工具调用 %s", u.Name))), execution{}, false
	}
	return anthropic.ContentBlockParamUnion{}, execution{idx: idx, t: t, u: u, ro: ro}, true
}

// runTool 执行已授权的工具调用;执行异常转成 error tool_result 回灌。
func (a *Agent) runTool(ctx context.Context, t tool.Tool, u anthropic.ToolUseBlock) anthropic.ContentBlockParamUnion {
	res, err := t.Run(ctx, u.Input)
	if err != nil {
		res = tool.ErrorResult(fmt.Sprintf("工具 %s 执行异常: %v", u.Name, err))
	}
	return toolResult(u.ID, res)
}

// trackTodos 维护任务清单提醒:本轮含 TodoWrite 则闲置计数清零,否则计数+1;
// 连续 todoReminderTurns 轮未更新且仍有未完成项时,把提醒追加到本轮最后一个
// tool_result 文本尾部——不新增消息、不破坏 tool_use/tool_result 配对(ADR-0002)。
func (a *Agent) trackTodos(uses []anthropic.ToolUseBlock, results []anthropic.ContentBlockParamUnion) {
	if a.todos == nil {
		return
	}
	if containsTool(uses, "TodoWrite") {
		a.todoTurns = 0
		return
	}
	a.todoTurns++
	if a.todoTurns >= todoReminderTurns && a.todos.HasPending() {
		appendReminder(results, fmt.Sprintf(todoReminderFormat, a.todoTurns))
	}
}

// appendReminder 在最后一个 tool_result 的文本尾部追加提醒(原地修改)。
func appendReminder(results []anthropic.ContentBlockParamUnion, text string) {
	for i := len(results) - 1; i >= 0; i-- {
		tr := results[i].OfToolResult
		if tr == nil || len(tr.Content) == 0 || tr.Content[0].OfText == nil {
			continue
		}
		tr.Content[0].OfText.Text += "\n" + text
		return
	}
}

// containsTool 报告本轮工具调用是否包含指定工具。
func containsTool(uses []anthropic.ToolUseBlock, name string) bool {
	for _, u := range uses {
		if u.Name == name {
			return true
		}
	}
	return false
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
