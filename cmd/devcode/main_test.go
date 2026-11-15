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

// 行为:项目配置路径 = 解析后工作目录下的 .devcode/config.toml,只查该目录一层,不向上遍历目录树。
func TestProjectConfigPath(t *testing.T) {
	if got := projectConfigPath("."); filepath.ToSlash(got) != ".devcode/config.toml" {
		t.Fatalf("当前目录: 期望 .devcode/config.toml,实际 %q", got)
	}
	got := projectConfigPath(filepath.Join("D:", "repos", "demo"))
	if want := filepath.Join("D:", "repos", "demo", ".devcode", "config.toml"); got != want {
		t.Fatalf("指定目录: 期望 %q,实际 %q", want, got)
	}
}

// 行为:workdir 解析跟随 DEV_CODE_WORKDIR,未设置时回落当前目录(.)
// (config.WorkdirFromEnv 是 config 包导出的唯一实现,项目配置发现位置跟随它)。
func TestWorkdirFromEnv(t *testing.T) {
	t.Setenv("DEV_CODE_WORKDIR", filepath.Join("D:", "repos", "demo"))
	if got := config.WorkdirFromEnv(); got != filepath.Join("D:", "repos", "demo") {
		t.Fatalf("应读取 DEV_CODE_WORKDIR,实际 %q", got)
	}
	t.Setenv("DEV_CODE_WORKDIR", "")
	if got := config.WorkdirFromEnv(); got != "." {
		t.Fatalf("未设置应回落当前目录,实际 %q", got)
	}
}

// 行为:横幅 config 行纯函数三态——两个文件都在显示「全局 + 项目」,仅其一显示单侧,
// 都不存在返回空串(不追加该行);语义是「文件已进入加载链」,逐项来源以 /config 为准。
func TestConfigBannerLine(t *testing.T) {
	cases := []struct {
		name          string
		global, proj bool
		want          string
	}{
		{"全局+项目", true, true, "          | config:  全局 + 项目"},
		{"仅全局", true, false, "          | config:  全局"},
		{"仅项目", false, true, "          | config:  项目"},
		{"都没有", false, false, ""},
	}
	for _, tc := range cases {
		if got := configBannerLine(tc.global, tc.proj); got != tc.want {
			t.Errorf("%s: 期望 %q,实际 %q", tc.name, tc.want, got)
		}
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
