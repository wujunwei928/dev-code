package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// readMaxLines 限制单次 Read 输出的最大行数,避免大文件全量灌入上下文。
const readMaxLines = 2000

// ReadInput 是 Read 工具的输入参数。
type ReadInput struct {
	Path   string `json:"path" jsonschema:"description=要读取的文件路径(相对工作目录或绝对路径),required"`
	Offset *int   `json:"offset,omitempty" jsonschema:"description=起始行号(从 1 开始);默认 1"`
	Limit  *int   `json:"limit,omitempty" jsonschema:"description=读取的最大行数;默认读至文件末尾"`
}

// ReadTool 读取文件内容,按行号输出,支持 offset/limit 读取指定范围。
type ReadTool struct {
	workdir string
}

// NewRead 构造一个相对路径解析到 workdir 的 Read 工具。
func NewRead(workdir string) *ReadTool {
	return &ReadTool{workdir: workdir}
}

func (*ReadTool) Name() string { return "Read" }

func (*ReadTool) Description() string {
	return "读取文件内容并按行号输出。可指定 offset(起始行,1-based)与 limit(行数)读取指定范围,适合高效查看大文件。"
}

func (*ReadTool) InputSchema() json.RawMessage { return SchemaFrom(ReadInput{}) }

// IsReadOnly 感知路径边界:工作目录内只读;越界返回 false(ask 模式下触发用户确认)。
func (t *ReadTool) IsReadOnly(params json.RawMessage) bool {
	var in ReadInput
	if err := json.Unmarshal(params, &in); err != nil {
		return false // 参数无法解析时按非只读处理(保守侧)
	}
	return withinWorkdir(t.workdir, in.Path)
}

func (t *ReadTool) Run(_ context.Context, params json.RawMessage) (Result, error) {
	var in ReadInput
	if err := json.Unmarshal(params, &in); err != nil {
		return ErrorResult(fmt.Sprintf("参数解析失败: %v", err)), nil
	}
	if in.Path == "" {
		return ErrorResult("path 不能为空"), nil
	}
	data, err := os.ReadFile(resolvePath(t.workdir, in.Path))
	if err != nil {
		return ErrorResult(fmt.Sprintf("无法读取文件 %q: %v", in.Path, err)), nil
	}
	lines := splitLines(string(data))
	start, count := readRange(len(lines), in.Offset, in.Limit)
	end := min(start+count, len(lines))
	var b strings.Builder
	for i := start; i < end; i++ {
		fmt.Fprintf(&b, "%6d\t%s\n", i+1, lines[i])
	}
	return TextResult(strings.TrimRight(b.String(), "\n")), nil
}

// splitLines 按 \n 拆分(兼容 \r\n / \r),去掉末尾因换行产生的空元素。
func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// readRange 依据 offset/limit 计算 0-based 起始行 start 与读取行数 count。
func readRange(total int, offset, limit *int) (start, count int) {
	start = 0
	if offset != nil && *offset > 1 {
		start = *offset - 1
	}
	start = min(start, total)
	count = total - start
	if limit != nil && *limit > 0 && *limit < count {
		count = *limit
	}
	if count > readMaxLines {
		count = readMaxLines
	}
	return start, count
}
