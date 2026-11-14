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

// globParams 构造 Glob 的入参 JSON。
func globParams(pattern string) json.RawMessage {
	b, _ := json.Marshal(GlobInput{Pattern: pattern})
	return b
}

// buildGlobTree 在 dir 下建测试目录树:
// a.go / d.md / .hidden.go / sub/b.go / sub/d.md / sub/deep/c.go / .git/x.go。
func buildGlobTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := []string{
		"a.go", "d.md", ".hidden.go",
		filepath.Join("sub", "b.go"),
		filepath.Join("sub", "d.md"),
		filepath.Join("sub", "deep", "c.go"),
		filepath.Join(".git", "x.go"),
	}
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// 行为:相对工作目录的 glob 匹配——** 跨层、* 单层、隐藏目录不进入、
// 通配符不匹配隐藏文件、空结果占位提示。
func TestGlob_MatchesTree(t *testing.T) {
	g := NewGlob(buildGlobTree(t))
	cases := []struct {
		pattern string
		want    []string // 期望出现的行;空切片表示期望"(无匹配)"
	}{
		{"**/*.go", []string{"a.go", "sub/b.go", "sub/deep/c.go"}},
		{"*.go", []string{"a.go"}},
		{"sub/**", []string{"sub/b.go", "sub/d.md", "sub/deep/c.go"}},
		{"**", []string{"a.go", "d.md", "sub/b.go", "sub/d.md", "sub/deep/c.go"}},
		{"**/*.txt", nil},
		{"sub/*.md", []string{"sub/d.md"}},
		{".hidden.go", []string{".hidden.go"}}, // 字面段可匹配隐藏文件
	}
	for _, tc := range cases {
		res, err := g.Run(context.Background(), globParams(tc.pattern))
		if err != nil {
			t.Fatalf("%s: Run 报错: %v", tc.pattern, err)
		}
		if res.IsError {
			t.Errorf("%s: 不应是错误结果: %s", tc.pattern, res.Text)
			continue
		}
		if len(tc.want) == 0 {
			if res.Text != "(无匹配)" {
				t.Errorf("%s: 应无匹配,实际 %q", tc.pattern, res.Text)
			}
			continue
		}
		lines := strings.Split(res.Text, "\n")
		if len(lines) != len(tc.want) {
			t.Errorf("%s: 应匹配 %d 条,实际 %d 条:\n%s", tc.pattern, len(tc.want), len(lines), res.Text)
			continue
		}
		for i, w := range tc.want {
			if lines[i] != w {
				t.Errorf("%s: 第 %d 行应为 %q,实际 %q", tc.pattern, i, w, lines[i])
			}
		}
	}
}

// 行为:通配符不匹配隐藏文件(* 不含 .hidden.go),隐藏目录内容永不返回。
func TestGlob_WildcardSkipsHidden(t *testing.T) {
	g := NewGlob(buildGlobTree(t))
	res, err := g.Run(context.Background(), globParams("*"))
	if err != nil || res.IsError {
		t.Fatalf("Run 失败: %v %s", err, res.Text)
	}
	if strings.Contains(res.Text, ".hidden.go") {
		t.Errorf("* 不应匹配隐藏文件,实际:\n%s", res.Text)
	}
	res, _ = g.Run(context.Background(), globParams("**/*.go"))
	if strings.Contains(res.Text, ".git/") {
		t.Errorf("** 不应进入隐藏目录,实际:\n%s", res.Text)
	}
}

// 行为:匹配超过 200 条时截断并提示总数。
func TestGlob_TruncatesAtLimit(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < globMaxMatches+5; i++ {
		p := filepath.Join(dir, fmt.Sprintf("f%03d.txt", i))
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := NewGlob(dir)
	res, err := g.Run(context.Background(), globParams("*.txt"))
	if err != nil || res.IsError {
		t.Fatalf("Run 失败: %v %s", err, res.Text)
	}
	lines := strings.Split(res.Text, "\n")
	if len(lines) != globMaxMatches+1 { // 200 条 + 1 行提示
		t.Errorf("应为 %d 行(200 条+提示),实际 %d 行", globMaxMatches+1, len(lines))
	}
	if !strings.Contains(res.Text, "已截断") || !strings.Contains(res.Text, "205") {
		t.Errorf("提示应含总数 205 与截断说明,实际末行: %s", lines[len(lines)-1])
	}
}

// 行为:越界 pattern(绝对路径/.. 逃逸)与空 pattern 返回错误结果,不执行遍历。
func TestGlob_RejectsOutOfScopePattern(t *testing.T) {
	g := NewGlob(buildGlobTree(t))
	for _, pattern := range []string{"../x/*.go", "/etc/*", `D:\somewhere\*`, "  "} {
		res, err := g.Run(context.Background(), globParams(pattern))
		if err != nil {
			t.Fatalf("%q: Run 报错: %v", pattern, err)
		}
		if !res.IsError {
			t.Errorf("%q: 应为错误结果,实际 %q", pattern, res.Text)
		}
	}
}

// 行为:schema 必填 pattern;任意参数下均为只读工具。
func TestGlob_SchemaAndReadOnly(t *testing.T) {
	g := NewGlob("dir")
	var schema struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(g.InputSchema(), &schema); err != nil {
		t.Fatalf("schema 解析失败: %v", err)
	}
	if len(schema.Required) != 1 || schema.Required[0] != "pattern" {
		t.Errorf("required 应为 [pattern],实际 %v", schema.Required)
	}
	if !g.IsReadOnly(globParams("**/*")) || !g.IsReadOnly(globParams("../escape")) {
		t.Error("Glob 对任意 pattern 都应报告只读")
	}
	if got := NewRegistry(g).Definitions(); len(got) != 1 {
		t.Errorf("注册表应导出 1 个定义,实际 %d", len(got))
	}
}
