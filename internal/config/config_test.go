package config

import "testing"

// 行为:无任何环境变量时,回落到内置默认值(GLM 端点 + glm-4.6)。
func TestFromEnv_DefaultsWhenEmpty(t *testing.T) {
	for _, k := range []string{
		"DEV_CODE_API_KEY", "ANTHROPIC_API_KEY",
		"DEV_CODE_BASE_URL", "ANTHROPIC_BASE_URL",
		"DEV_CODE_MODEL", "ANTHROPIC_MODEL",
	} {
		t.Setenv(k, "")
	}

	cfg := FromEnv()
	if cfg.BaseURL != DefaultBaseURL {
		t.Errorf("BaseURL 期望默认 %q,实际 %q", DefaultBaseURL, cfg.BaseURL)
	}
	if cfg.Model != DefaultModel {
		t.Errorf("Model 期望默认 %q,实际 %q", DefaultModel, cfg.Model)
	}
	if cfg.MaxTokens != DefaultMaxTokens {
		t.Errorf("MaxTokens 期望 %d,实际 %d", DefaultMaxTokens, cfg.MaxTokens)
	}
}

// 行为:DEV_CODE_* 优先于默认值与 ANTHROPIC_* 兜底。
func TestFromEnv_DevCodePrefixOverrides(t *testing.T) {
	t.Setenv("DEV_CODE_API_KEY", "sk-dev")
	t.Setenv("DEV_CODE_BASE_URL", "https://example.com/api")
	t.Setenv("DEV_CODE_MODEL", "custom-model")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant") // 应被 DEV_CODE 覆盖

	cfg := FromEnv()
	if cfg.APIKey != "sk-dev" {
		t.Errorf("APIKey 期望 sk-dev,实际 %q", cfg.APIKey)
	}
	if cfg.BaseURL != "https://example.com/api" {
		t.Errorf("BaseURL 期望覆盖,实际 %q", cfg.BaseURL)
	}
	if cfg.Model != "custom-model" {
		t.Errorf("Model 期望覆盖,实际 %q", cfg.Model)
	}
}

// 行为:DEV_CODE_* 缺失时,兜底 ANTHROPIC_*。
func TestFromEnv_AnthropicFallback(t *testing.T) {
	for _, k := range []string{"DEV_CODE_API_KEY", "DEV_CODE_BASE_URL", "DEV_CODE_MODEL"} {
		t.Setenv(k, "")
	}
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant")
	t.Setenv("ANTHROPIC_BASE_URL", "https://api.anthropic.com")
	t.Setenv("ANTHROPIC_MODEL", "claude-sonnet-4-6")

	cfg := FromEnv()
	if cfg.APIKey != "sk-ant" {
		t.Errorf("APIKey 应兜底 ANTHROPIC_API_KEY,实际 %q", cfg.APIKey)
	}
	if cfg.BaseURL != "https://api.anthropic.com" {
		t.Errorf("BaseURL 应兜底,实际 %q", cfg.BaseURL)
	}
	if cfg.Model != "claude-sonnet-4-6" {
		t.Errorf("Model 应兜底,实际 %q", cfg.Model)
	}
}

// 行为:PermissionMode 默认 trust,可由 DEV_CODE_PERMISSION 覆盖。
func TestFromEnv_PermissionMode(t *testing.T) {
	t.Setenv("DEV_CODE_PERMISSION", "")
	if cfg := FromEnv(); cfg.PermissionMode != DefaultPermissionMode {
		t.Errorf("默认应 %q,实际 %q", DefaultPermissionMode, cfg.PermissionMode)
	}
	t.Setenv("DEV_CODE_PERMISSION", "ask")
	if cfg := FromEnv(); cfg.PermissionMode != "ask" {
		t.Errorf("应被覆盖为 ask,实际 %q", cfg.PermissionMode)
	}
}

// 行为:MaxTokens 默认 8192,可由 DEV_CODE_MAX_TOKENS 覆盖(非法值回退默认)。
func TestFromEnv_MaxTokens(t *testing.T) {
	t.Setenv("DEV_CODE_MAX_TOKENS", "")
	if cfg := FromEnv(); cfg.MaxTokens != DefaultMaxTokens {
		t.Errorf("默认应 %d,实际 %d", DefaultMaxTokens, cfg.MaxTokens)
	}
	t.Setenv("DEV_CODE_MAX_TOKENS", "16384")
	if cfg := FromEnv(); cfg.MaxTokens != 16384 {
		t.Errorf("应被覆盖为 16384,实际 %d", cfg.MaxTokens)
	}
	t.Setenv("DEV_CODE_MAX_TOKENS", "not-a-number")
	if cfg := FromEnv(); cfg.MaxTokens != DefaultMaxTokens {
		t.Errorf("非法值应回退默认 %d,实际 %d", DefaultMaxTokens, cfg.MaxTokens)
	}
}

func TestFromEnv_ContextMaxBytes(t *testing.T) {
	for _, value := range []string{"", "bad", "0", "-1"} {
		t.Setenv("DEV_CODE_CONTEXT_MAX_BYTES", value)
		if got := FromEnv().ContextMaxBytes; got != 100_000 {
			t.Fatalf("%q 应使用默认预算，实际 %d", value, got)
		}
	}
	t.Setenv("DEV_CODE_CONTEXT_MAX_BYTES", "50000")
	if got := FromEnv().ContextMaxBytes; got != 50000 {
		t.Fatalf("预算配置未生效：%d", got)
	}
}
