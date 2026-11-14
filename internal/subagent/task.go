// Package subagent 实现一次性子代理委派(参照 learn-claude-code s06)。
//
// Task 工具把自包含子任务交给一个从全新 messages 起步的子 Agent:同进程、
// 同工作目录、同一权限安全闸;中间过程不进入父会话,只把最终文本(超长截断)
// 作为 Tool Result 返回。子代理没有 Task 工具,委派只有一层。
package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/permission"
	"github.com/wujunwei928/dev-code/internal/prompt"
	"github.com/wujunwei928/dev-code/internal/session"
	"github.com/wujunwei928/dev-code/internal/todo"
	"github.com/wujunwei928/dev-code/internal/tool"
)

// DefaultMaxTurns 是单个子代理的模型调用安全上限(learn-claude-code s06 取 30)。
const DefaultMaxTurns = 30

const (
	maxResultBytes = 16_000 // 最终文本字节上限,超长按 UTF-8 边界截断
	noticeRunes    = 48     // 启动提示中展示的 prompt 字符数
)

// finalAnswerRule 追加在类型守则之后,明确子代理输出的去向。
const finalAnswerRule = "本次对话从零开始,交给你的任务是唯一目标。你的最终回复文本会被原样返回给派发方,直接输出简洁、自包含的最终答案。"

// TypeConfig 描述一种子代理类型:可用工具集与追加在 System Prompt 末尾的守则。
type TypeConfig struct {
	Description string   // 注入 Task 工具描述,引导模型选择
	ToolNames   []string // 可用工具名白名单;nil 表示基础工具全部可用
	Prompt      string   // 类型守则(追加在 System Prompt 末尾)
}

// Types 是内置子代理类型注册表。
var Types = map[string]TypeConfig{
	"explore": {
		Description: "只读侦察(Read/Grep/Glob),不改动文件",
		ToolNames:   []string{"Read", "Grep", "Glob"},
		Prompt: "你是只读侦察子代理。用 Read/Grep/Glob 搜索与阅读代码,绝不创建、修改或删除任何文件,不执行命令。" +
			"基于真实读到的内容回答,给出事实与关键位置(文件:行号);不确定就说明不确定,不臆测。",
	},
	"general": {
		Description: "通用(全部基础工具),默认",
		Prompt: "你是通用子代理。独立完成交给你的子任务:先读取相关文件,再做最小且可验证的改动并验证;多步计划用 TodoWrite 维护。" +
			"遵循与主 agent 相同的编辑与执行守则。",
	},
}

// Config 用于构造 Task 工具。
type Config struct {
	Model  llm.LanguageModel // 子代理与父会话共享同一 Provider(含重试与备用模型)
	Gate   *permission.Gate  // 父权限闸:派生时快照当前模式;可为 nil(等同 trust)
	Askee  permission.Askee  // ask 模式确认入口,通常与父闸共享;子代理确认提示带来源前缀
	Workdir string           // 工作目录(装配子代理 System Prompt 与工具)
	Tools  []tool.Tool       // 父注册表中的无状态基础工具(不含 Task 与 TodoWrite)
	Out    io.Writer         // 启动提示输出;nil 静默
}

// TaskTool 把自包含子任务委派给一次性子代理。
type TaskTool struct {
	model   llm.LanguageModel
	gate    *permission.Gate
	askee   permission.Askee
	workdir string
	tools   []tool.Tool
	out     io.Writer
}

// NewTaskTool 构造 Task 工具。
func NewTaskTool(cfg Config) *TaskTool {
	if cfg.Out == nil {
		cfg.Out = io.Discard
	}
	return &TaskTool{
		model: cfg.Model, gate: cfg.Gate, askee: cfg.Askee,
		workdir: cfg.Workdir, tools: cfg.Tools, out: cfg.Out,
	}
}

// taskInput 是 Task 工具的输入参数。
type taskInput struct {
	Prompt    string `json:"prompt" jsonschema:"description=交给子代理的子任务描述,必须自包含(子代理看不到当前对话历史),required,minLength=1"`
	AgentType string `json:"agent_type" jsonschema:"description=子代理类型:explore(只读侦察)或 general(通用,默认)"`
}

func (*TaskTool) Name() string { return "Task" }

func (*TaskTool) Description() string {
	return "委派一个一次性子代理执行自包含的子任务。子代理从全新对话开始,看不到当前会话历史,只返回最终结果文本;" +
		"适合大范围搜索、梳理调用链等中间结果多的侦察工作,用它避免占用当前上下文。" +
		"类型:explore=只读侦察(Read/Grep/Glob,不改动文件);general=通用(可用全部基础工具,默认)。" +
		"prompt 必须自包含:写清目标、范围与期望产出。"
}

func (*TaskTool) InputSchema() json.RawMessage { return tool.SchemaFrom(taskInput{}) }

// IsReadOnly 恒为 false:general 类型含写工具,Task 调用按非只读走权限确认与串行执行。
func (*TaskTool) IsReadOnly(json.RawMessage) bool { return false }

// Run 派生子代理执行子任务。子代理内部的一切失败(含中断与调用上限)转为
// error Tool Result 回灌父会话,由父 agent 决定重派或换路,不触发父轮回滚。
func (t *TaskTool) Run(ctx context.Context, params json.RawMessage) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	var in taskInput
	if err := json.Unmarshal(params, &in); err != nil {
		return tool.ErrorResult(fmt.Sprintf("Task 参数解析失败: %v", err)), nil
	}
	in.Prompt = strings.TrimSpace(in.Prompt)
	if in.Prompt == "" {
		return tool.ErrorResult("Task 参数校验失败: prompt 不能为空"), nil
	}
	if in.AgentType == "" {
		in.AgentType = "general"
	}
	tc, ok := Types[in.AgentType]
	if !ok {
		return tool.ErrorResult(fmt.Sprintf("未知子代理类型 %q,可用: explore | general", in.AgentType)), nil
	}
	fmt.Fprintf(t.out, "▶ 子代理 %s：%s\n", in.AgentType, summarize(in.Prompt))

	// 子代理闸:快照父闸当前模式(REPL 单线程,回合中 /mode 不会变更);
	// ask 模式下确认提示带来源前缀,用户能看到是哪个子代理要执行什么。
	gate := permission.NewGate(t.gate.Mode(), prefixedAskee{inner: t.askee, prefix: "[task:" + in.AgentType + "] "})
	sub := agent.New(agent.Config{
		Model:    t.model,
		Tools:    tool.NewRegistry(t.subTools(tc)...),
		System:   prompt.Subagent(t.workdir, tc.Prompt+"\n\n"+finalAnswerRule),
		Gate:     gate,
		MaxTurns: DefaultMaxTurns,
	})
	sess := session.New()
	if err := sub.Run(ctx, sess, in.Prompt, nil); err != nil {
		if errors.Is(err, context.Canceled) {
			return tool.ErrorResult("子代理被中断，任务未完成"), nil
		}
		return tool.ErrorResult(fmt.Sprintf("子代理失败：%v", err)), nil
	}
	text := finalText(sess)
	if text == "" {
		return tool.ErrorResult("子代理结束但未输出任何文本"), nil
	}
	return tool.TextResult(truncate(text)), nil
}

// subTools 按类型装配子代理工具:白名单过滤,或全部基础工具加独立任务清单
// (子代理的 TodoWrite 写自己的清单,不污染父会话)。
func (t *TaskTool) subTools(tc TypeConfig) []tool.Tool {
	if tc.ToolNames == nil {
		tools := append([]tool.Tool(nil), t.tools...)
		return append(tools, tool.NewTodoWrite(todo.New()))
	}
	allowed := make(map[string]bool, len(tc.ToolNames))
	for _, name := range tc.ToolNames {
		allowed[name] = true
	}
	var out []tool.Tool
	for _, tl := range t.tools {
		if allowed[tl.Name()] {
			out = append(out, tl)
		}
	}
	return out
}

// prefixedAskee 在 ask 模式确认时给工具名加来源前缀;inner 为 nil 时拒绝(安全默认)。
type prefixedAskee struct {
	inner  permission.Askee
	prefix string
}

func (p prefixedAskee) Confirm(ctx context.Context, name string, params json.RawMessage) bool {
	if p.inner == nil {
		return false
	}
	return p.inner.Confirm(ctx, p.prefix+name, params)
}

// finalText 取子会话最后一条 assistant 消息的文本(无 Tool Use 而结束的回合)。
func finalText(sess *session.Session) string {
	msgs := sess.Messages()
	if len(msgs) == 0 {
		return ""
	}
	last := msgs[len(msgs)-1]
	if last.Role != "assistant" {
		return ""
	}
	var sb strings.Builder
	for _, b := range last.Content {
		if b.OfText != nil {
			sb.WriteString(b.OfText.Text)
		}
	}
	return strings.TrimSpace(sb.String())
}

// summarize 截取启动提示中展示的 prompt 前缀(按字符,不切断多字节文本)。
func summarize(prompt string) string {
	runes := []rune(prompt)
	if len(runes) <= noticeRunes {
		return prompt
	}
	return string(runes[:noticeRunes]) + "…"
}

// truncate 把最终文本裁到 maxResultBytes(按 UTF-8 边界),附回查指引。
func truncate(text string) string {
	if len(text) <= maxResultBytes {
		return text
	}
	cut := maxResultBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "\n…（子代理返回过长已截断；可要求其把完整内容写入文件后用 Read 查看）"
}
