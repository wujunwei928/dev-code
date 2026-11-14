package tool

import (
	"os"
	"path/filepath"
	"strings"
)

// resolvePath 把相对路径解析到 workdir 下;绝对路径原样返回。
// 供 Read/Write/Edit 等文件类工具统一处理路径。
func resolvePath(workdir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	if workdir == "" {
		return p
	}
	return filepath.Join(workdir, p)
}

// withinWorkdir 报告参数路径解析后是否位于 workdir 边界内(含 workdir 本身)。
// workdir 为空表示未限定工作目录,恒为 true(不设边界)。
// 判定基于 Clean+Rel,不解析 symlink——已知限制:路径边界防御的是模型跑偏,
// 不是恶意对抗。Windows 路径大小写不敏感,比较前统一折叠。
func withinWorkdir(workdir, p string) bool {
	if workdir == "" {
		return true
	}
	wd, err := filepath.Abs(workdir)
	if err != nil {
		return false
	}
	target, err := filepath.Abs(resolvePath(workdir, p))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(foldCase(wd), foldCase(target))
	if err != nil {
		return false // 如 Windows 上卷名不同
	}
	rel = filepath.ToSlash(rel)
	return rel != ".." && !strings.HasPrefix(rel, "../")
}

// foldCase 在 Windows(路径大小写不敏感)把路径折叠为小写;其他平台原样返回。
func foldCase(p string) string {
	if os.PathSeparator == '\\' {
		return strings.ToLower(p)
	}
	return p
}
