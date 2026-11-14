package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const grepMaxOutputBytes = 30 * 1024

// GrepInput 是 Grep 工具的输入参数。
type GrepInput struct {
	Pattern string `json:"pattern" jsonschema:"description=正则表达式(ripgrep 解析),required"`
	Path    string `json:"path,omitempty" jsonschema:"description=搜索的目录或文件(相对工作目录);默认工作目录"`
	Glob    string `json:"glob,omitempty" jsonschema:"description=文件名 glob 过滤(如 *.go)"`
}

// GrepTool 基于 ripgrep 搜索代码,返回带行号的匹配。
type GrepTool struct {
	workdir string
}

// NewGrep 构造一个在 workdir 下搜索的 Grep 工具。
func NewGrep(workdir string) *GrepTool {
	return &GrepTool{workdir: workdir}
}

func (*GrepTool) Name() string { return "Grep" }

func (*GrepTool) Description() string {
	return "用 ripgrep 搜索代码。支持正则模式与文件名 glob 过滤,返回带行号的匹配。"
}

func (*GrepTool) InputSchema() json.RawMessage { return SchemaFrom(GrepInput{}) }

// IsReadOnly 感知路径边界:默认搜索工作目录(path 为空)与界内路径只读;
// 越界返回 false(ask 模式下触发用户确认)。
func (t *GrepTool) IsReadOnly(params json.RawMessage) bool {
	var in GrepInput
	if err := json.Unmarshal(params, &in); err != nil {
		return false // 参数无法解析时按非只读处理(保守侧)
	}
	return withinWorkdir(t.workdir, in.Path)
}

func (t *GrepTool) Run(ctx context.Context, params json.RawMessage) (Result, error) {
	var in GrepInput
	if err := json.Unmarshal(params, &in); err != nil {
		return ErrorResult(fmt.Sprintf("参数解析失败: %v", err)), nil
	}
	if in.Pattern == "" {
		return ErrorResult("pattern 不能为空"), nil
	}
	searchPath := in.Path
	if searchPath == "" {
		searchPath = "."
	}
	args := []string{"--line-number", "--no-heading", "--color=never", "-e", in.Pattern}
	if in.Glob != "" {
		args = append(args, "--glob", in.Glob)
	}
	args = append(args, searchPath)

	cmd := exec.CommandContext(ctx, "rg", args...)
	if t.workdir != "" {
		cmd.Dir = t.workdir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	var exitErr *exec.ExitError
	switch {
	case err == nil:
		// 有匹配,落出 stdout。
	case errors.As(err, &exitErr) && exitErr.ExitCode() == 1:
		return TextResult("无匹配"), nil // rg exit 1 = 无匹配,属正常
	case errors.As(err, &exitErr):
		return ErrorResult(fmt.Sprintf("ripgrep 执行失败(exit %d): %s", exitErr.ExitCode(), strings.TrimSpace(stderr.String()))), nil
	default:
		return ErrorResult(fmt.Sprintf("ripgrep 不可用或启动失败: %v", err)), nil
	}

	out := string(truncateBytes(stdout.Bytes(), grepMaxOutputBytes))
	return TextResult(strings.TrimRight(out, "\n")), nil
}
