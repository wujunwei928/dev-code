package tool

import "path/filepath"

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
