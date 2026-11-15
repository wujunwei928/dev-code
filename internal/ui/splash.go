// Package ui 承载启动欢迎画面:TTY 下经 bubbletea 渲染定格帧(logo 渐变、窄终端降级),
// 非 TTY/降级路径提供现有格式的纯文本横幅。REPL 主体不感知本包,零改动。
package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Data 欢迎画面的信息载体,定格帧与纯文本横幅共用;可选字段为空串时对应行不显示。
// 由 cmd 层从配置与会话装配,本包不依赖 config/session,保持 TUI 层独立。
type Data struct {
	Version  string // 构建版本(ldflags 注入,默认 dev)
	Provider string // API 端点
	Model    string // 模型名
	Mode     string // 权限模式
	Config   string // 配置加载情况(「全局 + 项目」等);空串省略该行
	Session  string // 会话行(id / 已恢复 / 内存降级);空串省略该行
	Warning  string // 工作目录不一致警告;空串省略该行
	FirstRun string // 首次运行模板生成提示;空串省略该行
}

// logoGlyphs 组成 devcode 字样的字形:每列一个字形,4 行等高、每行等宽(含留白)。
// 拼接后 46 列,作为窄终端降级的宽度阈值(PRD: 约 40 列小型字体)。
var logoGlyphs = [][]string{
	{"     _ ", "  __| |", " / _` |", " \\__,_|"},   // d
	{"      ", "  ___ ", " / _ \\", " \\___/"},      // e
	{"       ", "__  __ ", "\\ \\/ / ", " \\__/  "}, // v
	{"       ", "  ___  ", " / __| ", " \\___| "},   // c
	{"  ___ ", " / _ \\", "| (_) |", " \\___/"},     // o
	{"     _ ", "  __| |", " / _` |", " \\__,_|"},   // d
	{"      ", "  ___ ", " / _ \\", " \\___/"},      // e
}

// logoLines 是拼接完成的 logo 文本行,包初始化时由字形拼装一次。
var logoLines = joinGlyphs(logoGlyphs)

// joinGlyphs 把等高字形横向拼接成完整 logo 文本行;行尾留白裁掉,不影响终端显示。
func joinGlyphs(glyphs [][]string) []string {
	lines := make([]string, len(glyphs[0]))
	for _, g := range glyphs {
		for i := range lines {
			lines[i] += g[i]
		}
	}
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return lines
}

// logoWidth 是 logo 的显示宽度(取各行裁尾后的最长行宽),终端宽度小于该值时降级为单行纯文本。
var logoWidth = func() int {
	w := 0
	for _, line := range logoLines {
		if len(line) > w {
			w = len(line)
		}
	}
	return w
}()

// hintLine 定格帧提示行文案(PRD 固定:查看配置与中断回合)。
const hintLine = "/config 查看配置 · Ctrl+C 中断回合"

// RenderFrame 渲染定格帧文本(经 lipgloss 默认渲染器,绑定 stdout):
// width 为终端宽度(0 视为未知,按窄终端处理)。宽度足够时输出 logo + 版本行 +
// 状态行 + 提示行;过窄时 logo 降级为单行纯文本,其余状态行照常(PRD:窄终端降级)。
// 以 \n 结尾——bubbletea 退出只擦除光标所在一行,尾随空行保证定格帧完整保留在提示符上方。
func RenderFrame(d Data, width int) string {
	return renderFrame(d, width, lipgloss.DefaultRenderer())
}

// renderFrame 是定格帧的实际渲染:样式经传入渲染器生成,色彩能力由渲染器按其绑定
// 终端自动降级(truecolor→256→16→单色),本包不做手工环境变量判断。
func renderFrame(d Data, width int, r *lipgloss.Renderer) string {
	var b strings.Builder
	for _, line := range frameLines(d, width, r, "") {
		b.WriteString(line + "\n")
	}
	return b.String()
}

// frameLines 组成画面的逐行文本(已带样式,不含行尾换行):帧头(logo + 版本行,
// 窄终端降级为单行纯文本)+ 状态行 + 提示行。reveal 动画按该行序逐行浮现;
// pendingSessionLine 非空时占据会话行位置(恢复进行中的 spinner 行)。
func frameLines(d Data, width int, r *lipgloss.Renderer, pendingSessionLine string) []string {
	lines := frameHeadLines(d, width, r)
	lines = append(lines, statusLines(d, pendingSessionLine)...)
	lines = append(lines, r.NewStyle().Faint(true).Render(hintLine))
	return lines
}

// frameHeadLines 组成帧头的逐行文本:logo 渐变 + 版本行,窄终端降级为单行纯文本。
// 帧头行序的单点定义——frameLines 与 sessionSlotIndex 共用,行序调整时下标自动跟随。
func frameHeadLines(d Data, width int, r *lipgloss.Renderer) []string {
	if width < logoWidth {
		// 窄终端:帧头降级为单行纯文本(无样式),状态行照常。
		return []string{"devcode v" + d.Version}
	}
	lines := make([]string, 0, len(logoLines)+1)
	for i, line := range logoLines {
		lines = append(lines, gradientStyle(r, i).Render(line))
	}
	return append(lines, r.NewStyle().Bold(true).Render("devcode v"+d.Version))
}

// statusLines 拼装状态行(无样式):provider/model/mode 固定,config/session/警告/
// 首跑提示可选。session 有值时输出会话行,否则 pendingSessionLine 非空时以其占位
// (并行恢复未完成时浮现的 spinner 行);两者都空则该位置不出现行。
func statusLines(d Data, pendingSessionLine string) []string {
	lines := statusPrefixLines(d)
	switch {
	case d.Session != "":
		lines = append(lines, "session:  "+d.Session)
	case pendingSessionLine != "":
		lines = append(lines, pendingSessionLine)
	}
	if d.Warning != "" {
		lines = append(lines, "⚠ "+d.Warning)
	}
	if d.FirstRun != "" {
		lines = append(lines, d.FirstRun)
	}
	return lines
}

// statusPrefixLines 是会话行之前的状态行:provider/model/mode 固定三行 + config 行
// (存在时)。行序的单点定义——statusLines 与 sessionSlotIndex 共用,
// sessionSlotIndex 以其长度派生会话行下标,行序调整时下标自动跟随。
func statusPrefixLines(d Data) []string {
	lines := []string{
		"provider: " + d.Provider,
		"model:    " + d.Model,
		"mode:     " + d.Mode,
	}
	if d.Config != "" {
		lines = append(lines, "config:   "+d.Config)
	}
	return lines
}

// gradientStyle 生成 logo 第 i 行的 cyan→magenta 渐变前景色(按行线性插值,
// 首行 #00FFFF、末行 #FF00FF)。
func gradientStyle(r *lipgloss.Renderer, i int) lipgloss.Style {
	t := float64(i) / float64(len(logoLines)-1)
	return r.NewStyle().Foreground(lipgloss.Color(fmt.Sprintf("#%02X%02XFF",
		uint8(math.Round(255*t)), uint8(math.Round(255*(1-t))))))
}

// sessionSlotIndex 返回会话行(及恢复中的 spinner 行)在画面行列表中的下标。
// 下标由行序派生:帧头行数(frameHeadLines)+ 会话行之前的状态行数(statusPrefixLines),
// 与 frameLines/statusLines 共用同一份行序定义,行序调整时下标自动跟随、不再平行漂移。
// 动画在会话行异步出现时用它判定是否需要推进 reveal 前沿。
func sessionSlotIndex(d Data, width int) int {
	return len(frameHeadLines(d, width, lipgloss.DefaultRenderer())) +
		len(statusPrefixLines(d))
}
