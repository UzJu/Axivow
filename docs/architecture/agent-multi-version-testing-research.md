# AI Agent 多版本 / 多 OS 真实自动化测试调研

- 状态：调研报告，供测试体系设计决策；未包含实现
- 调研日期：2026-11-02
- 方法：4 个并行调研 subagent（Claude Code、其他 Agent、探针 OS 兼容性、编排与 CI）+ 本机关键机制复现验证
- 事实分级：**[已复现]** 本次在本机执行验证；**[调研实测]** 调研 subagent 在本机执行（未逐条复核）；**[官方]** 官方文档/源码；**[社区]** 第三方实践/issue；**[未验证]** 无可靠来源

## 结论摘要

1. **核心机制可行且已复现。** 用自写本地 fake Anthropic 端点（`ANTHROPIC_BASE_URL`）驱动真实 Claude Code headless，可完整走完"prompt → tool_use → PreToolUse/PostToolUse → 工具真实执行 → 第二轮结束"，全程零真实模型调用。这是整套测试体系的基础。
2. **真实产品与真实模型不应作为主回归手段。** 建议 5 层：L0 单元/契约、L1 adapter 契约、L2 真实二进制集成、L3 真实产品版本 + fake 模型、L4 全 OS VM 矩阵。L0–L2 每 PR，L3 每 PR 冒烟 + 夜间全量，L4 夜间/发版门禁。
3. **版本矩阵必须是声明式的**（YAML + 下载 URL + sha256 lock），禁止在测试代码里写死 latest；夜间轮询上游版本并生成"能力差异报告"，人工确认后入矩阵。
4. **Claude Code 版本可完全 pin**（npm 精确版本 / 原生安装器指定版本 / GitHub Releases 历史构建）。**Codex 也可 pin**（npm 精确版本），但 `codex exec` 的 hook 事件覆盖跨版本不稳定，不能作为事件矩阵来源；应以源码 JSON Schema + fixture + app-server 通知为准。
5. **探针 OS 支持矩阵应收敛到仍受厂商维护的版本**；EOL 系统（macOS 12/13、Windows 10、Server 2016、Ubuntu 20.04、Debian 11）只做季度兼容冒烟。需要产品明确"Go 运行时下限 ≠ Axivow 支持承诺"。
6. **基础设施最小组合**：Apple Silicon 开发机用 Tart（macOS VM）+ Lima/Multipass（Linux）+ 1 台 x86 机器（Windows/Server）+ GitHub Actions 托管 runner 做冒烟；自托管 runner 只接 `schedule`/`workflow_dispatch`，绝不接 PR。
7. **工作量量级**：P0 最小可用 10–12 人日，P1 10–14 人日，P2 15–20 人日（1–2 人）。

## 1. 测试分层

| 层 | 覆盖目标 | 依赖 | 时长 | 频率 | 运行位置 |
| --- | --- | --- | --- | --- | --- |
| L0 单元/契约 | hook payload codec、事件映射、版本解析、DLP 规则、策略决策、覆盖声明 | Go 1.26、各 adapter `testdata/hooks` fixture | <2 min | 每 PR | 托管 ubuntu；平台相关包加 macOS/Windows |
| L1 adapter 契约 | 所有产品对同一标准化行为一致：install/uninstall 幂等、所有权标记、用户配置保留、未知字段保留、同步点输出 schema、fail-open/fail-closed | Go + 共享 contract harness + 各产品 fixture | 3–5 min | 每 PR | 托管三 OS |
| L2 真实二进制集成 | 构建 `axivow-agent`，隔离 HOME/`CODEX_HOME`/`CLAUDE_CONFIG_DIR`，真实 install/uninstall/hook stdin/stdout、spool、策略缓存；不装真实 AI 产品 | Go、临时目录、现有 `test/integration` 模式 | 5–10 min/OS | 每 PR | 托管三 OS |
| L3 真实产品 + 版本 + fake 模型 | 安装指定版本真实产品，指向本地 fake 模型端点，跑确定性回合，验证 hook 触发、阻断/改写、事件上报 | 产品二进制、fake LLM、trust/onboarding 预置 | 10–20 min/产品版本 | PR 冒烟；夜间全量 | 托管 ubuntu 为主；macOS 用自托管 VM |
| L4 全 VM 矩阵 | OS × arch × 安装包（pkg/msi/deb/rpm）× 服务管理（launchd/SCM/systemd）× 升级回滚 × 卸载残留 | 自托管 macOS/Windows/Linux VM、管理员权限、快照复位、可选重启 | 30–60 min/OS job | 夜间轮转；发版全量 | 仅自托管 VM |

原则：

- 真实产品和真实版本只用来验证"接线与真实行为"，不用来穷举事件矩阵。
- 决策语义、字段兼容、DLP 用 fixture 直调 handler 保证可重复和快速反馈。
- 事件是否 supported 以"该版本实测触发"为准，不能以文档宣称覆盖；未触发项明确标 `unknown`/`unsupported`。
- 现有 `test/integration` 的"PATH 无产品就 Skip"在 CI 会静默通过，必须拆开：L2 不依赖产品，L3 在矩阵声明要测时缺失必须失败而非 skip。

## 2. 无真实模型调用的确定性测试

### 2.1 本次复现验证 [已复现]

环境：macOS，Claude Code 2.1.314，临时 `CLAUDE_CONFIG_DIR`，本地 Go fake 服务，`claude -p --output-format json`。

验证 1：纯文本回合

```bash
CLAUDE_CONFIG_DIR="$CFG" DISABLE_UPDATES=1 \
ANTHROPIC_BASE_URL=http://127.0.0.1:18765 \
ANTHROPIC_API_KEY=sk-ant-api03-dummy \
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
claude -p "say hi" --output-format json --model claude-sonnet-5 < /dev/null
```

结果：`result=FAKE_OK`、`is_error=false`、`num_turns=1`、`cost≈0`。

验证 2：工具调用 + Hook

fake 服务第一次返回 `tool_use`（Bash），第二次检测到请求含 `tool_result` 后返回文本；`--settings` 注入 PreToolUse/PostToolUse hook，把 stdin 原样落盘。

结果：

- `result=DONE_AFTER_TOOL`、`num_turns=2`；
- 工具真实执行（目标文件内容 `axivow-e2e`）；
- PreToolUse stdin 字段：`cwd, effort, hook_event_name, permission_mode, prompt_id, session_id, tool_input, tool_name, tool_use_id, transcript_path`；
- PostToolUse 额外包含 `tool_response, duration_ms`。

证明：工具类 hook、DLP、阻断语义都可以脱离真实模型和真实 API 费用测试。**未验证**：Mods 插件在该隔离环境下的加载行为、Desktop/VS Code 表面、其他产品版本。

### 2.2 fake LLM 设计要求

建议自写 Go 标准库服务（`test/tools/fakellm`），不用社区 Node/JVM mock 作为 CI 门禁依赖：

- 同时暴露 Anthropic `POST /v1/messages`（含 `count_tokens`）与 OpenAI `POST /v1/responses`（Codex 必需）、`/v1/chat/completions`（其余产品）。
- SSE 事件序列严格按协议实现：Anthropic `message_start → content_block_start(tool_use) → input_json_delta → content_block_stop → message_delta(stop_reason=tool_use) → message_stop`；OpenAI Responses 按 `response.created → output_item.added(function_call) → function_call_arguments.delta/done → response.completed`。
- 按 `session_id + 请求序号` 推进剧本，支持工具调用/最终文本/错误/延迟/断流/429/5xx 注入。
- 记录完整请求到 JSONL，供断言"第二轮请求确实携带 tool_result""模型名/认证头正确"。
- 端口用 `:0` 或测试分配，避免并行冲突。调研过程中就出现过 subagent 遗留的 8765 端口服务被另一测试误连的情况。

### 2.3 现成方案对比

| 方案 | SSE | 工具调用 | 结论 |
| --- | --- | --- | --- |
| WireMock | 非一等能力，长连接流受限 | 需手工拼 body | 不适用 |
| MockServer | 支持 SSE 事件 | 可编排 | 可作对照，不作核心 |
| Prism | 无 SSE | 静态 JSON | 不适用 |
| 社区 llm-mock 类 | 支持 | 支持 | 单维护者/供应链风险，仅探索 |
| 自写 Go fake LLM | 完全可控 | 完全可控 | **推荐** |

## 3. Claude Code 多版本测试

### 3.1 版本获取与 pin

| 渠道 | 方法 | 注意 |
| --- | --- | --- |
| npm | `npm view @anthropic-ai/claude-code versions --json`；`npm i -g pkg@x.y.z --prefix /opt/cc/x.y.z`；`npm pack @anthropic-ai/claude-code-darwin-arm64@x.y.z` 可解包出原生二进制 | 全局升级会原地替换；矩阵不要依赖单一全局安装 |
| 原生安装器 | `curl -fsSL https://claude.ai/install.sh \| bash -s 2.1.287`；`claude install <ver>` | 安装器会自动清理旧版本，只保留少数几个，不能作为长期版本仓库 |
| GitHub Releases | 每个 tag 提供 `claude-<os>-<arch>.tar.gz` + `SHASUMS256.txt` + `.sig` | 最适合 CI 锁定与离线制品 |
| Desktop | 无官方历史版本归档，社区镜像需校验 | 仅手工冒烟 |
| VS Code | 扩展版本号 = 内置 Claude Code 版本；可下载指定版本 VSIX | 历史版本可从 Marketplace/Open VSX 获取 |

当前版本基线 [已复现]：npm `stable=2.1.309`、`latest=2.1.316`；本机 2.1.314。Mods 门槛：CLI 2.1.287、Desktop 2.1.286、VS Code 2.1.299 [官方/调研]。

### 3.2 隔离

- `CLAUDE_CONFIG_DIR` 必须是绝对路径，会把 `~/.claude` 与 `~/.claude.json` 整体迁移；项目/本地 settings 中设置会被忽略。
- `DISABLE_UPDATES=1` 必须设置；只设 `DISABLE_AUTOUPDATER=1` 不够。
- OAuth/keychain 凭证不随配置目录隔离；CI 用假 API key，避免读 keychain。
- 临时工作目录 + `--settings` 显式注入；`--restricted` 可忽略 user/project/local settings。
- **禁止**用 `--bare` / `--safe-mode` 做 hook 测试（会跳过 hooks/plugins）。
- `-p` 会跳过 workspace trust，且校验失败的 settings 被静默忽略；断言必须确认 hook 真的执行，不能只看退出码。
- 不重定向 stdin 会固定等待约 3 秒，统一 `< /dev/null`。

### 3.3 建议版本集合

| 类别 | 版本 | 理由 |
| --- | --- | --- |
| 最低支持（CLI/Desktop/VS Code） | 2.1.287 / 2.1.286 / 2.1.299 | Mods 正式门槛 |
| 能力边界 | 2.1.251 / 2.1.274 / 2.1.290 / 2.1.300 / 2.1.309 | 模型切换 hooks、`mcp_server` 字段、任务 `agent_id`、插件 Worktree 配合、`turn.step` 修复 |
| 稳定通道 | 2.1.309 | `stable` dist-tag |
| 最新 | 2.1.316 | `latest` dist-tag |
| 回归 | 各留 N-1/N-2 | 捕捉刚引入的回归 |

### 3.4 33 个 Settings Hook 事件的可触发性

| 组 | 自动化触发方式 | 判定 |
| --- | --- | --- |
| SessionStart / Setup / SessionEnd | `claude --init-only --settings ...` 一次触发 Setup(init)、SessionStart(startup)、SessionEnd(other) [调研实测]；resume/clear/compact/fork 用对应参数 | 可自动化 |
| UserPromptSubmit / UserPromptExpansion / MessageDisplay | `-p "文本"`；`-p "/skill args"`；fake 模型返回文本 | 可自动化 |
| PreToolUse / PostToolUse / PostToolUseFailure / PostToolBatch / PermissionDenied | fake 模型返回 tool_use、错误 tool_result、多 tool_use、deny 规则 | 可自动化（本次已复现 Pre/Post） |
| SubagentStart/Stop、TaskCreated/Completed | fake 模型发起 Agent/Task 工具调用 | 大体可自动化 |
| TeammateIdle | 依赖 agent team | headless 不可靠，fixture |
| Stop / StopFailure | 正常 `end_turn` vs fake 返回 429/500 | 可自动化 |
| ConfigChange / CwdChanged / FileChanged | 会话中改 settings、Bash `cd`、`watchPaths` 后 touch | 可自动化 |
| DirectoryAdded | `/add-dir` 需 TUI | 部分 fixture |
| WorktreeCreate / WorktreeRemove | `--worktree` 可触发 Create；Remove 多发生在交互退出 | Create 可自动化，Remove fixture |
| PreCompact / PostCompact | 逼自动压缩或 TUI `/compact` | CI 不稳，fixture |
| PreModelSwitch / PostModelSwitch | TUI `/model` 或 stream-json 控制请求 | 视版本，fixture 兜底 |
| Notification | idle/permission 提示有 TUI 计时 | CI 不稳，fixture 或测试 Mod 触发 |
| Elicitation / ElicitationResult | 本地 fake stdio MCP server 主动发起 | 可自动化 |
| InstructionsLoaded | 启动加载 CLAUDE.md / 嵌套目录懒加载 | 可自动化 |

无法在 headless/CI 稳定触发的事件，用两条断言组合：①录制真实 TUI payload 做版本化 fixture，直调 handler 验证决策；②单独断言"hook 确实被 Claude Code 调用"，避免只测 handler 不测接线。stdin 字段随版本漂移（如 2.1.234 移除 `bypass_permissions_disabled`、2.1.274 新增 `mcp_server`、2.1.290 新增任务 `agent_id`），fixture 必须带版本区间。

### 3.5 Mods 插件

- 测试加载用临时 `CLAUDE_CONFIG_DIR` + `--plugin-dir`，不碰用户 `~/.claude`；`~/.claude/skills/<name>/` 是自动加载路径。
- `claude plugin validate --json <dir>`：静态检查事件注册、API 调用、错误，可入 CI。
- `claude plugin test <dir>`：官方测试套件，无会话/无登录/无网络，5 秒/用例，可直接断言 `turn.step` async generator 的 `next(e)`/deny/改写语义。**这是 Mods 决策语义的首选回归手段。**
- `claude plugin eval` 每次都调用真实模型，只适合质量趋势，不能作阻断门禁。
- Desktop 无自动化入口；VS Code 聊天 webview 无公开自动化 API，只能手工冒烟 + `plugin test` 的 `$.ui.mount` 覆盖绘制语义。

### 3.6 主要坑

1. 自更新/旧版本清理替换被测二进制 → 每版独立目录 + `DISABLE_UPDATES=1` + 校验 `SHASUMS256.txt`。
2. npm 包要求 Node 22+；不要 `sudo npm -g`。
3. hook stdout 只允许单个 JSON 对象；日志混入 stdout 会破坏决策。
4. SessionEnd 默认预算约 1.5 秒，Mods 单事件约 10 秒。
5. `--include-hook-events` 对 Notification、SessionEnd、PreCompact/PostCompact 不产生 `hook_started`，不能只靠流事件判定。
6. macOS 下载二进制注意 quarantine 与签名校验；VSIX 直链可能 gzip 压缩。
7. Windows hook 路径为反斜杠，匹配前需归一化。

## 4. Codex 与其他 Agent

| 产品 | 版本 pin | headless | 模型 mock | hook 自动触发 | 建议版本 |
| --- | --- | --- | --- | --- | --- |
| Codex | npm `@openai/codex@x.y.z`、GitHub Releases | `codex exec --json` | 可行：`model_providers` + `wire_api="responses"` | 高难度：exec 事件覆盖随版本变化 | 0.124.0 / 0.141.0 / 0.166.0 |
| Cursor | 安装脚本内置 build 号，改 URL 可装任意 build | `agent -p` | 不可行（无自定义 provider） | 中：`-p` 仅部分事件 | 3.0.0 / 3.27.22 |
| Cline | npm `cline@x.y.z`、VSIX | `cline --json` | 可行：OpenAI 兼容 base URL | 低-中：`cline hook` stdin 入口 | 3.36.0 / 4.1.26 |
| Kilo Code | npm `@kilocode/cli@x.y.z` | `kilo run --auto --format json` | 已 VM 实测 | 低：插件 + mock 已实测 | 7.8.0 / 7.8.18 |
| Hermes | install.sh / git tag / pip（PyPI 与 GitHub 不同步） | CLI/gateway | 可行：`OPENAI_BASE_URL` | 低：`hermes hooks test` 免模型 | 0.20.5 / 0.22.5 |
| OpenClaw | npm `openclaw@x.y.z` | `openclaw agent exec --json` | 已 VM 实测 | 低 | 2026.10.9 |

Codex 要点：

- 隔离：`CODEX_HOME`（目录必须预先存在，Codex 不自动创建）、`CODEX_SQLITE_HOME`；`--ephemeral` 不落会话；`--ignore-user-config` 会连 hooks 配置一起跳过，测试优先临时 `CODEX_HOME`。
- mock provider：`wire_api` 只接受 `responses`，服务端必须实现 `/v1/responses` SSE；用 `-c` 覆盖而不写真实配置。
- **风险**：社区 issue 显示 `codex exec` 在多个版本只触发部分事件（如仅 `UserPromptSubmit`），且 hook trust 门控需要 `--dangerously-bypass-hook-trust`。不能假设 12 个事件都会触发，必须逐版本实测并记录实际触发集合。
- 权威契约：源码 `codex-rs/hooks/schema/generated/*.schema.json` 与 app-server 的 `HookEventName.ts`；CI 可按 tag diff 这两处发现新增/改名事件。
- 更稳的验证路径：直调安装后的 hook 命令 + fixture；用 `codex app-server` 的 `hooks/list`、`hook/started|completed` 通知断言安装、信任与派发；真实 exec 只做少量冒烟。

其他产品共性：Cursor 无 provider 注入点，只能跳过模型层；Cline/Kilo/Hermes/OpenClaw 都支持 OpenAI 兼容端点；Hermes 的 `hermes hooks test`、Cline 的 `cline hook` 是最友好的免模型测试入口。

统一框架可抽象的公共层：安装/版本解析 adapter、隔离 Home（`CODEX_HOME`/`CLINE_DATA_DIR`/`HERMES_HOME`/临时 HOME）、mock 模型服务、payload fixture、契约漂移监测、结果语义（只写 `emitted_deny`/`emitted_redact`/`would_block`/`not_applied`）。

## 5. 探针跨 OS 兼容性测试

### 5.1 OS 矩阵建议

| OS | 厂商支持状态 | 建议 | 理由 |
| --- | --- | --- | --- |
| macOS 12 Monterey | 2024-07 最后安全更新 | 季度冒烟 | 已 EOL；Go 1.26 是最后支持它的 Go 线 |
| macOS 13 Ventura | 2025-08/09 末版 | 季度冒烟 | 已 EOL |
| macOS 14 Sonoma | 预计 2026 秋起停止（推算） | 冒烟 | 过渡存量 |
| macOS 15 Sequoia | 预计 2027 秋 | 必测 | 当前主力 |
| macOS 26 Tahoe | 2025-09 发布，预计 2028 秋 | 必测 | 最新稳定、最后支持 Intel |
| macOS 27 | 2026-09 发布，预计 2029 秋 | 必测 | 最新；仅 Apple Silicon |
| Windows 10 22H2 | 2025-10-14 EOL（ESU 状态需再确认） | 季度冒烟 | 存量仍大但无常规补丁 |
| Windows 11 25H2 / 26H2 | 2027-10 / 2028-10（Home/Pro） | 必测 | 当前与最新 |
| Server 2016 | 2027-01-12 | 有限冒烟 | Go 支持但临近 EOL |
| Server 2019 / 2022 / 2025 | 2029-01 / 2031-10 / 2034-11 | 必测 | 企业存量与主力 |
| Ubuntu 20.04 | 标准支持 2025-05 结束 | 不测 | 已过标准支持 |
| Ubuntu 22.04 / 24.04 / 26.04 | 2027-05 / 2029-05 / 2031-05 | 必测 | 存量、主力、最新 LTS |
| Debian 11 | LTS 2026-08-31 | 不测 | 已 EOL |
| Debian 12 / 13 | 2028-06 / 2030-06 | 必测 | 主力与最新 |
| RHEL 8 / 9 / 10 | 2029-05 / 2032-05 / 2035-05 | 必测 | 企业存量与主力 |

关键取舍：旧 OS 的测试价值主要是"存量客户兼容声明"，不是回归收益。建议用"支持矩阵文档 + 季度冒烟"替代全量 nightly，避免为 EOL 系统维护镜像与补丁链。Apple 的 EOL 日期不公开，表中 macOS 14/15/27 为推算，需在发布决策前复核。

**必须明确的产品决策**：仓库当前写的是 Go 1.26 基线（macOS 12+、Win10/Server 2016+、kernel 3.2+）。这是 Go 运行时下限，不应自动变成 Axivow 支持承诺。若产品要声明支持 macOS 12，就必须保留相应测试；否则应把文档改为"Go 运行时下限 / 不承诺全功能支持"。

### 5.2 虚拟化与云方案

| 方案 | 能力 | 限制 | 自动化 | 结论 |
| --- | --- | --- | --- | --- |
| Tart | Apple Silicon 上 macOS guest + Linux | 每 host 同时最多 2 个 macOS VM；无嵌套虚拟化；host 需 macOS 13+ | 高：clone/headless/`tart exec`/Packer | **推荐 macOS** |
| Parallels | macOS guest；Windows 11 ARM | 不支持 Win10/Server ARM；偏 GUI | 中 | 交互调试 |
| UTM / VirtualBuddy | macOS、Linux、Win11 ARM | x86 模拟极慢 | 低-中 | 辅助 |
| AWS EC2 Mac | macOS，含 Intel `mac1.metal` | 24h 最小计费；成本高 | 高 | 发版前 Intel 验证 |
| GitHub Actions | macOS 15/26（arm64）、Windows 2022/2025、Ubuntu 22.04/24.04 | 无 macOS 12/13、无 Win10/Server 2016；macOS 分钟 10x | 最高 | 每次提交冒烟 |
| Lima / Multipass | Linux arm64，真实 systemd | Multipass 新版需 macOS 14+ | 高 | **推荐 Linux** |
| Docker | 应用级冒烟 | 无 systemd/launchd，测不了服务注册 | 高 | 仅冒烟 |

推荐组合（以 Apple Silicon 开发机为主）：

1. 本机：Tart 跑 macOS 15/26（必要时 27）arm64；Parallels 跑 Win11 ARM 做交互调试；Lima 跑 Ubuntu/Debian/RHEL arm64。
2. x86 覆盖：1 台 x86 mini PC 或旧 Intel Mac（Proxmox/Hyper-V）跑 Windows 10、Server 2016–2025、Linux amd64。Apple Silicon 上没有官方 Windows 10 虚拟化路径，云上也没有通用 client 镜像授权。
3. 云：GitHub Actions 承担 PR 冒烟；EC2 Mac 仅在发版前做 Intel/macOS 验证。
4. 现有 Parallels 的 `10.211.55.9` 应转为专用测试 runner，不与他人开发环境共用。

### 5.3 分平台验收清单（摘要）

| 平台 | 必测项 |
| --- | --- |
| macOS | `pkgutil --check-signature`、`spctl -a -vv`、launchd 注册/KeepAlive/重启、Gatekeeper 干净机、SIP 开启下工作、TCC/FDA 边界、arm64/Intel、系统域 daemon + 用户 hooks 并存、完全卸载零残留 |
| Windows | MSI 静默安装/卸载与退出码、SCM 服务、`Get-AuthenticodeSignature`、UAC、Defender/EDR 干扰、注册表/ProgramData 残留、Server Core 无 GUI、多用户并存 |
| Linux | systemd enable/start/stop/disable、非 systemd 发行版边界、SELinux/AppArmor、静态二进制（`ldd`）、旧内核冒烟、卸载后 unit/配置/日志清理 |
| 共性 | root daemon 与普通用户 AI Agent 并存、0600 权限、代理/离线、时钟偏差、休眠唤醒、网络切换、磁盘满、日志轮转 |

### 5.4 快照 vs 每次重装

- 安装/卸载残留类测试用**每次从黄金镜像 clone 全新 VM**，基线绝对干净、可复现。
- 快照只用于升级测试（升级前打点）和本地调试；长期快照链会漂移，不能替代 clone。
- 每个 VM job 结束强制复位并检查残留，失败现场先归档再复位。

### 5.5 成本与工期

- 2 台 Mac mini + 1 台 x86 mini PC 约 1.5–2 万元（未核价）；EC2 Mac 每次发版约 24h、约 $15.6（第三方报价，未官方核实）。
- harness 3–4 周，三平台加固各 1–2 周，合计 6–8 周（1–2 人）。

## 6. 统一测试框架设计

### 6.1 组件

1. **版本通道 adapter**：每产品一个，输出（可安装版本列表、安装命令、版本探测命令），支持 npm dist-tags、GitHub Releases、安装脚本内嵌 build、VSIX。
2. **隔离 Home 层**：临时 HOME + 产品环境变量；测试前后对真实 home 做哈希比对，断言零改动。
3. **fake LLM**：一个服务同时支持 Anthropic Messages 与 OpenAI Responses/Chat Completions。
4. **fake backend**：`test/fakebackend` 实现 Agent gRPC `Connect` 与 enroll HTTP，脚本化 Welcome、PolicySnapshot、ACK、命令下发；Agent YAML 指向 loopback。
5. **fixture 层**：`agent/internal/adapter/<product>/testdata/hooks/` 为 golden；新增 `versions/<min>-<max>/` 保留历史，不覆盖。
6. **矩阵 runner**：Go 实现，读取 YAML，按层/OS/产品调度；SSH（macOS/Linux）与 WinRM/OpenSSH（Windows）执行；结果转 JUnit XML。
7. **漂移监测**：按产品声明 schema 源（Claude Code changelog/types、Codex generated schema、Cline `hooks.proto`、Kilo plugin types、Hermes `shell_hooks.py`、OpenClaw plugin SDK），夜间 diff 已 pin 版本 vs 最新 tag。

### 6.2 版本矩阵示例

```yaml
schema: axivow.test-matrix/v1
products:
  - id: claude-code
    source: npm                 # @anthropic-ai/claude-code
    surfaces: [cli]
    versions: ["2.1.287", "2.1.309", "2.1.316", "latest"]
    hooks: {mode: settings+mods, mods_floor: "2.1.287"}
    e2e: {runner: hosted-linux, protocol: anthropic-messages}
  - id: codex
    source: github-release      # openai/codex
    surfaces: [cli]
    versions: ["0.124.0", "0.166.0", "latest"]
    hooks: {floor: "0.124.0", headless_flag: "--dangerously-bypass-hook-trust"}
    e2e: {runner: hosted-linux, protocol: openai-responses}
os_targets:
  - {os: linux, arch: amd64, runner: ubuntu-24.04, layers: [L2, L3]}
  - {os: darwin, arch: arm64, runner: self-hosted-macos-vm, layers: [L2, L3, L4]}
  - {os: windows, arch: amd64, runner: self-hosted-win-vm, layers: [L2, L4]}
skips:
  - {product: cline, layer: L3, reason: "VS Code 需 GUI，先人工 VM", until: "2026-12-31"}
```

配套 lock 文件记录解析后的版本、下载 URL、sha256、下载时间；CI 按 lock 文件 hash 缓存制品。

### 6.3 产品代码需要增加的能力（设计建议）

| 能力 | 侵入性 | 价值 | 建议 |
| --- | --- | --- | --- |
| `version --json`（产品/adapter/能力） | 低 | 高 | P0 |
| `hook --capture-dir`（原样落盘 stdin + 元数据，0600） | 低 | 高 | P1 |
| `install/uninstall --dry-run` | 低 | 中 | P1 |
| `doctor --json` | 中 | 中 | P1 |
| 全局 `--state-dir` | 中，且与"业务配置不用 flag"冲突 | 低 | 不新增，测试用 YAML |
| fake backend | 无产品改动 | 高 | P0 |

### 6.4 结果语义

只记录 `emitted_deny`、`emitted_redact`、`would_block`、`not_applied`、`unknown`；不得把"hook 已安装/已触发"写成"已阻断"。不可检查项显式记录原因，不静默通过。

## 7. CI 架构

```mermaid
flowchart LR
  subgraph PR[PR / push]
    A[L0 unit 三 OS] --> B[L1 adapter contract 三 OS] --> C[L2 real binary 三 OS] --> D[L3 smoke: 每产品 1 pin 版本, ubuntu]
  end
  subgraph N[Nightly]
    V[版本发现] --> CD[能力差异报告]
    E[L3 全版本矩阵] --> F[L4 macOS VM]
    E --> G[L4 Windows VM]
    E --> H[L4 Linux VM]
  end
  subgraph R[Release gate]
    I[按 lock 全量 L0-L4] --> J[安装/升级回滚/卸载残留] --> K[允许打 tag]
  end
```

- PR 目标 <15 分钟；路径过滤；adapter 改动强制 L1/L2 全产品；并发取消。
- 自托管 runner **绝不接** `pull_request`/`pull_request_target`；只由 `schedule`/`workflow_dispatch`/受保护分支触发；每 job 快照复位或 ephemeral runner；独立 VLAN，无生产凭证。
- 产物：`junit.xml`、hook stdin/stdout、spool 快照、mock 请求日志、CLI stream-json、VM 控制台日志、安装包 manifest；失败现场 `if: always()` 上传。
- 重试原则：L0/L1 不重试；L2–L4 仅基础设施错误重试 1 次并标注；断言失败不重试。
- 仓库当前没有 `.github/workflows`，需从零搭建。

## 8. 实施路线

| 阶段 | 内容 | 人日 |
| --- | --- | --- |
| P0 | PR 流水线；L0–L2 三 OS；Go fake LLM（Anthropic + Responses，一次 tool 回合）；Claude Code/Codex 各 1 个锁定版本 L3（ubuntu）；JUnit + 失败现场；`version --json`；fake enroll/gRPC | 10–12 |
| P1 | 版本矩阵 YAML + lock；夜间版本发现与能力差异报告；`hook --capture-dir`；Claude Code/Codex 多版本；自托管 macOS/Windows 的 L4 安装/卸载/服务基础用例；趋势报告 | 10–14 |
| P2 | 全 OS×arch×安装包矩阵；升级回滚；卸载残留与重启恢复；VS Code/Desktop 表面；离线制品镜像；release gate 自动化 | 15–20 |

## 9. 风险与未验证项

1. Claude Code 在全新 `CLAUDE_CONFIG_DIR` + `-p` 下 Mods 插件的完整加载行为需实测；社区 issue 显示项目信任与插件加载可能静默跳过。必须断言阳性对照（插件确实加载），不能只看退出码。
2. Codex `codex exec` 各版本的 hook 触发集合未确认；必须以逐版本实测结果作为 supported 依据。
3. OpenAI Responses 字段级 schema 未在本次调研中官方确认，接实现前需复核。
4. Desktop / VS Code 聊天 UI 无公开自动化入口，只能手工冒烟或 Accessibility 自动化（未验证）。
5. macOS 14/15/27 的确切 EOL 日期为推算；Windows 10 ESU 状态需复核。
6. Tart 的 macOS 12 guest 在新 host 上能否稳定启动未验证。
7. 成本数据（Mac mini、EC2 Mac、Parallels 授权）未核价。
8. 仓库现有 `codex_hook_e2e_test.go` 的 skip 逻辑会掩盖"矩阵要求测但环境缺失"，需要改造。

## 10. 主要来源

- Claude Code：<https://code.claude.com/docs/en/setup>、<https://code.claude.com/docs/en/cli-reference>、<https://code.claude.com/docs/en/env-vars>、<https://code.claude.com/docs/en/hooks>、<https://code.claude.com/docs/en/plugins/mods/>、<https://code.claude.com/docs/en/plugins/mods/test>、<https://code.claude.com/docs/en/plugin-evals>、<https://code.claude.com/docs/en/changelog>、<https://github.com/anthropics/claude-code/releases>
- Codex：<https://github.com/openai/codex>（源码 `codex-rs/hooks/`、`model-provider-info`、`exec`）、npm `@openai/codex`、issues #32491、#46210、#18607、#25875
- 其他产品：cursor.com/docs/agent/hooks、docs.cline.bot/customization/hooks、kilo.ai/docs/automate/extending/plugins、hermes-agent.nousresearch.com/docs、docs.openclaw.ai/cli/agent
- Go：<https://go.dev/wiki/MinimumRequirements>
- OS 生命周期：learn.microsoft.com/windows/release-health、ubuntu.com/about/release-cycle、wiki.debian.org/LTS
- 虚拟化：tart.run、docs.veertu.com/anka、parallels.com、github.com/actions/runner-images、learn.microsoft.com/azure/devops/pipelines/agents/hosted-deprecation-schedule
- Mock 工具：mock-server.com、github.com/wiremock/wiremock/issues/460、github.com/theblixguy/llm-mock-server
