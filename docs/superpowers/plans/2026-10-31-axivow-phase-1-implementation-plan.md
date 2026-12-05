# Axivow 首阶段产品闭环实施计划

> 状态（2026-12-05 核对）：本文件是 2026-10-31 的首阶段历史实施计划，保留任务与验收追溯。文中技术栈与目录（Vite、pnpm workspace、`apps/console`、`packages/api-client`、River、sqlc、独立 migrator 等）不代表当前实现；当前事实以各模块 `README.md` 的当前状态段、根目录与各模块 `CLAUDE.md`（约束）、`docs/architecture/` 和代码为准（前端 Umi Max + npm 单应用，Backend pgx + 手写参数化查询 + goose，异步队列为 PostgreSQL 租约）。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 交付可自托管部署的 Axivow 首阶段产品，使企业可管理员工账号和 Endpoint Agent，从平台分发并管理三平台探针，盘点 Claude Code 资产，评估 Skills，并通过多 Session 运行时事件、平台策略和控制台完成可追溯的端点安全闭环。

**Architecture:** 先冻结 OpenAPI、Protobuf 和事件模型，再按契约并行建设 Backend、Agent 和 Frontend，逐个端到端门集成。Backend 是 Go 模块化单体（API、Worker 独立进程），Agent 是 macOS/Windows/Linux 原生 Go 探针并随附 Claude Code JS/TS Mods adapter，Frontend 是 React/TypeScript/Vite/Ant Design，Control Plane 使用 Docker Compose 自托管，Skill 沙箱由独立 Linux gVisor runner 承载。

**Tech Stack:** Go 1.26.10、严格 YAML 配置、Go `net/http`、OpenAPI 3.1、Protobuf/gRPC/Buf、PostgreSQL 18、pgx/sqlc/goose、River、React 19、TypeScript、Vite、Ant Design、Node.js 26 LTS、pnpm 12、Docker Engine/Compose v2、NGINX Unprivileged、Distroless nonroot、gVisor `runsc`。

**Spec:** [首阶段开发设计](../../product/phase-1-development-design.md)、[首阶段功能实现细节](../../architecture/phase-1-implementation-details.md)、[整体产品规划](../../product/product-roadmap.md)、[Backend/Agent 技术栈](../../architecture/backend-stack.md)、[Agent 分发与 Hooks](../../architecture/agent-distribution-and-hooks.md)、[部署架构](../../architecture/deployment.md)、[协作约定](../../architecture/development-workflow.md)。

> 每个 Task 的具体实现步骤、API/数据契约、状态变化和失败处理以该 Task 链接的详细设计为准；跨任务架构与全局约束以[首阶段功能实现细节索引](../../architecture/phase-1-implementation-details.md)为准。本文负责整体依赖顺序和交付验收；开发者不得自行补齐未定义的安全语义。

## Global Constraints

- 首批唯一需要实现的 AI Agent adapter 是 Claude Code；领域模型、跨进程协议、API 和页面保持 Agent 无关。
- Endpoint Probe 原生支持 macOS、Windows、Linux；逐平台报告权限、可观察字段、阻断动作和版本能力，不用交叉编译成功冒充平台验收。
- Axivow 自身所有运行时配置使用严格校验 YAML；禁止用环境变量、dotenv、容器 `environment:` 或 `${VAR}` 覆盖配置。第三方 NGINX/PostgreSQL 使用固定只读原生配置可例外。
- 初始管理员账号 `admin` / `123456`，必须首次登录改密后才可使用；密码使用 bcrypt cost ≥12 哈希，不得记录、回显或存储明文。
- 所有用户、资产、事件、策略和操作必须有Organization 数据边界、RBAC 检查和审计；Frontend 不执行安全授权或策略裁决。
- Skill 完整内容经独立授权上传接口保存于 PostgreSQL 内容版本表；不能混入运行时事件 DLP、日志或高频 Trace 查询。
- 运行时 DLP 仅报告并处置 Hook/Mods/Probe 实际可见内容；未知/未观测字段显式表示未检查。策略由平台配置；Observe 不改变结果，Block 仅用于已验证同步控制点。
- 单设备多个并行、恢复 Session 必须隔离；事件支持幂等、重试、ACK 和断线续传。
- 不可信 Skill 在独立 Linux gVisor runner 运行；默认无网络、无宿主机敏感挂载、任务后销毁，不在 API/普通 Worker 执行。
- 首阶段排除 AI Security Gateway、其他 Agent 产品 adapter、Kubernetes/多节点 HA；不得将这些能力描述为首期已交付。
- 遵守 `docs/architecture/development-workflow.md` 的文件所有权、接口先行和单写者规则。每一任务合入前执行其列出的验证；未实际运行的检查不得报告通过。

## Review Focus

1. 未授权用户访问受保护的用户、设备、Skill 原文或 Session 正文；由 Task 2 的 `TestRBACAndOrganizationScope` 覆盖。首阶段每个自托管安装只有一个 Organization；测试在 repository 层用合成 Organization ID 验证 query scope，不提供跨 Organization 管理 UI/API。
2. 安装/升级凭证、Agent 身份密钥、模型密钥进入 URL、日志、环境变量或用户可读进程参数；由 Task 3 的 `TestEnrollmentTokenSingleUseAndExpiry` 与 `TestInstallerDoesNotPersistBootstrapSecret` 覆盖。
3. 离线/重复/乱序资产上报产生重复或丢失；由 Task 4 的 `TestAssetSnapshotIdempotencyAndTombstone` 覆盖。
4. 多并行/恢复 Session 事件串线或重复处理造成重复策略执行；由 Task 5 的 `TestConcurrentSessionsRemainIsolated` 与 `TestRuntimeEventDeduplication` 覆盖。
5. Observe 意外阻断、未支持 OS 动作谎报成功、沙箱访问宿主机或外网；由 Task 5 的 `TestObserveDoesNotBlock` 与 Task 6 的 `TestSandboxHasNoHostMountOrEgress` 覆盖。

## 实施顺序与并行边界

```text
Task 1 契约冻结
  ├─ Task 2 Backend 身份/管理 ─┐
  ├─ Task 3 Agent 生命周期 ────┼─ Task 4 资产/Skill 上传 ─ Task 6 检测/沙箱 ─┐
  └─ Task 5 运行时/策略 ───────┘                                           ├─ Task 8 部署/全链路验收
Task 7 Frontend 可在 Task 1 后先做壳和认证，随后接入 Task 2–6 ────────────┘
```

接口契约负责人完成 Task 1 后，Task 2、3、5 与 Frontend 静态页面可并行，按模块文件所有权提交。Task 4 等 Backend 存储与 Agent 上传接口稳定后完成；Task 6 依赖资产内容接口；Task 8 只在功能任务完成后做发行集成。

## File Structure

| 领域 | 主要路径 | 责任 |
| --- | --- | --- |
| 跨进程/API 契约 | `api/openapi/`、`api/proto/axivow/agent/v1/`、`api/events/` | 身份管理、Agent 生命周期、资产、上传、运行事件、策略/控制、审计的版本化契约 |
| Backend 身份与管理 | `backend/internal/identity/`、`backend/internal/transport/http/`、`backend/internal/app/`、`backend/internal/audit/` | 登录、用户/RBAC、Agent 注册/管理、下载授权、组织隔离、审计 |
| Backend 资产与评估 | `backend/internal/inventory/`、`backend/internal/assessment/`、`backend/internal/storage/postgres/`、`backend/migrations/`、`backend/internal/jobs/` | AI BOM、版本、Skill 内容、扫描与评测队列 |
| Backend Runtime | `backend/internal/runtime/`、`backend/internal/policy/`、`backend/internal/transport/agentgrpc/` | Session/Trace、事件接收、策略和紧急响应 |
| Endpoint Agent | `agent/internal/adapter/`、`agent/internal/discovery/`、`agent/internal/runtime/`、`agent/internal/platform/{darwin,windows,linux}/`、`agent/internal/transport/`、`agent/internal/spool/` | Claude Code 接入、资产发现、OS Probe、缓存与通信 |
| Claude Code Mods | `agent/mods/claude-code/` | JS/TS Mods 源码、manifest、构建与签名资源；由 Agent 安装器管理生命周期 |
| Frontend | `frontend/apps/console/`、`frontend/packages/api-client/`、`frontend/packages/ui/` | 登录、管理、端点/资产/检测/Trace/策略/响应页面 |
| 自托管交付 | `deployments/docker/`、`configs/`、`scripts/` | Compose、镜像、初始化/迁移、镜像 digest、端点发布与安装资产 |
| 集成验证 | `test/integration/` | 合成租户、端点和 Claude Code 工作区的端到端场景 |

## Task 1: 冻结首阶段共享契约与领域状态

**详细设计：**[Task 1 实现方案](details/2026-10-31-task-01-contracts-api-domain-states.md)

**Files:**
- Modify: `api/openapi/axivow.yaml`
- Modify: `api/proto/axivow/agent/v1/agent.proto`
- Create: `api/events/v1/runtime-event.schema.json`
- Create: `api/events/v1/asset-snapshot.schema.json`
- Modify: `api/README.md`
- Modify: `docs/architecture/development-workflow.md`

**Interfaces:**
- HTTP families: `/api/v1/auth/*`, `/api/v1/users`, `/api/v1/roles`, `/api/v1/endpoints`, `/api/v1/endpoint-groups`, `/api/v1/agent-releases`, `/api/v1/agent/*`（Bearer 令牌 enrollment/content upload）, `/api/v1/assets`, `/api/v1/assessments`, `/api/v1/findings`, `/api/v1/sessions`, `/api/v1/traces`, `/api/v1/policies`, `/api/v1/actions`, `/api/v1/audit`。
- Agent gRPC stream messages: enrollment/identity, heartbeat, capability report, asset snapshot + tombstone/delta, runtime event batch + ACK, policy snapshot, upgrade offer, kill-switch/action result。
- Skill archive upload is a distinct authenticated HTTPS endpoint; archive content is not embedded in gRPC event messages.
- Common objects: Organization, User, Role/Permission, Endpoint, AgentInstallation, Asset/AssetVersion/Relationship, SkillContentVersion, AssessmentRun/Finding, AgentInstance, Session/Trace/Span/RuntimeEvent, Policy/Decision, Action, AuditRecord。

- [ ] 写 OpenAPI 与 Protobuf 契约，给出字段含义、ID 来源、幂等键、错误/重试语义、版本兼容规则、权限要求和内容大小边界。
- [ ] 给 runtime event 与资产清单定 JSON Schema，统一 `agent_product`、`adapter_version`、`surface`、原生事件名、能力状态、采集时间及 `unknown/not_collected` 语义。
- [ ] 将每个契约列出的生产者/消费者映射至 `development-workflow.md` 文件责任表，并由 Agent、Backend、Frontend 消费方逐项确认。
- [ ] 运行 `buf lint api/proto`、`buf breaking api/proto --against <previous-release>`（首个版本对比基准由仓库建立）和 OpenAPI schema lint；全部无错误后标记契约冻结。

## Task 2: Backend 登录、RBAC、用户和探针控制面

**详细设计：**[Task 2 实现方案](details/2026-10-31-task-02-backend-auth-rbac-control-plane.md)

**Files:**
- Create: `backend/internal/identity/{user,session,password,rbac}.go`
- Create: `backend/internal/identity/*_test.go`
- Create: `backend/internal/inventory/endpoint.go`
- Create: `backend/internal/audit/record.go`
- Create: `backend/internal/storage/postgres/{db,queries}.go`
- Create: `backend/migrations/00001_identity_and_endpoint.sql`
- Modify: `backend/internal/app/api.go`
- Modify: `backend/internal/transport/http/router.go`
- Modify: `backend/internal/config/config.go`
- Modify: `go.mod`, `go.sum`, `configs/backend.yaml`

**Interfaces:**
- `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/auth/me`, first-login `POST /api/v1/auth/change-password`。
- `GET/POST /api/v1/users`, `GET/PATCH /api/v1/users/{userID}`, `GET /api/v1/roles`。
- RBAC built-in roles: `platform_admin`, `security_admin`, `security_analyst`, `endpoint_admin`, `viewer`; permissions are server-enforced and scoped to the deployment organization. User mutations and security actions are audited.
- Initial bootstrap user: `admin` / `123456`, seeded only when no user exists, forced password change gate on first login. Store bcrypt hash at cost ≥12. Use secure HttpOnly SameSite cookie sessions, CSRF protection for mutations, rate limiting and generic login errors; define session expiry/revocation in YAML.
- `GET /api/v1/endpoints` provides endpoint inventory and online/last-seen/version/OS/capability/policy/upgrade status; group CRUD uses `/api/v1/endpoint-groups`.

- [ ] Write tests `TestPasswordHashNeverEqualsPlaintext`, `TestDefaultAdminMustChangePassword`, `TestRBACAndOrganizationScope`, and `TestSessionLogoutRevokesCookie`.
- [ ] Run focused identity tests and confirm each role has explicit allow/deny outcomes for users, assets, Skill content, policies, upgrades, kill-switch actions and audit.
- [ ] Implement migrations, repository methods, login/session handlers, middleware and authorization checks in Backend-owned packages.
- [ ] Seed `admin` only on empty database; require password change before any other Console route; never log password, cookie or recovery token.
- [ ] Run `go test ./backend/internal/identity/... ./backend/internal/transport/http/...` and `go vet ./backend/...`.

## Task 3: Endpoint Agent 安装、注册、升级与卸载

**详细设计：**[Task 3 实现方案](details/2026-10-31-task-03-agent-install-enroll-upgrade-uninstall.md)

**Files:**
- Create: `agent/internal/enrollment/{client,credentials}.go`
- Create: `agent/internal/update/{manifest,verify,apply,rollback}.go`
- Create: `agent/internal/platform/{darwin,windows,linux}/service.go`
- Create: `scripts/release-agent.*` and platform packaging metadata under `deployments/agent/`
- Modify: `agent/cmd/axivow-agent/main.go`, `agent/internal/app/app.go`, `agent/internal/config/config.go`, `configs/agent.yaml`, `Makefile`
- Create: platform-specific lifecycle tests under `agent/internal/{enrollment,update,platform}/`

**Interfaces:**
- Console exposes signed, versioned per-OS artifacts and a short-lived one-time enrollment bootstrap. macOS/Linux provide a copyable install command that fetches a verified installer then prompts for bootstrap input; Windows provides signed MSI/installer download.
- Agent enrollment returns installation ID, organization binding, device credentials and initial policy using TLS. Bootstrap tokens are one-use and expire; device credentials are stored in OS-protected storage or permission-restricted files and can rotate/revoke.
- Update manifest binds version, OS, architecture, artifact digest, signature and minimum supported version. Agent verifies before replacement, retains rollback slot and reports result.
- Uninstall removes only Axivow-owned program/service, credentials, cache/spool/logs and Claude Code Hook/Mods entries; preserves unrelated user configuration and user data.

- [ ] Write `TestEnrollmentTokenSingleUseAndExpiry`, `TestUpdateRejectsBadSignature`, `TestUpdateRollbackRestoresPreviousVersion` and `TestInstallerDoesNotPersistBootstrapSecret`.
- [ ] Implement shared enrollment/update state machines; every operation is idempotent and reports explicit success/failure stage.
- [ ] Implement native service/package integration separately for macOS, Windows and Linux; publish supported OS and architecture matrix.
- [ ] Implement one-command macOS/Linux bootstrap and signed Windows package; installer never places enrollment secret in persistent YAML, URL, environment variable or ordinary log.
- [ ] Implement full uninstall including settings hook command and Mods registration cleanup, without deleting unrelated Claude Code settings.
- [ ] Build for each release target and run lifecycle tests on native platform runners/VMs; cross-compilation alone is insufficient.

## Task 4: Claude Code 资产发现与完整 Skill 上传

**详细设计：**[Task 4 实现方案](details/2026-10-31-task-04-claude-code-inventory-skill-upload.md)

**Files:**
- Create: `agent/internal/discovery/claudecode/{agents,skills,mcp,plugins,prompts,endpoints}.go`
- Create: `agent/internal/inventory/{snapshot,diff,upload}.go`
- Create: `backend/internal/inventory/{asset,version,relationship,ingest}.go`
- Create: `backend/internal/storage/postgres/asset_repository.go`
- Create: `backend/migrations/00002_asset_inventory_and_skill_content.sql`
- Modify: `agent/internal/transport/`, `backend/internal/transport/agentgrpc/`, `backend/internal/app/`
- Create: integration fixtures under `test/integration/agent-backend/fixtures/`

**Interfaces:**
- Discovery covers Claude Code product/version/path/config sources, workspaces, Skills, MCP server/tool declarations, Plugins, Prompt/instruction files, Hooks and declared model endpoints. Each result carries evidence path/source, hash/version, collection time and confidence.
- Asset metadata and relationships travel through the versioned gRPC asset protocol. Skill bytes use the separate HTTPS upload route with content hash, archive format, declared byte count, idempotency key and explicit authorization.
- Postgres stores immutable Skill content versions in a dedicated `BYTEA`/TOAST table with hash, tenant, source endpoint, owner, size, retention/deletion metadata and audit references; set an application upload limit below PostgreSQL field maximum.
- Actual process network endpoint evidence remains separate from declared config endpoint. Do not collect environment-variable secret values, tokens or API keys.

- [ ] Write `TestAssetSnapshotIdempotencyAndTombstone`, `TestDiscoveryNeverUploadsCredentialValue` and `TestSkillArchiveHashAndBytesRoundTrip`.
- [ ] Implement OS-independent Claude Code discovery interfaces plus per-OS file and process source adapters; unsupported/permission-denied results carry a reason, not an empty success.
- [ ] Implement stable asset IDs, snapshot/delta merge, duplicate suppression, removed/tombstone state and provenance relationships.
- [ ] Implement bounded, authenticated, idempotent Skill archive upload with whole-archive retry on interrupted transfers, server-side hash verification, content retrieval authorization and deletion/retention audit.
- [ ] Run Agent discovery, Backend repository tests and `go test ./test/integration/agent-backend/...` with synthetic data only.

## Task 5: Claude Code Hooks/Mods 运行时、多 Session 和策略执行

**详细设计：**[Task 5 实现方案](details/2026-10-31-task-05-runtime-session-policy-dlp.md)

**Files:**
- Create: `agent/internal/adapter/claudecode/{settings,mods,session,capabilities}.go`
- Create: `agent/mods/claude-code/{package.json,src/index.ts,manifest.yaml}`
- Create: `agent/internal/runtime/{session,trace,event,decision,dlp}.go`
- Create: `agent/internal/platform/{darwin,windows,linux}/{process,file,network}.go`
- Create: `backend/internal/runtime/{ingest,session,trace,query}.go`
- Create: `backend/internal/policy/{policy,decision,dispatch}.go`
- Create: `backend/migrations/00003_runtime_policy_audit.sql`
- Modify: `api/proto/axivow/agent/v1/agent.proto`, `api/events/v1/runtime-event.schema.json`
- Create: tests under Agent adapter/runtime/platform and Backend runtime/policy packages

**Interfaces:**
- Hook/Mods capability matrix is keyed by Claude Code version, CLI/Desktop/VS Code surface, event, action and permission. Go handles Settings Hooks; Mods runtime is bundled with Agent and installed/removed by it. Preserve native event name/schema and unknown payload fields.
- Session key is `(endpoint_id, os_user_id, agent_instance_id, native_session_id)` plus adapter-generated ID/source when native ID is unavailable. `os_user_id` is the stable OS SID/UID, not a display name; `agent_instance_id` identifies a Claude Code installation in that user scope, not a short-lived process. Trace/Span causal parent and Session run/resume are explicit. Event IDs/sequence numbers support idempotent ingestion and ACK-based spool cleanup.
- Policies are platform-owned versioned Observe/Block configuration. Decisions include policy version, source, control point, action, reason and execution confirmation; Agent only executes the assigned policy.
- Endpoint DLP only inspects fields exposed to a validated synchronous Hook/Mods control point. OS process/file/network probe evidence is capability-scoped and separately identifies observation vs enforcement.

- [ ] Write `TestConcurrentSessionsRemainIsolated`, `TestRuntimeEventDeduplication`, `TestObserveDoesNotBlock`, `TestBlockOnlyAtSupportedSynchronousHook`, and `TestUnknownPayloadFieldsArePreserved`.
- [ ] Implement Settings Hook installer/handler for every supported Claude Code hook event and Mods adapter for supported extension events, with per-client-version/surface detection and graceful partial support.
- [ ] Implement session lifecycle, resumed/parallel runs, Trace/Span construction, local bounded spool, ACK/retry/backoff and reconnect replay.
- [ ] Implement platform-managed policy publication, local signed/versioned cache, Observe and validated Block execution, outcomes and audit.
- [ ] Add endpoint visible-field DLP and runtime endpoint identification; keep secrets out of event body and persist explicit `not_observed/not_checked` status.
- [ ] Add OS-specific process tree, file and network observers with per-platform permissions; implement only supported, verified enforcement actions.
- [ ] Implement Kill Switch command authorization, agent confirmation, execution status, unsupported status and recovery record. Never display unconfirmed action as completed.
- [ ] Run Claude Code CLI/Desktop/VS Code test matrix, Agent/Backend runtime tests, `go test ./agent/... ./backend/internal/runtime/... ./backend/internal/policy/...` and cross-platform native integration checks.

## Task 6: Skill 静态/AI 检测与隔离沙箱

**详细设计：**[Task 6 实现方案](details/2026-10-31-task-06-skill-ai-assessment-sandbox.md)

**Files:**
- Create: `backend/internal/assessment/{static,ai,report,service}.go`
- Create: `backend/internal/jobs/assessment_worker.go`
- Create: `backend/internal/storage/postgres/assessment_repository.go`
- Create: `backend/migrations/00004_assessment_findings.sql`
- Create: `deployments/sandbox-runner/` runner protocol and isolated worker image
- Modify: `api/openapi/axivow.yaml`, `backend/cmd/axivow-worker/main.go`, `docs/architecture/deployment.md`
- Create: tests under assessment/jobs and `test/integration/assessment/`

**Interfaces:**
- Findings include category, severity, confidence, detector/model version, exact content hash, file/line evidence, trigger/impact and review/remediation recommendation.
- AI assessment runs as a versioned asynchronous job against authorized Skill content; model provider and retention settings are YAML-configured, rate-limited and audited. A model opinion is never a security pass by itself.
- Sandbox request binds Skill hash, harness image digest, task fixture, resource bounds and network policy. Dedicated Linux runner accepts authenticated task protocol; does not expose Docker socket to API or ordinary Worker.

- [ ] Write `TestFindingReferencesExactSkillHashAndLocation`, `TestAIUnavailableDoesNotMarkSkillSafe`, and `TestSandboxHasNoHostMountOrEgress`.
- [ ] Implement deterministic static checks and AI semantic assessment as distinct detector records; aggregate without losing source evidence.
- [ ] Implement isolated runner with gVisor `runsc`, one task per disposable container, no default egress, no host mounts/secrets, nonroot/read-only filesystem, dropped capabilities and CPU/memory/PID/time limits.
- [ ] Implement queued task state, cancellation, timeout, retry classification, runner health and task cleanup. Failed/unsupported evaluation remains `inconclusive`, not `clean`.
- [ ] Verify runner policy on supported Linux kernels and run an isolation test suite; capture logs/artifacts without persisting unauthorized Skill content outside database policy.

## Task 7: Frontend 首阶段管理与安全工作流

**详细设计：**[Task 7 实现方案](details/2026-10-31-task-07-frontend-console-workflows.md)

**Files:**
- Modify: `frontend/apps/console/src/App.tsx`, `main.tsx`, `styles.css`
- Create: route/page modules under `frontend/apps/console/src/pages/{login,users,endpoints,assets,skills,runtime,policies,audit}/`
- Create: `frontend/packages/api-client/src/{auth,users,endpoints,assets,assessments,runtime,policies,audit}.ts`
- Create: `frontend/apps/console/public/runtime-config.yaml` and runtime config loader/schema
- Modify: `frontend/package.json`, workspace packages as needed
- Create: Frontend component/API tests in owning packages

**Interfaces:**
- Frontend consumes only Task 1 OpenAPI and generated/typed API Client. API root is same-origin; login uses HttpOnly session cookie and CSRF token; no access token in localStorage.
- Pages: login/forced password change; users and roles; Agent release/download and endpoint lifecycle; asset/BOM and relationships; Skill content authorization and assessment findings; multi-Session Trace investigation; endpoint coverage/model-address evidence; policy Observe/Block; Kill Switch; audit.
- Runtime configuration is public YAML served with static assets; no `process.env`, `import.meta.env`, dotenv, build substitution or secret in browser bundle.

- [ ] Write page/API tests for `loginRequiresPasswordChange`, `viewerCannotPublishPolicy`, `endpointShowsUnsupportedOSAction`, `skillPageShowsUploadAndAssessmentState`, and `parallelSessionFilterKeepsSessionIdentity`.
- [ ] Implement typed API client, session lifecycle, forced password change flow, permission-aware navigation and server-side authorization error handling.
- [ ] Implement endpoint/asset/Skill/assessment/runtime/policy/response/audit views with server pagination, filters, loading/empty/error/forbidden/unknown states.
- [ ] Implement OS-specific Agent download/install instructions and release digest/signature metadata; do not expose enrollment secrets in navigable URL or persistent client storage.
- [ ] Verify desktop and narrow-screen layouts, keyboard access, token-free browser storage and all states above; run `pnpm install --frozen-lockfile` after `pnpm-lock.yaml` exists, then frontend tests and `pnpm build`.

## Task 8: Compose 发行包、运维与首阶段端到端验收

**详细设计：**[Task 8 实现方案](details/2026-10-31-task-08-docker-deployment-integration-acceptance.md)

**Files:**
- Create: `deployments/docker/compose.yaml`, `compose.production.yaml`
- Create: Backend/Web/PostgreSQL Dockerfiles and NGINX config under `deployments/docker/`
- Create: `deployments/docker/migrations/` and PostgreSQL secret-file bootstrap entrypoint
- Modify: `docs/architecture/deployment.md`, `deployments/docker/README.md`, root `README.md`, module READMEs
- Create: release/installation/upgrade/backup scripts and `test/integration/agent-backend/`, `test/integration/assessment/`

**Interfaces:**
- Services: `web`, `api`, `worker`, `migrator`, `postgres`; no Gateway service/profile in the first-stage release. Sandbox runner is a separately provisioned Linux host.
- Pin OCI versions and digests. Axivow processes read mounted YAML via `--config`; secrets are read-only secret files; no Compose environment injection. PostgreSQL 18 uses `/var/lib/postgresql` volume layout.
- Release bundles include signed per-OS Agent artifacts, compose files, safe YAML examples, secret setup guide, migration/rollback notes and verified checksums.

- [ ] Write compose validation and startup smoke verification for `web/api/worker/migrator/postgres`, secret-file PostgreSQL initialization, volume persistence and nonroot/read-only runtime policy.
- [ ] Implement install → initialize `admin/123456` → forced password change → create endpoint group/user → download/install probe → enroll/heartbeat → discover assets/Skill upload → view AI finding → run two parallel Claude Code Sessions → observe event → publish Block policy → verify supported action → Kill Switch → uninstall.
- [ ] Add recovery validation: stop Backend, collect bounded local spool, restore connection, verify ACK replay without duplicates; restore DB backup with full Skill content and audit references.
- [ ] Validate macOS, Windows and Linux install/upgrade/rollback/uninstall on native runners; validate Agent adapter behavior against declared Claude Code versions/surfaces.
- [ ] Verify runtime event/DLP coverage claims, organization scoping, sandbox isolation, signatures/digests and deployment upgrade path before release sign-off.
- [ ] Run `docker compose config --quiet`, `go test ./...`, `go vet ./...`, release builds for each declared OS/architecture, integration suite, frontend tests/build and Markdown link/consistency checks; record exact tool outputs and any unsupported capability.

## 首阶段发布验收门

- 本地 `admin / 123456` 首次登录被强制修改密码；越权用户无法读取未授权的用户、资产、Skill 内容、Session 或策略。
- 管理员能创建用户/角色并查看审计；至少覆盖平台管理员、安全管理员、分析员、端点管理员、只读查看者的授权差异。
- macOS、Windows、Linux 均可获取签名/校验信息，安装注册、心跳、在线升级/失败回滚和完整卸载通过本机验收。
- Claude Code 资产清单覆盖 Agent、Skill、MCP、Plugin、Prompt/指令、Hook 与模型端点声明；Skill 原文上传与数据库内容哈希一致，重复上报不重复创建版本。
- 静态、AI、沙箱检测结果关联精确 Skill hash 和证据；检测失败/AI 不可用/沙箱不兼容显示无法判定，不显示“安全通过”。
- Settings Hooks、Mods 和 OS Probe 的事件分别标来源；并行、恢复 Session 隔离且可形成 Trace；断网续传不丢失、不重复执行策略。
- Observe 保持原行为；Block 只在逐 OS/版本验证的同步控制点有效；平台区分策略已发布、已送达、已确认和效果已验证。
- 端点 DLP 显示实际可检查字段与未知范围；模型地址区分配置声明和进程连接证据；Kill Switch 对不支持动作显示不支持而非成功。
- Docker Compose 部署、升级、迁移、备份恢复可复现，含完整 Skill 内容；生产镜像无 `latest` 漂移、无 root、无不必要端口或 Docker Socket。
- Gateway 不属于此发布包，不部署、不测试、不作为完成依赖；后续 Agent 产品只要求协议/adapter 扩展能力可被通用架构承接。

---

此文档是首阶段总体实施计划。Task 1 冻结后，若需要将大型 Task 分配给不同开发者，应按 `development-workflow.md` 文件所有权拆为独立子计划；不得以本计划为由让多个开发者并发改同一契约、迁移或共享类型。
