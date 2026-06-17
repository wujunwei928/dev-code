// Package tool 定义 agent 可调用工具的契约。
//
// 所有内置工具(Read/Write/Edit/Bash/Grep)遵循同一 Tool 接口。InputSchema 为
// JSON Schema(Issue 02 起由 invopop/jsonschema 从 Go struct tag 自动生成)。
// 工具执行结果以 Result 统一表达:正常文本输出或业务错误,二者都会被 agent loop
// 作为 Tool Result 回灌给模型。
package tool

import (
	"context"
	"encoding/json"
)

// Tool 是 agent 可调用的受控能力的契约。
type Tool interface {
	// Name 返回工具名(模型发起 tool_use 时引用)。
	Name() string
	// Description 返回工具描述(注入给模型,引导其正确使用)。
	Description() string
	// InputSchema 返回工具输入的 JSON Schema。
	InputSchema() json.RawMessage
	// IsReadOnly 报告给定参数下的调用是否只读(只读工具不触发权限确认)。
	IsReadOnly(params json.RawMessage) bool
	// Run 执行工具,返回结果。
	//   - error 用于工具无法产生有意义结果的执行异常(如上下文取消、panic 恢复);
	//   - Result.IsError 用于业务级错误(文件不存在、匹配失败等),模型可据此自愈。
	// 两者都会被 agent loop 作为 Tool Result 回灌给模型。
	Run(ctx context.Context, params json.RawMessage) (Result, error)
}

// Result 是工具执行结果。
type Result struct {
	Text    string
	IsError bool // true 表示这是错误结果(回灌给模型时标记 is_error)
}

// TextResult 构造一个正常文本结果。
func TextResult(text string) Result {
	return Result{Text: text}
}

// ErrorResult 构造一个业务错误结果。
func ErrorResult(text string) Result {
	return Result{Text: text, IsError: true}
}
