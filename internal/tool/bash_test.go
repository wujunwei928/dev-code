package tool

import (
	"context"
	"strings"
	"testing"
)

// 行为:返回 stdout 与 exit code 0。
func TestBash_StdoutAndExitZero(t *testing.T) {
	res, err := NewBash(t.TempDir()).Run(context.Background(), mustJSON(t, BashInput{Command: "echo hello"}))
	if err != nil || res.IsError {
		t.Fatalf("失败: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Text, "hello") {
		t.Errorf("应含 stdout 'hello',实际 %q", res.Text)
	}
	if !strings.Contains(res.Text, "exit code: 0") {
		t.Errorf("应含 exit code 0,实际 %q", res.Text)
	}
}

// 行为:非零 exit 标记为错误(供 Agent 自愈)。
func TestBash_NonZeroExitIsError(t *testing.T) {
	res, err := NewBash(t.TempDir()).Run(context.Background(), mustJSON(t, BashInput{Command: "exit 3"}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if !res.IsError {
		t.Errorf("非零 exit 应 IsError,实际 %+v", res)
	}
	if !strings.Contains(res.Text, "exit code: 3") {
		t.Errorf("应含 exit code 3,实际 %q", res.Text)
	}
}

// 行为:命令在 workdir 下执行。
func TestBash_WorkingDir(t *testing.T) {
	dir := t.TempDir()
	res, _ := NewBash(dir).Run(context.Background(), mustJSON(t, BashInput{Command: "pwd"}))
	if !strings.Contains(res.Text, dir) {
		t.Errorf("应在 workdir 执行,stdout 应含 %q,实际 %q", dir, res.Text)
	}
}

// 行为:超时返回错误提示。
func TestBash_Timeout(t *testing.T) {
	timeout := 1
	res, err := NewBash(t.TempDir()).Run(context.Background(), mustJSON(t, BashInput{Command: "sleep 5", Timeout: &timeout}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Text, "超时") {
		t.Errorf("超时应返回 IsError 提示,实际 %+v", res)
	}
}

// 行为:超长输出被截断。
func TestBash_LongOutputTruncated(t *testing.T) {
	res, err := NewBash(t.TempDir()).Run(context.Background(), mustJSON(t, BashInput{Command: "yes x | head -c 60000"}))
	if err != nil || res.IsError {
		t.Fatalf("失败: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Text, "截断") {
		t.Errorf("超长输出应截断提示,实际长度 %d", len(res.Text))
	}
}
