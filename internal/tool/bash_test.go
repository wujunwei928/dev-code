package tool

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func commandForOS(unix, windows string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return unix
}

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
	res, _ := NewBash(dir).Run(context.Background(), mustJSON(t, BashInput{Command: commandForOS("pwd", "(Get-Location).Path")}))
	if !strings.Contains(res.Text, dir) {
		t.Errorf("应在 workdir 执行,stdout 应含 %q,实际 %q", dir, res.Text)
	}
}

// 行为:超时返回错误提示。
func TestBash_Timeout(t *testing.T) {
	timeout := 1
	res, err := NewBash(t.TempDir()).Run(context.Background(), mustJSON(t, BashInput{Command: commandForOS("sleep 5", "Start-Sleep -Seconds 5"), Timeout: &timeout}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Text, "超时") {
		t.Errorf("超时应返回 IsError 提示,实际 %+v", res)
	}
}

// 行为:超长输出被截断。
func TestBash_LongOutputTruncated(t *testing.T) {
	res, err := NewBash(t.TempDir()).Run(context.Background(), mustJSON(t, BashInput{Command: commandForOS("yes x | head -c 60000", "[Console]::Write(('x' * 60000))")}))
	if err != nil || res.IsError {
		t.Fatalf("失败: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Text, "截断") {
		t.Errorf("超长输出应截断提示,实际长度 %d", len(res.Text))
	}
}

// 行为:parent ctx 取消时(Agent 中断的真实路径)快速返回、不阻塞、标记错误。
// 这是 Issue 05 "中断 Turn" 的关键覆盖,堵住进程组未隔离导致的回归。
func TestBash_ParentCtxCancelReturns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	res, err := NewBash(t.TempDir()).Run(ctx, mustJSON(t, BashInput{Command: commandForOS("sleep 30", "Start-Sleep -Seconds 30")}))
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("ctx 取消后应快速返回(<2s),实际 %v(进程组可能未隔离)", elapsed)
	}
	if !res.IsError {
		t.Errorf("被中断应 IsError,实际 %+v", res)
	}
	if !strings.Contains(res.Text, "中断") {
		t.Errorf("应提示被中断,实际 %q", res.Text)
	}
}

// The helper is a real descendant of the shell. A surviving child would modify a
// file after the tool returned, even if the shell itself was successfully killed.
func TestShellChildProcess(t *testing.T) {
	if os.Getenv("DEV_CODE_SHELL_HELPER") != "1" {
		return
	}
	args := os.Args[len(os.Args)-2:]
	if err := os.WriteFile(args[0], []byte("ready"), 0o600); err != nil {
		os.Exit(2)
	}
	time.Sleep(time.Second)
	_ = os.WriteFile(args[1], []byte("survived"), 0o600)
	os.Exit(0)
}

func TestBash_CancelKillsDescendant(t *testing.T) {
	t.Setenv("DEV_CODE_SHELL_HELPER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	marker := filepath.Join(dir, "survived")
	quote := func(s string) string {
		if runtime.GOOS == "windows" {
			return "'" + strings.ReplaceAll(s, "'", "''") + "'"
		}
		return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
	}
	command := quote(exe) + " " + quote("-test.run=^TestShellChildProcess$") + " " + quote(ready) + " " + quote(marker)
	if runtime.GOOS == "windows" {
		command = "& " + command
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan Result, 1)
	input := mustJSON(t, BashInput{Command: command})
	go func() {
		res, _ := NewBash(dir).Run(ctx, input)
		done <- res
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case res := <-done:
			t.Fatalf("shell returned before child started: %s", res.Text)
		case <-deadline.C:
			t.Fatal("child did not start")
		case <-ticker.C:
		}
	}
	cancel()
	select {
	case res := <-done:
		if !res.IsError {
			t.Fatal("cancelled shell must report failure")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shell did not stop after cancellation")
	}
	// Wait beyond the child's delayed write to distinguish tree cancellation from
	// merely returning early while leaving the descendant alive.
	time.Sleep(1100 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("child survived shell cancellation: %v", err)
	}
}
