package tool

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 行为:withinWorkdir 判定相对路径、界内绝对路径在边界内;../ 逃逸与外部绝对路径在边界外。
func TestWithinWorkdir(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"相对路径", "a.txt", true},
		{"嵌套相对路径", "sub/deep/a.txt", true},
		{"界内绝对路径", filepath.Join(dir, "a.txt"), true},
		{"工作目录本身", dir, true},
		{"空路径视为工作目录", "", true},
		{"相对逃逸", "../a.txt", false},
		{"多层相对逃逸", "sub/../../a.txt", false},
		{"外部绝对路径", filepath.Join(filepath.Dir(dir), "outside.txt"), false},
	}
	for _, tc := range cases {
		if got := withinWorkdir(dir, tc.path); got != tc.want {
			t.Errorf("%s: withinWorkdir(%q) 期望 %v,实际 %v", tc.name, tc.path, tc.want, got)
		}
	}
}

// 行为:workdir 为空(未限定工作目录)时不设边界。
func TestWithinWorkdir_EmptyWorkdir(t *testing.T) {
	if !withinWorkdir("", "/任意/路径") {
		t.Error("workdir 为空应恒为 true")
	}
}

// 行为:Windows 路径大小写不敏感,大小写差异不产生误判。
func TestWithinWorkdir_WindowsCaseFold(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅 Windows")
	}
	dir := t.TempDir()
	if !withinWorkdir(dir, strings.ToLower(filepath.Join(dir, "A.TXT"))) {
		t.Errorf("大小写折叠后界内路径应判定为边界内: %s", dir)
	}
}

// 行为:Write 拒绝工作目录外的绝对路径,且不创建外部文件与目录。
func TestWrite_RejectsOutsideWorkdir(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(filepath.Dir(dir), "outside", "x.txt")
	res, err := NewWrite(dir).Run(context.Background(), mustJSON(t, WriteInput{Path: outside, Content: "x"}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Text, "工作目录之外") {
		t.Fatalf("越界写入应拒绝并说明边界,实际: %+v", res)
	}
	if _, statErr := os.Stat(filepath.Dir(outside)); !os.IsNotExist(statErr) {
		t.Error("不应在工作目录外创建目录")
	}
}

// 行为:Write 拒绝相对路径逃逸(../)。
func TestWrite_RejectsRelativeEscape(t *testing.T) {
	dir := t.TempDir()
	res, _ := NewWrite(dir).Run(context.Background(), mustJSON(t, WriteInput{Path: "../escape.txt", Content: "x"}))
	if !res.IsError {
		t.Fatalf("相对逃逸应拒绝,实际: %+v", res)
	}
	if _, statErr := os.Stat(filepath.Join(filepath.Dir(dir), "escape.txt")); !os.IsNotExist(statErr) {
		t.Error("逃逸目标文件不应被创建")
	}
}

// 行为:Edit 拒绝工作目录外的路径,外部文件内容不变。
func TestEdit_RejectsOutsideWorkdir(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(filepath.Dir(dir), "outside.txt")
	os.WriteFile(outside, []byte("原文"), 0o644)

	res, err := NewEdit(dir).Run(context.Background(), mustJSON(t, EditInput{
		Path: outside, OldString: "原文", NewString: "篡改",
	}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Text, "工作目录之外") {
		t.Fatalf("越界编辑应拒绝并说明边界,实际: %+v", res)
	}
	got, _ := os.ReadFile(outside)
	if string(got) != "原文" {
		t.Errorf("外部文件不应被修改,实际 %q", string(got))
	}
}

// 行为:Read 的只读判定感知路径边界——界内 true、越界 false。
func TestRead_IsReadOnlyAwareOfWorkdir(t *testing.T) {
	dir := t.TempDir()
	read := NewRead(dir)
	if !read.IsReadOnly(mustJSON(t, ReadInput{Path: "a.txt"})) {
		t.Error("界内路径应为只读")
	}
	if read.IsReadOnly(mustJSON(t, ReadInput{Path: filepath.Join(filepath.Dir(dir), "x.txt")})) {
		t.Error("越界路径应为非只读(ask 模式触发确认)")
	}
}

// 行为:Grep 的只读判定感知路径边界——默认(工作目录)与界内 true、越界 false。
func TestGrep_IsReadOnlyAwareOfWorkdir(t *testing.T) {
	dir := t.TempDir()
	grep := NewGrep(dir)
	if !grep.IsReadOnly(mustJSON(t, GrepInput{Pattern: "x"})) {
		t.Error("默认搜索工作目录应为只读")
	}
	if !grep.IsReadOnly(mustJSON(t, GrepInput{Pattern: "x", Path: "sub"})) {
		t.Error("界内路径应为只读")
	}
	if grep.IsReadOnly(mustJSON(t, GrepInput{Pattern: "x", Path: filepath.Join(filepath.Dir(dir), "x")})) {
		t.Error("越界路径应为非只读")
	}
}
