package llm_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/wujunwei928/dev-code/internal/llm"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
)

// apiErr 构造指定状态码的 SDK 风格错误。
// Request/Response 必填:apierror.Error 的 Error() 会解引用这两个字段。
func apiErr(status int) error {
	return &anthropic.Error{
		StatusCode: status,
		Request:    httptest.NewRequest(http.MethodPost, "https://api.example.com/v1/messages", nil),
		Response:   &http.Response{StatusCode: status},
	}
}

// noSleep 测试用零等待 sleep。
func noSleep(context.Context, time.Duration) error { return nil }

// 行为:429 与限流类错误按退避自动重试,成功后文本增量不重复。
func TestRetryClient_BackoffRetrySucceeds(t *testing.T) {
	inner := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(apiErr(429)),
		llmtest.ErrorResponse(errors.New("rate limit exceeded")),
		llmtest.TextResponse("成功"),
	)
	var events []llm.Event
	c := llm.NewRetryClient(inner, "", llm.RetryOptions{Sleep: noSleep})

	msg, err := c.Stream(context.Background(), llm.Call{}, func(ev llm.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("第三次应成功: %v", err)
	}
	if got := msg.Content[0].AsText().Text; got != "成功" {
		t.Errorf("应返回成功消息,实际 %q", got)
	}
	if inner.Calls() != 3 {
		t.Errorf("应共请求 3 次,实际 %d", inner.Calls())
	}
	var status, deltas int
	for _, ev := range events {
		switch ev.Type {
		case llm.EventStatus:
			status++
		case llm.EventTextDelta:
			deltas++
		}
	}
	if status != 2 || deltas != 1 {
		t.Errorf("应有 2 条重试状态提示与 1 条文本增量,实际 status=%d deltas=%d", status, deltas)
	}
	if !strings.Contains(events[0].TextDelta, "重试 1/3") {
		t.Errorf("第一条状态提示应含 '重试 1/3',实际 %q", events[0].TextDelta)
	}
}

// 行为:连续失败耗尽重试(4 次请求)后返回带原因的错误。
func TestRetryClient_ExhaustedWithoutFallback(t *testing.T) {
	inner := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(apiErr(529)),
		llmtest.ErrorResponse(apiErr(529)),
		llmtest.ErrorResponse(apiErr(529)),
		llmtest.ErrorResponse(apiErr(529)),
	)
	c := llm.NewRetryClient(inner, "", llm.RetryOptions{Sleep: noSleep})

	_, err := c.Stream(context.Background(), llm.Call{}, nil)
	if err == nil || !strings.Contains(err.Error(), "重试 3 次后仍失败") {
		t.Fatalf("应报重试耗尽,实际 %v", err)
	}
	if inner.Calls() != 4 {
		t.Errorf("应共请求 4 次(1+3 重试),实际 %d", inner.Calls())
	}
}

// 行为:主模型重试链耗尽后切换备用模型,以备用模型重试成功。
func TestRetryClient_FallbackSwitch(t *testing.T) {
	inner := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(apiErr(529)),
		llmtest.ErrorResponse(apiErr(529)),
		llmtest.ErrorResponse(apiErr(529)),
		llmtest.ErrorResponse(apiErr(529)),
		llmtest.TextResponse("备用成功"),
	)
	var events []llm.Event
	c := llm.NewRetryClient(inner, "fb-model", llm.RetryOptions{Sleep: noSleep})

	msg, err := c.Stream(context.Background(), llm.Call{}, func(ev llm.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("备用模型应成功: %v", err)
	}
	if got := msg.Content[0].AsText().Text; got != "备用成功" {
		t.Errorf("应返回备用模型消息,实际 %q", got)
	}
	if inner.Calls() != 5 {
		t.Errorf("应共请求 5 次(主 4+备 1),实际 %d", inner.Calls())
	}
	recv := inner.Received()
	if recv[0].Model != "" || recv[4].Model != "fb-model" {
		t.Errorf("备用链应以 fb-model 请求,实际 [0]=%q [4]=%q", recv[0].Model, recv[4].Model)
	}
	var switched bool
	for _, ev := range events {
		if ev.Type == llm.EventStatus && strings.Contains(ev.TextDelta, "切换备用模型 fb-model") {
			switched = true
		}
	}
	if !switched {
		t.Error("应有切换备用模型的状态提示")
	}
}

// 行为:主/备模型都耗尽时报双方失败。
func TestRetryClient_FallbackAlsoExhausted(t *testing.T) {
	responses := make([]llmtest.Response, 8) // 主 4 次 + 备 4 次
	for i := range responses {
		responses[i] = llmtest.ErrorResponse(apiErr(429))
	}
	inner := llmtest.NewScriptedModel(responses...)
	c := llm.NewRetryClient(inner, "fb-model", llm.RetryOptions{Sleep: noSleep})

	_, err := c.Stream(context.Background(), llm.Call{}, nil)
	if err == nil || !strings.Contains(err.Error(), "均失败") {
		t.Fatalf("应报主/备均失败,实际 %v", err)
	}
	if inner.Calls() != 8 {
		t.Errorf("应共请求 8 次,实际 %d", inner.Calls())
	}
}

// 行为:流已开始输出(收到过事件)后失败不自动重试,避免重复渲染。
func TestRetryClient_MidStreamFailureNoRetry(t *testing.T) {
	inner := llmtest.NewScriptedModel(
		llmtest.MidStreamErrorResponse(errors.New("connection reset by peer"), "半截"),
		llmtest.TextResponse("不应出现"),
	)
	var events []llm.Event
	c := llm.NewRetryClient(inner, "", llm.RetryOptions{Sleep: noSleep})

	_, err := c.Stream(context.Background(), llm.Call{}, func(ev llm.Event) { events = append(events, ev) })
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("应返回断流错误,实际 %v", err)
	}
	if inner.Calls() != 1 {
		t.Errorf("断流不应重试,应只请求 1 次,实际 %d", inner.Calls())
	}
	var status int
	for _, ev := range events {
		if ev.Type == llm.EventStatus {
			status++
		}
	}
	if status != 0 {
		t.Errorf("断流不应有重试状态提示,实际 %d 条", status)
	}
}

// 行为:流已开始输出后失败,配置了备用模型也不切换重放——半截文本已渲染,
// 备用模型只会拼出主备混合文本(与链内不自动重试同一守则)。
func TestRetryClient_MidStreamFailureSkipsFallback(t *testing.T) {
	inner := llmtest.NewScriptedModel(
		llmtest.MidStreamErrorResponse(errors.New("connection reset by peer"), "半截"),
		llmtest.TextResponse("不应出现"),
	)
	var events []llm.Event
	c := llm.NewRetryClient(inner, "fb-model", llm.RetryOptions{Sleep: noSleep})

	_, err := c.Stream(context.Background(), llm.Call{}, func(ev llm.Event) { events = append(events, ev) })
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Fatalf("应返回断流错误,实际 %v", err)
	}
	if inner.Calls() != 1 {
		t.Errorf("断流不应进备用模型,应只请求 1 次,实际 %d", inner.Calls())
	}
	for _, ev := range events {
		if ev.Type == llm.EventStatus && strings.Contains(ev.TextDelta, "切换备用模型") {
			t.Error("断流不应有切换备用模型的状态提示")
		}
	}
}

// 行为:重试策略唯一归 RetryClient——SDK 内建重试已关闭,持续 429 下一次
// Stream 共 4 次 HTTP 请求(1+3 重试),不因双层重试翻倍。
func TestRetryClient_SingleLayerHTTPRequests(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	client := llm.NewAnthropicClient("k", srv.URL, "m", 16)
	c := llm.NewRetryClient(client, "", llm.RetryOptions{MaxRetries: 3, Sleep: noSleep})

	if _, err := c.Stream(context.Background(), llm.Call{}, nil); err == nil {
		t.Fatal("持续 429 应失败")
	}
	if hits != 4 {
		t.Errorf("应共 4 次 HTTP 请求(SDK 内建重试已关闭),实际 %d", hits)
	}
}

// 行为:任何流式事件(不限 text_delta)都标记流已开始——message_start 后
// 断流(工具调用阶段常见)不自动重试,只发出 1 次请求。
func TestAnthropicClient_StreamEventStopsRetry(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		// 声明的长度大于实际写入:客户端读到 EOF 时得到 unexpected EOF。
		w.Header().Set("Content-Length", "4096")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"type\":\"message\",\"role\":\"assistant\",\"content\":[],\"model\":\"m\",\"stop_reason\":null,\"stop_sequence\":null,\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
	}))
	defer srv.Close()
	client := llm.NewAnthropicClient("k", srv.URL, "m", 16)
	c := llm.NewRetryClient(client, "", llm.RetryOptions{MaxRetries: 3, Sleep: noSleep})

	var streamEvents int
	_, err := c.Stream(context.Background(), llm.Call{}, func(ev llm.Event) {
		if ev.Type == llm.EventStreamEvent {
			streamEvents++
		}
	})
	if err == nil {
		t.Fatal("截断的流应报错")
	}
	if hits != 1 {
		t.Errorf("流已开始(message_start 已收到)不应重试,应 1 次 HTTP,实际 %d", hits)
	}
	if streamEvents == 0 {
		t.Error("message_start 应产生 EventStreamEvent 通知")
	}
}

// 行为:建立阶段的裸 io.EOF(服务器在响应头之前关闭连接)按错误链识别,
// 退避后重试成功。
func TestRetryClient_EstablishEOFRetries(t *testing.T) {
	inner := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(io.EOF),
		llmtest.TextResponse("成功"),
	)
	c := llm.NewRetryClient(inner, "", llm.RetryOptions{Sleep: noSleep})

	msg, err := c.Stream(context.Background(), llm.Call{}, nil)
	if err != nil {
		t.Fatalf("EOF 后重试应成功: %v", err)
	}
	if got := msg.Content[0].AsText().Text; got != "成功" {
		t.Errorf("应返回成功消息,实际 %q", got)
	}
	if inner.Calls() != 2 {
		t.Errorf("EOF 应重试一次,共 2 次请求,实际 %d", inner.Calls())
	}
}

// 行为:不可重试错误(如 401)与 ctx 取消不重试。
func TestRetryClient_NonRetryableAndCancel(t *testing.T) {
	// 401:立即失败
	inner := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(apiErr(401)),
		llmtest.TextResponse("x"),
	)
	c := llm.NewRetryClient(inner, "", llm.RetryOptions{Sleep: noSleep})
	if _, err := c.Stream(context.Background(), llm.Call{}, nil); err == nil {
		t.Fatal("401 应失败")
	}
	if inner.Calls() != 1 {
		t.Errorf("401 不应重试,实际请求 %d 次", inner.Calls())
	}

	// ctx 已取消:不发起请求
	inner2 := llmtest.NewScriptedModel(llmtest.ErrorResponse(apiErr(429)))
	c2 := llm.NewRetryClient(inner2, "", llm.RetryOptions{Sleep: noSleep})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c2.Stream(ctx, llm.Call{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("应返回 ctx 取消,实际 %v", err)
	}
	if inner2.Calls() != 0 {
		t.Errorf("ctx 取消不应发起请求,实际 %d 次", inner2.Calls())
	}

	// 退避等待中被取消:返回取消错误,不再重试
	inner3 := llmtest.NewScriptedModel(
		llmtest.ErrorResponse(apiErr(429)),
		llmtest.TextResponse("x"),
	)
	c3 := llm.NewRetryClient(inner3, "", llm.RetryOptions{
		Sleep: func(context.Context, time.Duration) error { return context.Canceled },
	})
	if _, err := c3.Stream(context.Background(), llm.Call{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("等待中取消应返回取消错误,实际 %v", err)
	}
	if inner3.Calls() != 1 {
		t.Errorf("等待中取消后不应再请求,实际 %d 次", inner3.Calls())
	}
}

// 行为:可重试错误分类——状态码、特征串、包装错误、显式排除项。
func TestIsRetryableStreamError(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{apiErr(429), true},
		{apiErr(408), true},
		{apiErr(500), true},
		{apiErr(502), true},
		{apiErr(529), true},
		{apiErr(400), false},
		{apiErr(401), false},
		{apiErr(404), false},
		{fmt.Errorf("wrapped: %w", apiErr(429)), true},
		{io.EOF, true},                                 // 建立阶段裸 EOF(错误链识别)
		{fmt.Errorf("wrapped: %w", io.EOF), true},      //
		{errors.New("Overloaded Error"), true},         // 特征串大小写不敏感
		{errors.New("connection reset by peer"), true}, //
		{errors.New("unexpected EOF"), true},           //
		{errors.New("invalid api key"), false},         //
		{context.Canceled, false},                      // 中断不是故障
		{context.DeadlineExceeded, false},              // turn 级超时不重试
		{errors.New("prompt is too long"), false},      // 上下文超限走压缩补救
	}
	for _, tc := range cases {
		if got := llm.IsRetryableStreamError(tc.err); got != tc.want {
			t.Errorf("llm.IsRetryableStreamError(%v) 期望 %v,实际 %v", tc.err, tc.want, got)
		}
	}
}
