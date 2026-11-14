package tool

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/wujunwei928/dev-code/internal/todo"
)

// TodoInput 是 TodoWrite 工具的输入参数。
type TodoInput struct {
	Todos []todo.Item `json:"todos" jsonschema:"description=完整任务清单(整表替换现有清单,空数组表示清空),required"`
}

// TodoWriteTool 维护会话任务清单(整表替换)。
type TodoWriteTool struct {
	manager *todo.Manager
}

// NewTodoWrite 构造绑定指定清单管理器的 TodoWrite 工具。
func NewTodoWrite(manager *todo.Manager) *TodoWriteTool {
	return &TodoWriteTool{manager: manager}
}

func (*TodoWriteTool) Name() string { return "TodoWrite" }

func (*TodoWriteTool) Description() string {
	return "维护任务清单(整表替换,会话内存态)。每次提交完整清单:最多 20 项,每项 content 非空、" +
		"status 为 pending/in_progress/completed,同时至多 1 个 in_progress。多步任务开始时建立清单," +
		"每完成一步或计划变化时更新。"
}

func (*TodoWriteTool) InputSchema() json.RawMessage { return SchemaFrom(TodoInput{}) }

func (*TodoWriteTool) IsReadOnly(json.RawMessage) bool { return true }

func (t *TodoWriteTool) Run(ctx context.Context, params json.RawMessage) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	var in TodoInput
	if err := json.Unmarshal(params, &in); err != nil {
		return ErrorResult(fmt.Sprintf("参数解析失败: %v", err)), nil
	}
	if err := t.manager.Replace(in.Todos); err != nil {
		return ErrorResult(fmt.Sprintf("清单更新被拒绝: %v", err)), nil
	}
	return TextResult("清单已更新:\n" + t.manager.Render()), nil
}
