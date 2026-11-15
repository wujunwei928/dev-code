package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clearEnv 清空全部配置相关环境变量,避免宿主环境泄漏进断言(t.Setenv 以空串视为未设置)。
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"DEV_CODE_API_KEY", "ANTHROPIC_API_KEY",
		"DEV_CODE_BASE_URL", "ANTHROPIC_BASE_URL",
		"DEV_CODE_MODEL", "ANTHROPIC_MODEL",
		"DEV_CODE_MAX_TOKENS", "DEV_CODE_FALLBACK_MODEL",
		"DEV_CODE_WORKDIR", "DEV_CODE_PERMISSION", "DEV_CODE_CONTEXT_MAX_BYTES",
	} {
		t.Setenv(k, "")
	}
}

// writeTemp 把内容写入临时目录下的指定文件并返回路径;Load 的文件路径经此注入。
func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写临时配置文件失败: %v", err)
	}
	return path
}

// 行为:全局配置文件不存在时静默跳过,生效配置即环境变量层(既有 FromEnv 语义),零回归。
func TestLoad_MissingFileSilentlySkipped(t *testing.T) {
	clearEnv(t)
	t.Setenv("DEV_CODE_MODEL", "env-model")

	eff, err := Load(filepath.Join(t.TempDir(), "config.toml"))
	if err != nil {
		t.Fatalf("文件缺失应静默跳过,却返回错误: %v", err)
	}
	if eff.Config.Model != "env-model" {
		t.Errorf("Model 期望 env-model,实际 %q", eff.Config.Model)
	}
	if eff.Config.BaseURL != DefaultBaseURL {
		t.Errorf("BaseURL 期望默认 %q,实际 %q", DefaultBaseURL, eff.Config.BaseURL)
	}
	if eff.Config.MaxTokens != DefaultMaxTokens {
		t.Errorf("MaxTokens 期望默认 %d,实际 %d", DefaultMaxTokens, eff.Config.MaxTokens)
	}
	if eff.Config.Workdir != "." {
		t.Errorf("Workdir 期望默认 \".\",实际 %q", eff.Config.Workdir)
	}
}

// 行为:全局文件设置的全部允许键生效(含 api_key),来源标记为「全局」;
// 文件未设置的字段保持环境变量层结果,来源为默认。
func TestLoad_GlobalFileValuesTakeEffect(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", `
api_key = "sk-file"
base_url = "https://file.example.com/api"
model = "glm-4.5-air"
max_tokens = 4096
fallback_model = "glm-4.5-air-2"
permission = "ask"
context_max_bytes = 50000
`)
	eff, err := Load(path)
	if err != nil {
		t.Fatalf("合法配置不应报错: %v", err)
	}
	cfg := eff.Config
	if cfg.APIKey != "sk-file" {
		t.Errorf("APIKey 期望 sk-file,实际 %q", cfg.APIKey)
	}
	if cfg.BaseURL != "https://file.example.com/api" {
		t.Errorf("BaseURL 期望文件值,实际 %q", cfg.BaseURL)
	}
	if cfg.Model != "glm-4.5-air" {
		t.Errorf("Model 期望 glm-4.5-air,实际 %q", cfg.Model)
	}
	if cfg.MaxTokens != 4096 {
		t.Errorf("MaxTokens 期望 4096,实际 %d", cfg.MaxTokens)
	}
	if cfg.FallbackModel != "glm-4.5-air-2" {
		t.Errorf("FallbackModel 期望文件值,实际 %q", cfg.FallbackModel)
	}
	if cfg.PermissionMode != "ask" {
		t.Errorf("PermissionMode 期望 ask,实际 %q", cfg.PermissionMode)
	}
	if cfg.ContextMaxBytes != 50000 {
		t.Errorf("ContextMaxBytes 期望 50000,实际 %d", cfg.ContextMaxBytes)
	}
	for _, k := range []string{KeyAPIKey, KeyBaseURL, KeyModel, KeyMaxTokens, KeyFallback, KeyPermission, KeyContextMax} {
		if eff.Sources[k] != SourceGlobal {
			t.Errorf("Sources[%s] 期望 全局,实际 %q", k, eff.Sources[k])
		}
	}
	if eff.Sources[KeyWorkdir] != SourceCwd {
		t.Errorf("Sources[workdir] 期望 当前目录,实际 %q", eff.Sources[KeyWorkdir])
	}
}

// 行为:优先级 DEV_CODE_* > ANTHROPIC_* > 全局 > 默认;环境变量永远最高,
// 被 env 覆盖的字段来源标记为 env。
func TestLoad_EnvOverridesGlobalFile(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "model = \"file-model\"\nbase_url = \"https://file.example.com/api\"\n")

	// ANTHROPIC_* 兜底压过全局文件。
	t.Setenv("ANTHROPIC_MODEL", "ant-model")
	eff, err := Load(path)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if eff.Config.Model != "ant-model" {
		t.Errorf("ANTHROPIC_MODEL 应压过全局文件,实际 %q", eff.Config.Model)
	}
	if got := eff.Sources[KeyModel]; got != SourceEnv {
		t.Errorf("Sources[model] 期望 env,实际 %q", got)
	}
	// 文件设置而 env 未设置的 base_url 仍来自全局。
	if eff.Config.BaseURL != "https://file.example.com/api" {
		t.Errorf("env 未设置时应用文件值,实际 %q", eff.Config.BaseURL)
	}
	if got := eff.Sources[KeyBaseURL]; got != SourceGlobal {
		t.Errorf("Sources[base_url] 期望 全局,实际 %q", got)
	}

	// DEV_CODE_* 永远最高。
	t.Setenv("DEV_CODE_MODEL", "dev-model")
	eff, err = Load(path)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if eff.Config.Model != "dev-model" {
		t.Errorf("DEV_CODE_MODEL 应最高优先,实际 %q", eff.Config.Model)
	}
}

// 行为:未设置任何 env 且文件缺席时,全部字段来源为默认(workdir 为当前目录)。
func TestLoad_SourcesDefaultWhenNothingSet(t *testing.T) {
	clearEnv(t)
	eff, err := Load(filepath.Join(t.TempDir(), "config.toml"))
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	for _, k := range []string{KeyAPIKey, KeyBaseURL, KeyModel, KeyMaxTokens, KeyFallback, KeyPermission, KeyContextMax} {
		if eff.Sources[k] != SourceDefault {
			t.Errorf("Sources[%s] 期望 默认,实际 %q", k, eff.Sources[k])
		}
	}
}

// 行为:文件显式写 fallback_model = "" 表示禁用备用模型,来源为全局(区别于默认)。
func TestLoad_ExplicitEmptyFallbackModel(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "fallback_model = \"\"\n")
	eff, err := Load(path)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if eff.Config.FallbackModel != "" {
		t.Errorf("FallbackModel 期望空(禁用),实际 %q", eff.Config.FallbackModel)
	}
	if got := eff.Sources[KeyFallback]; got != SourceGlobal {
		t.Errorf("Sources[fallback_model] 期望 全局,实际 %q", got)
	}
}

// 行为:非法 env 值宽松回退默认,不报错;此时文件层可正常生效。
func TestLoad_LenientEnvInvalidValue(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "max_tokens = 2048\n")
	t.Setenv("DEV_CODE_MAX_TOKENS", "not-a-number")
	eff, err := Load(path)
	if err != nil {
		t.Fatalf("非法 env 值不应报错: %v", err)
	}
	if eff.Config.MaxTokens != 2048 {
		t.Errorf("env 非法时应采用文件值 2048,实际 %d", eff.Config.MaxTokens)
	}
	if got := eff.Sources[KeyMaxTokens]; got != SourceGlobal {
		t.Errorf("Sources[max_tokens] 期望 全局,实际 %q", got)
	}
}

// 行为:未知键(如 modle)报错,文案含键名与允许键清单。
func TestLoad_UnknownKeyError(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "modle = \"glm-4.6\"\n")
	_, err := Load(path)
	if err == nil {
		t.Fatal("未知键应报错")
	}
	msg := err.Error()
	if !strings.Contains(msg, "modle") {
		t.Errorf("错误文案应含未知键名,实际 %q", msg)
	}
	if !strings.Contains(msg, "允许的键") || !strings.Contains(msg, "api_key") {
		t.Errorf("错误文案应含允许键清单,实际 %q", msg)
	}
}

// 行为:max_tokens 为非正整数时报错。
func TestLoad_NonPositiveMaxTokensError(t *testing.T) {
	clearEnv(t)
	for _, v := range []string{"0", "-1"} {
		path := writeTemp(t, "config.toml", "max_tokens = "+v+"\n")
		_, err := Load(path)
		if err == nil {
			t.Fatalf("max_tokens = %s 应报错", v)
		}
		if !strings.Contains(err.Error(), "max_tokens") {
			t.Errorf("错误文案应含字段名,实际 %q", err.Error())
		}
	}
}

// 行为:permission 非 trust/ask 时报错,文案给出合法取值。
func TestLoad_InvalidPermissionError(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "permission = \"safe\"\n")
	_, err := Load(path)
	if err == nil {
		t.Fatal("非法 permission 应报错")
	}
	msg := err.Error()
	if !strings.Contains(msg, "permission") || !strings.Contains(msg, "trust") || !strings.Contains(msg, "ask") {
		t.Errorf("错误文案应含字段名与合法取值,实际 %q", msg)
	}
}

// 行为:TOML 类型错误(字符串键给了数字)报错退出。
func TestLoad_TypeMismatchError(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "model = 123\n")
	if _, err := Load(path); err == nil {
		t.Fatal("类型错误应报错")
	}
}

// 行为:TOML 语法错误的报错文案带行号(库提供)。
func TestLoad_SyntaxErrorHasLineNumber(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "model = \"glm-4.6\"\nmax_tokens = = 3\n")
	_, err := Load(path)
	if err == nil {
		t.Fatal("语法错误应报错")
	}
	if !strings.Contains(err.Error(), "line 2") {
		t.Errorf("语法错误文案应带行号 line 2,实际 %q", err.Error())
	}
}

// 行为:文件存在但不可读(路径是目录等 IO 错误)时硬错误。
func TestLoad_UnreadableFileHardError(t *testing.T) {
	clearEnv(t)
	_, err := Load(t.TempDir()) // 目录不可作为文件读,等价权限/IO 失败
	if err == nil {
		t.Fatal("不可读文件应硬错误")
	}
}

// 行为:空文件或全注释文件容忍,等于没配,全部字段来源为默认。
func TestLoad_EmptyAndCommentOnlyFileTolerated(t *testing.T) {
	clearEnv(t)
	for name, content := range map[string]string{
		"empty.toml":         "",
		"comments-only.toml": "# dev-code 全局配置\n# model = \"glm-4.6\"\n",
	} {
		eff, err := Load(writeTemp(t, name, content))
		if err != nil {
			t.Fatalf("%s 应被容忍,却报错: %v", name, err)
		}
		if eff.Config.Model != DefaultModel {
			t.Errorf("%s 未配置应回落默认模型,实际 %q", name, eff.Config.Model)
		}
		if eff.Sources[KeyModel] != SourceDefault {
			t.Errorf("%s 来源应保持 默认,实际 %q", name, eff.Sources[KeyModel])
		}
	}
}

// 行为:环境变量保持现状宽松——DEV_CODE_PERMISSION 非法值不报错直接透传(与文件严格性有意分裂)。
func TestLoad_LenientEnvPermissionPassthrough(t *testing.T) {
	clearEnv(t)
	path := writeTemp(t, "config.toml", "permission = \"ask\"\n")
	t.Setenv("DEV_CODE_PERMISSION", "safe")
	eff, err := Load(path)
	if err != nil {
		t.Fatalf("非法 env 值不应报错: %v", err)
	}
	if eff.Config.PermissionMode != "safe" {
		t.Errorf("env 非法值按现状透传,期望 safe,实际 %q", eff.Config.PermissionMode)
	}
	if got := eff.Sources[KeyPermission]; got != SourceEnv {
		t.Errorf("Sources[permission] 期望 env,实际 %q", got)
	}
}
