# 端点 Agent 版本核验

## 对象与边界

端点详情的「Agent 版本」页签把 Axivow daemon 版本、会话中的产品版本、桥接协议版本和厂商发行渠道放在独立字段中。运行记录按端点、会话、运行、入口和观测版本保留。安装表按产品、分发方式和规范位置记录身份来源、版本来源和端点采集时间。发行表按产品、分发方式和渠道记录查询时间、最近确认时间及结果，支持确认、缓存和未知三种状态。

## 已核验的误判路径

- 安装清单 `EndpointProducts` 选取每种产品最近上报的一条安装记录，可能折叠同机多版本。旧字段只在已上报版本一致时提供标量。新页保留每个安装位置，资产卡片优先读取逐位置证据。gRPC 同时处理旧零值和新版显式 `ASSET_TYPE_AGENT`。新页签从 `runtime_events` 和 `agent_sessions` 读取会话证据，查询按组织及端点约束，过滤合成事件。
- Kilo Code 把 Axivow `plugin_version` 写入 `ProductVersion`。OpenClaw 的 `gateway_version` 和 DeepSeek Harness 的 `harness_version` 取自安装期 `bridge.json`，重启前后可能与实际进程不同。三处错误赋值已移除，当前 daemon 也会清理这类旧 spool 记录。新查询拒绝缺少来源的历史值。历史会话事件接口没有回填。
- Codex 的 `session_meta.cli_version` 描述创建会话时的运行时。只接收同一原生会话、`SessionStart` 的 `startup` 来源以及一分钟内写入的第一行元数据。恢复、未写盘、读取失败和不匹配均返回未知。读取限制为普通 `.jsonl` 文件，最多 128 KiB，不上传此次读取的原始内容。
- CLI 安装版本发现移除了对 PATH 候选的生产 `--version` 回退。Codex、Kilo、Qoder、OpenClaw 和 DSH 在入口关联包的名称与产品匹配时读取清单。Cursor CLI 缺少可用静态版本来源时保留未知。Cline 的 npm 包位置与未建立关联的 PATH 入口分开上报。能力探测及 OpenClaw 配置查询属于现有独立入口。

## 运行时核验范围

| 产品 | 进入运行版本字段的证据 | 本次验证 |
|---|---|---|
| Codex | 原生 hook 指向且与 session ID 对应的新会话 `session_meta.cli_version` | 实机 Orca Codex 的已保存原生元数据，另外跑通过版本采集夹具 |
| Cursor | 产品 hook 的 `cursor_version` | 官方文档与本仓库 hook 夹具，运行入口可能仍为 `unknown` |
| Cline | 产品 hook 的 `clineVersion` | 本仓库 hook 夹具，生产样本待验证 |
| Claude Code | `PostToolUse` 或 `PostToolUseFailure` 与当次工具记录关联 | 本机签名 `2.1.329` 的真实 CLI 调用了 Axivow Hook。会话 ID 和版本均与同一进程的 `system/init` 一致 |
| Qoder CLI、Qoder CLI 国内版 | 运行版本未知 | 官方 Hook Reference 与现有 adapter 契约观察到发行渠道，现有 hook 未验证运行版本 |
| Hermes | 运行版本未知 | 官方安装分发可查询，现有 hook 未验证当前 Python 发行身份 |
| Kilo Code、OpenClaw、DeepSeek Harness | 运行版本未知 | 已移除插件或安装期版本冒充运行版本的路径，协议可独立保留 |
| WorkBuddy | 运行版本未知 | 企业 Hook 契约与现有 adapter 载荷，`version` 扩展字段的宿主语义未验证；`genieVersion` 是安装包证据 |

2026-12-04 17:05:23 UTC，在本机读取 Orca 启动会话的 `ORCA_APP_VERSION=1.4.284`。同一环境中的原生 Codex 会话头有 `originator=orca_desktop` 与 `cli_version=0.174.0`，其中本工作会话的 `session_meta` 时间为 `2026-12-04T16:48:53.432Z`。Orca 的 GitHub Releases 在本轮查询返回 `v1.4.290`。Orca README 说明它可以托管原生 Chat UI 和 CLI。Codex App Server 是独立进程协议，`initialize` 是应用服务器连接握手。本次没有安装、启动或附加到另一个 App Server 进程，未把协议版本或 Orca 发行号当作其产品版本，也未启用基于握手的采集。

一手资料

- [Codex 原生 hook](https://developers.openai.com/codex/hooks/) · [App Server 协议](https://developers.openai.com/codex/app-server/) · [Codex SessionMeta 源码](https://github.com/openai/codex/blob/main/codex-rs/protocol/src/protocol.rs)
- [Claude Code Hooks Reference](https://code.claude.com/docs/en/hooks) · [Claude Agent SDK TypeScript 参考](https://platform.claude.com/docs/en/agent-sdk/typescript)
- [Cursor hooks](https://cursor.com/docs/agent/hooks) · [Cline hooks](https://docs.cline.bot/features/hooks)
- [Qoder Hook Reference](https://docs.qoder.com/cli/hooks-reference) · [Kilo CLI 安装](https://kilo.ai/docs/cli) · [Hermes](https://github.com/NousResearch/hermes-agent) · [腾讯 WorkBuddy 企业 Hooks](https://cloud.tencent.cn/document/product/1831/137030)
- [Orca 项目 README](https://github.com/stablyai/orca) · [Orca 发行渠道](https://github.com/stablyai/orca/releases/latest) · [Orca Native Chat](https://orca.dev/docs/agents/native-chat)

## 厂商发行查询

2026-12-04 18:04:53–55 UTC 重新向下列固定官方地址查询，均收到 HTTP 200。`latest` 与 `stable` 是独立 npm dist-tag。GitHub 使用发行重定向。Cursor CLI 静态读取安装器，Windows x64 桌面走厂商下载服务。WorkBuddy 网页未提供本次可确认的机器可读渠道。Orca 官方发行同批查询为 `v1.4.290`。这些数值只描述该查询时点。

| 产品和渠道 | 实际值 | 一手来源 |
|---|---|---|
| Codex CLI npm `latest` | `0.174.0` | [npm dist-tags](https://registry.npmjs.org/-/package/@openai%2Fcodex/dist-tags) |
| Claude Code CLI npm `latest` / `stable` | `2.1.336` / `2.1.332` | [npm dist-tags](https://registry.npmjs.org/-/package/@anthropic-ai%2Fclaude-code/dist-tags) |
| Cursor CLI 安装器 | `2026.12.02-8b70b6c` | [安装脚本](https://cursor.com/install)，静态读 `DOWNLOAD_URL` |
| Cursor 桌面 Windows x64 `stable` | `3.32.25` | [下载服务](https://cursor.com/api/download?platform=win32-x64&releaseTrack=stable) |
| Cline CLI npm `latest` | `3.0.76` | [npm dist-tags](https://registry.npmjs.org/-/package/cline/dist-tags) |
| Cline VS Code GitHub latest release | `4.1.28` | [GitHub Releases](https://github.com/cline/cline/releases/latest) |
| Kilo CLI npm `latest` | `7.8.40` | [npm dist-tags](https://registry.npmjs.org/-/package/@kilocode%2Fcli/dist-tags) |
| OpenClaw CLI npm `latest` | `2026.12.2` | [npm dist-tags](https://registry.npmjs.org/-/package/openclaw/dist-tags) |
| Hermes CLI GitHub latest release | `0.23.6` | [GitHub Releases](https://github.com/NousResearch/hermes-agent/releases/latest) |
| Qoder CLI 国际版和国内版 npm `latest` | 各 `1.1.106` | [国际版](https://registry.npmjs.org/-/package/@qoder-ai%2Fqodercli/dist-tags) · [国内版](https://registry.npmjs.org/-/package/@qodercn-ai%2Fqoderclicn/dist-tags) |
| DeepSeek Harness CLI npm `latest` | `0.2.2-rc.5` | [npm dist-tags](https://registry.npmjs.org/-/package/@deepseek-ai%2Fdsh/dist-tags) |
| WorkBuddy 桌面 | 未知 | [厂商下载页](https://www.workbuddy.ai/) |

后端以 3 秒截止时间并行查询固定来源。成功结果使用一小时内存缓存，失败一分钟后重试，同一来源的并发查询合并。上游失败时，24 小时内的最后确认值可作为缓存返回，同时保留原确认时间。空缓存及过期结果标为未知。

## 独立审阅逐项复核

原审阅与基线失败记录见 [端点 Agent 版本改造独立验收](./endpoint-agent-versions-review.md)。

| 审阅项 | 修改与验证 |
|---|---|
| 安装位置与版本 | 2026-12-04 17:50:49 UTC 复核 `D:/npm-global/node_modules/@anthropic-ai/claude-code/bin/claude.exe`。包名 `@anthropic-ai/claude-code`，manifest `2.1.329`，Authenticode `Valid`，签名者 `Anthropic, PBC`，PE `2.1.329.0`。验签后按绝对路径执行 `--version` 返回 `2.1.329 (Claude Code)`。2026-12-04 18:14:02.464697 UTC 的实际 Axivow 发现返回同一位置、身份来源 `claude-signed-pe`、版本来源 `claude-npm-manifest`。PostgreSQL 验证两个位置 `2.1.328`、`2.1.329` 均保留。规范位置相同而版本冲突时显示未知。旧上报保留原有资产字段，并标明旧适配器来源或后端时间。 |
| Claude 会话绑定 | 2026-12-04T17:59:43.6936232Z，本机签名 Claude 对回环模拟服务执行 `Read`，触发实际 Axivow Hook。spool 和 `system/init` 均记录会话 `1ad9525c-0071-49d2-8d40-6daad01f2e7e` 和版本 `2.1.329`。模型服务为回环 HTTP 夹具，使用测试密钥。经典 Hook 在转录文件末尾 256 KiB 内检查完整的 assistant 行，要求会话、当次工具 ID、记录时间均匹配。恢复入口、旧记录、截断与冲突的测试都返回未知。此路径没有使用 PID 或从文件版本反推启动版本。 |
| 忙端点与多版本 | 最近七天内的可信版本走独立部分索引查询。按会话、运行、产品、入口、产品版本和协议聚合。每个产品的未知运行只取最新 2,049 条活动事件进行去重，2048 条阈值用于声明抽样截断。每产品最多输出 100 条，已知优先，按实例轮转，超过任一阈值即输出 `truncated`。真实 PostgreSQL 通过 2,048 条后续无版本事件、同次运行两个版本、两产品和两实例配额、合成事件、外组织与其他端点隔离、旧 Kilo 插件数据回归。 |
| 发行缓存 | 每次返回时检查最后确认时间。23:59:30 上游失败，24:00:00 仍可返回缓存，24:00:01 返回未知，冷却结束时重试，恢复后返回新确认值。自动测试验证请求次数与时间。 |
| 正常抽屉入口 | Chromium 打开 `EndpointsPage` 的真实抽屉和「Agent 版本」页签。默认请求省略版本参数，页签才发独立请求。用未完成的请求验证加载状态，释放后显示两条安装、两条运行、未知及缓存。界面文字为「Agent 版本」及「安装 v…」。 |
| 普通资产请求 | 默认和显式 `false` 保持资产响应字段，同时避开运行版本存储和发行查询。显式 `true` 在组织端点鉴权后才执行。版本页签额外关闭 probes。模型与 MCP 调用继续使用默认共享函数。 |
| 迁移 89 | Goose 使用 `NO TRANSACTION`，通过 `CREATE INDEX CONCURRENTLY` 建索引。隔离的真实库中填充 500,000 行，并在同一条件下持有一个两秒的写事务。排队的普通建索引使另一 INSERT 等待 2.141 秒，并发建索引对应 0.062 秒。重跑 Up DDL 后两索引均有效，保留 500004 行。若中断发生在版本号登记前，重跑先并发删除同名残留，再重建。已登记的迁移由 Goose 跳过。Down 并发删除。 |

## 复现与限度

PowerShell 测试环境使用 `CGO_ENABLED=1`，`CC=C:/msys64/ucrt64/bin/gcc.exe`，把 `C:/msys64/ucrt64/bin` 加入 `PATH`，并令 `TEMP`、`TMP` 和 `GOTMPDIR` 指向 ASCII 路径 `F:/tmp/axivow-item7`。

```powershell
# 仅在此实验隔离集群上执行重建 schema 的存储测试。
powershell -NoProfile -ExecutionPolicy Bypass -File F:/tmp/axivow-item7/verify_pg_final.ps1
go test ./backend/internal/inventory ./backend/internal/productversion ./backend/internal/transport/http ./backend/internal/transport/agentgrpc -count=1
go test ./agent/internal/runtime ./agent/internal/adapter/... -run 'TestToolTranscriptVersionBinding|TestSessionStartupRecordsVersionButResumeDoesNot|TestCodexStartupVersion|TestHandleHookObservesSessionStart|TestHandleHookRecordsEvidenceAndOmitsUserEmail|TestEventRecordCarriesClineVersion|TestHandleHookRecordsScrubbedEvent|TestNormalizeToolBefore|TestEventRecordNativeIDs' -count=1
go test -overlay F:/tmp/axivow-item7/live_discover_overlay.json ./agent/internal/discovery/claudecode -run TestLiveClaudeInstallLocal -v -count=1
go build -o F:/tmp/axivow-item7/axivow-agent.exe ./agent/cmd/axivow-agent
# 核对 Claude 绝对路径的签名后运行回环测试。
python F:/tmp/axivow-item7/claude_live.py
Set-Location frontend
npm exec -- max setup
npm run tsc
npm run build
npm run test -- src/components/AIInventory/product-versions.test.tsx src/components/AIInventory/model.test.ts
```

本机隔离脚本持有 `Global\AxivowDeveloperPostgres5432` 锁，确认 5432 空闲，调用 `initdb` 新建实验目录，并核对该目录 `postmaster.pid` 与 `127.0.0.1:5432` 的监听 PID。六项定向测试通过。负载试验使用同一实例中的独立 `migration_load` 数据库。脚本停止该实例后释放锁。原始记录位于 `F:/tmp/axivow-item7/postgres-final.log`，发行查询脚本与逐项 UTC 结果位于 `release_checks.py` 和 `release_checks.json`。

HTTP、agentgrpc、inventory、productversion 全包与版本定向运行时用例通过。前端 16 项用例、类型检查和生产构建通过。Windows 全量 discovery 失败项在 `c07c523` 基线复现，包括 POSIX 权限、路径和 shell 夹具。独立审阅已复现的 token OS 绑定与 `syscall.Kill` 编译问题沿用其原始结论，未计为通过。

实际运行覆盖本机 Claude CLI 的经典 `PostToolUse` 和保存的 Orca Codex 新会话元数据。Claude 无工具事件、转录尚未落盘和缺少当次工具证据的恢复场景仍可为未知。SDK `system/init` 用于实测交叉核对，生产入口仍为经典 Hook。PATH 之外的原生、IDE 与部分多安装布局依赖现有扫描范围，尚无跨平台实机矩阵。缺少已关联的文件、包清单或厂商握手时保留未知。七天查询受配置的事件保留期与每产品上限约束。其余需求与版本改动的合并验收留待负责人执行。
