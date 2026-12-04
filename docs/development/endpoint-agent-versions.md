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
| 忙端点与多版本 | 最近七天内的可信版本走独立部分索引查询。按会话、运行、产品、入口、产品版本和协议聚合。七天窗口中的活动全部按会话、运行、产品、入口与协议去重。结果按产品及实例交替排序。显式分页可达全部观测。兼容请求维持每产品 100 条，实际省略结果时输出 `truncated`。真实 PostgreSQL 通过 2,048 条后续无版本事件、同次运行两个版本、两产品和两实例配额、合成事件、外组织与其他端点隔离、旧 Kilo 插件数据回归。 |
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

实际运行覆盖本机 Claude CLI 的经典 `PostToolUse` 和保存的 Orca Codex 新会话元数据。Claude 无工具事件、转录尚未落盘和缺少当次工具证据的恢复场景仍可为未知。SDK `system/init` 用于实测交叉核对，生产入口仍为经典 Hook。以下复验补充 Windows 原生安装、运行映像、VS Code 多位置及新分页。

## 冻结 18423f7 的四项反例复跑

| 项 | 最小有效输入与冻结反例 | 修复后实际结果 |
|---|---|---|
| D1 PostgreSQL | 单迁移者、保留写事务并另发 INSERT。双迁移者时，B 的阻塞 SQL 持有旧快照并等待 A 的会话锁，A 等待 B 的快照。重跑冻结版在 24 秒测试期限退出 1。独立复验的 `migration-wait-graph.json` 记录两条等待边。 | 专用连接轮询 `pg_try_advisory_lock`，失败语句退出后等待 100 ms，Goose 在其他连接上建索引。6,001 条既有事件起步，取消实际迁移 PID 139028 得到 SQLSTATE 57014，Goose 保留 88，索引残留无效。重试成功。双迁移者使用不同 PostgreSQL 后端，索引 PID 140944 与竞争 PID 141016 同时存在，独立 INSERT 耗时 4.9762 ms。两次调用和重复调用均成功，Goose 89，两个索引均有效且 ready，6,003 条事件保留。复跑独立 60,003 行夹具也通过。 |
| D2 未知实例 | 冻结版在同产品的 101 个已知 run 和另一个未知实例中只返回已知。2,048 条后续无版本事件还可排除较早的未知活动。 | PostgreSQL 实际写入 2,152 条事件，覆盖两个产品和三个会话。查询共 104 条去重观测，分页返回 100 和 4，越界页返回 0 条及总数 104。两个产品的未知行均保留。旧调用保留每产品上限及真实截断标记。旧无来源版本、其他组织和端点隔离、同 run 多版本回归通过。 |
| D3 Claude | 同 home、同 PATH 的两个进程在冻结版得到相同 profile ID。现有历史 transcript 必须满足当次 tool 和 session 匹配，恢复入口的旧版本保持未知。 | Windows 两个规范路径的真实签名 2.1.329 进程经实际 Axivow helper 收到独立启动 ID。首会话 `fc04c1a0-785a-4842-96ff-e3db7502f65d` 的工具记录和 SDK 均为 2.1.329，恢复同 session 产生独立启动 ID，恢复入口产品版本为空。另一绝对路径 `F:/tmp/axivow-item7-r2/second-install/.local/bin/claude.exe` 具有独立启动证据。相同字节替换、无签名映像、路径冲突、另一进程的 run、缺绑定及两个版本由回归覆盖。 |
| D4 VS Code | 单位置 2.1.328 可见，冻结版放入第二真实形状的 2.1.329 清单时仍仅返回第一处。 | `.vscode` 首条伪 publisher 被拒绝并标记扫描不完整，后续 2.1.328 与 `.vscode-insiders` 的 2.1.329 各保留规范路径、扩展清单来源和版本。五个默认扩展根的独立夹具通过。 |

Windows 上，Hook 在本进程内检查同 SID 的活进程祖先。PID 与创建时间防止复用，固定文件句柄阻止采集期间写入和删除，内核映像比较把文件句柄关联到实际映像，规范路径复查用于拒绝变化。产品名称和 Anthropic 签名由 PE 与 Windows 信任状态提供。映像观测带独立时间，SDK 与工具 transcript 提供独立运行版本。辅助进程由同一用户以本地 capability 接收一次单事件批次中的映像元数据，本地用户可写入自身遥测的信任边界与现有 spool 相同。Windows 的映像比较使用系统的 ProcessImageFileMapping 信息类，Microsoft 未承诺其长期 ABI。查询失败或不支持时维持未知。运行中重命名后把相同字节写回旧路径的反例通过。工具版本仍依赖当前 session、工具 ID 和新鲜记录。授权策略和普通资产请求的发行查询行为保持兼容。

分页响应按本次查询完整的保留事件窗口计数，返回 `runtime_versions_page.{number,size,total,until}`。页面继续使用首请求的 UTC 上界，七天是事件时间范围，后传事件和保留策略仍可影响后续页。无启动证明的记录保留空路径。缺少运行版本的实例照常参与轮转。版本、启动映像和渠道各自保留来源及观测时间。

## Claude 安装来源矩阵

Axivow 默认打包目标为 Windows amd64、Linux amd64/arm64、macOS amd64/arm64。下表的夹具结果仅覆盖列出的来源和路径规则。Linux 与 macOS 的交叉构建已运行，现场来源请按各格的方法验证。Windows 安装发现覆盖 PATH 各绝对目录和用户、系统预设位置，有效 Anthropic 签名与 Claude Code 产品名构成身份来源。

| 来源 | Windows amd64 | Linux amd64/arm64 | macOS amd64/arm64 |
|---|---|---|---|
| 厂商原生 CLI | 实机签名文件放入隔离用户的 `.local/bin`，保留 PE 2.1.329.0、规范路径及采集时间。官方安装器本身未运行。 | 真实签名清单与平台校验夹具通过，发现测试已为两个架构编译。完整文件与 Linux 主机尚未验证。在真实主机运行 `TestNativeClaudeCandidatesKeepLocationsAndHashCurrentFile` 并采集实际安装目录。 | 相同原生布局。真实签名清单与平台校验夹具通过，发现测试已为两个架构编译。完整文件与 macOS 主机尚未验证。实机验证方式同 Linux。 |
| 系统包管理器 | WinGet Links 路径已接入相同验签，未运行 WinGet 安装。可在隔离用户装 `Anthropic.ClaudeCode` 后核对链接目标与 PE。 | apt、dnf、apk 收据未集成。用厂商签名仓库和已安装文件所有权、摘要核对后验证。 | 两个 Homebrew cask 收据未集成。可各装一个 cask，核对 Caskroom 收据及可执行文件。 |
| npm 全局 | 实机 `D:/npm-global/node_modules/@anthropic-ai/claude-code/bin/claude.exe`，manifest 2.1.329、PE 2.1.329.0，两个独立 npm 位置为夹具验证。 | npm 清单验证为平台通用逻辑，Unix 安装及架构未实测。用独立 prefix 安装固定版本并核对各路径清单和入口。 | 同 Linux。 |
| VS Code、Insiders、OSS、Cursor、Windsurf | 各默认根与多位置为夹具验证。可用两个真实扩展目录复核各 `package.json`。 | 路径和清单规则为通用夹具，未安装实际客户端。按扩展目录复验。 | 同 Linux。 |
| Desktop 和 JetBrains | 既有路径及 JetBrains 根为夹具。Desktop 只有旧安装位置证据，版本可能未知。 | 既有桌面入口和 JetBrains 根为夹具或静态检查。用实际客户端清单、安装路径验证。 | 既有 macOS bundle 和 JetBrains 根为夹具或静态检查。用签名 bundle 的 Info.plist 与实际路径验证。 |

2026-12-04 18:53:50–55 UTC 实查 Anthropic setup、Hooks Guide 与 Microsoft VS Code Extension Marketplace，均返回 200。2026-12-04 19:03:02.877 UTC 查询 Claude 官方 npm 渠道得到 latest 2.1.336、stable 2.1.332、next 2.1.337。相同批次复核 Microsoft WinVerifyTrust、NtQueryInformationProcess、Anthropic SDK TypeScript 参考与安装故障说明。Windows 第二路径使用同一个已验证发行物。试取官方 npm 2.1.328 Windows 175,210,862 字节包在 180 秒只收 5,718,016 字节，未运行该文件。真实双版本间的归属由数据库夹具覆盖，实机结果覆盖同版本的两份发行文件。模型请求仅使用回环 SSE、固定测试工具与假 API key。

来源原文见 [Anthropic 安装](https://code.claude.com/docs/en/setup) · [安装诊断](https://code.claude.com/docs/en/troubleshoot-install) · [Hooks](https://code.claude.com/docs/en/hooks) · [SDK](https://code.claude.com/docs/en/agent-sdk/typescript) · [VS Code 扩展](https://code.visualstudio.com/docs/configure/extensions/extension-marketplace) · [Microsoft 进程映像](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-queryfullprocessimagenamew) · [签名验证](https://learn.microsoft.com/en-us/windows/win32/api/wintrust/nf-wintrust-winverifytrust) · [NtQueryInformationProcess](https://learn.microsoft.com/en-us/windows/win32/api/winternl/nf-winternl-ntqueryinformationprocess) · [PostgreSQL 并发索引](https://www.postgresql.org/docs/current/sql-createindex.html)。

## Unix 原生安装证据

本节保留 1a5350a 的初次结果。完整文件的后续复验见下方 Unix 会话与启动映像复验。

Anthropic 安装文档的 Binary integrity and code signing 节给出 `~/.local/share/claude/versions/VERSION`、签名主密钥指纹 `31DD DE24 DDFA B679 F42D 7BD2 BAA9 29FF 1A7E CACE`，并说明签名始于 2.1.89。2026-12-04 19:19:05–06 UTC，固定官方源返回公钥及 2.1.329 的清单和独立签名，均为 HTTP 200。测试保留三个文件的原始字节。来源为 [Anthropic 安装文档](https://code.claude.com/docs/en/setup#binary-integrity-and-code-signing)、[公钥](https://downloads.claude.ai/keys/claude-code.asc)、[清单](https://downloads.claude.ai/claude-code-releases/2.1.329/manifest.json)和[签名](https://downloads.claude.ai/claude-code-releases/2.1.329/manifest.json.sig)。

端点枚举版本目录内的文件，限制在规范用户目录下，以只读句柄采集路径、大小和 SHA-256。版本目录名提供查询候选。哈希完成后核对文件身份与路径并记录 UTC 采集时间。平台只在显式请求版本页时查询固定官方源，外发请求只包含规范发行号。版本缓存复用发行目录的客户端、请求合并、刷新和失败冷却策略，最多存 128 个版本，同步刷新上限为 4。上游不可达时，已有验证清单的最大可用年龄为 24 小时。新响应的签名或版本不符时清除验证结果。平台或摘要不符，以及缺少可用清单时，页面仍保留位置但身份和版本显示未知。已安装文件的证明只属于采集时刻，Unix 启动归属仍需要独立的会话证据。

| 2.1.329 平台 | 签名清单字节数 | 签名清单 SHA-256 |
|---|---:|---|
| `linux-x64` | 377545232 | `30e2724e2aecb1bf5dc9f3130901afb71c5fa229051c190a6d7ad9aff6378d6d` |
| `darwin-arm64` | 360277120 | `8c1729568b19cdadedd0a978bf692f9f279ef554c8a333c4e132b94fd8725550` |

离线 `TestSignedClaudeManifest` 与 `TestClaudeNativePlatformDigestAndCache` 通过。覆盖错版本的有效签名、损坏清单、错误平台、替换摘要、大小差异、Linux musl、缓存到期、重试和恢复。HTTP 回归用两条同版本提示，其中替换文件保留未知行。默认调用、`false` 与外组织请求均未调用验证器。在 Windows 上交叉编译四个 Unix 发现测试，现场执行仍待两类主机复验。

二进制下载经官方 CDN、分段请求、npm 镜像和 Google Storage 直连均未完成。最后一次直连从 2026-12-04T20:09:21Z 开始，150 秒后以 curl 28 退出。Linux 和 macOS 分别收到 3,641,321 与 3,283,590 字节。将这两个不完整文件交给离线验证器，退出 1，两个均被拒绝。日志为 `gcs-direct-binaries.log`、`manifest-artifacts-download.log`、`native-range-pilot.log` 与 `claude-partial-files.log`。完整官方文件的正向摘要比对尚未完成。持有完整文件后执行以下命令，文件只被读取。

```powershell
$env:AXIVOW_CLAUDE_LINUX_X64 = 'F:/tmp/axivow-item7-r2/official-linux-x64'
$env:AXIVOW_CLAUDE_DARWIN_ARM64 = 'F:/tmp/axivow-item7-r2/official-darwin-arm64'
go test ./backend/internal/productversion -run '^TestClaudeNativeReleaseFiles$' -count=1 -v
```

## 本轮命令与日志

在工作树根目录执行 Go 命令。Go CGO 环境见上。将三个临时目录变量改为 `F:/tmp/axivow-item7-r2`。本轮存储使用独占的 PostgreSQL 16.2，PID 106040，监听 127.0.0.1:55493，`SHOW data_directory` 为 `F:/tmp/axivow-item7-r2/fixed-pg`，`axivow_test` 所有者为 `axivow`。运行任何存储测试前需用 `Get-NetTCPConnection -State Listen -LocalPort 55493`、`postmaster.pid` 和 `psql` 对照监听进程、目录、库名及角色。卸载测试端口 55491 独立。

```powershell
$v = 'F:/tmp/axivow-item7-r2'
go test -overlay "$v/overlay-fixed.json" ./backend/internal/storage/postgres -run '^TestMigration89ConcurrentUpgradeAndRetry$' -count=1 -v -timeout=60s
go test -overlay "$v/overlay-fixed.json" ./backend/internal/storage/postgres -run 'TestEndpointProductVersions|TestReviewVersion|TestEndpointProductsIgnoresRemovedAndNonAgentVersions|TestEndpointProductsRetainsMultipleInstallLocations|TestReacceptQuota' -count=1 -v -timeout=100s
go test ./backend/internal/transport/http ./backend/internal/transport/agentgrpc ./backend/internal/productversion ./backend/internal/inventory -count=1
go test ./agent/internal/adapter/claudecode ./agent/internal/discovery/claudecode ./agent/internal/platform/windows -run 'TestDiscoveryVSCode|TestDiscoveryInstall|TestJetBrainsRootsPerOS|TestToolTranscriptVersion' -count=1 -v
go test ./agent/internal/platform/windows -run '^TestMappedProcessImageRejectsFileReplacedAfterStart$' -count=1 -v
go test ./agent/internal/helper -run 'Test(BatchEvents|PostEvents)' -count=1 -v
go test ./agent/cmd/axivow-agent -run 'TestRunHookCommand|TestRecordHookSessionPID' -count=1
go test -overlay "$v/overlay-app-windows.json" ./agent/internal/app -run '^(TestExplicitRunWinsOverFallback|TestRunFallbackSeparatedByProductUserAndInstance|TestLegacyClaudeRunBoundariesUnchanged|TestClaudeLaunchProofCannotBorrowAnotherProcessRun)$' -count=1 -v
go test -overlay "$v/overlay-native.json" ./agent/internal/discovery/claudecode -run '^TestLiveSignedNativeLocationOutsidePATH$' -count=1 -v
go build -o "$v/axivow-agent.exe" ./agent/cmd/axivow-agent
$env:AXIVOW_LIVE_HELPER = '1'
$env:AXIVOW_LIVE_RESUME = '1'
python "$v/claude_live_helper.py"
$env:AXIVOW_LIVE_RESUME = ''
python "$v/claude_live_helper.py" "$v/second-install/.local/bin/claude.exe"
Set-Location frontend
npm exec -- max setup
npm run tsc
npm test -- src/components/AIInventory
npm run build
```

这些命令退出 0。Go 日志为 `postgres-migration-regression.log`、`postgres-fixed-pages.log`、`backend-passed.log`、`go-claude.log`、`win-image.log`、`helper-targeted.log`、`cmd-hooks.log`、`app-version-fixed.log`、`claude-live-native-discovery.log`。两个回环会话日志为 `claude-helper-resume.log` 和 `claude-helper-second.log`。Chromium 的真实抽屉测试用本地 API 夹具，验证异步加载、第 2 页未知实例、总数与版本页签按需查询。前端 19 项通过，日志见 `frontend-tests-verified.log`、`frontend-tsc-verified.log`、`frontend-build-verified.log` 与 `frontend-setup.log`。Helper 全包的权限夹具仍退出 1，冻结版同用例亦退出 1，见 `go-packs.log` 与 `frozen-helper.log`。App 直接测试仍受 `syscall.Kill` Windows 编译夹具约束，定向命令以 overlay 省略该既有测试文件。

## 合并范围

| 已明确的三项版本验收 | 输入与预期 | 责任边界 |
|---|---|---|
| Claude 安装及运行 | 用两处签名映像和两个 run 触发现场 Hook。页面逐位置显示安装及采集时间，逐会话显示当次工具版本、启动路径及来源。恢复启动缺运行值时显示未知。 | 本分支验证真实 CLI、helper 与 spool，以及存储和页面夹具。负责人安排合并树的 endpoint 到页面验收。 |
| 繁忙端点 | 安静未知与繁忙已知实例、另一产品、超过 2,048 条活动、跨 100 条分页。旧版本接口保持兼容，所有新页观测可达，外组织不可读。 | 本分支验证真实 PostgreSQL、HTTP 和抽屉夹具。负责人在合并树复跑。 |
| 发行缓存 | t0 成功，23:59:30 上游失败，24:00:01 冷却期间返回未知，上游恢复后确认新值及时间。普通资产不触发该请求。 | 本分支的定向缓存和入口回归覆盖。负责人在合并树复跑。 |

独立验收报告把已有记录中的“三项”解释为上述三个项目。若原需求另有三项，其范围需由负责人关联原始记录。跨工作树的合并由负责人安排。

版本与卸载分支都使用 Goose 89，迁移历史只存编号。建议在合并树保留卸载 89，将版本索引移动至 90 并沿用无事务并发 DDL、先删同名残留再建的重试语义。加 91 修复可能已登记为版本 89 的数据库的卸载对象。表和列以幂等方式创建，随后检查主键、外键、长度约束和列型，结构不符则失败并保留现有数据。90 在版本 89 历史上会重建现有两个索引，应按写入压力验证成本。保留 88、版本 89、卸载 89 三种独立初始化库，预期每种最终拥有有效索引、原始事件和完整卸载 schema。要求两台升级实例均运行非阻塞等待实现。历史 89 内容存在歧义，合并回滚降低版本可能删除仍在使用的卸载对象，应由合并方为 91 定义不可破坏的回退策略并在三类库上跑。当前分支维持原 89 文件，仅验证本分支升级，三类合并迁移仍待负责人验收。

最终复跑的 PostgreSQL 身份记录见 `postgres-final-ownership.log`。两个池的迁移进程均成功，写入 5.1533 ms，最终数据库测试退出 0，见 `postgres-final-pass.log`。Windows 原生安装时间复核值为 `2026-12-04T20:17:08.2187039Z`，见 `claude-live-native-time.log`。Unix 新增代码复跑通过的日志为 `backend-native-manifest.log`、`native-cross-targets.log`、`frontend-tsc-native.log`、`frontend-tests-native.log` 及 `frontend-build-native.log`。在打包矩阵每个 `GOOS`/`GOARCH` 下用 `CGO_ENABLED=0 go build -trimpath -o "$v/axivow-final-$name" ./agent/cmd/axivow-agent` 构建，Unix 目标另用 `go test -c -o "$v/discover-test-$name" ./agent/internal/discovery/claudecode` 编译测试，均退出 0。

## Unix 会话与启动映像复验

| 证据 | Linux x64 | macOS arm64 / x64 |
|---|---|---|
| 官方 2.1.329 完整文件 | 官方 npm 包 SHA-512 SRI 匹配。`package/claude` 的 377,545,232 字节与 SHA-256 匹配官方签名清单。 | arm64 官方 npm 包 SHA-512 SRI 匹配。`package/claude` 的 360,277,120 字节与 SHA-256 匹配官方签名清单。x64 未下载。 |
| 同用户同名进程及替换 | 无网络 QEMU Linux，UID 1000。两个同名测试可执行文件路径各自保留。恢复后 ID 变化。运行期间同字节换文件，采集为未知。 | 同一测试和正式 Agent 在两个架构交叉编译通过。需要 macOS 实机执行。 |
| 厂商 CLI 与正常 Hook | 无网络 QEMU Linux 执行已验证的官方 CLI，正常调用 Axivow `hook` 子命令，走本地 spool。`SessionStart:startup` 与 `PostToolUse` 同映像，`SessionStart:resume` 同 session、新映像实例 ID、运行版本未知。 | 未执行。需要在两个架构分别验证同用户 `proc_pidpath`、`PROC_PIDREGIONPATHINFO` 的文件标识和权限，再跑同名、替换与官方 CLI 的回环。 |
| 安装发现 | QEMU 内官方目录形状、两个路径、FIFO 拒绝和替换摘要夹具通过。 | 上轮发现测试交叉编译通过，待在真实 macOS 上执行。 |

Linux 从 `/proc/PID/stat` 读取父 PID 和启动 tick，检查 `/proc/PID/status` 的所有 UID，并从 `/proc/PID/exe` 打开进程映像。macOS 通过 `kern.proc.pid` 获取创建时间和用户，通过 `proc_pidpath` 获取内核映像路径，并核对 `proc_pidinfo(PROC_PIDREGIONPATHINFO)` 返回的可执行区域设备号与 inode。macOS 文件的状态变更时间必须早于进程创建。两平台都复查祖先、规范路径及同一普通文件，限制到 12 层祖先、1 GiB 和 8 秒。虚拟机的早期 2 秒上限只读到约 137 MB，触发未知。进程启动标识加入本次系统启动标识，端点上报摘要、大小、独立实例 ID、路径、采集时间及发行提示。兼容入口的运行版本仍取当次工具记录。

原生版本目录可提供发行提示。名为 `claude` 的其他安装位置需要当次工具版本作为发行提示。平台在显式版本请求中验证发行签名和平台摘要，成功后才公开启动路径。恢复时的历史转录不能填充运行版本。权限或运行证据缺失、发行号冲突、清单未验证、采集超时都保留未知。Linux 的路径是本次采集时内核映像路径。macOS 的权限、系统版本和 Rosetta 行为有待实机核对。

2026-12-04 20:42–20:44 UTC 读取 [Linux x64 官方 npm 元数据](https://registry.npmjs.org/@anthropic-ai%2fclaude-code-linux-x64/2.1.329) 和 [macOS arm64 官方 npm 元数据](https://registry.npmjs.org/@anthropic-ai%2fclaude-code-darwin-arm64/2.1.329)。两个官方 npm tarball 合计 336,917,849 字节，续传完成后按注册表 SRI 核对，再提取唯一 `package/claude`。签名清单及主密钥来自前述官方固定源。系统接口依据 [Linux proc_pid_exe](https://man7.org/linux/man-pages/man5/proc_pid_exe.5.html)、[proc_pid_stat](https://man7.org/linux/man-pages/man5/proc_pid_stat.5.html)、[Apple libproc](https://github.com/apple-oss-distributions/xnu/blob/main/libsyscall/wrappers/libproc/libproc.h) 和 [proc_info.h](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/sys/proc_info.h)。2026-12-04 20:42 UTC 取回 Apple 头文件和内核实现进行核对。

复现目录 `F:/tmp/axivow-item7-r3`。`extract-official.py` 验证并提取 npm 包，`npm-integrity.log` 记录来源、大小和完整 SRI。设置 `AXIVOW_CLAUDE_LINUX_X64` 和 `AXIVOW_CLAUDE_DARWIN_ARM64` 后，执行 `go test ./backend/internal/productversion -run '^TestClaudeNativeReleaseFiles$' -v -count=1`，退出 0，见 `claude-signed-binaries.log`。`init.go` 与 `initrd.py` 构建无网络 Linux 夹具，执行 `TestUnixLiveClaudeHook` 和 `TestNativeClaudeCandidatesKeepLocationsAndHashCurrentFile`，见 `linux-guest.log`。`live-init.go` 与 `live-initrd.py` 构建官方 CLI 回环。QEMU 使用 `F:/tmp/vmlinuz-virt` 和 `-nic none`，同一 UID 下运行 CLI 与 Hook。HTTP 回环服务固定提供 `Read` 指令和 SSE，应答、本地工具、会话恢复及 Hooks 为真实 CLI 链路，模型输出与 token 数来自替身。`linux-official-guest-8s.log` 记录 `AXIVOW-OFFICIAL-CLAUDE-EXIT 0`。

| 回归命令 | 结果 |
|---|---|
| `go test ./backend/internal/transport/http ./backend/internal/transport/agentgrpc ./backend/internal/productversion ./backend/internal/inventory -count=1` | 退出 0。HTTP 覆盖签名匹配、替换文件、错误平台及恢复入口。 |
| `go test -overlay F:/tmp/axivow-item7-r3/overlay-pg.json ./backend/internal/storage/postgres -run '^TestEndpointProductVersions' -count=1 -v -timeout=60s` | 五项均通过。55496 监听 PID 170140 与 `F:/tmp/axivow-item7-r3/postgres` 匹配，`axivow_test` 属于 `axivow`。测试结束后停止实例。见 `pg-identity.log`、`pg-test.log`。 |
| `CGO_ENABLED=0 go test -c ./agent/internal/adapter/claudecode` 与 `go build -trimpath ./agent/cmd/axivow-agent` | darwin amd64/arm64、linux arm64 交叉编译通过。linux amd64 的二进制用于实际隔离运行。 |
| `npm run tsc` 与 `npm test -- src/components/AIInventory` | 退出 0，19 项通过。 |

Windows 的 Claude adapter 全包运行中，三个 Mods 安装测试在 `bridge.js` 中以未转义 Windows 路径匹配序列化的路径而失败。当前版本采集、Hook 与 HTTP 定向用例通过。Windows 全包失败见 `go-full.log`。冻结 `1a5350a` 单独重跑三个失败测试，退出 1，见 `mods-frozen.log`。`npm run lint` 与 `npx --no-install antd lint ./src` 均退出 0，见 `frontend-lint.log` 和 `antd-lint.log`。
