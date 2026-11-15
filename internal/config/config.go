// Package config 提供 dev-code 运行配置。
//
// Load 按「环境变量 > 项目配置文件 > 全局配置文件 > 内置默认值」合并出生效配置并携带来源标记;
// 环境变量层为 DEV_CODE_*(优先)兜底 ANTHROPIC_*(兼容既有 Claude 兼容工具
// 的环境变量约定),内置默认值指向 GLM 智谱 BigModel 的 Claude 兼容端点。
package config

import (
	"os"
	"strconv"

	"github.com/wujunwei928/dev-code/internal/compact"
)

// 内置默认值:默认指向 GLM(智谱 BigModel)的 Claude 兼容端点。
const (
	DefaultBaseURL        = "https://open.bigmodel.cn/api/anthropic"
	DefaultModel          = "glm-4.6"
	DefaultMaxTokens      = int64(8192)
	DefaultPermissionMode = "trust"
)

// Config 是 dev-code 的运行配置。
type Config struct {
	APIKey          string // Provider 鉴权密钥
	BaseURL         string // Claude 兼容端点
	Model           string // 模型名
	MaxTokens       int64  // 单次生成最大 token 数
	FallbackModel   string // 备用模型名;主模型重试链耗尽后切换,空表示禁用
	Workdir         string // agent 工作目录(读写文件、执行命令的根)
	PermissionMode  string // 权限模式:trust | ask
	ContextMaxBytes int    // 包含 system/tools/messages 的输入字节预算，非 token 上限
}

// FromEnv 从环境变量构造配置。
//
// 读取顺序(前者优先):DEV_CODE_API_KEY > ANTHROPIC_API_KEY(无默认);
// DEV_CODE_BASE_URL > ANTHROPIC_BASE_URL > 默认 GLM 端点;
// DEV_CODE_MODEL > ANTHROPIC_MODEL > 默认 glm-4.6;
// DEV_CODE_WORKDIR > 当前目录 ".";
// DEV_CODE_PERMISSION > 默认 trust；DEV_CODE_CONTEXT_MAX_BYTES > 默认 100000 字节;
// DEV_CODE_FALLBACK_MODEL(无默认,空=禁用备用模型切换)。
//
// 本函数是 Load 的环境变量层;启动入口应使用 Load 以纳入两层配置文件并获得来源标记。
func FromEnv() Config {
	return fromEnvLayer().Config
}

// fromEnvLayer 从环境变量构造生效层:值同 FromEnv,并为每个字段标记来源——
// 设置过变量(值实际生效)的字段为 env,否则为默认;workdir 缺省语义是当前目录。
func fromEnvLayer() Effective {
	eff := Effective{Config: Config{
		APIKey:          firstNonEmpty(os.Getenv("DEV_CODE_API_KEY"), os.Getenv("ANTHROPIC_API_KEY")),
		BaseURL:         firstNonEmpty(os.Getenv("DEV_CODE_BASE_URL"), os.Getenv("ANTHROPIC_BASE_URL"), DefaultBaseURL),
		Model:           firstNonEmpty(os.Getenv("DEV_CODE_MODEL"), os.Getenv("ANTHROPIC_MODEL"), DefaultModel),
		MaxTokens:       maxTokensFromEnv(),
		FallbackModel:   os.Getenv("DEV_CODE_FALLBACK_MODEL"),
		Workdir:         firstNonEmpty(os.Getenv("DEV_CODE_WORKDIR"), "."),
		PermissionMode:  firstNonEmpty(os.Getenv("DEV_CODE_PERMISSION"), DefaultPermissionMode),
		ContextMaxBytes: contextMaxBytesFromEnv(),
	}}
	eff.Sources = map[string]Source{}
	envOr := func(key string, vars ...string) {
		eff.Sources[key] = SourceDefault
		for _, v := range vars {
			if os.Getenv(v) != "" {
				eff.Sources[key] = SourceEnv
				return
			}
		}
	}
	envOr(KeyAPIKey, "DEV_CODE_API_KEY", "ANTHROPIC_API_KEY")
	envOr(KeyBaseURL, "DEV_CODE_BASE_URL", "ANTHROPIC_BASE_URL")
	envOr(KeyModel, "DEV_CODE_MODEL", "ANTHROPIC_MODEL")
	envOr(KeyFallback, "DEV_CODE_FALLBACK_MODEL")
	envOr(KeyPermission, "DEV_CODE_PERMISSION")
	// 数值字段仅在解析成功(值确实来自 env)时标记 env,非法值宽松回退默认。
	if _, ok := parsePositiveInt64(os.Getenv("DEV_CODE_MAX_TOKENS")); ok {
		eff.Sources[KeyMaxTokens] = SourceEnv
	} else {
		eff.Sources[KeyMaxTokens] = SourceDefault
	}
	if _, ok := parsePositiveInt(os.Getenv("DEV_CODE_CONTEXT_MAX_BYTES")); ok {
		eff.Sources[KeyContextMax] = SourceEnv
	} else {
		eff.Sources[KeyContextMax] = SourceDefault
	}
	if os.Getenv("DEV_CODE_WORKDIR") != "" {
		eff.Sources[KeyWorkdir] = SourceEnv
	} else {
		eff.Sources[KeyWorkdir] = SourceCwd
	}
	return eff
}

func contextMaxBytesFromEnv() int {
	if n, ok := parsePositiveInt(os.Getenv("DEV_CODE_CONTEXT_MAX_BYTES")); ok {
		return n
	}
	return compact.DefaultMaxBytes
}

// parsePositiveInt64 把字符串解析为正整数;解析失败或非正返回 false。
func parsePositiveInt64(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// parsePositiveInt 同 parsePositiveInt64,int 版本。
func parsePositiveInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// firstNonEmpty 返回第一个非空字符串;全空则返回空串。
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// maxTokensFromEnv 从 DEV_CODE_MAX_TOKENS 读取正整数;缺失或非法时用默认值。
func maxTokensFromEnv() int64 {
	if n, ok := parsePositiveInt64(os.Getenv("DEV_CODE_MAX_TOKENS")); ok {
		return n
	}
	return DefaultMaxTokens
}
