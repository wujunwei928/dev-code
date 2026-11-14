package config

import "testing"

// 行为:DEV_CODE_FALLBACK_MODEL 读取;未设置时为空(禁用备用模型)。
func TestFromEnv_FallbackModel(t *testing.T) {
	t.Setenv("DEV_CODE_FALLBACK_MODEL", "glm-4.5-air")
	if got := FromEnv().FallbackModel; got != "glm-4.5-air" {
		t.Errorf("应读取 DEV_CODE_FALLBACK_MODEL,实际 %q", got)
	}

	t.Setenv("DEV_CODE_FALLBACK_MODEL", "")
	if got := FromEnv().FallbackModel; got != "" {
		t.Errorf("未设置时应为空(禁用),实际 %q", got)
	}
}
