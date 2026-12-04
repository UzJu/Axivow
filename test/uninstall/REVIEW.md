# Axivow 卸载与授权独立验收

验收对象是提交 `b7f2135` 相对基线 `c07c523` 的卸载授权与状态改动。代码只读，本报告是本次新增文件。工作树根目录已有未跟踪的 `package.json` 与 `pnpm-lock.yaml`，来源无法由 Git 记录确定，本次未修改或删除。

## 结论

**验收不通过。** 首要阻塞是本地机器级 `purge` 没有管理员密码输入或二次确认。它只判断当前进程是否已经以 OS 管理员身份运行。因此，已提权的自动化/编码 Agent 可以直接执行 `axivow-agent purge`，代码没有等待人的确认。若需求是必须由本机用户输入密码并授权，这一要求未实现。

## 定义与边界

- OS 权限检查只回答当前进程令牌是否已提权并属于管理员组（Windows），或有效 UID 是否为 0（Linux/macOS）。它不验证操作者此刻输入的密码，不识别谁启动了提权进程，也不提供交互确认。
- 远程平台审批由平台授权策略、审批服务和签名命令实现。它不能替代本地管理员确认。Agent 侧只接受有签名且 `ApprovalId` 非空的卸载命令，随后依靠平台公钥、命令有效期和 v3 绑定检查真实性及目标绑定。
- 平台审批覆盖远程卸载动作的批准与投递。它不能证明系统服务已停止或延迟删除已完成。平台最终只有收到 VERIFIED 且 `verified=true` 的结果，才投影为 `uninstalled` 并清空安装令牌。

## 阻塞项与证据

### 1. 本地 purge 缺少管理员密码/人为确认

`agent/cmd/axivow-agent/main.go:1060-1077` 对非 dry-run 的 `purge` 调用 `checkMachinePurgePrivilege(platform.HasMachineUninstallPrivilege())`。`agent/cmd/axivow-agent/uninstall_auth.go:15-43` 对有权限进程立即返回成功，对无权限进程写入当前用户事件缓冲后拒绝。Windows 实现仅检查 `IsElevated` 和 Administrators SID，见 `agent/internal/platform/uninstall_windows.go:5-17`。Unix 实现仅检查 `os.Geteuid() == 0`，见 `agent/internal/platform/uninstall_unix.go:1-5`。

最小反例是管理员 PowerShell 或 root 下直接运行 `axivow-agent purge --config <有效配置>`。代码路径不会读取密码或询问确认。非管理员会被拒绝，但管理员组成员以非提权令牌运行时同样会被拒绝，代码没有 UAC/sudo 提权流程。OS 权限是必要条件，不是用户确认的证据。

### 2. 本地拒绝告警有条件，且缓冲不是可靠审计

拒绝记录写入 `os.UserHomeDir()/.axivow/events.jsonl`，见 `agent/cmd/axivow-agent/uninstall_auth.go:19-37`。这是当前用户可写位置，文件可被删除或修改。若无法定位 home、随机 ID 生成失败或写盘失败，只打印错误并拒绝，事件不会被可靠持久化。

Agent daemon 的 spool 汇总和传输入口在 `agent/internal/app/events.go:55-79,115-143`。机器级安装脚本配置 `event_spool_file` 与 `event_spool_glob`，见 `backend/internal/transport/http/install_script_sh.go:180-181`、`install_script_ps1.go:135-136`。旧配置是否包含 glob 取决于该配置文件，当前补报路径按配置扫描，未见明确迁移旧配置或自动将用户 homes 纳入 glob 的保证。本次本机没有成功运行端到端 PostgreSQL 流程，不能确认旧安装自动补报。

### 3. README 所列回归测试无法在当前环境复现

`test/uninstall/README.md` 声称 Windows 通过若干 app 回归、backend 包测试及隔离数据库测试，但没有记录可复制的精确命令、依赖版本或 PostgreSQL fixture 启动步骤。当前复跑结果：

| 命令 | 真实结果 |
|---|---|
| `go test ./internal/app ./internal/platform ./cmd/axivow-agent`（`agent`） | 失败。`internal/app/blockstate_test.go:684` 引用 Windows 不支持的 `syscall.Kill`。 |
| `go test ./cmd/axivow-agent ./internal/platform`（`agent`） | 通过。 |
| `go test ./internal/transport/http ./internal/transport/agentgrpc ./internal/runtime`（`backend`） | HTTP 包编译失败，三个 Tree-sitter Go bindings 报 `build constraints exclude all Go files`。`agentgrpc`、`runtime` 通过。 |
| `go test ./internal/storage/postgres -run TestIsolatedUninstallLifecycleAndOfflineDenialReplay -count=1`（`backend`） | 编译阶段因同一 Tree-sitter build constraints 失败，测试未执行。 |
| `Test-NetConnection 127.0.0.1 -Port 55491` | `False`，隔离 fixture 当前未运行。README 未提供可复建的 fixture 启动命令。 |
| `npm run lint`（`frontend`） | 找到全量检查入口，运行到 `biome lint` 后失败，`biome` 命令不可用。`frontend/node_modules` 不存在。 |
| `go test ./internal/platform`（`agent`） | 通过。平台测试替身不等于原生服务实机验证。 |

因此，本次无法确认 README 中提及的历史回归测试曾如何运行，也无法复现其 PostgreSQL 结果。当前阻塞可能来自环境/依赖，不能据此判定这些测试断言本身失败。

## 状态机与卸载路径审查

- HTTP 端点创建卸载动作时调用 `actions.Create`，见 `backend/internal/transport/http/endpoint_actions.go:124-155`。数据库投递查询排除 `pending_approval`，只选 dispatchable 状态，见 `backend/internal/storage/postgres/runtime.go:744-766`。Agent `handleCommand` 校验签名、时间窗及 v3 组织/安装绑定，并以命令 journal 防重放，见 `agent/internal/app/commands.go:99-108,247-347`。收到卸载时要求 `ApprovalId` 非空且用原子 CAS 阻止本进程并发卸载，见 `agent/internal/app/commands.go:215-230`。只凭此代码能确认命令绑定及本进程串行化，数据库 grant 校验和并发投递依赖审批/存储完整路径，未能在当前 Windows 环境重跑 HTTP 集成测试。
- 终态更新和端点投影/安装令牌清除在同一 PostgreSQL 事务中，且 `uninstalled` 强制 VERIFIED 与 `verified=true`，见 `backend/internal/storage/postgres/control_action.go:50-54,154-176`。失败、partial、失联、待核验不会清令牌。相关事务代码可读，DB 回归未在本次环境执行。
- Linux `UnregisterRunningService` 执行 `systemctl disable`、删除 unit 文件、`daemon-reload` 并检查文件不存在，不执行 `stop`，见 `agent/internal/platform/service_linux.go:38-65`。Agent 在回报后停止自身。它没有通过 `systemctl is-active` 验证服务管理器状态，因此“unit 文件不存在”不等价于服务确定停止。真实 systemd 行为未验证。
- macOS 执行 `launchctl disable`、删除 plist，报告为 deferred，再在报告后执行 `launchctl bootout`，见 `agent/internal/platform/service_darwin.go:40-56`。Windows 查询服务、禁用并 `sc.exe delete`，报告为 deferred，`FinishUnregisterRunningService` 是 no-op，见 `agent/internal/platform/service_windows.go:33-52`。Windows SCM 延迟完成取决于服务句柄/服务停止，代码没有后续轮询核验。两平台 deferred 都会使 `uninstallOutcome` 返回 PARTIAL，而不会报告 VERIFIED，见 `agent/internal/app/commands.go:875-895`。原生 launchd/SCM 调用以及进程退出时序未实机验证。
- Windows 的安装目录清理可登记重启后删除，但 `verifyStep` 在 Windows 默认路径明确返回 SKIPPED，见 `agent/internal/app/purge.go:329-340,397-405`。scheduled 项被报告为 deferred，结论是 PARTIAL，而不是完全卸载。没有重启后的自动二次核验或自动终态升级机制，本次也未重启验证。
- `scheduleRemoteCleanup` 在 Windows/macOS 延迟项仍 pending 时，先发送 PARTIAL、等待 outbox 后，再调用 finish 并停止 Agent，见 `agent/internal/app/commands.go:796-832`。若最终回执投递失败，日志会记录未确认并继续停止，平台应保持未确认/失联而非 `uninstalled`。掉线时最终回执可能丢失，之后进程退出则无重试发送方。
- 旧 Agent 成功回报不带核验凭证时，存储层拒绝将 action 设成 VERIFIED/uninstalled，README 的说法与事务条件一致。但未在当前环境跑回归。
- 根目录 `package.json` 与 `pnpm-lock.yaml` 是本次开始时已存在的未跟踪文件。Git 无法说明其来源，报告不将它们归因于本任务操作。

## 前端全量检查

已识别 `frontend/package.json` 的 `lint` 脚本为 `npm run biome:lint && npm run tsc`，入口命令 `npm run lint`。命令因依赖未安装，在 Biome 阶段停止，TypeScript 检查和前端构建均未执行。未安装依赖，以免改动锁文件或工作树状态。

## 最小验收条件

1. 若本地要求是“必须输入管理员密码或由人在场确认”，实现该认证/确认并增加自动化反例，证明已提权但无人确认时不能 purge。
2. 明确本地拒绝事件的持久性边界，并验证安装脚本默认配置、旧配置升级及恢复联机补报路径。
3. 提供可复制的 Windows 测试命令和隔离 PostgreSQL 启停流程，修复或隔离跨平台 `syscall.Kill` 编译问题与 HTTP 包 Tree-sitter 构建环境，使回归可重复运行。
4. Windows/macOS 延迟删除若要最终显示“已卸载”，提供重启后的二次核验与平台终态更新；当前实现只安全地保留 PARTIAL/未完成状态。

## 未验证

本次未运行真实管理员密码交互、UAC/sudo 提权、systemd、launchd、Windows SCM、重启后文件清理、隔离 PostgreSQL 生命周期、HTTP 包卸载回归、Biome/TypeScript 全量检查或浏览器测试。未操作真实端点、服务、数据库、线上资源；未修改实现文件，未删除未跟踪文件。
