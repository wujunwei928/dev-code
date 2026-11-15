package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 行为:全局配置文件缺席时自动创建所在目录并写入模板;模板为全注释文件,
// 经 Load 加载等价空配置(不报错,全部字段回落默认值,无任何副作用)。
func TestEnsureTemplate_CreatesWhenAbsent(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), ".devcode", "config.toml")
	if err := EnsureTemplate(path); err != nil {
		t.Fatalf("文件缺席时应创建模板,却返回错误: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("模板文件应已写入: %v", err)
	}
	content := string(data)
	if strings.TrimSpace(content) == "" {
		t.Fatal("模板内容不应为空")
	}
	for i, line := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		// 空行无配置语义,允许作视觉分组;其余行必须全是注释。
		if trimmed := strings.TrimSpace(line); trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			t.Fatalf("模板应为全注释文件,第 %d 行不是注释: %q", i+1, line)
		}
	}
	// 每个允许的键都在模板里有一行中文注释说明,不查文档即可知道能配什么。
	for _, key := range fileKeys {
		if !strings.Contains(content, key) {
			t.Errorf("模板应包含键 %q 的说明", key)
		}
	}
	eff, err := Load(path, "")
	if err != nil {
		t.Fatalf("全注释模板应等价空配置,却报错: %v", err)
	}
	if eff.Config.Model != DefaultModel {
		t.Errorf("模板不应改变生效配置,Model 期望默认 %q,实际 %q", DefaultModel, eff.Config.Model)
	}
	if eff.Sources[KeyModel] != SourceDefault {
		t.Errorf("模板不应产生来源标记,Sources[model] 期望 默认,实际 %q", eff.Sources[KeyModel])
	}
}

// 行为:幂等——文件已存在(含用户已手工修改)绝不覆盖;文件被删除后下次调用重建。
func TestEnsureTemplate_IdempotentAndRecreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".devcode", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	userConfig := "# 用户手工配置\nmodel = \"my-model\"\n"
	if err := os.WriteFile(path, []byte(userConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureTemplate(path); err != nil {
		t.Fatalf("文件已存在应直接跳过,却返回错误: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != userConfig {
		t.Fatalf("已存在文件不应被覆盖:\n期望 %q\n实际 %q", userConfig, string(data))
	}
	// 删除后下次启动(调用)重建。
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := EnsureTemplate(path); err != nil {
		t.Fatalf("删除后应重建模板,却返回错误: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("删除后应重建模板文件: %v", err)
	}
}

// 行为:创建失败(如父路径是普通文件)返回错误且不 panic,错误带路径;
// 空路径(主目录不可知)静默跳过,返回 nil。
func TestEnsureTemplate_FailureReturnsErrorEmptyPathSkipped(t *testing.T) {
	tmp := t.TempDir()
	plain := filepath.Join(tmp, "plainfile")
	if err := os.WriteFile(plain, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 父路径是普通文件,目录与文件创建必然失败。
	path := filepath.Join(plain, ".devcode", "config.toml")
	err := EnsureTemplate(path)
	if err == nil {
		t.Fatal("创建失败应返回错误")
	}
	if !strings.Contains(err.Error(), plain) {
		t.Errorf("错误应能定位失败位置(%s),实际 %q", plain, err.Error())
	}
	if err := EnsureTemplate(""); err != nil {
		t.Errorf("空路径应静默跳过,却返回错误: %v", err)
	}
}
