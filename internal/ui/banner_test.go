package ui

import (
	"strings"
	"testing"
)

// 行为:非 TTY/--no-logo 降级路径的纯文本横幅保持迁移前格式——`dev-code |` 三行
// 基础信息 + 可选 config/session/警告行,且无任何 ANSI 转义(管道/重定向的日志里
// 不出现乱码,工单验收项)。
func TestPlainBannerExistingFormat(t *testing.T) {
	d := Data{
		Provider: "https://api.example.com",
		Model:    "glm-4.6",
		Mode:     "trust",
		Config:   "全局 + 项目",
		Session:  "已恢复 abc123（2 条消息，创建于 2026-01-02 15:04:05）",
		Warning:  "会话记录的工作目录不同",
	}
	want := strings.Join([]string{
		"dev-code | provider: https://api.example.com",
		"          | model:    glm-4.6",
		"          | mode:     trust",
		"          | config:  全局 + 项目",
		"          | session:  已恢复 abc123（2 条消息，创建于 2026-01-02 15:04:05）",
		"          ⚠ 会话记录的工作目录不同",
		"",
	}, "\n")
	got := PlainBanner(d)
	if got != want {
		t.Fatalf("横幅应保持迁移前格式:\n期望 %q\n实际 %q", want, got)
	}
	if strings.Contains(got, "\x1b") {
		t.Fatal("纯文本横幅不应含 ANSI 转义序列")
	}
}

// 行为:可选项缺省时对应行不出现,只剩三行基础信息(与会话/配置不可知的启动一致)。
func TestPlainBannerOmitsEmptyLines(t *testing.T) {
	got := PlainBanner(Data{Provider: "p", Model: "m", Mode: "ask"})
	want := "dev-code | provider: p\n          | model:    m\n          | mode:     ask\n"
	if got != want {
		t.Fatalf("缺省可选项应只有三行:\n期望 %q\n实际 %q", want, got)
	}
}

// 行为:FirstRun 非空时横幅追加首跑提示行,措辞与动画帧一致(PRD 用户故事 16:
// 引导行为不因动画丢失——管道/重定向等非 TTY 路径同样出现),缩进与其余行对齐。
func TestPlainBannerFirstRunHint(t *testing.T) {
	d := Data{
		Provider: "p",
		Model:    "m",
		Mode:     "ask",
		FirstRun: "首次运行:已生成全局配置模板 ~/.devcode/config.toml",
	}
	want := strings.Join([]string{
		"dev-code | provider: p",
		"          | model:    m",
		"          | mode:     ask",
		"          首次运行:已生成全局配置模板 ~/.devcode/config.toml",
		"",
	}, "\n")
	got := PlainBanner(d)
	if got != want {
		t.Fatalf("首跑提示应出现在纯文本横幅:\n期望 %q\n实际 %q", want, got)
	}
}
