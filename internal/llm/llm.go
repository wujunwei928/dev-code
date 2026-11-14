// Package llm 封装 LLM 后端(Provider)层。
//
// 唯一具体实现 AnthropicClient 基于 anthropic-sdk-go,通过 base_url 接入各家
// Claude 兼容端点(GLM/Kimi/Claude 等)。LanguageModel 抽象保留,以便测试注入
// 脚本化 fake(见 internal/llm/llmtest)以及未来多 Provider 扩展。
package llm

import (
	"context"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// LanguageModel 是 LLM 后端(Provider)抽象。
type LanguageModel interface {
	// Stream 发起一次流式调用。
	//   - onEvent 在每个流式事件触发,用于传递文本增量(REPL 据此逐字渲染);可为 nil。
	//   - 返回累积的完整 assistant 消息(含全部 content blocks,供 agent loop
	//     判断 tool_use 与写回历史)。
	//   - 调用失败(鉴权、网络、超时等)时返回非空 error。
	Stream(ctx context.Context, call Call, onEvent EventHandler) (anthropic.Message, error)
}

// EventHandler 处理模型流式事件。
type EventHandler func(Event)

// Event 承载模型文本增量或 Agent 运行时状态提示。
type Event struct {
	Type      EventType
	TextDelta string // 文本增量或运行时提示；状态提示不写入 Session
}

// EventType 标识流式事件种类。
type EventType string

const (
	// EventTextDelta 文本增量事件。
	EventTextDelta EventType = "text_delta"
	// EventStatus 是运行时状态提示，不是模型生成的文本。
	EventStatus EventType = "status"
	// EventStreamEvent 通知收到任意流式事件(不限 text_delta,如 message_start、
	// tool_use 块开始)。供重试装饰器以"收到过任何事件"判定流已开始——
	// 已开始输出的流中断后不自动重试;文本渲染不受影响。
	EventStreamEvent EventType = "stream_event"
)

// Call 是一次模型调用请求(Anthropic Messages 格式)。
type Call struct {
	Model      anthropic.Model // 留空则用 client 默认模型
	MaxTokens  int64           // 留空(<=0)则用 client 默认值
	System     []anthropic.TextBlockParam
	Messages   []anthropic.MessageParam
	Tools      []anthropic.ToolUnionParam     // 工具定义;留空则不启用工具
	ToolChoice anthropic.ToolChoiceUnionParam // 留空则由模型自主决定是否调用工具
}

// AnthropicClient 是基于 anthropic-sdk-go 的 Claude 兼容 Provider 实现。
type AnthropicClient struct {
	client    anthropic.Client
	model     anthropic.Model
	maxTokens int64
	baseURL   string
}

// NewAnthropicClient 构造一个指向指定 Claude 兼容端点的 client。
// baseURL 为空时使用 SDK 默认(Anthropic 官方)端点。
// SDK 内建重试显式关闭(默认 2):重试策略唯一归 RetryClient 持有,
// 否则两层重试叠乘,一次逻辑调用的 HTTP 请求数翻三倍。
func NewAnthropicClient(apiKey, baseURL, model string, maxTokens int64) *AnthropicClient {
	opts := []option.RequestOption{option.WithAPIKey(apiKey), option.WithMaxRetries(0)}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return &AnthropicClient{
		client:    anthropic.NewClient(opts...),
		model:     model,
		maxTokens: maxTokens,
		baseURL:   baseURL,
	}
}

// Model 返回当前生效的模型名。
func (c *AnthropicClient) Model() anthropic.Model { return c.model }

// BaseURL 返回当前生效的 Provider 端点。
func (c *AnthropicClient) BaseURL() string { return c.baseURL }

// Stream 实现 LanguageModel:发起流式调用,边累积完整 Message 边把文本增量推给 onEvent。
// 流式期间若 ctx 被取消,stream 会终止并返回 ctx 错误(支持中断 Turn)。
func (c *AnthropicClient) Stream(ctx context.Context, call Call, onEvent EventHandler) (anthropic.Message, error) {
	model := c.model
	if call.Model != "" {
		model = call.Model
	}
	maxTokens := c.maxTokens
	if call.MaxTokens > 0 {
		maxTokens = call.MaxTokens
	}

	params := anthropic.MessageNewParams{
		Model:      model,
		MaxTokens:  maxTokens,
		System:     call.System,
		Messages:   call.Messages,
		Tools:      call.Tools,
		ToolChoice: call.ToolChoice,
	}

	stream := c.client.Messages.NewStreaming(ctx, params)
	defer stream.Close()

	var msg anthropic.Message
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return anthropic.Message{}, err
		}
		if onEvent == nil {
			continue
		}
		// 每个流事件恰好通知一次:text_delta 走文本增量,其余(含 message_start、
		// tool_use 块开始)走 EventStreamEvent——否则工具调用阶段断流时装饰器
		// 误判"流未开始"而自动重试。
		if ev.Type == "content_block_delta" {
			if d := ev.AsContentBlockDelta().Delta; d.Type == "text_delta" {
				onEvent(Event{Type: EventTextDelta, TextDelta: d.Text})
				continue
			}
		}
		onEvent(Event{Type: EventStreamEvent})
	}
	if err := stream.Err(); err != nil {
		return anthropic.Message{}, err
	}
	return msg, nil
}
