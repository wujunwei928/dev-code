package llm

import (
	"errors"
	"strings"
)

// ErrContextLengthExceeded 表示请求超出模型上下文长度上限。
// AnthropicClient 不主动包装,由上层用 IsContextLengthExceeded 识别。
var ErrContextLengthExceeded = errors.New("请求超出模型上下文长度上限")

// IsContextLengthExceeded 判断错误是否为 token 超限。
// 依据:显式 ErrContextLengthExceeded(含 wrap),或错误信息含上下文超限特征串。
func IsContextLengthExceeded(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrContextLengthExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "context length") ||
		strings.Contains(msg, "prompt_too_long") ||
		strings.Contains(msg, "prompt is too long") ||
		strings.Contains(msg, "context_length_exceeded") ||
		strings.Contains(msg, "too many input tokens") ||
		strings.Contains(msg, "maximum context length")
}
