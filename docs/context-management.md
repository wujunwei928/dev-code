# 长会话上下文管理

dev-code 在同一个 Session 内精简模型输入，支持自动处理和手动 `/compact`。设计借鉴 `learn-claude-code/s08_context_compact` 的分层整理与单次补救，保留薄 Agent Loop；没有引入技能、子 Agent 或目标循环。

## 使用

CLI 默认启用。输入 `/compact` 可以在空闲时整理当前历史；之后直接继续输入任务。压缩与正常 Turn 一样可以用 Ctrl+C 中断，中断后返回提示符。

`DEV_CODE_CONTEXT_MAX_BYTES` 设置包含 System Prompt、工具定义和 Message 历史的 UTF-8 JSON 序列化字节预算，默认 `100000`；缺失或非正整数使用默认值。例如 PowerShell：

```powershell
$env:DEV_CODE_CONTEXT_MAX_BYTES = '100000'
go run ./cmd/devcode
```

这个预算是自动整理的触发条件，不能换算成精确的模型 token 上限；生成输出仍由已有的 `DEV_CODE_MAX_TOKENS` 控制。需要模型摘要时，使用当前 Provider 和模型，输出最多 2000 tokens，不提供工具；摘要不会作为正常回复流式输出。

## 处理顺序

1. 每次正常模型请求前检查输入大小；预算内的自动检查不写磁盘、不额外调用模型。
2. 需要精简时，先归档完整 Message 历史。较大的文本 Tool Result 转存为单独文件，近期结果保留预览与原文路径；较旧的结果只保留原文路径。Tool Use ID 和 Tool Result 的错误标记保持不变。
3. 仍然超预算时，总结早期历史，保留最近至少 6 条 Message；切点遇到 Tool Result 时连同对应的 Tool Use 一起保留。当前用户请求原文独立保留，摘要标为参考资料。手动 `/compact` 也先尝试确定性精简，有空间需要时再生成摘要。
4. 正常请求被 Provider 判定上下文过长时，最多再精简并重试该请求一次；第二次拒绝就返回错误。摘要、正常请求和补救共用每个 Turn 的模型调用上限，不重新执行工具。

摘要输入也受字节预算约束。若当前请求、固定上下文、近期交互或摘要输入本身过大，或者摘要仍不能缩小到预算内，会明确停止；不会静默截断摘要输入中间部分或无限调用模型。摘要为空、含 Tool Use 或达到输出截断上限也视为失败。

## 归档与失败行为

归档按需保存在工作目录的 `.devcode/context/session-<随机标识>/`：

- `history-*.jsonl`：精简前的 Message 历史，每条 Message 一行。
- `result-*.txt`：工具已经返回的原始文本，可通过 Read 的 `offset` / `limit` 分段读取。工具自身已经截断的输出不能由归档补回。
- `.gitignore`：忽略该会话目录内的所有文件，适用于在其他仓库运行 dev-code 的场景。

文件名随机生成，同名 Tool Use 不会覆盖旧结果。归档包含会话中读到的源码和日志，只用于可信本地交互场景；不会自动清理，也没有跨重启 Session 恢复能力。

精简先在独立副本上进行。自动精简结果在后续正常模型请求成功后提交；手动精简在整理全部成功后提交。归档或摘要失败、取消时保留执行检查点的原始历史，已完成工具的副作用及成对记录继续保留。成功写出的归档可能在后续摘要失败时仍留在本地。

权限仍遵循现有 `trust` / `ask` 行为；归档与摘要不会授予新权限。本功能没有提供文件系统或 Shell 沙箱。

设计取舍见 [ADR-0003](adr/0003-archive-before-context-compaction.md)。离线验证入口为 `go test ./...`、`go vet ./...` 和 `go build ./...`；测试使用 fake model、临时文件和本地进程，不调用真实 Provider。
