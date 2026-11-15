package ui

import (
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// 行为:真彩终端下 logo 逐行 cyan→magenta 渐变(首行纯 cyan、末行纯 magenta),
// 版本行加粗。渲染器显式设置 truecolor profile 验证,不经真终端。
func TestFrameGradientTrueColor(t *testing.T) {
	r := newTestRenderer(termenv.TrueColor)
	frame := renderFrame(testData(), 100, r)
	lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
	if len(lines) != 13 {
		t.Fatalf("定格帧应 13 行,实际 %d:\n%s", len(lines), frame)
	}
	if !strings.Contains(lines[0], "\x1b[38;2;0;255;255m") {
		t.Fatalf("logo 首行应为 cyan 真彩前缀,实际 %q", lines[0])
	}
	if !strings.Contains(lines[3], "\x1b[38;2;255;0;255m") {
		t.Fatalf("logo 末行应为 magenta 真彩前缀,实际 %q", lines[3])
	}
	if !strings.Contains(lines[4], "\x1b[1m") {
		t.Fatalf("版本行应加粗,实际 %q", lines[4])
	}
}

// 行为:16 色终端下色彩由样式库自动降级——不再出现 truecolor 序列,但 logo 仍着色
// (降级链 truecolor→256→16→单色由 termenv/lipgloss 负责,本包无手工环境变量判断)。
func TestFrameColorDowngradesToANSI(t *testing.T) {
	r := newTestRenderer(termenv.ANSI)
	frame := renderFrame(testData(), 100, r)
	lines := strings.Split(strings.TrimSuffix(frame, "\n"), "\n")
	if strings.Contains(frame, "\x1b[38;2;") {
		t.Fatalf("ANSI 渲染器不应保留 truecolor 序列:\n%q", frame)
	}
	if !strings.Contains(lines[0], "\x1b[") || !strings.Contains(lines[3], "\x1b[") {
		t.Fatalf("ANSI 渲染器下 logo 首末行仍应着色:\n%q\n%q", lines[0], lines[3])
	}
}

// 行为:单色渲染器下帧文本无任何 ANSI 转义——色彩能力降级到无色的极端情况。
func TestFrameAsciiNoANSI(t *testing.T) {
	r := newTestRenderer(termenv.Ascii)
	frame := renderFrame(testData(), 100, r)
	if strings.Contains(frame, "\x1b") {
		t.Fatalf("Ascii 渲染器不应产生 ANSI 转义:\n%q", frame)
	}
}

// newTestRenderer 构造绑定丢弃输出、显式设置色彩 profile 的渲染器。
// 不经 WithProfile:非 TTY 输出上 EnvColorProfile 恒为 Ascii,会覆盖构造参数;
// SetColorProfile 是 lipgloss 提供的显式入口。
func newTestRenderer(p termenv.Profile) *lipgloss.Renderer {
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(p)
	return r
}
