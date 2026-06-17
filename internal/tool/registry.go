package tool

import (
	"encoding/json"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
)

// Registry 是工具注册表,供 agent loop 按名查找工具并导出工具定义给模型。
type Registry struct {
	tools map[string]Tool
	order []string // 保持注册顺序,使工具列表稳定
}

// NewRegistry 构造注册表并注册给定工具。
func NewRegistry(tools ...Tool) *Registry {
	r := &Registry{tools: make(map[string]Tool)}
	for _, t := range tools {
		r.Register(t)
	}
	return r
}

// Register 注册一个工具;同名工具会被覆盖。
func (r *Registry) Register(t Tool) {
	name := t.Name()
	if _, exists := r.tools[name]; !exists {
		r.order = append(r.order, name)
	}
	r.tools[name] = t
}

// Get 按名查找工具。
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Names 按注册顺序返回工具名。
func (r *Registry) Names() []string {
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

// schemaParam 从扁平 JSON Schema(raw)提取 properties 与 required,
// 构造 Anthropic 工具输入 schema(Type 默认 object)。
func schemaParam(raw json.RawMessage) anthropic.ToolInputSchemaParam {
	var s struct {
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	_ = json.Unmarshal(raw, &s)
	return anthropic.ToolInputSchemaParam{
		Properties: s.Properties,
		Required:   s.Required,
	}
}

// Definitions 导出工具定义(Anthropic ToolUnionParam),供 Call.Tools 使用。
// InputSchema 经 param.Override 以原始 JSON 注入。
func (r *Registry) Definitions() []anthropic.ToolUnionParam {
	out := make([]anthropic.ToolUnionParam, 0, len(r.order))
	for _, name := range r.order {
		t := r.tools[name]
		out = append(out, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
			Name:        t.Name(),
			Description: param.NewOpt(t.Description()),
			InputSchema: schemaParam(t.InputSchema()),
			Type:        anthropic.ToolTypeCustom,
		}})
	}
	return out
}
