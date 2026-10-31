# 首阶段实现状态（代码证据对照）

- 日期：2026-10-31
- 基准：`phase-1-detailed-plans` 分支
- 判定口径：**已贯通** = 真实调用方可发起 → Backend 授权并持久化 → 执行方完成工作 → 结果/失败回到平台 → 前端与审计可见。仅有路由、页面可打开或单元测试通过不计为已贯通。
- 本文件随实现推进更新；不以计划描述代替事实。

## 总览

| Task | 状态 | 核心缺口 |
| --- | --- | --- |
| 1 契约冻结 | 已贯通 | — |
| 2 身份/RBAC/用户/端点清单 | 已贯通 | 前端强制改密跳转未通过 E2E |
| 3 Agent 发布/注册/升级/卸载 | **部分实现** | 认证为每 Agent 随机令牌（`agent-auth-token.md`），enroll 与 Bearer 鉴权已贯通；一键安装与制品下载已贯通；升级 UpgradeOffer 与完整卸载（服务/身份清理）仍缺失 |
| 4 资产与 Skill 上报 | **部分实现** | 发现（workspace 配置、嵌套 Skill）、归档上传、服务端清单、内容与资产版本关联、gRPC 快照入库与按 scope tombstone 已贯通；插件内 Skill、进程端点证据仍缺 |
| 5 Runtime Session/Trace/策略 | **部分实现** | 令牌 gRPC、Session（含 synthetic/实例 ID）、Trace、策略签名与下发、命令实时推送与结果回写、DLP 脱敏与字段覆盖、持久 spool 与 events_dropped 已贯通；Mods 运行时未实机验证，redact 改写未实现（发布时拒绝） |
| 6 Skill 评估 | **部分实现** | Worker 已消费评估任务并写 findings（静态）；AI 与 gVisor 沙箱未实现（明确 inconclusive） |
| 7 前端控制台 | **部分实现** | 分组菜单/总览/检测发现/评估任务/安装向导/Session Trace/策略发布已实现；登录 E2E 与部分详情页仍需完善 |
| 8 部署与端到端验收 | **部分实现** | 一键安装与制品下载已贯通；Compose 镜像未构建验证、浏览器 TLS 未启用、E2E 仅覆盖部分页面 |

## 逐项证据

### Task 1 契约冻结 — 已贯通
- `api/openapi/axivow.yaml`、`api/proto/axivow/agent/v1/agent.proto`、`api/events/v1/*.schema.json` 已冻结；`buf lint/build`、redocly、ajv 通过；`api/gen/agent/v1` 已生成。

### Task 2 身份/RBAC/端点清单 — 已贯通
- 证据：`backend/internal/identity/{password,rbac,session,user}.go`、`transport/http/{auth,users,endpoints}.go`、`storage/postgres/*`。
- 测试：`TestPasswordHashNeverEqualsPlaintext`、`TestDefaultAdminMustChangePassword`、`TestRBACAndOrganizationScope`、`TestSessionLogoutRevokesCookie` 均对真实 PostgreSQL 通过。
- 缺口：前端强制改密后的跳转在 Playwright 中不稳定（见 Task 7）。

### Task 3 Agent 发布/注册/升级/卸载 — 部分实现（偏离）
- 已实现：enrollment token 单次/过期（`TestEnrollmentTokenSingleUseAndExpiry`）、enroll 返回一次性 `agent_token` 且仅持久化 SHA-256、gRPC 与 Skill 上传按 `Authorization: Bearer` 鉴权、Agent `enroll` 保存 0600 身份文件（`agent_token`、`installation.id`，`TestRunEnrollmentStoresIdentityAndNeverCode`）、update manifest 验签与槽位回滚（4 个测试）。
- 缺口：
  - 升级/卸载/KillSwitch 仅创建 `control_actions` 行，**未通过 gRPC 下发**，Agent 无对应处理与结果回报。
  - Agent 无完整卸载子命令（仅 Hook 卸载）。

### Task 4 资产与 Skill 上报 — 部分实现
- 已实现：发现器（凭证值绝不采集，`TestDiscoveryNeverUploadsCredentialValue`）、确定性归档（2 测试）、上传客户端、资产 API/存储（2 个 DB 测试）。
- 缺口：manifest 未随上传、项目级 workspace 发现未接入、tombstone 需按 scope 验证。

### Task 5 Runtime Session/Trace/策略 — 部分实现（偏离）
- 已实现：本地策略引擎（Observe 不阻断、仅同步控制点 Block，`TestObserveDoesNotBlock` 等）、Hook 处理器、spool（2 测试）、transport 客户端（bufconn 往返测试）、事件幂等入库（`TestRuntimeEventDeduplication`）。
- 缺口：
  - `app.RunAPI` 未启动 gRPC；Agent `App.Run` 空实现，不连接、不上报。
  - 事件入库 `session_id` 为空，不创建/更新 `agent_sessions` → Session 列表永远为空。
  - `/sessions/{id}/trace` 固定返回空数组（`transport/http/runtime.go`）。
  - 策略发布不产生 `PolicySnapshot` 下发；Agent Hook 恒用本地 observe 默认策略。
  - KillSwitch/控制命令不送达 Agent，无 ActionResult 回报。

### Task 6 Skill 评估 — 部分实现
- 已实现：静态扫描器（3 测试）、评估任务幂等创建、Findings API。
- 缺口：Worker 不消费 `assessment_runs`（永远 queued）；AI 与沙箱未实现，需明确 `inconclusive/not_configured`，不得显示安全通过。

### Task 7 前端 — 部分实现
- 已实现：Ant Design Pro 脚手架、登录/强制改密、用户/端点/资产/运行时/策略/响应/审计页面接真实 API、端点生命周期动作。
- 缺口：Session Trace 详情页缺失；策略发布（Observe/Block）UI 缺失；资产/Skill 详情不完整；登录 E2E 跳转失败。

### Task 8 部署与端到端验收 — 部分实现
- 已实现：Compose 骨架（`docker compose config` 通过）、Dockerfile、NGINX 同源反代。
- 缺口：镜像未构建验证；无 TLS；Worker 未纳入运行；E2E 未覆盖真实业务闭环，且登录用例失败。
