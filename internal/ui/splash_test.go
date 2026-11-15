package ui

import (
	"strings"
	"testing"
)

// testData 构造定格帧/横幅契约测试的通用信息载体:字段值覆盖全部可选行。
func testData() Data {
	return Data{
		Version:  "dev",
		Provider: "https://api.example.com",
		Model:    "glm-4.6",
		Mode:     "trust",
		Config:   "全局 + 项目",
		Session:  "已恢复 abc123（2 条消息，创建于 2026-01-02 15:04:05）",
		Warning:  "会话记录的工作目录不同",
		FirstRun: "首次运行:已生成全局配置模板 ~/.devcode/config.toml",
	}
}

// 行为:宽终端定格帧自上而下为 ASCII logo(4 行)→ 版本行 → 状态行 → 提示行,
// 信息内容与纯文本横幅对齐(Provider/model/mode/config/session/警告/首跑提示),
// 并以 \n 结尾——bubbletea 退出只擦除光标所在一行,尾随空行保证定格帧完整保留。
func TestRenderFrameFull(t *testing.T) {
	frame := RenderFrame(testData(), 100)

	lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
	if len(lines) != 13 { // 4 logo + 版本 + 7 状态/提示 + 1 提示行
		t.Fatalf("定格帧应 13 行,实际 %d 行:\n%s", len(lines), frame)
	}
	want := []string{
		"devcode vdev",
		"provider: https://api.example.com",
		"model:    glm-4.6",
		"mode:     trust",
		"config:   全局 + 项目",
		"session:  已恢复 abc123（2 条消息，创建于 2026-01-02 15:04:05）",
		"⚠ 会话记录的工作目录不同",
		"首次运行:已生成全局配置模板 ~/.devcode/config.toml",
		"/config 查看配置 · Ctrl+C 中断回合",
	}
	for i, w := range want {
		if lines[4+i] != w {
			t.Errorf("第 %d 行: 期望 %q,实际 %q", 5+i, w, lines[4+i])
		}
	}
	for i := 0; i < 4; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			t.Errorf("logo 第 %d 行不应为空", i+1)
		}
	}
	if !strings.HasSuffix(frame, "\n") {
		t.Fatal("定格帧应以 \\n 结尾")
	}
}

// 行为:logo 形状约束——4 行、仅 ASCII、行尾无空白,logoWidth 等于裁尾后的最长行宽,
// 总宽落在「约 40 列」量级(PRD)。
func TestLogoShape(t *testing.T) {
	if len(logoLines) != 4 {
		t.Fatalf("logo 应 4 行,实际 %d 行", len(logoLines))
	}
	width := 0
	for i, line := range logoLines {
		if line != strings.TrimRight(line, " ") {
			t.Errorf("logo 第 %d 行行尾不应有空白", i+1)
		}
		for _, r := range line {
			if r > 126 {
				t.Errorf("logo 第 %d 行含非 ASCII 字符 %q", i+1, r)
			}
		}
		if len(line) > width {
			width = len(line)
		}
	}
	if width != logoWidth {
		t.Fatalf("logoWidth 应等于最长行宽 %d,实际 %d", width, logoWidth)
	}
	if width < 30 || width > 50 {
		t.Fatalf("logo 宽度应约 40 列(PRD),实际 %d", width)
	}
}

// 行为:终端宽度小于 logo 宽度时降级——帧头为单行「devcode v<版本>」,logo 不出现,
// 状态行与提示行照常(PRD:窄终端降级);宽度恰等于 logo 宽度不降级;宽度未知(0)按窄降级。
func TestRenderFrameNarrow(t *testing.T) {
	d := Data{Version: "1.2.3", Provider: "p", Model: "m", Mode: "ask"}
	narrow := RenderFrame(d, logoWidth-1)
	lines := strings.Split(strings.TrimSuffix(narrow, "\n"), "\n")
	want := []string{
		"devcode v1.2.3",
		"provider: p",
		"model:    m",
		"mode:     ask",
		"/config 查看配置 · Ctrl+C 中断回合",
	}
	if len(lines) != len(want) {
		t.Fatalf("窄终端应 %d 行,实际 %d 行:\n%s", len(want), len(lines), narrow)
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("窄终端第 %d 行: 期望 %q,实际 %q", i+1, w, lines[i])
		}
	}

	full := RenderFrame(d, logoWidth)
	if !strings.Contains(full, "  __| |") {
		t.Fatal("宽度恰等于 logo 宽度时不应降级")
	}
	if first := strings.Split(strings.TrimSuffix(RenderFrame(d, 0), "\n"), "\n")[0]; first != "devcode v1.2.3" {
		t.Fatalf("宽度未知应按窄终端降级,实际首行 %q", first)
	}
}
