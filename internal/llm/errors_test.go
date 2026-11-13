package llm

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsContextLengthExceeded(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"sentinel", ErrContextLengthExceeded, true},
		{"wrapped sentinel", fmt.Errorf("调用失败: %w", ErrContextLengthExceeded), true},
		{"message context length", errors.New("Request too large: context length exceeded"), true},
		{"message context_length_exceeded", errors.New("error: context_length_exceeded"), true},
		{"prompt_too_long", errors.New("prompt_too_long"), true},
		{"prompt is too long", errors.New("prompt is too long: reduce input"), true},
		{"message too many input tokens", errors.New("too many input tokens"), true},
		{"unrelated auth", errors.New("invalid api key"), false},
		{"unrelated network", errors.New("connection refused"), false},
	}
	for _, c := range cases {
		if got := IsContextLengthExceeded(c.err); got != c.want {
			t.Errorf("%s: 期望 %v,实际 %v(err=%v)", c.name, c.want, got, c.err)
		}
	}
}
