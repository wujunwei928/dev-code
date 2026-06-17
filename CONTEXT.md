# dev-code 编程 Agent

一个用 Go 实现的编程 agent，对标 crush 与 claude-code：以 Anthropic Messages API 为统一接口，自写薄 agent loop，通过工具自主完成"读—改—验证"的编程任务。本文件是项目的领域术语表（ubiquitous language），记录讨论这个系统时使用的精确词汇——只定义"是什么"，不涉及实现细节。

## 核心实体

**Agent**：
能自主调用工具、多轮推理以完成编程任务的 AI 实体；区别于无工具的单轮聊天机器人。
_Avoid_: 助手(assistant)、机器人(bot)、AI

**Turn（回合）**：
agent loop 的一个完整循环——调用模型、收集工具调用、执行工具、回灌结果。判据："出现 Tool Use 即续跑，无 Tool Use 即回合结束"。
_Avoid_: 轮次、迭代(iteration)、循环(loop)

**Tool（工具）**：
agent 可调用的受控能力，覆盖读、写、改、执行命令、搜索代码。
_Avoid_: 函数(function)、技能(skill，专指 MCP 语境)、动作(action)

**Session（会话）**：
一次连续的 agent 交互，持有有序的 Message 历史。
_Avoid_: 对话(conversation)、聊天(chat)

## Anthropic 消息协议

**Message（消息）**：
对话历史的一帧，带 user/assistant 角色与一组 Content Block。
_Avoid_: 记录(record)、条目(entry)

**Content Block**：
消息内容的组成单元，类型为 text / tool_use / tool_result；统一 Claude 格式的基础单元。
_Avoid_: 片段、part（仅在指 SDK 具体类型时使用）

**Tool Use**：
模型在一个回合内发起的一次工具调用请求，含工具名与结构化输入。
_Avoid_: tool call（口语可用，文档与代码统一用 Tool Use）

**Tool Result**：
工具执行后回灌给模型的结果，按 tool_use_id 与对应的 Tool Use 配对。
_Avoid_: 工具输出、tool output

**Cache Breakpoint**：
prompt cache 的分界标记，划分可缓存的前缀。
_Avoid_: 缓存点、cache point

## 提示词与上下文

**System Prompt（系统提示词）**：
定义 agent 角色、能力与守则的固定指令，在每次调用前缀于消息。
_Avoid_: 提示模板、prompt template

**AGENTS.md**：
项目级 agent 上下文说明（架构、约定、约束），运行时注入 System Prompt。
_Avoid_: README、说明文档

## 控制平面

**Provider**：
LLM 后端；统一走 Claude 兼容接口，切换厂商即切换端点。
_Avoid_: 模型供应商、backend

**Permission Mode（权限模式）**：
工具执行的安全闸，决定危险工具（Bash/Write/Edit）执行前是否需人工确认。
_Avoid_: 权限系统、approval、授权
