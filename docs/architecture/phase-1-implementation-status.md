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
| 3 Agent 发布/注册/升级/卸载 | **部分实现（偏离）** | CA 仅内存、重启丢失；TLS/mTLS 未装配到监听；控制命令（升级/卸载/KillSwitch）未下发；Agent 无完整卸载命令 |
| 4 资产与 Skill 上报 | **部分实现** | 发现逻辑未接入 daemon；gRPC AssetSnapshot 服务端未处理；Skill 上传依赖的 mTLS 未装配 |
| 5 Runtime Session/Trace/策略 | **部分实现（偏离）** | gRPC 服务未接入入口；事件入库不建 Session；Trace 返回固定空数组；策略未下发，Hook 恒用本地 observe；KillSwitch 未送达 |
| 6 Skill 评估 | **部分实现** | Worker 不消费评估任务；AI/沙箱未实现（应明确显示 inconclusive/not_configured） |
| 7 前端控制台 | **部分实现** | Session Trace 详情缺失；策略发布 UI 缺失；资产/Skill 详情不完整；登录 E2E 未通过 |
| 8 部署与端到端验收 | **部分实现** | Compose 未构建镜像、无 TLS、Worker 未运行；E2E 未覆盖真实业务闭环 |

## 逐项证据

### Task 1 契约冻结 — 已贯通
- `api/openapi/axivow.yaml`、`api/proto/axivow/agent/v1/agent.proto`、`api/events/v1/*.schema.json` 已冻结；`buf lint/build`、redocly、ajv 通过；`api/gen/agent/v1` 已生成。

### Task 2 身份/RBAC/端点清单 — 已贯通
- 证据：`backend/internal/identity/{password,rbac,session,user}.go`、`transport/http/{auth,users,endpoints}.go`、`storage/postgres/*`。
- 测试：`TestPasswordHashNeverEqualsPlaintext`、`TestDefaultAdminMustChangePassword`、`TestRBACAndOrganizationScope`、`TestSessionLogoutRevokesCookie` 均对真实 PostgreSQL 通过。
- 缺口：前端强制改密后的跳转在 Playwright 中不稳定（见 Task 7）。

### Task 3 Agent 发布/注册/升级/卸载 — 部分实现（偏离）
- 已实现：enrollment token 单次/过期（`TestEnrollmentTokenSingleUseAndExpiry`）、enroll 签发客户端证书（冒烟通过）、Agent `enroll` 子命令与 0600 身份落盘（`TestRunEnrollmentStoresIdentityAndNeverCode`）、update manifest 验签与槽位回滚（4 个测试）。
- 缺口：
  - `identity.NewCA()` 在 `app.RunAPI` 里每次启动重新生成，**重启后旧证书全部失效**（无持久化）。
  - HTTP 监听是明文 `ListenAndServe`，**TLS/mTLS 未装配**；gRPC 服务未启动。
  - 升级/卸载/KillSwitch 仅创建 `control_actions` 行，**未通过 gRPC 下发**，Agent 无对应处理与结果回报。
  - Agent 无完整卸载子命令（仅 Hook 卸载）。

### Task 4 资产与 Skill 上报 — 部分实现
- 已实现：发现器（凭证值绝不采集，`TestDiscoveryNeverUploadsCredentialValue`）、确定性归档（2 测试）、上传客户端、资产 API/存储（2 个 DB 测试）。
- 缺口：发现器未接入 daemon；`agentgrpc` 服务端未处理 `AssetSnapshot`；Skill 上传要求已验证 mTLS，但服务未以 TLS 监听。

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
