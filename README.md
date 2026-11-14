# dev-code

一个用 Go 实现的终端编程 agent：以 Anthropic Messages API 为统一接口（默认对接 GLM 智谱 BigModel 的 Claude 兼容端点），自写薄 agent loop，通过工具自主完成「读—改—验证」的编程任务。

## 特性

- **薄 agent loop**：Tool Use 驱动的多轮推理，同轮只读工具并行执行、写操作按序串行，模型调用次数上限防失控
- **8 个工具**：Read / Write / Edit / Bash / Grep / Glob / TodoWrite / Task
- **子代理委派**：Task 把自包含子任务交给全新会话的一次性子代理（explore 只读侦察 / general 通用），只回最终文本，中间过程不占主上下文
- **权限分级**：trust / ask 两种模式 + 任何模式都拒绝的硬命令黑名单 + 工作目录路径边界
- **长上下文**：接近预算时自动压缩历史并归档原文，也可 `/compact` 手动触发
- **网络韧性**：429/5xx/网络错误指数退避重试，可配置备用模型自动切换
- **任务清单**：多步任务用 TodoWrite 维护计划，闲置多轮未更新时注入提醒拉回注意力
- **中断恢复**：Ctrl+C 中断当前回合回到提示符，已执行工具的历史保留，失败回滚到检查点
- **会话持久化**：每条消息落盘（JSONL 追加、压缩后原子重写），`devcode -c` 恢复最近会话、`devcode -r <id>` 恢复指定会话

## 安装与运行

要求 Go 1.24+，从源码构建：

```bash
go build -o devcode ./cmd/devcode
export DEV_CODE_API_KEY=你的密钥
./devcode
```

启动后显示当前 Provider、模型、权限模式与会话 id，`>` 提示符等待输入；直接输入自然语言任务即可，agent 会自主调用工具并流式输出。`devcode -c` 恢复最近一次会话，`devcode -r <id>` 恢复指定会话。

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

## 会话持久化

会话消息自动落盘到 `<工作目录>/.devcode/sessions/<id>.jsonl`（首行元数据，其后每行一条消息；目录自带 `.gitignore`）。上下文压缩或回滚后文件全量原子重写，与内存保持一致。

- `devcode -c`：恢复最近一次会话
- `devcode -r <id>`：恢复指定会话（id 见启动横幅）

恢复时自动修剪尾部不完整的回合（崩溃现场），Tool Use / Tool Result 配对保持合法；运行配置（模型、工作目录）以恢复时的当前环境为准，与会话记录的工作目录不一致时会警告。会话文件包含源码与命令日志，仅适合本地可信环境；子代理的中间过程不落盘。

## 网络韧性

主模型请求遇 429/408/5xx 或网络类错误时按 1s/2s/4s 指数退避自动重试（共 3 次）；流已开始输出则不自动重试，避免重复渲染半截文本。配置 `DEV_CODE_FALLBACK_MODEL` 后，主模型重试链耗尽会切换备用模型再走一轮完整重试链。

## 任务清单

模型接到多步任务先用 TodoWrite 建立清单（最多 20 项、同时仅一个 in_progress、整表替换），每完成一步更新状态；连续 3 个工具轮次未更新且仍有未完成项时，提醒会附加在该轮最后一个工具结果尾部。清单为会话内存态，不落盘。

## 并发工具执行

同一轮响应里的多个工具调用分两阶段执行：先串行完成权限确认（ask 模式下逐个提问，不打架），再并行执行获批的只读工具（Read / Grep / Glob / TodoWrite 及判定为只读的 Bash 命令）；非只读工具在只读批次全部完成后按调用顺序串行执行。tool_result 一律按 tool_use 原序回灌。

## 子代理委派

`Task` 工具把自包含子任务委派给一次性子代理：子代理从全新会话开始（看不到当前对话）、同进程同工作目录、共享权限安全闸，中间过程不进入主会话，只把最终文本作为 Tool Result 返回（超过 16KB 截断并提示）。

- **explore**：只读侦察（Read / Grep / Glob），不改动文件——适合大范围搜索、梳理调用链
- **general**：通用（全部基础工具 + 独立任务清单），默认

委派只有一层（子代理没有 Task 工具）；ask 模式下 Task 本身与子代理内的写操作都逐次确认，确认提示带 `[task:类型]` 来源前缀；子代理模型调用上限 30 次，其失败（含中断）以错误 Tool Result 回灌主会话，由主 agent 决定重派或换路。

## 已知限制

- 同轮多个 Task 串行执行（并行侦察后置）；子代理不参与上下文压缩，超长子任务由 30 轮调用上限兜底
- 旧会话文件不自动清理，需要时手动删除 `.devcode/sessions/`
- Bash 命令分级按 `&&`/`||`/`;`/`|` 与换行拆段判断（多行命令逐行检查）；含重定向（`>`/`>>`/`<`）、写副作用旗标（`git --output=` 写文件、`--set-upstream-to`/`--unset-upstream`/`--ext-diff`、`rg --pre` 注入执行）、`env` 前缀的子命令判为非只读；`git branch` 免审仅限明确的查询旗标白名单（`-v`/`-a`/`-l` 等），位置参数、改写类与未识别旗标一律确认。硬拒绝按规范化形态（去引号、统一斜杠、连接符换空格）匹配，覆盖短/长选项、Windows 反斜杠路径与复合命令的常见变体。仍不感知引号与命令替换，带值长选项组合（如 `rm --interactive=never /`）等形态未特殊处理——未识别命令一律按非只读确认（偏保守）
- 路径边界不做 symlink 解析
- 任务清单不跨会话持久化

## 文档

- [CONTEXT.md](CONTEXT.md)——领域术语表
- [docs/adr/](docs/adr/)——架构决策记录
