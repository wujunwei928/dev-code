package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// 行为:读取文件并按行号输出(cat -n 风格)。
func TestRead_WithLineNumbers(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("第一行\n第二行\n第三行"), 0o644)

	res, err := NewRead(dir).Run(context.Background(), mustJSON(t, ReadInput{Path: "a.txt"}))
	if err != nil || res.IsError {
		t.Fatalf("读取失败: err=%v res=%+v", err, res)
	}
	want := "     1\t第一行\n     2\t第二行\n     3\t第三行"
	if res.Text != want {
		t.Errorf("期望:\n%s\n实际:\n%s", want, res.Text)
	}
}

// 行为:offset/limit 读取指定范围。
func TestRead_OffsetLimit(t *testing.T) {
	dir := t.TempDir()
	var content strings.Builder
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&content, "第%d行\n", i)
	}
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte(content.String()), 0o644)

	offset, limit := 3, 2
	res, _ := NewRead(dir).Run(context.Background(), mustJSON(t, ReadInput{Path: "b.txt", Offset: &offset, Limit: &limit}))
	want := "     3\t第3行\n     4\t第4行"
	if res.Text != want {
		t.Errorf("offset=3,limit=2 期望:\n%s\n实际:\n%s", want, res.Text)
	}
}

// 行为:文件不存在返回结构化错误(IsError),而非 panic 或 Go error。
func TestRead_NonexistentIsError(t *testing.T) {
	res, err := NewRead(t.TempDir()).Run(context.Background(), mustJSON(t, ReadInput{Path: "不存在.txt"}))
	if err != nil {
		t.Fatalf("应为 Result 错误而非 Go error: %v", err)
	}
	if !res.IsError {
		t.Fatalf("应 IsError,实际 %q", res.Text)
	}
	if !strings.Contains(res.Text, "不存在.txt") {
		t.Errorf("错误信息应含文件名,实际 %q", res.Text)
	}
}

// 行为:绝对路径不受 workdir 限制。
func TestRead_AbsolutePath(t *testing.T) {
	p := writeTempFile(t, "abs.txt", "绝对路径内容")
	res, err := NewRead(t.TempDir()).Run(context.Background(), mustJSON(t, ReadInput{Path: p}))
	if err != nil || res.IsError {
		t.Fatalf("绝对路径应可读: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Text, "绝对路径内容") {
		t.Errorf("应含文件内容,实际 %q", res.Text)
	}
}

// 行为:InputSchema 由 struct tag 自动生成,含 path 属性且标记 required。
func TestRead_InputSchemaGenerated(t *testing.T) {
	raw := NewRead(".").InputSchema()
	s := string(raw)
	if !strings.Contains(s, `"path"`) {
		t.Errorf("schema 应含 path 属性,实际 %s", s)
	}
	if !strings.Contains(s, `"required"`) {
		t.Errorf("schema 应标记 required,实际 %s", s)
	}
}
