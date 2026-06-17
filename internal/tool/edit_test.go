package tool

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 行为:old_string 唯一匹配时完成精确替换。
func TestEdit_UniqueReplace(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "e.txt"), []byte("foo bar foo"), 0o644)
	res, err := NewEdit(dir).Run(context.Background(), mustJSON(t, EditInput{
		Path: "e.txt", OldString: "bar", NewString: "baz",
	}))
	if err != nil || res.IsError {
		t.Fatalf("替换失败: err=%v res=%+v", err, res)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "e.txt"))
	if string(got) != "foo baz foo" {
		t.Errorf("替换后期望 'foo baz foo',实际 %q", string(got))
	}
}

// 行为:零匹配时返回清晰错误。
func TestEdit_NoMatchError(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "e.txt"), []byte("hello"), 0o644)
	res, err := NewEdit(dir).Run(context.Background(), mustJSON(t, EditInput{
		Path: "e.txt", OldString: "xyz", NewString: "abc",
	}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if !res.IsError {
		t.Errorf("零匹配应 IsError,实际 %q", res.Text)
	}
}

// 行为:多处匹配时报错(避免误改多处)。
func TestEdit_MultipleMatchError(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "e.txt"), []byte("dup dup"), 0o644)
	res, err := NewEdit(dir).Run(context.Background(), mustJSON(t, EditInput{
		Path: "e.txt", OldString: "dup", NewString: "x",
	}))
	if err != nil {
		t.Fatalf("不应 Go error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Text, "2") {
		t.Errorf("多匹配应 IsError 且提示匹配数,实际 %+v", res)
	}
}
