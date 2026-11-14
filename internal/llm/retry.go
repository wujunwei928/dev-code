// retry.go 提供 LanguageModel 的重试装饰器(参照 learn-claude-code s15 错误恢复)。
//
// RetryClient 对可重试错误(HTTP 429/408/5xx 或特征串匹配的网络/限流错误)按
// 指数退避自动重试;流已开始输出(收到过任何流事件)则不自动重试,避免重复
// 渲染半截文本,交给上层既有失败恢复处理。可选在主模型重试链耗尽后切换
// 备用模型再走一轮完整重试链。重试发生在 Provider 层,对 agent 的模型调用
// 次数上限计一次逻辑调用。
package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
)

const (
	defaultRetryMaxRetries = 3           // 首次之外最多重试 3 次(共 4 次请求)
	defaultRetryBackoff    = time.Second // 指数退避基数:1s/2s/4s
	errSummaryMaxLen       = 80          // 状态提示中错误摘要的最大长度
)

// RetryOptions 定制 RetryClient 行为,零值字段用默认。
// Backoff/Sleep 主要供测试注入(如零等待)。
type RetryOptions struct {
	MaxRetries int                                              // <=0 用默认 3
	Backoff    time.Duration                                    // 退避基数;<=0 用默认 1s
	Sleep      func(ctx context.Context, d time.Duration) error // 默认 context 感知 sleep
}

// RetryClient 是 LanguageModel 装饰器:可重试错误指数退避重试,可选切换备用模型。
type RetryClient struct {
	inner      LanguageModel
	fallback   anthropic.Model
	maxRetries int
	backoff    time.Duration
	sleep      func(context.Context, time.Duration) error
}

// NewRetryClient 构造重试装饰器。inner 不可为 nil;fallbackModel 为空表示
// 不启用备用模型切换。
func NewRetryClient(inner LanguageModel, fallbackModel string, opts RetryOptions) *RetryClient {
	if inner == nil {
		panic("llm: NewRetryClient 的 inner 不可为 nil")
	}
	maxRetries := opts.MaxRetries
	if maxRetries <= 0 {
		maxRetries = defaultRetryMaxRetries
	}
	backoff := opts.Backoff
	if backoff <= 0 {
		backoff = defaultRetryBackoff
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = contextSleep
	}
	return &RetryClient{
		inner:      inner,
		fallback:   anthropic.Model(fallbackModel),
		maxRetries: maxRetries,
		backoff:    backoff,
		sleep:      sleep,
	}
}

// contextSleep 等待 d 或 ctx 取消,ctx 先结束返回其错误。
func contextSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stream 实现 LanguageModel:主模型重试链耗尽且错误可重试、配置了备用模型时,
// 切换备用模型再走一轮完整重试链。流已开始输出(半截文本已渲染)时同样不切
// 换——备用模型只会重放整段输出,在终端拼出主备混合文本。
func (c *RetryClient) Stream(ctx context.Context, call Call, onEvent EventHandler) (anthropic.Message, error) {
	msg, started, err := c.tryChain(ctx, call, onEvent)
	if err == nil || c.fallback == "" {
		return msg, err
	}
	if ctx.Err() != nil || started || !IsRetryableStreamError(err) {
		return msg, err
	}
	emitStatus(onEvent, fmt.Sprintf("主模型重试链耗尽(%s),切换备用模型 %s", summarizeErr(err), c.fallback))
	fb := call
	fb.Model = c.fallback
	fbMsg, _, fbErr := c.tryChain(ctx, fb, onEvent)
	if fbErr != nil {
		return anthropic.Message{}, fmt.Errorf("主模型与备用模型 %s 均失败: %w", c.fallback, fbErr)
	}
	return fbMsg, nil
}

// tryChain 执行一次完整的退避重试链;链内每次失败都检查可重试性与流状态。
// 第二返回值标记最后一次尝试的流是否已开始输出。
func (c *RetryClient) tryChain(ctx context.Context, call Call, onEvent EventHandler) (anthropic.Message, bool, error) {
	var lastErr error
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return anthropic.Message{}, false, err
		}
		if attempt > c.maxRetries {
			return anthropic.Message{}, false, fmt.Errorf("重试 %d 次后仍失败: %w", c.maxRetries, lastErr)
		}
		if attempt > 0 {
			wait := c.backoff << (attempt - 1)
			emitStatus(onEvent, fmt.Sprintf("请求失败(%s),%s 后重试 %d/%d…",
				summarizeErr(lastErr), wait, attempt, c.maxRetries))
			if err := c.sleep(ctx, wait); err != nil {
				return anthropic.Message{}, false, err
			}
		}
		// 包装 onEvent 记录"流是否已开始";已开始则不再自动重试。
		started := false
		handler := func(ev Event) {
			started = true
			if onEvent != nil {
				onEvent(ev)
			}
		}
		msg, err := c.inner.Stream(ctx, call, handler)
		if err == nil {
			return msg, started, nil
		}
		lastErr = err
		if !IsRetryableStreamError(err) || started || ctx.Err() != nil {
			return anthropic.Message{}, started, err
		}
	}
}

// IsRetryableStreamError 判断错误是否值得自动重试:HTTP 429/408/5xx(含 529)
// 或特征串匹配的网络/限流错误;裸 io.EOF 按错误链识别——服务器在响应头与
// 首个流事件之前关闭连接的典型形态,其错误串"EOF"不含"unexpected eof"。
// ctx 取消、turn 级超时与上下文超限(已有压缩补救通道)显式排除。
// 流已开始后的断流由调用方的 started 检查拦截,不会因可重试而重放。
func IsRetryableStreamError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) {
		return true
	}
	if IsContextLengthExceeded(err) {
		return false
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == 429 || apiErr.StatusCode == 408 || apiErr.StatusCode >= 500
	}
	msg := strings.ToLower(err.Error())
	for _, h := range retryableHints {
		if strings.Contains(msg, h) {
			return true
		}
	}
	return false
}

// retryableHints 是非 SDK 错误(网关/代理层文本)的可重试特征串。
var retryableHints = []string{
	"too many requests", "rate limit", "overloaded", "timeout", "timed out",
	"connection reset", "connection refused", "connection aborted",
	"unexpected eof", "bad gateway", "service unavailable", "internal server error",
}

// emitStatus 推送运行时状态提示(不写入历史)。
func emitStatus(onEvent EventHandler, text string) {
	if onEvent != nil {
		onEvent(Event{Type: EventStatus, TextDelta: text})
	}
}

// summarizeErr 截断过长的错误信息用于状态提示。
func summarizeErr(err error) string {
	msg := err.Error()
	if len(msg) > errSummaryMaxLen {
		msg = msg[:errSummaryMaxLen] + "…"
	}
	return msg
}
