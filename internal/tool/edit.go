package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// EditInput 是 Edit 工具的输入参数。
type EditInput struct {
	Path      string `json:"path" jsonschema:"description=要编辑的文件路径,required"`
	OldString string `json:"old_string" jsonschema:"description=要被替换的原文;必须在文件中唯一匹配,required"`
	NewString string `json:"new_string" jsonschema:"description=替换后的新文本,required"`
}

// EditTool 对文件做精确字符串替换(要求 old_string 唯一匹配,单次替换)。
type EditTool struct {
	workdir string
}

// NewEdit 构造 Edit 工具。
func NewEdit(workdir string) *EditTool {
	return &EditTool{workdir: workdir}
}

func (*EditTool) Name() string { return "Edit" }

func (*EditTool) Description() string {
	return "对文件做精确字符串替换。old_string 必须在文件中唯一匹配(零匹配或多匹配都报错),单次替换,适合安全修改现有代码。"
}

func (*EditTool) InputSchema() json.RawMessage { return SchemaFrom(EditInput{}) }

func (*EditTool) IsReadOnly(json.RawMessage) bool { return false }

func (t *EditTool) Run(ctx context.Context, params json.RawMessage) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	var in EditInput
	if err := json.Unmarshal(params, &in); err != nil {
		return ErrorResult(fmt.Sprintf("参数解析失败: %v", err)), nil
	}
	if in.Path == "" {
		return ErrorResult("path 不能为空"), nil
	}
	if in.OldString == "" {
		return ErrorResult("old_string 不能为空"), nil
	}
	if in.OldString == in.NewString {
		return ErrorResult("old_string 与 new_string 相同,无需替换"), nil
	}
	// 路径边界(读写分级):写操作越出工作目录在任何权限模式下都拒绝。
	if !withinWorkdir(t.workdir, in.Path) {
		return ErrorResult(fmt.Sprintf("拒绝编辑工作目录之外的路径 %q(工作目录 %q)。如确需修改工作目录外的文件,请提示用户手动处理", in.Path, t.workdir)), nil
	}
	path := resolvePath(t.workdir, in.Path)
	data, err := os.ReadFile(path)
	if err != nil {
		return ErrorResult(fmt.Sprintf("无法读取文件 %q: %v", in.Path, err)), nil
	}
	content := string(data)

	count := strings.Count(content, in.OldString)
	if count == 0 {
		return ErrorResult(fmt.Sprintf("old_string 在 %s 中未匹配", in.Path)), nil
	}
	if count > 1 {
		return ErrorResult(fmt.Sprintf("old_string 在 %s 中匹配 %d 处,要求唯一匹配", in.Path, count)), nil
	}

	newContent := strings.Replace(content, in.OldString, in.NewString, 1)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(path, []byte(newContent), 0o644); err != nil {
		return ErrorResult(fmt.Sprintf("无法写入文件 %q: %v", in.Path, err)), nil
	}
	return TextResult(fmt.Sprintf("已在 %s 中完成 1 处替换", in.Path)), nil
}
