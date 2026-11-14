// Package prompt 装配 System Prompt。
//
// 固定的 system.md(定义 agent 角色与守则)经 go:embed 内联;若工作目录下存在
// AGENTS.md(项目上下文),追加其后。整体在最后一个 block 打一个 cache_control
// breakpoint,使 System Prompt 享受 prompt cache。
package prompt

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
)

//go:embed system.md
var systemPrompt string

// System 装配 System Prompt:固定的 system.md 内容 + 项目根 AGENTS.md(若存在),
// 在最后一个 block 上打 ephemeral cache_control breakpoint,返回供 Call.System 使用。
// workdir 为空时不加载 AGENTS.md。
func System(workdir string) []anthropic.TextBlockParam {
	return assemble(workdir, nil)
}

// Subagent 装配子代理 System Prompt:在 System 的基础上追加类型守则块,
// 末块统一打 ephemeral cache_control breakpoint。addendum 为空时与 System 等价。
func Subagent(workdir string, addendum string) []anthropic.TextBlockParam {
	return assemble(workdir, []string{addendum})
}

// assemble 拼装 system.md + AGENTS.md(若存在) + 追加块,并在最后一个 block 打 breakpoint。
func assemble(workdir string, extra []string) []anthropic.TextBlockParam {
	blocks := []anthropic.TextBlockParam{{Text: systemPrompt}}
	if agents := readAgentsMD(workdir); agents != "" {
		blocks = append(blocks, anthropic.TextBlockParam{Text: agents})
	}
	for _, e := range extra {
		if strings.TrimSpace(e) == "" {
			continue
		}
		blocks = append(blocks, anthropic.TextBlockParam{Text: e})
	}
	// 整体打一个 cache breakpoint:标记最后一个 block。
	blocks[len(blocks)-1].CacheControl = anthropic.CacheControlEphemeralParam{
		Type: constant.Ephemeral("ephemeral"),
	}
	return blocks
}

// readAgentsMD 读取 workdir 下的 AGENTS.md;不存在或读取失败时返回空串。
func readAgentsMD(workdir string) string {
	if workdir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(workdir, "AGENTS.md"))
	if err != nil {
		return ""
	}
	return string(data)
}
