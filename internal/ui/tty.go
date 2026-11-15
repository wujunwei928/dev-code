package ui

import (
	"os"

	isatty "github.com/mattn/go-isatty"
)

// IsTTY 运行时终端查询:文件 fd 是否终端(ioctl,不做环境变量猜测)。
func IsTTY(f *os.File) bool {
	return f != nil && isatty.IsTerminal(f.Fd())
}

// UseSplash 报告是否应播放欢迎定格帧:stdout 与 stdin 皆为终端且未指定 --no-logo;
// 任一非终端(管道/重定向/CI)降级为纯文本横幅(PRD:非 TTY 防护)。
func UseSplash(stdoutTTY, stdinTTY, noLogo bool) bool {
	return stdoutTTY && stdinTTY && !noLogo
}
