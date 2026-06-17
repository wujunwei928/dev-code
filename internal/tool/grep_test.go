package tool

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 行为:返回带行号的匹配。
func TestGrep_MatchesWithLineNumbers(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package main\n\nfunc foo() {}\nfunc bar() {}\n"), 0o644)
	res, err := NewGrep(dir).Run(context.Background(), mustJSON(t, GrepInput{Pattern: "func"}))
	if err != nil || res.IsError {
		t.Fatalf("失败: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Text, "foo") || !strings.Contains(res.Text, "bar") {
		t.Errorf("应匹配 foo 与 bar,实际 %q", res.Text)
	}
	if !strings.Contains(res.Text, ":3:") || !strings.Contains(res.Text, ":4:") {
		t.Errorf("应含行号(文件:行号:内容),实际 %q", res.Text)
	}
}

// 行为:无匹配时返回正常提示(非错误)。
func TestGrep_NoMatch(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package main\n"), 0o644)
	res, err := NewGrep(dir).Run(context.Background(), mustJSON(t, GrepInput{Pattern: "不存在XYZ"}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if res.IsError {
		t.Errorf("无匹配不应 IsError,实际 %q", res.Text)
	}
	if !strings.Contains(res.Text, "无匹配") {
		t.Errorf("无匹配应提示,实际 %q", res.Text)
	}
}

// 行为:glob 过滤文件类型。
func TestGrep_GlobFilter(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("target\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("target\n"), 0o644)
	res, _ := NewGrep(dir).Run(context.Background(), mustJSON(t, GrepInput{Pattern: "target", Glob: "*.go"}))
	if !strings.Contains(res.Text, "a.go") {
		t.Errorf("应匹配 .go 文件,实际 %q", res.Text)
	}
	if strings.Contains(res.Text, "b.txt") {
		t.Errorf("glob 应过滤掉 .txt,实际 %q", res.Text)
	}
}

// 行为:支持正则。
func TestGrep_Regex(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("foo123\nbar456\nfoo789\n"), 0o644)
	res, _ := NewGrep(dir).Run(context.Background(), mustJSON(t, GrepInput{Pattern: `foo\d+`}))
	if !strings.Contains(res.Text, "foo123") || !strings.Contains(res.Text, "foo789") {
		t.Errorf("正则应匹配 foo123/foo789,实际 %q", res.Text)
	}
	if strings.Contains(res.Text, "bar456") {
		t.Errorf("不应匹配 bar456,实际 %q", res.Text)
	}
}
