# 统一采用 Anthropic Messages API 格式与官方 SDK

## 背景

做一个对标 crush 与 claude-code 的编程 agent。crush 的核心循环依赖 `charm.land/fantasy`——一个 provider-agnostic 的抽象层，用 `fantasy.Call/Response/Message` 自有格式，再由各 provider（含 anthropic）翻译成具体 API。本项目的模型后端要"统一用 Claude 格式接口"，让 GLM/Kimi/Claude 等各家模型都走 Claude 兼容端点接入。

## 决策

不引入 fantasy。内部数据模型直接采用 **Anthropic Messages API 格式**（messages / content blocks / tool_use·tool_result / system 分段 / cache_control）；用官方 **anthropic-sdk-go** 做 provider 层，靠 `base_url` 切换各家 Claude 兼容端点；agent loop 自写薄层（基于 claude-code 的"出现 tool_use 即续跑"模式）。

## 理由

fantasy 的抽象层会挡住 claude-code 最值得借鉴的精细控制——分层 system + cache breakpoint、`tool_use` 出现即续跑的流式判定、fork subagent 共享 prompt cache。既然各家模型都走 Claude 兼容端点，根本不需要 fantasy 的"多格式翻译"能力，只需一个可切 `base_url` 的 Anthropic client。官方 SDK 的数据模型就是裸 Anthropic 格式，prompt caching、流式、extended thinking 等新特性官方第一时间跟进，无需自己维护 HTTP/streaming 解析。

## 备选方案（曾考虑）

- **fantasy 起步再换**：曾选定。否决——fantasy 自有格式与"统一 Claude 格式"冲突，抽象层阻挡精细 harness 控制，"后期无痛替换"实为伪命题，不如一开始就不引入。
- **全自写（不依赖任何 SDK）**：否决——手写 HTTP/streaming/重试脏活多，而官方 SDK 已是裸 Anthropic 格式，无抽象层代价。
- **openai-go + OpenAI 格式**：否决——claude-code 的提示词工程面向 Anthropic 格式，用 OpenAI 格式要重写整套分层提示词与 cache 策略。

## 后果

- 锁定 Anthropic Messages API 格式；接入**非** Claude 兼容端点的模型需另写适配层。
- 直接受益官方 SDK 的 prompt caching、流式、extended thinking 等新特性。
- fantasy 的 tool schema 自动生成（struct tag → JSON schema）需自行实现（计划用 `invopop/jsonschema`）。
