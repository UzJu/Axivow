# 首阶段实现状态（代码事实对照）

> **2026-10-31 历史快照，已过时。** 本文保留当时的核对结果，不再作为完成度依据；当前状态以各模块 README（`agent/README.md`、`backend/README.md` 的当前状态段，`frontend/README.md`）与代码为准。

- 日期：2026-10-31
- 基准：`phase-1-detailed-plans` 分支当前工作区
- 判定口径：
  - **已贯通** = 真实调用方可发起 → Backend 授权并持久化 → 执行方完成工作 → 结果/失败回到平台 → 前端与审计可见。
  - **部分实现** = 主链路可用，但存在明确的未完成环节。
  - **未实现** = 只有契约、路由或占位代码，没有可执行的完成路径。
  - **偏离** = 实现与设计文档不一致，且不是单纯的“尚未做完”。
- 本文按代码核对；自动化验证结果见文末，人工实机项不写成已通过。

## 总览

| 领域 | 状态 | 关键事实与缺口 |
| --- | --- | --- |
| Agent 认证（每 Agent Bearer 令牌） | 已贯通 | 注册码换令牌、仅存 SHA-256、HTTP/gRPC Bearer 鉴权、撤销清空令牌；gRPC 可选服务端 TLS |
| 共享契约 | 已贯通 | OpenAPI 与 Protobuf/gRPC 均使用 Bearer 令牌；`api/proto` 与生成代码已无 mTLS/客户端证书注释 |
| 一键安装脚本 | 已贯通（制品签名缺失） | 共享策略缓存 + 每用户 spool、真实用户解析、服务安装、Hook 与 Mods 安装；不验证制品签名 |
| 远程升级 | 已贯通（Windows 更新器已实现，待实机验证） | Offer 签名校验、截止时间、版本单调、暂存/自检/回滚槽位、重启后确认；Windows 由独立 updater 停服务/替换/重启 |
| 远程卸载 | 已贯通（Unix） | 先回报结果，再清理身份/队列/缓存/服务/二进制；Windows 二进制删除尽力而为 |
| Kill Switch | 已贯通（Windows 需实机验证） | Agent 枚举进程、匹配 `claude`、SIGTERM→SIGKILL 并回报数量；无目标或探针不可用回报失败/不支持 |
| Claude Code Mods | 已接线（运行时未验证） | 守护进程启动 loopback bridge；`install --mods-state` 安装插件；observe-only |
| OS 探针 | 已接线（Windows 未实机验证） | 进程 5s、socket 15s、文件对账 30s，证据作为 `AxivowOSProbe` 事件上报 |
| 资产与 Skill 上报 | 已贯通（覆盖有限） | Agent 安装资产、插件元数据与插件 Skill、Prompt、模型端点、MCP 参数脱敏、去重、50 MiB 上限、manifest、重试 |
| Agent adapter（多产品） | 部分预览 | Claude Code 为首个完整实现；`agent/internal/adapter/` 另有 Kilo Code、OpenClaw、Hermes、DeepSeek Harness、Codex、Cursor、Cline、Qoder、WorkBuddy 等 adapter，能力覆盖与验证程度不一 |
| Runtime Session/Trace/策略/DLP | 已贯通（覆盖有限） | 事件入库、Session、派生 Span、策略签名与在线推送、离线巡检、Hook 阻断与 PreToolUse 改写可用；Mods 运行时未实机验证 |
| Skill 评估 | 已实现（覆盖有限） | Worker 消费队列并写静态 findings；AI 语义检测（`backend/internal/assessment/semantic.go`）与 gVisor 沙箱 Runner（`backend/internal/sandbox/runner.go`、`backend/cmd/axivow-sandbox-runner`、迁移 `00074_skill_sandbox_auto.sql`）均已实现；生产准确率与实机验收仍待验证 |
| 前端控制台 | 部分实现 | 主要页面已接真实 API；工作区无自动化 E2E |
| Docker 部署 | 部分实现 | Compose 含 postgres/api/worker/web；Gateway 使用独立 `compose.gateway.yaml`；无独立 migrator，API/Worker 启动时通过 goose 迁移；gRPC 支持可选 TLS，默认未启用 |

## 逐项事实

### 1. Agent 认证：每 Agent Bearer 令牌 — 已贯通

- 注册：`POST /api/v1/agent/enroll` 从 `X-Enrollment-Code` 读取一次性注册码，请求体 `{os, architecture, agent_version, hostname}`；响应 `{endpoint_id, installation_id, agent_token, policy_version, policy_public_key}`。
- 服务端只持久化 `agent_token` 的 SHA-256；撤销清空 `token_hash`。gRPC `Connect` 以 Bearer 令牌鉴权，首帧 `AgentHello.installation_id` 必须匹配，连接内每 30 秒复查令牌。
- Agent 把令牌、installation ID、平台公钥写入 0600 身份目录。
- Agent 核心通过 `agent/internal/integration.Adapter` 接缝调用产品能力；Claude Code 是首个实现，核心不再直接导入产品包。
- 传输：gRPC 支持 `backend.grpc_tls` / `grpc_tls` 服务端 TLS，默认关闭；非回环明文部署会在 Agent 日志中告警。
- 限制：撤销对已建立连接最多延迟 30 秒生效；`api/proto` 与生成代码已无 mTLS/客户端证书注释。

### 2. 共享契约 — 已贯通

- `api/openapi/axivow.yaml` 已改为 Bearer：注册、Skill 上传、撤销语义不再涉及 CSR/客户端证书。
- `api/proto/axivow/agent/v1/agent.proto` 与 `api/gen/agent/v1/*` 的注释已不再描述 mTLS 客户端证书；字段本身（`PolicySnapshot.signature`、`UpgradeOffer.signature`）已被 Backend 填充、Agent 校验。
- 本次未运行 `buf lint`/`buf breaking`/redocly：仓库无对应配置，按约束不安装新依赖。

### 3. 一键安装脚本 — 已贯通（制品签名缺失）

- `/api/v1/install/agent.sh` 与 `agent.ps1`：查询 release index → 下载 → 校验 SHA-256 → 写配置 → 交互读取注册码 → enroll → 安装服务（launchd/systemd/Windows Service）→ 为真实登录用户安装 Hook 与 Mods。
- 安装拓扑：机器服务写共享策略缓存（0644）；每个用户 Hook 写自己的 `~/.axivow/events.jsonl`；服务按 `state.event_spool_glob` 汇总。macOS/Linux 通过 `SUDO_USER` + `dscl`/`getent` 解析真实用户，不再使用 sudo 下的 `$HOME`。
- 用户 Helper：安装器为真实用户注册登录自启的 `axivow-agent helper`（LaunchAgent / systemd --user / Windows 登录任务）；Helper 读取共享策略、执行同步决策并写用户 spool，不持有设备令牌；Hook 优先走本机 Helper，失败时回退本地策略并写 `AxivowHelperUnavailable` 覆盖缺口。
- 缺口：只校验 SHA-256，不验证制品签名；`scripts/package-agent.sh` 仍产出 `local-unsigned`；Windows 其他用户需各自执行 `install`。

### 4. 远程升级 — 已贯通（Windows 更新器已实现，待实机验证）

- Backend 对 `{job_id, version, os, arch, sha256, deadline}` 做 Ed25519 签名并设置 TTL；Agent 用注册时获得的平台公钥验证签名、截止时间、OS/arch、SHA-256 与版本单调性。
- Agent 写入 `.new` → 执行 `version` 自检 → 备份当前二进制到 `.previous` → 原子替换 → 写 pending 标记 → 主动停止自身，由服务管理器重启新版本。
- 下次启动由 `ConsumePending` 校验运行版本：一致则回报 `SUCCEEDED`，不一致则回滚 `.previous` 并回报 `ROLLED_BACK`。确认之前不报告成功。
- Windows 无法覆盖运行中的 exe 时，Agent 写 pending 并启动独立的 `.updater.exe`：停服务、等待文件释放、备份旧版本、替换、重启服务；重启后由 `ConsumePending` 确认或回滚。需 Windows 实机验证。

### 5. 远程卸载与 Kill Switch — 已贯通 / 部分实现

- 本地卸载：`axivow-agent purge` 移除 Hook、Mods、服务、身份、事件队列与策略缓存。
- 远程卸载：Agent 先移除 Hook 与 Mods，回报 `SUCCEEDED`；3 秒后清理身份、队列、缓存，停止服务并尝试删除二进制。Windows 删除运行中 exe 可能失败（已忽略并保留服务停止）。
- Kill Switch：Agent 通过 OS 探针枚举进程，支持 `endpoint` 与 `session` 两种目标。`session` 目标读取 Hook 记录的新鲜 PID（10 分钟内）并校验进程名含 `claude` 后才终止；`agent`/未指定目标返回 `UNSUPPORTED`，不会退化为端点级终止。匹配到进程后 SIGTERM 等待 2 秒再 SIGKILL，回报终止数量。
- `recover` 只记录恢复请求；被终止的进程需用户重新启动。

### 6. Claude Code Mods — 已接线（运行时未验证）

- 守护进程启动只绑定 loopback 的 bridge，capability 持久化到共享目录的 `mods-bridge.json`。
- `axivow-agent install --mods-state <file>` 安装 Axivow 自有插件目录；卸载只删除带 marker 的目录。
- 插件 observe-only，不保存策略/设备令牌、不直连 Backend；`verification: unverified`，需真实 Claude Code Mods runtime 实机确认。

### 7. OS 探针 — 已接线（Windows 未实机验证）

- `platform.StartCollectors` 每 5 秒枚举进程、每 15 秒枚举 socket、每 30 秒对账文件（间隔由 `probe.*` YAML 配置）；证据以 `AxivowOSProbe` 事件进入同一 spool。
- macOS：`ps`/`lsof` 解析，文件观察为轮询（非 FSEvents）。
- Linux：`/proc` 与 `/proc/net`，inotify（溢出显式跳过），缺权限降级。
- Windows：Toolhelp32Snapshot、`GetExtendedTcpTable/UdpTable`；文件观察使用 ReadDirectoryChangesW 子树通知，目录不可打开时回退轮询。
- 并发：Hook 事件文件追加与截断使用文件锁（Unix flock / Windows LockFileEx），避免多 Session 并发写坏 JSONL。
- 所有平台均为用户态、按权限降级，不承诺完整可见或强制阻断。

### 8. 资产与 Skill 上报 — 已贯通（覆盖有限）

- 发现：Claude Code 安装资产（路径/版本/表面）、用户与项目 settings、MCP、Skill（含插件内 `skills/**/SKILL.md`）、Plugin manifest/组件、Prompt、模型端点（settings 与已知 env）。
- 凭证边界：MCP env/header 只记键名与存在性；args 中明显凭证参数脱敏；不读取认证库。
- 多用户：用户级 SourceKey/AssetID 含 home，项目级含 workspace；多 home 合并后按 AssetID 去重。
- Skill 归档：确定性 tar.gz、50 MiB 上限（`too_large`）、SHA-256、服务端从归档重建 manifest、最多 3 次重试；同 hash 幂等。发布脚本把 Mods 源码树摘要写入 `mods_bundle_sha256`。
- 缺口：单快照 `complete` 仍无法表达逐 scope 完整性；插件 manifest 自定义 `skills` 路径只计数量，实际扫描 `<pluginRoot>/skills`。

### 9. Runtime Session/Trace/策略/DLP — 已贯通（覆盖有限）

- 已实现：Hook/Mods/OS 探针事件进入有界加密 spool → gRPC → `runtime_events`；按 `(installation_id, event_id)` 去重并 ACK；按原生 Session 创建/更新 `agent_sessions`；策略决策写入 `policy_decisions`；队列淘汰上报 `AxivowCoverageGap`。
- 策略：Backend 用 Ed25519 签名，Agent 校验版本、过期时间、签名后缓存；连接建立时下发，之后每 5 秒检查版本变化并重新下发；策略严格 YAML 解析，`failureMode=open/closed` 与过期语义已实现。
- 控制命令：Backend 对 `{command_id, action, target_type, target_id, expires, reason}` 签名；Agent 验签、验过期、验目标后才执行，缺少签名直接失败。
- 离线：Backend 每 30 秒巡检，超过 90 秒无心跳置 `offline`（可由 `agent.*` 配置调整）。
- Trace：`BuildSpans` 按同 Session 的已知原生事件配对生成 session/turn/tool/subagent/policy span；未闭合的标 `incomplete`，不做跨 Session 或因果推断。
- DLP：Hook 与 Mods 事件在离开端点前递归脱敏；`PreToolUse` 的 redact 通过 `updatedInput` 执行真实改写，其他控制点只记录 `would_redact`，不伪报。
- 缺口：`session_runs` 表已存在（迁移 `00008_session_runs.sql`）；Span 由 `BuildSpans` 从观察事件派生，不是原始 OTel。

### 10. Skill 评估 — 已实现（覆盖有限）

- `axivow-worker` 启动评估 Worker，消费 queued 任务并写静态 findings。
- AI 语义检测（`backend/internal/assessment/semantic.go`）、gVisor 沙箱 Runner（`backend/internal/sandbox/runner.go`、`backend/cmd/axivow-sandbox-runner`）与沙箱持久化（迁移 `00074_skill_sandbox_auto.sql`）均已实现；Runner 未配置或不可达时相关状态为 `inconclusive`/未配置，不能显示“安全通过”。

### 11. 前端控制台 — 部分实现

- 已有总览、端点与安装向导、资产、评估、检测发现、用户、策略、运行时 Session 与详情、响应动作、审计页面，均调用 Backend API。
- 工作区中的 `frontend/e2e/` 与 `playwright.config.ts` 仍存在；`frontend/e2e/` 目前只有 README，没有可运行的 spec，`npm run e2e` 使用 `--pass-with-no-tests`。
- Session 详情页能展示事件、策略决定与 `BuildSpans` 派生的 spans。

### 12. Docker 部署 — 部分实现

- `compose.yaml` 当前包含 `postgres`、`api`、`worker`、`web`；没有独立的一次性 `migrator` 服务，`axivow-backend`/`axivow-worker` 启动时通过 goose 执行迁移。Gateway 使用独立 `compose.gateway.yaml`（服务声明 `profiles: ["gateway"]`）。
- `api` 发布 9443（Agent gRPC，Bearer；可配置 TLS）；8080 仅内网经 NGINX 反代。
- `nginx.conf` 同时反代管理 API、安装脚本、Agent 注册与 Skill 上传；`client_max_body_size 64m`。
- `backend.yaml` 增加 `grpc_tls`、`agent.*` 配置；策略签名密钥需预置。
- 缺口：镜像未构建验证；PostgreSQL 使用浮动 `postgres:18` 标签；本地 Compose 为明文 HTTP（`cookies_secure: false`），生产 TLS 未验证；无健康就绪探针、`compose.production.yaml`、备份/升级脚本；端到端验收未执行。

### 13. Kilo Code adapter — 预览（preview；VS Code/Windows 未验证）

- 说明：本节只覆盖 Kilo Code；仓库另有 Claude Code、OpenClaw、Hermes、DeepSeek Harness、Codex、Cursor、Cline、Qoder、WorkBuddy 等 adapter（`agent/internal/adapter/`）。

- 接入：只安装全局 JS 插件 `~/.config/kilo/plugin/axivow.js`（Windows 路径未验证，可用 `integrations.kilocode.plugin_dir` 覆盖），只写 Axivow 自有插件与状态文件；不修改 `kilo.json(c)`/`opencode.json(c)` 等 Kilo 自身配置。
- 已支持：`tool.execute.before` 观察/阻断/原地改写；`tool.execute.after` 观察/改写；`chat.message` 观察；`command.execute.before`、`experimental.session.compacting` 已注册但未经 VM 单独实测，能力保持 `unknown`。受控资产发现只记录安装/版本证据、配置路径/大小/SHA-256/符号链接、严格 `kilo.json` 的 MCP 名称，以及项目插件文件风险资产；JSONC 只哈希不解析。
- 不支持：`permission.ask` 权限弹窗层 deny（Kilo 7.3.0+ 运行时未接线）、fail-closed（插件缺失/删除或 `KILO_PURE` 时 Kilo fail-open）、用户 `!`/skill 模板 shell/PTY/外部 MCP 阻断，以及附件读取前阻断。
- 验证边界：hook 机制在 VM `10.211.55.9` 以 Kilo 7.8.18 + mock provider 验证；真实模型/provider、真实 VS Code 表面与 Windows 路径未验证。Task 10/11 的合成测试在 VM 执行，本机未运行 Go 测试；结果记录在[实施计划](../superpowers/plans/2026-10-31-kilocode-hook-adapter-implementation-plan.md)对应任务报告（`.superpowers/sdd/2026-10-31-kilocode-hook-adapter-implementation-plan/task-1011-report.md`）中，不写成已验收。

## 本次自动化验证

- `gofmt -l agent backend api`：无输出。
- `buf lint` / `buf build`（`api/proto`）：通过。
- `go build ./...`：通过。
- `go vet ./...`：通过。
- `go test -count=1 ./...`：Agent、Backend（含 PostgreSQL 测试）、api 生成包全部通过。
- 交叉编译：`darwin/arm64`、`darwin/amd64`、`linux/amd64`、`linux/arm64`、`windows/amd64` 全部通过。
- `docker compose config --quiet`：通过。

## 明确未实现/未验证清单

- 制品签名与 Windows 签名 MSI 分发（当前远程升级由 Agent 自更新器执行，更新器已实现，仍需 Windows 实机验证）。
- Windows 探针、升级与 Kill Switch 的实机验证。
- Span 为观察事件派生，不是原始 OTel（`session_runs` 表已存在）。
- AI 语义检测与 gVisor 沙箱 Runner 的生产验证（实现已存在）。
- 浏览器/部署 TLS、独立 Migrator Compose 服务（当前 API/Worker 启动时迁移）、自动化 E2E（目录存在但无 spec）与三平台实机验收。
