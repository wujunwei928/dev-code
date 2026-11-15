package ui

import (
	"fmt"
	"strings"
)

// PlainBanner 渲染迁移前的纯文本横幅(非 TTY、--no-logo 的降级路径):
// 格式与迁移前逐字节一致,不含 ANSI 转义——管道/重定向的日志里不出现乱码。
// 可选字段(Config/Session/Warning/FirstRun)为空串时对应行不出现。
func PlainBanner(d Data) string {
	var b strings.Builder
	fmt.Fprintf(&b, "dev-code | provider: %s\n", d.Provider)
	fmt.Fprintf(&b, "          | model:    %s\n", d.Model)
	fmt.Fprintf(&b, "          | mode:     %s\n", d.Mode)
	if d.Config != "" {
		fmt.Fprintf(&b, "          | config:  %s\n", d.Config)
	}
	if d.Session != "" {
		fmt.Fprintf(&b, "          | session:  %s\n", d.Session)
	}
	if d.Warning != "" {
		fmt.Fprintf(&b, "          ⚠ %s\n", d.Warning)
	}
	if d.FirstRun != "" {
		fmt.Fprintf(&b, "          %s\n", d.FirstRun)
	}
	return b.String()
}
