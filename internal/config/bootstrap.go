package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// 全注释引导模板:首次启动写入全局配置文件,每个键附一行中文说明,
// 用户不查文档即可知道能配什么、怎么配。全注释文件经 Load 等价空配置,无副作用。
// 注意:README 的「配置文件」章节引用此份模板文本,改动需同步。
const templateText = `# dev-code 全局配置(~/.devcode/config.toml)
# 用法:去掉行首 # 并填值即可生效;项目级配置放 <项目>/.devcode/config.toml。
# 优先级:环境变量 > 项目配置 > 本文件 > 内置默认值;项目配置不允许写 api_key。

# api_key:Provider 鉴权密钥。写在全局文件或环境变量 DEV_CODE_API_KEY,不要提交进仓库。
# api_key = "sk-xxxx"

# base_url:Claude 兼容 API 端点,默认智谱 BigModel 的 Claude 兼容端点。
# base_url = "https://open.bigmodel.cn/api/anthropic"

# model:模型名,默认 glm-4.6。
# model = "glm-4.6"

# max_tokens:单次生成的最大 token 数,必须是正整数,默认 8192。
# max_tokens = 8192

# fallback_model:备用模型名,主模型重试耗尽后自动切换;留空表示禁用。
# fallback_model = "glm-4.5-air"

# permission:权限模式,trust(危险操作自动放行)或 ask(执行前逐次确认),默认 trust。
# permission = "ask"

# context_max_bytes:单次请求的输入字节预算(含 system/tools/messages),默认 100000。
# context_max_bytes = 100000
`

// EnsureTemplate 首次引导:全局配置文件缺席时创建所在目录并写入全注释模板。
// globalPath 为空(主目录不可知)时跳过;失败(目录/文件创建、IO)返回错误,
// 由调用方降级处理,本函数不 panic。
func EnsureTemplate(globalPath string) error {
	if globalPath == "" {
		return nil // 主目录不可知:跳过引导,行为退回纯环境变量
	}
	if _, err := os.Stat(globalPath); err == nil {
		return nil // 幂等:文件已在(含用户手工修改),绝不覆盖
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("检测配置模板 %s: %w", globalPath, err)
	}
	dir := filepath.Dir(globalPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建配置目录 %s: %w", dir, err)
	}
	if err := os.WriteFile(globalPath, []byte(templateText), 0o644); err != nil {
		return fmt.Errorf("写入配置模板 %s: %w", globalPath, err)
	}
	return nil
}
