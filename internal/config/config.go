// Package config 提供 dev-code 运行配置。
//
// Load 按「环境变量 > 项目配置文件 > 全局配置文件 > 内置默认值」合并出生效配置并携带来源标记;
// 环境变量层为 DEV_CODE_*(优先)兜底 ANTHROPIC_*(兼容既有 Claude 兼容工具
// 的环境变量约定),内置默认值指向 GLM 智谱 BigModel 的 Claude 兼容端点。
package config

import (
	"math"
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

// envVars 是环境变量层变量名的唯一声明点:字段键 → 按优先级排列的变量名(前者优先)。
// 值计算与来源标记都经 envVal 从这张表派生,新增变量只改这一处,消除双处列举的漂移。
var envVars = map[string][]string{
	KeyAPIKey:     {"DEV_CODE_API_KEY", "ANTHROPIC_API_KEY"},
	KeyBaseURL:    {"DEV_CODE_BASE_URL", "ANTHROPIC_BASE_URL"},
	KeyModel:      {"DEV_CODE_MODEL", "ANTHROPIC_MODEL"},
	KeyMaxTokens:  {"DEV_CODE_MAX_TOKENS"},
	KeyFallback:   {"DEV_CODE_FALLBACK_MODEL"},
	KeyPermission: {"DEV_CODE_PERMISSION"},
	KeyContextMax: {"DEV_CODE_CONTEXT_MAX_BYTES"},
	KeyWorkdir:    {"DEV_CODE_WORKDIR"},
}

// envVal 按声明表返回字段的首个非空变量值;全空(或字段不在表)返回空串。
func envVal(key string) string {
	return firstNonEmpty(getenvs(envVars[key])...)
}

// getenvs 依次读取一组环境变量,返回其中非空的值。
func getenvs(names []string) []string {
	var vals []string
	for _, name := range names {
		if v := os.Getenv(name); v != "" {
			vals = append(vals, v)
		}
	}
	return vals
}

// WorkdirFromEnv 从环境变量解析工作目录:DEV_CODE_WORKDIR 优先,未设置回落当前目录 "."。
// 导出供启动入口复用:项目配置文件的发现位置(<workdir>/.devcode/config.toml)跟随同一语义。
func WorkdirFromEnv() string {
	return firstNonEmpty(envVal(KeyWorkdir), ".")
}

// fromEnvLayer 从环境变量构造生效层:值同 FromEnv,并为每个字段标记来源——
// 设置过变量(值实际生效)的字段为 env,否则为默认;workdir 缺省语义是当前目录。
func fromEnvLayer() Effective {
	eff := Effective{Config: Config{
		APIKey:          envVal(KeyAPIKey),
		BaseURL:         firstNonEmpty(envVal(KeyBaseURL), DefaultBaseURL),
		Model:           firstNonEmpty(envVal(KeyModel), DefaultModel),
		MaxTokens:       maxTokensFromEnv(),
		FallbackModel:   envVal(KeyFallback),
		Workdir:         WorkdirFromEnv(),
		PermissionMode:  firstNonEmpty(envVal(KeyPermission), DefaultPermissionMode),
		ContextMaxBytes: contextMaxBytesFromEnv(),
	}}
	eff.Sources = map[string]Source{}
	// 字符串字段与 workdir:任一声明变量非空即 env,否则默认(workdir 缺省语义是当前目录)。
	for _, key := range []string{KeyAPIKey, KeyBaseURL, KeyModel, KeyFallback, KeyPermission} {
		if envVal(key) != "" {
			eff.Sources[key] = SourceEnv
		} else {
			eff.Sources[key] = SourceDefault
		}
	}
	// 数值字段仅在解析成功(值确实来自 env)时标记 env,非法值宽松回退默认。
	if _, ok := parsePositiveInt64(envVal(KeyMaxTokens)); ok {
		eff.Sources[KeyMaxTokens] = SourceEnv
	} else {
		eff.Sources[KeyMaxTokens] = SourceDefault
	}
	if _, ok := parsePositiveInt(envVal(KeyContextMax)); ok {
		eff.Sources[KeyContextMax] = SourceEnv
	} else {
		eff.Sources[KeyContextMax] = SourceDefault
	}
	if envVal(KeyWorkdir) != "" {
		eff.Sources[KeyWorkdir] = SourceEnv
	} else {
		eff.Sources[KeyWorkdir] = SourceCwd
	}
	return eff
}

func contextMaxBytesFromEnv() int {
	if n, ok := parsePositiveInt(envVal(KeyContextMax)); ok {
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

// parsePositiveInt 基于 parsePositiveInt64 的 int 版本;越出 int 范围按解析失败处理。
func parsePositiveInt(s string) (int, bool) {
	n, ok := parsePositiveInt64(s)
	if !ok || n > math.MaxInt {
		return 0, false
	}
	return int(n), true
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
	if n, ok := parsePositiveInt64(envVal(KeyMaxTokens)); ok {
		return n
	}
	return DefaultMaxTokens
}
