package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/shared/constant"
)

// 行为:System Prompt 含 system.md 中的 agent 角色定义。
func TestSystem_IncludesSystemPrompt(t *testing.T) {
	blocks := System("")
	if len(blocks) < 1 {
		t.Fatal("至少应有 system.md 一个 block")
	}
	if !strings.Contains(blocks[0].Text, "dev-code") {
		t.Errorf("system prompt 应含 dev-code 角色标识,实际首段:\n%s", blocks[0].Text)
	}
}

// 行为:工作目录下有 AGENTS.md 时,其内容被追加为独立 block。
func TestSystem_AppendsAgentsMD(t *testing.T) {
	dir := t.TempDir()
	agents := "# 项目约定\n用 Go 编写测试"
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(agents), 0o644); err != nil {
		t.Fatal(err)
	}

	blocks := System(dir)
	if len(blocks) != 2 {
		t.Fatalf("有 AGENTS.md 时应返回 2 个 block,实际 %d", len(blocks))
	}
	if !strings.Contains(blocks[1].Text, "项目约定") {
		t.Errorf("第 2 个 block 应含 AGENTS.md 内容,实际 %q", blocks[1].Text)
	}
}

// 行为:工作目录下无 AGENTS.md 时,仅返回 system.md 一个 block。
func TestSystem_NoAgentsMD(t *testing.T) {
	blocks := System(t.TempDir()) // 空临时目录
	if len(blocks) != 1 {
		t.Fatalf("无 AGENTS.md 时应仅 1 个 block,实际 %d", len(blocks))
	}
}

// 行为:最后一个 block 带 ephemeral cache_control breakpoint,其余 block 不带。
func TestSystem_LastBlockHasCacheBreakpoint(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("项目约定"), 0o644); err != nil {
		t.Fatal(err)
	}

	blocks := System(dir)
	last := blocks[len(blocks)-1]
	if last.CacheControl.Type != constant.Ephemeral("ephemeral") {
		t.Errorf("最后一个 block 应有 ephemeral cache_control,实际 %q", last.CacheControl.Type)
	}
	for i := 0; i < len(blocks)-1; i++ {
		if blocks[i].CacheControl.Type != "" {
			t.Errorf("第 %d 个 block 不应有 cache_control,实际 %q", i, blocks[i].CacheControl.Type)
		}
	}
}

// 行为:子代理 System Prompt 在 System 基础上追加类型守则块,breakpoint 移至末块。
func TestSubagent_AppendsTypeAddendum(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("项目约定"), 0o644); err != nil {
		t.Fatal(err)
	}

	blocks := Subagent(dir, "类型守则X")
	if len(blocks) != 3 {
		t.Fatalf("子代理应为 system.md+AGENTS.md+守则共 3 块,实际 %d", len(blocks))
	}
	if blocks[2].Text != "类型守则X" {
		t.Errorf("末块应为类型守则,实际 %q", blocks[2].Text)
	}
	if blocks[2].CacheControl.Type != constant.Ephemeral("ephemeral") {
		t.Error("守则块应带 ephemeral cache_control")
	}
	if blocks[1].CacheControl.Type != "" {
		t.Error("中间块不应带 cache_control")
	}
}

// 行为:守则为空白时不追加空块,退化为与 System 相同的结构。
func TestSubagent_EmptyAddendum(t *testing.T) {
	blocks := Subagent(t.TempDir(), "  ")
	if len(blocks) != 1 {
		t.Fatalf("空守则不应追加块,实际 %d 块", len(blocks))
	}
}
