package repl

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/wujunwei928/dev-code/internal/agent"
	"github.com/wujunwei928/dev-code/internal/config"
	"github.com/wujunwei928/dev-code/internal/llm/llmtest"
	"github.com/wujunwei928/dev-code/internal/session"
)

// newConfigREPL 构造注入了生效配置的测试 REPL:scripted model + 内存会话 + 输出缓冲。
func newConfigREPL(eff *config.Effective, input string) (*REPL, *bytes.Buffer, *llmtest.ScriptedModel) {
	model := llmtest.NewScriptedModel()
	out := &bytes.Buffer{}
	r := New(Config{
		Agent:   agent.New(agent.Config{Model: model}),
		Session: session.New(),
		Eff:     eff,
		In:      NewInput(strings.NewReader(input)),
		Out:     out,
	})
	return r, out, model
}

// testEffective 构造一份全默认来源的生效配置(7 个可配置键为默认值,workdir 为当前目录),
// 测试按需直接覆盖字段与来源标记,聚焦被测行为。
func testEffective() *config.Effective {
	return &config.Effective{
		Config: config.Config{
			BaseURL:         "https://open.bigmodel.cn/api/anthropic",
			Model:           "glm-4.6",
			MaxTokens:       8192,
			PermissionMode:  "trust",
			ContextMaxBytes: 100000,
			Workdir:         ".",
		},
		Sources: map[string]config.Source{
			config.KeyAPIKey:     config.SourceDefault,
			config.KeyBaseURL:    config.SourceDefault,
			config.KeyModel:      config.SourceDefault,
			config.KeyMaxTokens:  config.SourceDefault,
			config.KeyFallback:   config.SourceDefault,
			config.KeyPermission: config.SourceDefault,
			config.KeyContextMax: config.SourceDefault,
			config.KeyWorkdir:    config.SourceCwd,
		},
	}
}

// fieldRow 在 /config 表格输出中找到某字段的行,便于按行断言值与来源;找不到返回空串。
func fieldRow(table, field string) string {
	for _, line := range strings.Split(table, "\n") {
		if strings.HasPrefix(line, field) {
			return line
		}
	}
	return ""
}

// 行为:/config 输出「字段 | 生效值 | 来源」三列表格,列出全部字段(7 个可配置键 + workdir)
// 并标注来源(env / 项目 / 全局 / 默认);本地命令不触发模型调用。
func TestConfigCommandShowsTableWithSources(t *testing.T) {
	eff := &config.Effective{
		Config: config.Config{
			APIKey:          "sk-ant-api03-abcdefghij",
			BaseURL:         "https://open.bigmodel.cn/api/anthropic",
			Model:           "glm-proj",
			MaxTokens:       4096,
			FallbackModel:   "glm-air-global",
			PermissionMode:  "ask",
			ContextMaxBytes: 100000,
			Workdir:         "D:/work/proj",
		},
		Sources: map[string]config.Source{
			config.KeyAPIKey:     config.SourceEnv,
			config.KeyBaseURL:    config.SourceDefault,
			config.KeyModel:      config.SourceProject,
			config.KeyMaxTokens:  config.SourceDefault,
			config.KeyFallback:   config.SourceGlobal,
			config.KeyPermission: config.SourceDefault,
			config.KeyContextMax: config.SourceDefault,
			config.KeyWorkdir:    config.SourceEnv,
		},
	}
	r, out, model := newConfigREPL(eff, "/config\n/exit\n")

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	s := out.String()
	for _, head := range []string{"字段", "生效值", "来源"} {
		if !strings.Contains(s, head) {
			t.Errorf("表头应含 %q,实际:\n%s", head, s)
		}
	}
	for _, want := range []string{
		"api_key", "base_url", "model", "max_tokens", "fallback_model", "permission", "context_max_bytes", "workdir",
		"glm-proj", "glm-air-global", "4096", "100000", "ask",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("输出应含 %q,实际:\n%s", want, s)
		}
	}
	for _, src := range []string{"env", "项目", "全局", "默认"} {
		if !strings.Contains(s, src) {
			t.Errorf("输出应含来源标签 %q,实际:\n%s", src, s)
		}
	}
	if model.Calls() != 0 {
		t.Errorf("/config 不应调用模型,实际调用 %d 次", model.Calls())
	}
}

// 行为:api_key 遮盖——长密钥只显示末 4 位(如 ****wxyz),完整值不出现在输出里;
// 过短密钥(不超过 4 位)全遮为 ****,不泄露原文。
func TestConfigCommandMasksAPIKey(t *testing.T) {
	t.Run("长密钥只显示末 4 位", func(t *testing.T) {
		eff := testEffective()
		eff.Config.APIKey = "sk-ant-api03-0123456789wxyz"
		eff.Sources[config.KeyAPIKey] = config.SourceGlobal
		r, out, _ := newConfigREPL(eff, "/config\n/exit\n")

		if err := r.Run(context.Background()); err != nil {
			t.Fatalf("Run 报错: %v", err)
		}
		s := out.String()
		if !strings.Contains(s, "****wxyz") {
			t.Errorf("应只显示末 4 位 ****wxyz,实际:\n%s", s)
		}
		if strings.Contains(s, "sk-ant-api03-0123456789wxyz") {
			t.Errorf("完整密钥不应出现在输出里,实际:\n%s", s)
		}
	})
	t.Run("过短密钥全遮", func(t *testing.T) {
		eff := testEffective()
		eff.Config.APIKey = "abcd"
		r, out, _ := newConfigREPL(eff, "/config\n/exit\n")

		if err := r.Run(context.Background()); err != nil {
			t.Fatalf("Run 报错: %v", err)
		}
		s := out.String()
		if strings.Contains(s, "abcd") {
			t.Errorf("过短密钥应全遮,原文不应出现在输出里,实际:\n%s", s)
		}
		if !strings.Contains(s, "****") {
			t.Errorf("过短密钥应显示全遮 ****,实际:\n%s", s)
		}
	})
}

// 行为:未设置的字段(空字符串值)显示 (未设置)——如空 fallback_model 与未配置的 api_key。
func TestConfigCommandShowsUnsetFields(t *testing.T) {
	eff := testEffective() // fallback_model 与 api_key 默认即空
	r, out, _ := newConfigREPL(eff, "/config\n/exit\n")

	if err := r.Run(context.Background()); err != nil {
		t.Fatalf("Run 报错: %v", err)
	}
	s := out.String()
	if row := fieldRow(s, "fallback_model"); !strings.Contains(row, "(未设置)") {
		t.Errorf("空 fallback_model 应显示 (未设置),实际行:%q", row)
	}
	if row := fieldRow(s, "api_key"); !strings.Contains(row, "(未设置)") {
		t.Errorf("未配置的 api_key 应显示 (未设置),实际行:%q", row)
	}
}

// 行为:workdir 行的来源——env 注入时显示 env;缺省语义显示 当前目录。
func TestConfigCommandShowsWorkdirSource(t *testing.T) {
	t.Run("env 注入", func(t *testing.T) {
		eff := testEffective()
		eff.Config.Workdir = "D:/other/project"
		eff.Sources[config.KeyWorkdir] = config.SourceEnv
		r, out, _ := newConfigREPL(eff, "/config\n/exit\n")

		if err := r.Run(context.Background()); err != nil {
			t.Fatalf("Run 报错: %v", err)
		}
		row := fieldRow(out.String(), "workdir")
		if !strings.Contains(row, "env") || !strings.Contains(row, "D:/other/project") {
			t.Errorf("workdir 行应显示生效值与 env 来源,实际行:%q", row)
		}
	})
	t.Run("当前目录缺省", func(t *testing.T) {
		eff := testEffective() // workdir "." + SourceCwd
		r, out, _ := newConfigREPL(eff, "/config\n/exit\n")

		if err := r.Run(context.Background()); err != nil {
			t.Fatalf("Run 报错: %v", err)
		}
		row := fieldRow(out.String(), "workdir")
		if !strings.Contains(row, "当前目录") {
			t.Errorf("workdir 缺省来源应显示 当前目录,实际行:%q", row)
		}
	})
}
