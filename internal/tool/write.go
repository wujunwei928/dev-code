package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// WriteInput 是 Write 工具的输入参数。
type WriteInput struct {
	Path    string `json:"path" jsonschema:"description=要写入的文件路径(相对工作目录或绝对),required"`
	Content string `json:"content" jsonschema:"description=文件完整内容(将整体覆盖现有内容),required"`
}

// WriteTool 创建新文件或整体覆盖已有文件。
type WriteTool struct {
	workdir string
}

// NewWrite 构造一个相对路径解析到 workdir 的 Write 工具。
func NewWrite(workdir string) *WriteTool {
	return &WriteTool{workdir: workdir}
}

func (*WriteTool) Name() string { return "Write" }

func (*WriteTool) Description() string {
	return "创建新文件或整体覆盖已有文件(写入完整内容)。会自动创建不存在的父目录。"
}

func (*WriteTool) InputSchema() json.RawMessage { return SchemaFrom(WriteInput{}) }

func (*WriteTool) IsReadOnly(json.RawMessage) bool { return false }

func (t *WriteTool) Run(ctx context.Context, params json.RawMessage) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	var in WriteInput
	if err := json.Unmarshal(params, &in); err != nil {
		return ErrorResult(fmt.Sprintf("参数解析失败: %v", err)), nil
	}
	if in.Path == "" {
		return ErrorResult("path 不能为空"), nil
	}
	// 路径边界(读写分级):写操作越出工作目录在任何权限模式下都拒绝,
	// 且必须在 MkdirAll 之前,避免在工作目录外创建目录。
	if !withinWorkdir(t.workdir, in.Path) {
		return ErrorResult(fmt.Sprintf("拒绝写入工作目录之外的路径 %q(工作目录 %q)。如确需修改工作目录外的文件,请提示用户手动处理", in.Path, t.workdir)), nil
	}
	path := resolvePath(t.workdir, in.Path)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return ErrorResult(fmt.Sprintf("无法创建目录: %v", err)), nil
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(path, []byte(in.Content), 0o644); err != nil {
		return ErrorResult(fmt.Sprintf("无法写入文件 %q: %v", in.Path, err)), nil
	}
	return TextResult(fmt.Sprintf("已写入 %s(%d 字节)", in.Path, len(in.Content))), nil
}
