package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// globMaxMatches 是 Glob 单次返回的匹配条数上限(参照 learn-claude-code s02)。
const globMaxMatches = 200

// GlobInput 是 Glob 工具的输入参数。
type GlobInput struct {
	Pattern string `json:"pattern" jsonschema:"description=相对工作目录的文件 glob 模式,** 匹配任意层级目录,* 单层文件名通配;如 **/*.go、src/**/*.ts,required"`
}

// GlobTool 在工作目录内按 glob 模式查找文件。
type GlobTool struct {
	workdir string
}

// NewGlob 构造一个在 workdir 下查找的 Glob 工具。
func NewGlob(workdir string) *GlobTool {
	return &GlobTool{workdir: workdir}
}

func (*GlobTool) Name() string { return "Glob" }

func (*GlobTool) Description() string {
	return "按 glob 模式查找工作目录内的文件,返回相对路径列表(字典序)。** 匹配任意层级目录,* 单段文件名通配,模式区分大小写;不进入隐藏目录(如 .git),通配符不匹配隐藏文件;最多返回 200 条。"
}

func (*GlobTool) InputSchema() json.RawMessage { return SchemaFrom(GlobInput{}) }

// IsReadOnly 恒 true:遍历根固定为工作目录,结构上不可能读界外文件。
func (*GlobTool) IsReadOnly(json.RawMessage) bool { return true }

func (t *GlobTool) Run(ctx context.Context, params json.RawMessage) (Result, error) {
	var in GlobInput
	if err := json.Unmarshal(params, &in); err != nil {
		return ErrorResult(fmt.Sprintf("参数解析失败: %v", err)), nil
	}
	pattern := strings.TrimSpace(in.Pattern)
	if pattern == "" {
		return ErrorResult("pattern 不能为空"), nil
	}
	// pattern 限定为工作目录内的相对模式:绝对路径或 ".." 逃逸直接拒绝,
	// 避免模型用它探测工作目录之外的结构。
	// (Windows 上 "/x" 无盘符不算 filepath.IsAbs,需补 ToSlash 前缀判定。)
	if filepath.IsAbs(pattern) ||
		strings.HasPrefix(filepath.ToSlash(pattern), "/") ||
		hasDotDotSegment(filepath.ToSlash(pattern)) {
		return ErrorResult("pattern 需为工作目录内的相对 glob 模式"), nil
	}
	segs := strings.Split(filepath.ToSlash(pattern), "/")
	root := t.workdir
	if root == "" {
		root = "."
	}

	var matches []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr // 取消遍历
		}
		if err != nil {
			return nil // 单个条目不可读(如权限)跳过,继续遍历
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && strings.HasPrefix(path.Base(rel), ".") {
				return fs.SkipDir // 隐藏目录不进入
			}
			return nil
		}
		if matchSegments(segs, strings.Split(rel, "/")) {
			matches = append(matches, rel)
		}
		return nil
	})
	if err != nil && ctx.Err() == nil {
		return ErrorResult(fmt.Sprintf("遍历失败: %v", err)), nil
	}
	if len(matches) == 0 {
		return TextResult("(无匹配)"), nil
	}
	sort.Strings(matches)
	shown := matches
	truncated := ""
	if len(shown) > globMaxMatches {
		shown = shown[:globMaxMatches]
		truncated = fmt.Sprintf("\n…(共 %d 条,已截断,请收窄模式)", len(matches))
	}
	return TextResult(strings.Join(shown, "\n") + truncated), nil
}

// hasDotDotSegment 报告 slash 路径是否含 ".." 段。
func hasDotDotSegment(slash string) bool {
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// matchSegments 报告文件相对路径分段是否匹配模式分段。
// 模式段 "**" 匹配零或多层目录段;其余段按 filepath.Match 单段匹配,
// 其中通配符不匹配 "." 开头的隐藏文件名(字面段可以,与 Unix glob 惯例一致)。
func matchSegments(pat, seg []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			// ** 含通配语义,它覆盖到的段按惯例不得为隐藏名。
			if len(pat) == 1 {
				return !anyHidden(seg) // 末尾 ** 吃掉剩余全部段
			}
			for i := 0; i <= len(seg); i++ {
				if anyHidden(seg[:i]) {
					break // 前缀已含隐藏段,i 更大时仍会命中,提前结束
				}
				if matchSegments(pat[1:], seg[i:]) {
					return true
				}
			}
			return false
		}
		if len(seg) == 0 {
			return false
		}
		if strings.HasPrefix(seg[0], ".") && strings.ContainsAny(pat[0], "*?[") {
			return false
		}
		ok, err := filepath.Match(pat[0], seg[0])
		if err != nil || !ok {
			return false
		}
		pat, seg = pat[1:], seg[1:]
	}
	return len(seg) == 0
}

// anyHidden 报告路径分段中是否存在 "." 开头的隐藏名。
func anyHidden(seg []string) bool {
	for _, s := range seg {
		if strings.HasPrefix(s, ".") {
			return true
		}
	}
	return false
}
