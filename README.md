# dev-code

一个用 Go 实现的终端编程 agent：以 Anthropic Messages API 为统一接口（默认对接 GLM 智谱 BigModel 的 Claude 兼容端点），自写薄 agent loop，通过工具自主完成「读—改—验证」的编程任务。

## 特性

- **薄 agent loop**：Tool Use 驱动的多轮推理，同轮只读工具并行执行、写操作按序串行，模型调用次数上限防失控
- **8 个工具**：Read / Write / Edit / Bash / Grep / Glob / TodoWrite / Task
- **子代理委派**：Task 把自包含子任务交给全新会话的一次性子代理（explore 只读侦察 / general 通用），只回最终文本，中间过程不占主上下文
- **权限分级**：trust / ask 两种模式 + 任何模式都拒绝的硬命令黑名单 + 工作目录路径边界
- **两层 TOML 配置**：全局 + 项目配置文件按「环境变量 > 项目 > 全局 > 默认」合并，文件严格校验，首次启动自动生成注释模板，`/config` 查看生效值与来源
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

版本号与提交哈希默认 `dev`/`none`，正式构建经 ldflags 注入：

```bash
go build -ldflags "-X main.Version=0.1.0 -X main.Commit=$(git rev-parse --short HEAD)" -o devcode ./cmd/devcode
```

`devcode version` 输出版本三要素（如 `devcode v0.1.0 (abc1234, go1.24.10)`），不播欢迎画面、不进 REPL。

终端（stdout 与 stdin 皆为 TTY）下启动播放欢迎画面：logo 以 cyan→magenta 渐变逐行浮现，状态行（Provider、模型、权限模式、配置文件加载情况、会话）错落出现；动画结束定格帧保留在提示符上方、不清屏，播放中按任意键立即跳到定格帧，总时长有约 2.5 秒硬上限；会话恢复（`-c`/`-r`）与动画并行，恢复较慢时会话行位置先显示加载提示、完成后自动填充。`--no-logo` 显式跳过动画，直接打纯文本横幅；输出被管道或重定向（非 TTY）时同样降级为该纯文本横幅，不含 ANSI 转义、日志不出现乱码。

`>` 提示符等待输入；直接输入自然语言任务即可，agent 会自主调用工具并流式输出。`devcode -c` 恢复最近一次会话，`devcode -r <id>` 恢复指定会话。密钥也可以写进全局配置文件、免去每次 export（见下文「配置文件」）；首次启动会自动生成全注释配置模板。

### 真终端手动验收清单

自动化测试不覆盖真终端观感，发版前在真实终端逐项确认：

- **Windows Terminal**：欢迎动画播放正常，logo 渐变呈色
- **Git Bash**：动画与颜色正常
- **管道降级**：`devcode | cat` 输出纯文本横幅、无 ANSI 乱码，REPL 仍可交互
- **窄窗口降级**：窗口宽度放不下 logo 时静态显示单行 `devcode v<版本>` 与状态行，不播动画

## 配置文件

dev-code 支持两层 TOML 配置文件，启动时与环境变量合并出一份生效配置：

- **全局配置** `~/.devcode/config.toml`：个人偏好，跨项目共享；可写 `api_key`
- **项目配置** `<工作目录>/.devcode/config.toml`：随仓库提交，团队成员开箱即得同一套配置；**不允许写 `api_key`**——出现即启动报错（防密钥入库），改用全局配置或环境变量；只在启动目录一层查找、不向上遍历

优先级从高到低：`DEV_CODE_*` 环境变量 > `ANTHROPIC_*` 环境变量 > 项目配置 > 全局配置 > 内置默认值。环境变量永远最高，临时换模型等一次性覆盖不必改文件；`workdir` 不进配置文件，始终由 `DEV_CODE_WORKDIR` 或当前目录决定。

首次启动会在全局路径自动生成全注释模板（文件已存在则绝不覆盖；生成失败打一行警告后照常启动），去掉行首 `#` 填值即可生效；项目配置不自动生成，是否入库由你决定。模板全文即全部可配置键：

```toml
# dev-code 全局配置(~/.devcode/config.toml)
# 用法:去掉行首 # 并填值即可生效;项目级配置放 <项目>/.devcode/config.toml。
# 优先级:环境变量 > 项目配置 > 本文件 > 内置默认值;项目配置不允许写 api_key。

# api_key:Provider 鉴权密钥。写在全局文件或环境变量 DEV_CODE_API_KEY,不要提交进仓库。
# api_key = "sk-xxxx"

# base_url:Claude 兼容 API 端点,默认智谱 BigModel 的 Claude 兼容端点。
# base_url = "https://open.bigmodel.cn/api/anthropic"

# model:模型名,默认 glm-4.6。
# model = "glm-4.6"

# max_tokens:单次生成的最大 token 数,必须是正整数,默认 8192。
# max_tokens = 8192

# fallback_model:备用模型名,主模型重试耗尽后自动切换;留空表示禁用。
# fallback_model = "glm-4.5-air"

# permission:权限模式,trust(危险操作自动放行)或 ask(执行前逐次确认),默认 trust。
# permission = "ask"

# context_max_bytes:单次请求的输入字节预算(含 system/tools/messages),默认 100000。
# context_max_bytes = 100000
```

**严格性**：配置文件是显式意图——语法错误（报错带行号）、未知键（列出允许的键）、非法值（如 `max_tokens = 0`、`permission = "safe"`）、文件存在但不可读，都会在启动时报错退出；空文件与全注释文件静默容忍。环境变量保持宽松回退，非法值退回默认值、不报错。

REPL 中用 `/config` 查看「字段 | 生效值 | 来源」三列表格，`api_key` 只显示末 4 位；启动横幅在至少一个配置文件存在时追加 `config:` 行（首次启动生成模板后恒显示「全局」属预期），逐项来源以 `/config` 为准。

## 环境变量

优先读 `DEV_CODE_*`，兜底 `ANTHROPIC_*`；除 `DEV_CODE_WORKDIR` 外均可由配置文件提供（优先级见「配置文件」）：

| 变量 | 默认 | 说明 | 可由配置文件提供 |
| --- | --- | --- | --- |
| `DEV_CODE_API_KEY`（或 `ANTHROPIC_API_KEY`） | 无 | API 密钥，必填 | 可（仅全局配置） |
| `DEV_CODE_BASE_URL`（或 `ANTHROPIC_BASE_URL`） | `https://open.bigmodel.cn/api/anthropic` | Claude 兼容端点 | 可（全局 / 项目） |
| `DEV_CODE_MODEL`（或 `ANTHROPIC_MODEL`） | `glm-4.6` | 主模型名 | 可（全局 / 项目） |
| `DEV_CODE_FALLBACK_MODEL` | 空 | 备用模型；主模型重试链耗尽后自动切换，空表示禁用 | 可（全局 / 项目） |
| `DEV_CODE_MAX_TOKENS` | `8192` | 单次生成最大 token 数 | 可（全局 / 项目） |
| `DEV_CODE_WORKDIR` | 当前目录 | agent 读写文件、执行命令的工作目录 | 不可（不进配置文件） |
| `DEV_CODE_PERMISSION` | `trust` | 权限模式：`trust` \| `ask` | 可（全局 / 项目） |
| `DEV_CODE_CONTEXT_MAX_BYTES` | `100000` | 输入字节预算（system + tools + messages），超过触发压缩 | 可（全局 / 项目） |

## 斜杠命令

| 命令 | 作用 |
| --- | --- |
| `/mode` | 查看当前权限模式 |
| `/mode trust` / `/mode ask` | 切换权限模式 |
| `/config` | 查看生效配置与每项来源（`api_key` 只显示末 4 位） |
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
