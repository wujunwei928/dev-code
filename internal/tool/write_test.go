package tool

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// 行为:写入新文件,内容正确。
func TestWrite_CreatesNewFile(t *testing.T) {
	dir := t.TempDir()
	res, err := NewWrite(dir).Run(context.Background(), mustJSON(t, WriteInput{Path: "new.txt", Content: "hello"}))
	if err != nil || res.IsError {
		t.Fatalf("写入失败: err=%v res=%+v", err, res)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "new.txt"))
	if string(got) != "hello" {
		t.Errorf("文件内容期望 hello,实际 %q", string(got))
	}
}

// 行为:整体覆盖已有文件。
func TestWrite_OverwritesExisting(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("旧内容更长"), 0o644)
	NewWrite(dir).Run(context.Background(), mustJSON(t, WriteInput{Path: "f.txt", Content: "新"}))
	got, _ := os.ReadFile(filepath.Join(dir, "f.txt"))
	if string(got) != "新" {
		t.Errorf("应整体覆盖为 '新',实际 %q", string(got))
	}
}

// 行为:自动创建不存在的父目录。
func TestWrite_CreatesParentDirs(t *testing.T) {
	dir := t.TempDir()
	NewWrite(dir).Run(context.Background(), mustJSON(t, WriteInput{Path: "sub/deep/f.txt", Content: "x"}))
	got, _ := os.ReadFile(filepath.Join(dir, "sub/deep/f.txt"))
	if string(got) != "x" {
		t.Errorf("应自动建目录并写入,实际 %q", string(got))
	}
}
