# 上下文压缩前保留可回查的本地原文

> 注：其中「不引入子 Agent」与「不提供跨重启 Session 恢复」两条阶段性边界已由 [ADR-0004](0004-subagent-and-session-persistence.md) 解除；其余决策继续有效。

面向可信本地仓库的交互式单 Agent，先解决长会话的上下文管理。保留薄 Agent Loop、Anthropic Messages API 与现有 trust/ask 行为；本阶段不引入子 Agent、技能加载或目标完成检查。

Context Compaction 优先使用无需模型的精简，仍然不足时允许当前 Provider 额外生成无工具的状态摘要。与直接丢弃旧历史相比，选择先将待精简的原文保存到独立会话目录下的 Context Archive，并忽略归档目录，使 Agent 能通过 Read 回查细节，避免为找回日志而重新执行命令。该选择会在本地持久保存会话中的源码与日志，不提供跨重启 Session 恢复。

当前用户请求与摘要明确分开；摘要只作为参考资料。归档或摘要失败、取消时保留原历史并报告，不自动重放已执行工具。ADR-0002 的 Tool Use/Tool Result 配对与副作用保留约束继续有效。

输入预算采用可配置的完整请求 UTF-8 JSON 序列化字节数，默认 100000；它是触发条件，不等价于模型 token 容量。每次请求前自动检查，也提供 `/compact`；Provider 拒绝上下文后最多补救重试一次，摘要与补救计入 Turn 调用上限。具体行为、使用方式与限制见 [上下文管理](../context-management.md)。
