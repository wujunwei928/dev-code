package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// Source 标记配置字段值的来源层级。
type Source string

const (
	// SourceEnv 环境变量(DEV_CODE_* 或 ANTHROPIC_*)。
	SourceEnv Source = "env"
	// SourceGlobal 全局配置文件 ~/.devcode/config.toml。
	SourceGlobal Source = "全局"
	// SourceCwd 当前目录(workdir 的缺省语义)。
	SourceCwd Source = "当前目录"
	// SourceDefault 内置默认值。
	SourceDefault Source = "默认"
)

// 配置字段名,即 Sources 映射的键;与配置文件的平铺键一致(workdir 不进配置文件)。
const (
	KeyAPIKey     = "api_key"
	KeyBaseURL    = "base_url"
	KeyModel      = "model"
	KeyMaxTokens  = "max_tokens"
	KeyFallback   = "fallback_model"
	KeyPermission = "permission"
	KeyContextMax = "context_max_bytes"
	KeyWorkdir    = "workdir"
)

// Effective 是合并出的生效配置:除配置值外,为每个字段(含 workdir)携带来源标记,
// 供后续 /config 与启动横幅消费。
type Effective struct {
	Config  Config
	Sources map[string]Source
}

// Load 读取全局配置文件与环境变量,合并出带来源标记的生效配置。
//
// 优先级:DEV_CODE_* > ANTHROPIC_* > 全局配置文件 > 内置默认值。
// 严格性有意分裂:配置文件是显式意图,语法错误(库自带行号)、未知键、非法值、
// 文件存在但不可读均返回错误;环境变量保持宽松回退,非法值不报错。
// globalPath 为空或文件不存在时静默跳过文件层。
func Load(globalPath string) (Effective, error) {
	eff := fromEnvLayer()
	if globalPath == "" {
		return eff, nil
	}
	data, err := os.ReadFile(globalPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return eff, nil // 文件不存在:静默跳过,零回归
		}
		return Effective{}, err // 存在但不可读(权限/IO):硬错误
	}
	var fc fileValues
	md, err := toml.Decode(string(data), &fc)
	if err != nil {
		return Effective{}, err // 语法/类型错误,文案自带行号(库提供)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return Effective{}, unknownKeyError(undecoded)
	}
	present := presentKeys(md.Keys())
	if err := validateFile(fc, present); err != nil {
		return Effective{}, err
	}
	eff.applyFile(fc, present)
	return eff, nil
}

// fileKeys 是配置文件允许的全部键,供未知键报错提示。
var fileKeys = []string{
	KeyAPIKey, KeyBaseURL, KeyModel, KeyMaxTokens, KeyFallback, KeyPermission, KeyContextMax,
}

// fileValues 是配置文件允许的全部平铺 snake_case 键;解码目标即白名单。
type fileValues struct {
	APIKey          string `toml:"api_key"`
	BaseURL         string `toml:"base_url"`
	Model           string `toml:"model"`
	MaxTokens       int64  `toml:"max_tokens"`
	FallbackModel   string `toml:"fallback_model"`
	Permission      string `toml:"permission"`
	ContextMaxBytes int    `toml:"context_max_bytes"`
}

// presentKeys 收集文件中实际出现的顶层键,用于区分「显式设置」与「未写」。
func presentKeys(keys []toml.Key) map[string]bool {
	present := map[string]bool{}
	for _, k := range keys {
		if len(k) == 1 {
			present[k[0]] = true
		}
	}
	return present
}

// unknownKeyError 构造未知键错误:给出键名与允许键清单(库不提供未知键的行号)。
func unknownKeyError(keys []toml.Key) error {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = fmt.Sprintf("%q", k.String())
	}
	return fmt.Errorf("未知键 %s;允许的键: %s", strings.Join(names, ", "), strings.Join(fileKeys, ", "))
}

// validateFile 校验文件中实际出现的键值,返回第一个非法项;字符串键的类型错误由解码器拦截。
func validateFile(fc fileValues, present map[string]bool) error {
	if present[KeyMaxTokens] && fc.MaxTokens <= 0 {
		return fmt.Errorf("max_tokens 必须是正整数,当前为 %d", fc.MaxTokens)
	}
	if present[KeyContextMax] && fc.ContextMaxBytes <= 0 {
		return fmt.Errorf("context_max_bytes 必须是正整数,当前为 %d", fc.ContextMaxBytes)
	}
	if present[KeyPermission] && fc.Permission != "trust" && fc.Permission != "ask" {
		return fmt.Errorf("permission 必须是 trust 或 ask,当前为 %q", fc.Permission)
	}
	return nil
}

// applyFile 把文件层的值并入生效配置:env 已设置的字段保留 env,其余标记为全局。
func (eff *Effective) applyFile(fc fileValues, present map[string]bool) {
	setStr := func(key string, dst *string, val string) {
		if present[key] && eff.Sources[key] != SourceEnv {
			*dst = val
			eff.Sources[key] = SourceGlobal
		}
	}
	setStr(KeyAPIKey, &eff.Config.APIKey, fc.APIKey)
	setStr(KeyBaseURL, &eff.Config.BaseURL, fc.BaseURL)
	setStr(KeyModel, &eff.Config.Model, fc.Model)
	setStr(KeyFallback, &eff.Config.FallbackModel, fc.FallbackModel)
	setStr(KeyPermission, &eff.Config.PermissionMode, fc.Permission)
	if present[KeyMaxTokens] && eff.Sources[KeyMaxTokens] != SourceEnv {
		eff.Config.MaxTokens = fc.MaxTokens
		eff.Sources[KeyMaxTokens] = SourceGlobal
	}
	if present[KeyContextMax] && eff.Sources[KeyContextMax] != SourceEnv {
		eff.Config.ContextMaxBytes = fc.ContextMaxBytes
		eff.Sources[KeyContextMax] = SourceGlobal
	}
}
