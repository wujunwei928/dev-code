package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wujunwei928/dev-code/internal/config"
	"github.com/wujunwei928/dev-code/internal/repl"
)

func TestTerminalApproval_CancelThenNewPrompt(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	in := repl.NewInput(reader)
	defer in.Close()
	askee := &terminalAskee{in: in, out: io.Discard}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- askee.Confirm(ctx, "Write", nil) }()
	cancel()
	select {
	case approved := <-done:
		if approved {
			t.Fatal("cancelled prompt approved a tool")
		}
	case <-time.After(time.Second):
		t.Fatal("approval did not respond to cancellation")
	}
	// A late yes must still fail closed for the old cancelled prompt.
	go func() { _, _ = io.WriteString(writer, "yes\n") }()
	if askee.Confirm(ctx, "Write", nil) {
		t.Fatal("late input approved a cancelled prompt")
	}
	nextCtx, nextCancel := context.WithTimeout(context.Background(), time.Second)
	defer nextCancel()
	if line, err := in.ReadLine(nextCtx); err != nil || line != "yes" {
		t.Fatalf("late input was consumed by a cancelled prompt: %q, %v", line, err)
	}
	go func() { _, _ = io.WriteString(writer, "no\n") }()
	if askee.Confirm(nextCtx, "Write", nil) {
		t.Fatal("previous yes leaked into the new approval")
	}
}

func TestResolveResumePath(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"20260101-000000-aaaaaa.jsonl", "20260102-000000-bbbbbb.jsonl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 精确 id。
	path, err := resolveResumePath(dir, "20260101-000000-aaaaaa", false)
	if err != nil || filepath.Base(path) != "20260101-000000-aaaaaa.jsonl" {
		t.Fatalf("精确 id 解析: path=%q err=%v", path, err)
	}
	// 不存在的 id:报错并列出可用会话。
	_, err = resolveResumePath(dir, "nope", false)
	if err == nil || !strings.Contains(err.Error(), "20260101-000000-aaaaaa") {
		t.Fatalf("不存在 id 应列出可用会话: %v", err)
	}
	// 最近会话。
	path, err = resolveResumePath(dir, "", true)
	if err != nil || filepath.Base(path) != "20260102-000000-bbbbbb.jsonl" {
		t.Fatalf("最近会话解析: path=%q err=%v", path, err)
	}
	// 无可恢复会话。
	if _, err = resolveResumePath(t.TempDir(), "", true); err == nil || !strings.Contains(err.Error(), "没有可恢复") {
		t.Fatalf("无会话应报错: %v", err)
	}
	// 默认(空) → 新建。
	if path, err = resolveResumePath(dir, "", false); err != nil || path != "" {
		t.Fatalf("默认应新建会话: path=%q err=%v", path, err)
	}
}

func TestWorkdirWarning(t *testing.T) {
	abs, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	if warn := workdirWarning(".", abs); warn != "" {
		t.Fatalf("一致时不应警告: %q", warn)
	}
	warn := workdirWarning(".", `D:\other\repo`)
	if warn == "" || !strings.Contains(warn, "不一致") {
		t.Fatalf("不一致时应警告: %q", warn)
	}
}

// 行为:会话文件创建失败不退出——降级为内存会话并继续可用。
func TestOpenSessionDegradesWhenCreateFails(t *testing.T) {
	// workdir 指向普通文件,sessions 目录无法创建。
	tmp := t.TempDir()
	file := filepath.Join(tmp, "plainfile")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sess, store, resumed := openSession(config.Config{Workdir: file, Model: "m"}, "", false)
	if resumed || store != nil || sess == nil || sess.Len() != 0 {
		t.Fatalf("创建失败应降级内存会话: resumed=%v store=%v", resumed, store)
	}
	sess.AppendUser("hi")
	if sess.Len() != 1 {
		t.Fatalf("降级会话应可继续使用: %d", sess.Len())
	}
}
