# dev-code 编程 Agent

一个用 Go 实现的编程 agent，对标 crush 与 claude-code：以 Anthropic Messages API 为统一接口，自写薄 agent loop，通过工具自主完成"读—改—验证"的编程任务。本文件是项目的领域术语表（ubiquitous language），记录讨论这个系统时使用的精确词汇——只定义"是什么"，不涉及实现细节。

## 核心实体

**Agent**：
能自主调用工具、多轮推理以完成编程任务的 AI 实体；区别于无工具的单轮聊天机器人。
_Avoid_: 助手(assistant)、机器人(bot)、AI

**Turn（回合）**：
一次用户输入引发的完整执行，可包含多次模型调用与工具执行，直到结束、失败或中断。出现 Tool Use 时继续执行，无 Tool Use 时正常结束。
_Avoid_: 轮次、迭代(iteration)、循环(loop)

**Tool（工具）**：
agent 可调用的受控能力，覆盖读、写、改、执行命令、搜索代码与委派子代理。
_Avoid_: 函数(function)、技能(skill，专指 MCP 语境)、动作(action)

**Session（会话）**：
一次连续的 agent 交互，持有有序的 Message 历史。
_Avoid_: 对话(conversation)、聊天(chat)

**Session File（会话文件）**：
本地持久保存的会话 Message 历史（每行一条），用于跨重启恢复会话。
_Avoid_: 上下文归档（那是压缩前的原文备份，供回查而非恢复）

**Session Resume（会话恢复）**：
从会话文件重建会话历史并继续交互；运行配置以恢复时的当前环境为准。
_Avoid_: 长期记忆、回放

**Subagent（子代理）**：
由主 Agent 通过 Task 工具派生的一次性 Agent：以全新会话独立执行自包含的子任务，只把最终答案交回主会话，中间过程不进入主上下文；不嵌套派生子代理。
_Avoid_: 队友(teammate)、后台任务(background task)、多 Agent 协作

**Agent Type（子代理类型）**：
Subagent 的预设分工，决定其可用工具集与附加守则：explore 只读侦察、general 通用执行。
_Avoid_: 角色(role)、人格(persona)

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
对应一次 Tool Use 的反馈，描述执行结果、拒绝或取消状态，按 tool_use_id 与该请求配对。
_Avoid_: 工具输出、tool output

**Cache Breakpoint**：
prompt cache 的分界标记，划分可缓存的前缀。
_Avoid_: 缓存点、cache point

## 提示词与上下文

**Context Compaction（上下文压缩）**：
在同一个 Session 内精简后续模型调用所需的 Message 历史，使长会话中的当前任务能够继续。
_Avoid_: 新开会话、长期记忆

**Context Archive（上下文归档）**：
压缩前保存在本地的 Message 历史或 Tool Result 原文，供当前任务按需回查。
_Avoid_: 会话恢复、长期记忆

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

**Hard Deny（硬拒绝）**：
灾难级操作的最高优先级拦截，在任何 Permission Mode 下都不执行，拒绝原因以 Tool Result 回灌。与 ask 确认的区别：硬拒绝不可被用户授权放行。
_Avoid_: 拉黑、封禁、黑名单

**Path Boundary（路径边界）**：
文件类 Tool 的读写分级约束：写操作（Write/Edit）越出工作目录即 Hard Deny；读操作（Read/Grep）越界视为危险，在 ask 模式下需确认。
_Avoid_: 沙箱、目录限制

**Global Config（全局配置）**：
用户主目录下的 TOML 配置文件（`~/.devcode/config.toml`），存放跨项目共享的个人偏好，允许写入 api_key；首次启动缺席时自动生成全注释模板。
_Avoid_: settings、rc 文件

**Project Config（项目配置）**：
工作目录下的 TOML 配置文件（`<workdir>/.devcode/config.toml`），随仓库入库供团队共享；禁止出现 api_key（防密钥入库），只在启动目录一层发现、不向上遍历。
_Avoid_: settings、rc 文件

**Effective Config（生效配置）**：
按「环境变量 > 项目配置 > 全局配置 > 内置默认值」合并出的单份运行配置，每个字段（含 workdir）携带来源标记，由 `/config` 命令与启动横幅消费。
_Avoid_: settings、合并配置

## 终端界面

**Welcome Splash（欢迎画面）**：
启动时播放、结束后定格在 REPL 提示符上方的欢迎画面：logo 以渐变逐行浮现，任意键可跳过、总时长有硬上限，定格不清屏；非 TTY（管道/重定向/CI）或显式 `--no-logo` 时降级为纯文本横幅、不播动画。
_Avoid_: 启动页、开机动画、横幅（横幅专指 Welcome Splash 的纯文本降级形态）
