# dev-code

一个用 Go 实现的终端编程 agent：以 Anthropic Messages API 为统一接口（默认对接 GLM 智谱 BigModel 的 Claude 兼容端点），自写薄 agent loop，通过工具自主完成「读—改—验证」的编程任务。

## 特性

- **薄 agent loop**：Tool Use 驱动的多轮推理，同轮只读工具并行执行、写操作按序串行，模型调用次数上限防失控
- **7 个工具**：Read / Write / Edit / Bash / Grep / Glob / TodoWrite
- **权限分级**：trust / ask 两种模式 + 任何模式都拒绝的硬命令黑名单 + 工作目录路径边界
- **长上下文**：接近预算时自动压缩历史并归档原文，也可 `/compact` 手动触发
- **网络韧性**：429/5xx/网络错误指数退避重试，可配置备用模型自动切换
- **任务清单**：多步任务用 TodoWrite 维护计划，闲置多轮未更新时注入提醒拉回注意力
- **中断恢复**：Ctrl+C 中断当前回合回到提示符，已执行工具的历史保留，失败回滚到检查点

## 安装与运行

要求 Go 1.24+，从源码构建：

```bash
go build -o devcode ./cmd/devcode
export DEV_CODE_API_KEY=你的密钥
./devcode
```

启动后显示当前 Provider、模型与权限模式，`>` 提示符等待输入；直接输入自然语言任务即可，agent 会自主调用工具并流式输出。

## 环境变量

优先读 `DEV_CODE_*`，兜底 `ANTHROPIC_*`：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `DEV_CODE_API_KEY`（或 `ANTHROPIC_API_KEY`） | 无 | API 密钥，必填 |
| `DEV_CODE_BASE_URL`（或 `ANTHROPIC_BASE_URL`） | `https://open.bigmodel.cn/api/anthropic` | Claude 兼容端点 |
| `DEV_CODE_MODEL`（或 `ANTHROPIC_MODEL`） | `glm-4.6` | 主模型名 |
| `DEV_CODE_FALLBACK_MODEL` | 空 | 备用模型；主模型重试链耗尽后自动切换，空表示禁用 |
| `DEV_CODE_MAX_TOKENS` | `8192` | 单次生成最大 token 数 |
| `DEV_CODE_WORKDIR` | 当前目录 | agent 读写文件、执行命令的工作目录 |
| `DEV_CODE_PERMISSION` | `trust` | 权限模式：`trust` \| `ask` |
| `DEV_CODE_CONTEXT_MAX_BYTES` | `100000` | 输入字节预算（system + tools + messages），超过触发压缩 |

## 斜杠命令

| 命令 | 作用 |
| --- | --- |
| `/mode` | 查看当前权限模式 |
| `/mode trust` / `/mode ask` | 切换权限模式 |
| `/compact` | 手动压缩当前会话上下文 |
| `/exit` / `/quit` | 退出 |

其他行为：**Ctrl+C** 在回合执行中中断当前回合并回到提示符，空闲时退出程序；SIGTERM 直接退出。

## 权限与安全

- **trust**：只读工具（Read、Grep、Glob、TodoWrite）与安全命令（如 `ls`、`git status`）直接执行
- **ask**：非只读操作逐次向用户确认（`y`/`N`）
- **硬拒绝**（任何模式都不执行、不可授权放行）：删除盘根/系统目录、`mkfs`、`dd` 直写磁盘设备、关机/重启、格式化盘符
- **路径边界**：Write / Edit 只能写工作目录内文件（任何模式，包括 trust）；Read / Grep 越出工作目录时 ask 模式下需确认

## 长上下文与压缩

输入接近 `DEV_CODE_CONTEXT_MAX_BYTES` 预算时自动压缩：生成历史摘要替换原文，原文归档到本地文件，工具结果带归档路径可按需回查。压缩保持 Tool Use / Tool Result 配对完整。

## 网络韧性

主模型请求遇 429/408/5xx 或网络类错误时按 1s/2s/4s 指数退避自动重试（共 3 次）；流已开始输出则不自动重试，避免重复渲染半截文本。配置 `DEV_CODE_FALLBACK_MODEL` 后，主模型重试链耗尽会切换备用模型再走一轮完整重试链。

## 任务清单

模型接到多步任务先用 TodoWrite 建立清单（最多 20 项、同时仅一个 in_progress、整表替换），每完成一步更新状态；连续 3 个工具轮次未更新且仍有未完成项时，提醒会附加在该轮最后一个工具结果尾部。清单为会话内存态，不落盘。

## 并发工具执行

同一轮响应里的多个工具调用分两阶段执行：先串行完成权限确认（ask 模式下逐个提问，不打架），再并行执行获批的只读工具（Read / Grep / Glob / TodoWrite 及判定为只读的 Bash 命令）；非只读工具在只读批次全部完成后按调用顺序串行执行。tool_result 一律按 tool_use 原序回灌。

## 已知限制

- 非只读工具串行执行（子 agent 后置）
- Bash 只读命令分级按 `&&`/`||`/`;`/`|` 拆段判断，不感知引号——只会把命令误判为非只读（偏保守），不会漏判危险命令
- 路径边界不做 symlink 解析
- 任务清单不跨会话持久化

## 文档

- [CONTEXT.md](CONTEXT.md)——领域术语表
- [docs/adr/](docs/adr/)——架构决策记录
