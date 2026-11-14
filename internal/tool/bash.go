package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	bashDefaultTimeoutSec = 120       // 默认超时(秒)
	bashMaxOutputBytes    = 30 * 1024 // 单个流(stdout/stderr)截断阈值
)

// BashInput 是 Bash 工具的输入参数。
type BashInput struct {
	Command string `json:"command" jsonschema:"description=要执行的 shell 命令(Windows 使用 PowerShell,其他平台使用 sh),required"`
	Timeout *int   `json:"timeout,omitempty" jsonschema:"description=超时秒数;默认 120"`
}

// BashTool 在工作目录执行 shell 命令,捕获 stdout/stderr/exit code。
type BashTool struct {
	workdir string
}

// NewBash 构造一个在 workdir 下执行命令的 Bash 工具。
func NewBash(workdir string) *BashTool {
	return &BashTool{workdir: workdir}
}

func (*BashTool) Name() string { return "Bash" }

func (*BashTool) Description() string {
	return "在工作目录执行 " + shellName + " 命令,返回 stdout/stderr/exit code。命令失败(非零 exit)标记为错误;支持超时与取消。"
}

func (*BashTool) InputSchema() json.RawMessage { return SchemaFrom(BashInput{}) }

// IsReadOnly(命令分级)与硬拒绝表见 bashgate.go。

func (t *BashTool) Run(ctx context.Context, params json.RawMessage) (Result, error) {
	var in BashInput
	if err := json.Unmarshal(params, &in); err != nil {
		return ErrorResult(fmt.Sprintf("参数解析失败: %v", err)), nil
	}
	if strings.TrimSpace(in.Command) == "" {
		return ErrorResult("command 不能为空"), nil
	}
	// 硬拒绝表:灾难命令在任何权限模式下都不执行,不启动进程。
	if reason := bashHardDenyReason(in.Command); reason != "" {
		return ErrorResult(formatBashHardDeny(reason, in.Command)), nil
	}
	timeout := bashDefaultTimeoutSec
	if in.Timeout != nil && *in.Timeout > 0 {
		timeout = *in.Timeout
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	cmd := shellCommand(runCtx, in.Command)
	if t.workdir != "" {
		cmd.Dir = t.workdir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	interrupted := runCtx.Err() != nil // 自身超时或被 parent ctx 取消(如 Agent 中断)

	exitCode := 0
	isError := false
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
		isError = true
	}

	// 超时/中断:拼上已捕获的部分输出,便于 Agent 据此自愈(而非丢弃)。
	if interrupted {
		hint := fmt.Sprintf("命令被中断(超时 %ds 或手动取消)", timeout)
		return ErrorResult(formatBashOutput(stdout.Bytes(), stderr.Bytes(), exitCode) + "\n⚠ " + hint), nil
	}

	res := TextResult(formatBashOutput(stdout.Bytes(), stderr.Bytes(), exitCode))
	res.IsError = isError // 非零 exit:命令失败,回灌为错误供 Agent 自愈
	return res, nil
}

// formatBashOutput 组合 stdout/stderr/exit code,超长输出截断。
func formatBashOutput(stdout, stderr []byte, exitCode int) string {
	so := truncateBytes(stdout, bashMaxOutputBytes)
	se := truncateBytes(stderr, bashMaxOutputBytes)
	var b strings.Builder
	if len(so) > 0 {
		b.WriteString("stdout:\n")
		b.Write(so)
		if so[len(so)-1] != '\n' {
			b.WriteByte('\n')
		}
	}
	if len(se) > 0 {
		b.WriteString("stderr:\n")
		b.Write(se)
		if se[len(se)-1] != '\n' {
			b.WriteByte('\n')
		}
	}
	fmt.Fprintf(&b, "exit code: %d", exitCode)
	return b.String()
}

// truncateBytes 把超过 max 的字节流截断并追加提示。
func truncateBytes(b []byte, max int) []byte {
	if len(b) <= max {
		return b
	}
	out := make([]byte, 0, max+len("\n...[输出已截断]..."))
	out = append(out, b[:max]...)
	out = append(out, []byte("\n...[输出已截断]...")...)
	return out
}
