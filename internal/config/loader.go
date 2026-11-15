package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// Source 标记配置字段值的来源层级;值只作程序标识(比较、映射键),
// 面向用户的展示文案由消费方(如 repl 的 /config)自行映射,不直接复用标识串。
type Source string

const (
	// SourceEnv 环境变量(DEV_CODE_* 或 ANTHROPIC_*)。
	SourceEnv Source = "env"
	// SourceProject 项目配置文件 <workdir>/.devcode/config.toml。
	SourceProject Source = "project"
	// SourceGlobal 全局配置文件 ~/.devcode/config.toml。
	SourceGlobal Source = "global"
	// SourceCwd 当前目录(workdir 的缺省语义)。
	SourceCwd Source = "cwd"
	// SourceDefault 内置默认值。
	SourceDefault Source = "default"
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

// Load 读取全局与项目两层配置文件和环境变量,合并出带来源标记的生效配置。
//
// 优先级:DEV_CODE_* > ANTHROPIC_* > 项目配置 > 全局配置 > 内置默认值。
// 严格性有意分裂:配置文件是显式意图,语法错误(库自带行号)、未知键、非法值、
// 文件存在但不可读均返回错误;环境变量保持宽松回退,非法值不报错。
// 路径为空或文件不存在时静默跳过该文件层;先加载全局再加载项目,fail-fast 报第一个错。
func Load(globalPath, projectPath string) (Effective, error) {
	eff := fromEnvLayer()
	for _, layer := range []struct {
		path string
		src  Source
	}{
		{globalPath, SourceGlobal},
		{projectPath, SourceProject},
	} {
		if layer.path == "" {
			continue
		}
		fl, err := loadFile(layer.path)
		if err != nil {
			return Effective{}, err
		}
		if fl.absent {
			continue // 文件不存在:静默跳过该层
		}
		if layer.src == SourceProject && fl.present[KeyAPIKey] {
			// 项目配置防密钥入库:api_key 只允许写进全局配置(本机个人文件)或环境变量;
			// 出现即错,含显式空串——不提供「空串=清空」的旁路,密钥语义只属于全局层与环境变量。
			return Effective{}, fmt.Errorf(
				"配置文件错误 %s: 项目配置不允许设置 api_key(防密钥入库);请改用全局配置文件或环境变量 DEV_CODE_API_KEY(或 ANTHROPIC_API_KEY)",
				layer.path)
		}
		eff.applyFile(fl, layer.src)
	}
	return eff, nil
}

// fileLayer 是一层配置文件的解析结果:值与实际出现的键捆在一起传递;
// absent 表示文件不存在(调用方静默跳过该层),此时其余字段为零值。
type fileLayer struct {
	values  fileValues
	present map[string]bool
	absent  bool
}

// loadFile 读取并校验单个配置文件:语法错误(库自带行号)、未知键、非法值、
// 存在但不可读(权限/IO)均返回错误,错误文案带文件路径;文件不存在时 absent 为 true(静默跳过)。
func loadFile(path string) (fileLayer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fileLayer{absent: true}, nil
		}
		return fileLayer{}, fmt.Errorf("配置文件错误 %s: %w", path, err)
	}
	var vals fileValues
	md, err := toml.Decode(string(data), &vals)
	if err != nil {
		return fileLayer{}, fmt.Errorf("配置文件错误 %s: %w", path, err) // 语法/类型错误,文案自带行号(库提供)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return fileLayer{}, fmt.Errorf("配置文件错误 %s: %w", path, unknownKeyError(undecoded))
	}
	present := presentKeys(md.Keys())
	if err := validateFile(vals, present); err != nil {
		return fileLayer{}, fmt.Errorf("配置文件错误 %s: %w", path, err)
	}
	return fileLayer{values: vals, present: present}, nil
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

// applyFile 把一层文件值并入生效配置:env 或更高文件层已确定的字段保留,
// 其余字段采用本层值并标记来源为该层(调用序先全局后项目,即项目覆盖全局)。
func (eff *Effective) applyFile(fl fileLayer, src Source) {
	// taken 报告字段是否已被更高层确定:env 永远最高;项目层只应用一次,出现即项目层已定。
	taken := func(key string) bool {
		s := eff.Sources[key]
		return s == SourceEnv || s == SourceProject
	}
	fc, present := fl.values, fl.present
	setStr := func(key string, dst *string, val string) {
		if present[key] && !taken(key) {
			*dst = val
			eff.Sources[key] = src
		}
	}
	setStr(KeyAPIKey, &eff.Config.APIKey, fc.APIKey)
	setStr(KeyBaseURL, &eff.Config.BaseURL, fc.BaseURL)
	setStr(KeyModel, &eff.Config.Model, fc.Model)
	setStr(KeyFallback, &eff.Config.FallbackModel, fc.FallbackModel)
	setStr(KeyPermission, &eff.Config.PermissionMode, fc.Permission)
	if present[KeyMaxTokens] && !taken(KeyMaxTokens) {
		eff.Config.MaxTokens = fc.MaxTokens
		eff.Sources[KeyMaxTokens] = src
	}
	if present[KeyContextMax] && !taken(KeyContextMax) {
		eff.Config.ContextMaxBytes = fc.ContextMaxBytes
		eff.Sources[KeyContextMax] = src
	}
}
