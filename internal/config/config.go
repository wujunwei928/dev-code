// Package config 提供 dev-code 运行配置。
//
// 配置优先从 DEV_CODE_* 环境变量读取,兜底 ANTHROPIC_*(兼容既有 Claude 兼容工具
// 的环境变量约定),最后回落到内置默认值(GLM 智谱 BigModel 的 Claude 兼容端点)。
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
func FromEnv() Config {
	return Config{
		APIKey:          firstNonEmpty(os.Getenv("DEV_CODE_API_KEY"), os.Getenv("ANTHROPIC_API_KEY")),
		BaseURL:         firstNonEmpty(os.Getenv("DEV_CODE_BASE_URL"), os.Getenv("ANTHROPIC_BASE_URL"), DefaultBaseURL),
		Model:           firstNonEmpty(os.Getenv("DEV_CODE_MODEL"), os.Getenv("ANTHROPIC_MODEL"), DefaultModel),
		MaxTokens:       maxTokensFromEnv(),
		FallbackModel:   os.Getenv("DEV_CODE_FALLBACK_MODEL"),
		Workdir:         firstNonEmpty(os.Getenv("DEV_CODE_WORKDIR"), "."),
		PermissionMode:  firstNonEmpty(os.Getenv("DEV_CODE_PERMISSION"), DefaultPermissionMode),
		ContextMaxBytes: contextMaxBytesFromEnv(),
	}
}

func contextMaxBytesFromEnv() int {
	if n, err := strconv.Atoi(os.Getenv("DEV_CODE_CONTEXT_MAX_BYTES")); err == nil && n > 0 {
		return n
	}
	return compact.DefaultMaxBytes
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
	if v := os.Getenv("DEV_CODE_MAX_TOKENS"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return DefaultMaxTokens
}
