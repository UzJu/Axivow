# Axivow Skill Sandbox 现状审计报告

- 日期：2026-12-05
- 范围：Skill 检测/评估、容器执行、Docker 依赖、后端 API 与数据模型、前端页面、部署与配置、Agent 链路
- 方法：静态代码审计。`codegraph` MCP 在本会话不可用，审计直接读取源码；5 个只读 subagent 分域取证，关键结论由主会话复核（`backend/internal/sandbox/runner.go:210`、全仓 `docker.sock`/`DOCKER_HOST` 检索）
- 限制：**未执行任何运行时、容器、隔离或性能测试**。本机为 macOS，现有测试 VM（`10.211.55.9`）同为 macOS，均不具备 KVM，不能在本环境验证 Kata。本文所有"已实现/未实现"均指代码事实，不代表已验证生效。

## 1. 结论摘要

1. **现状不是"普通 Docker runc + 裸 Docker Socket"**。系统已有独立的 `axivow-sandbox-runner` 进程，在专用 Linux 节点通过 docker CLI 创建容器，使用 **gVisor `runsc`** runtime，mTLS 接收任务，容器无网络、无宿主机挂载、只读根、非 root、drop 全部 capabilities，并限制 CPU/内存/PID/时长。Docker Socket 没有挂载给 API、Worker、Gateway 或评测容器。
2. **与改造目标的真实差距**主要在五处：隔离是 gVisor 而非 VM 级 Kata；只有"一次性评估任务"一种模式；没有 Sandbox Manager / Worker 的调度与多节点抽象；没有 Egress Gateway（评测容器 `--network=none`，模型流量靠 Runner 进程内 stdio relay）；Kata/隔离/逃逸验收从未执行。
3. **现有评估链路完整可用作迁移基座**：API → PostgreSQL 队列（`sandbox_tasks`）→ Worker → mTLS → Runner → 容器 → 证据（`sandbox_runs`）→ API → 控制台。队列具备租约、attempt 栅栏、退避、429 背压。
4. **主要风险**：单 Runner 单点；容器清理依赖 Runner 进程存活；取消被误判为失败；无周期回收；无磁盘配额；无显式 seccomp/AppArmor；docker stderr 被丢弃；清理失败会覆盖已完成的观测结果；无真实 Docker/runsc 集成测试。
5. **结论**：应采用"保留旧 Runner + 新增 Manager/Worker + 可配置切换"的演进路线，而不是替换现有执行器。旧实现冻结为 legacy 后端，新架构承担 Kata、多模式、网络管控与多节点调度。

## 2. 现状架构与端到端链路

```text
Console (React/Umi)
  │ REST /api/v1
  ▼
Backend API (axivow-backend)
  │ 事务写 assessment_runs / sandbox_tasks
  ▼
PostgreSQL
  │ FOR UPDATE SKIP LOCKED
  ▼
Worker (axivow-worker)
  │ HTTPS + mTLS, POST /evaluate（7 分钟超时）
  ▼
Sandbox Runner (axivow-sandbox-runner，专用 Linux 节点独立进程)
  │ docker CLI（本机 Docker daemon，隐式 /var/run/docker.sock 权限）
  ▼
Docker Engine ──runtime=runsc──► gVisor 容器（一次性，无网络，无挂载）
  │
  └─ 证据 JSON ──► Worker ──► sandbox_runs ──► API ──► Console
```

关键事实：

- 手动检测：`POST /api/v1/skill-assessments` 绑定 `SandboxPolicyRevision`（`backend/internal/transport/http/assessments.go:81`）。
- 快速阶段不执行不可信内容，只登记沙箱任务（`backend/internal/jobs/assessment_execution.go:155,173-183`）。
- 入队：快速阶段同事务插入 `sandbox_tasks`（`backend/internal/storage/postgres/assessment_fast_stage.go:23,72`）；Sweeper 补建（`backend/internal/jobs/assessment_sweeper.go:372`）。
- 消费：`axivow-worker` 全局领取，15 分钟租约（`backend/internal/storage/postgres/sandbox_tasks.go:51,73`）。
- 调用：`sandbox_worker.go:243` → mTLS `POST /evaluate`（`backend/internal/sandbox/client.go:86-96`，超时 7 分钟 `client.go:84`）→ Runner `server.go:34` → `runner.go:147`。
- 落库：单事务写 `sandbox_runs`、只替换 `detector='sandbox'` 的 findings、重算 run 终态（`backend/internal/storage/postgres/sandbox_completion.go:26,57,62,78,89,114`）。
- Agent 不执行 Skill，也不参与检测触发；Agent 只负责发现 Skill 并通过 `PUT /api/v1/agent/skill-contents/{sha256}` 上传内容（`agent/internal/app/skill_upload.go:26-28`、`agent/internal/inventory/upload.go:41,66`）。端到端检测全部发生在 Backend/Worker/Runner 内。

## 3. Docker 与 Socket 使用位置

全仓 `grep -rn "docker.sock|DOCKER_HOST|/var/run/docker"` 无结果。容器调用全部集中在 Runner 进程：

| 位置 | 作用 |
| --- | --- |
| `backend/internal/sandbox/runner.go:107,117` | 统一 docker 命令执行入口（`r.Docker`） |
| `backend/internal/sandbox/runner.go:211` | `docker run`（唯一容器创建点） |
| `backend/internal/sandbox/runner.go:217` | `docker rm -f`（任务结束清理） |
| `backend/internal/sandbox/runner.go:225,346,480,489` | `docker exec`（版本探测、Claude CLI、快照等） |
| `backend/internal/sandbox/runner.go:269` | `docker exec -i ... model-relay.py`（模型通道） |
| `backend/internal/sandbox/server.go:97,105` | 启动对账：清理带 `axivow.sandbox=true` 标签的残留容器 |

事实说明：

- Runner 只配置 docker CLI 路径（`configs/sandbox-runner.yaml:8`），依赖自身运行在专用宿主机上；未配置 `DOCKER_HOST`、未使用 `-H`。
- `deployments/docker/compose.yaml` 无 sandbox-runner 服务，也未挂载 `/var/run/docker.sock`；API/Worker 无 Docker 调用。
- 评测容器参数中没有 `-v`，不挂载 Docker Socket（`runner.go:209-210` 注释与参数）。
- **但 Runner 进程本身持有本机 Docker 的高权限**。这是当前架构唯一的高权限执行边界，也是必须由专用节点隔离的原因。

## 4. 当前容器隔离参数

`backend/internal/sandbox/runner.go:210` 单行参数（已人工核对）：

```text
docker run -d --name axivow-eval-<hash> --label axivow.sandbox=true
  --runtime=runsc --network=none --read-only --user=1000:1000
  --cap-drop=ALL --security-opt=no-new-privileges
  --pids-limit=128 --memory=512m --cpus=1
  --tmpfs=/workspace:rw,nosuid,nodev,size=64m,mode=1777
  --tmpfs=/tmp:rw,nosuid,nodev,size=64m,mode=1777
  --tmpfs=/home/agent:rw,nosuid,nodev,size=16m,mode=1777
  --workdir=/workspace <digest-pinned-image> sleep 360
```

已有保障：镜像强制 digest（`runner.go:50,56`）；无宿主机 bind mount；无网络；只读根；非 root；capabilities 全 drop；禁止提权；PID/内存/CPU 限制；工作区使用受限 tmpfs。

缺失项：

- 无显式 `--ulimit`、无显式 seccomp profile、无 AppArmor/SELinux 参数（走 Docker 默认）。
- 无独立磁盘配额（tmpfs 上限之外没有磁盘限制）。
- 无 Guest Kernel 级隔离（gVisor 是用户态内核，不是 VM）。
- 容器清理在 `defer` 中执行（`runner.go:214-221`），Runner 被 SIGKILL 时容器会残留到下次启动对账；没有周期回收。
- 清理失败会无条件把结果置为 `failed/container_cleanup_failed`（`:217-220`），可能覆盖已完成的观测。
- `cmd.Stderr = io.Discard`（`runner.go:111`），docker 失败原因不可见。

## 5. Skill 安装与依赖处理

- 评测镜像构建期执行 `npm install -g @anthropic-ai/claude-code`（`deployments/sandbox-runner/Dockerfile:6`），运行时不再联网安装。
- 运行期由容器内 `claude -p ... --allowedTools Skill,Read,Glob,Grep,Write,Edit,Bash` 执行 Skill（`runner.go:346`）。Skill 自带脚本可在容器内运行，但 `--network=none` 阻断 npm/pip/git 等远程依赖安装。
- 宿主机不执行 Skill 内容：`backend/internal/assessment` 全包无 `os/exec`；静态/AST/shellflow 均为纯解析（shellflow 仅用 `mvdan.cc/sh` 解析）。归档与 frontmatter 只在 Runner 进程做文本解析（`runner.go:169,180,502-518`）。
- **缺口**：需求中的"依赖安装和解析"当前无法完成。任何需要联网拉取依赖的 Skill 会因无网络失败或进入 unsupported，而不是被安全地允许安装。改造必须通过 Egress Gateway + 白名单或预构建依赖镜像解决，不能简单放开网络。

## 6. 后端 API、数据模型与鉴权

### 6.1 现有契约

- `POST /assessments`（`api/openapi/axivow.yaml:2482-2505`），必填 `asset_version_id`，`static` 默认 true，`ai`/`sandbox` 默认 false；`GET /assessments/{runID}`（`:2507-2526`）。
- `GET /skill-assessments` 使用 **offset 分页**、每页 20（`:5205-5228`）；详情、处置、结构图、AST、沙箱证据分别位于 `:5229/:5244/:5263/:5284/:5312`。
- run 状态：`queued/static_running/ai_running/sandbox_pending/sandbox_running/completed/partial/inconclusive/failed/cancelled`（`:9008-9062`）。
- Agent 上传：`PUT /api/v1/agent/skill-contents/{sha256}`，`security: agentBearer`（`:1329-1375`）。

### 6.2 表结构

- `assessment_runs`、`findings`（`backend/migrations/00004_assessment_findings.sql:4-45`）。
- `sandbox_tasks`（`00074:24-47`）：`state`、`attempt`、`failures`、`available_at`、`claimed_at`、`lease_expires_at`、`priority`、`UNIQUE(run, policy_revision)`。
- `sandbox_runs`（`00074:49-76`）：`UNIQUE(run, policy_revision, attempt)`，保存 coverage/evidence/hash/镜像与 Harness 版本。
- `skill_contents` BYTEA + `retention_until`（`00002:60-68`）。
- 审计双轨：旧 `audit_records`（`00001:75-88`）与新哈希链 `audit_events`（`00068:7-59`，禁止 UPDATE/DELETE 触发器 `:99-109`）。

### 6.3 队列语义

- 快速阶段：单条 `UPDATE ... FOR UPDATE SKIP LOCKED`，`attempt < 3`（`backend/internal/storage/postgres/assessment.go:242-270`）。
- 沙箱：CTE 领取，按 `priority, available_at, created_at`，15 分钟租约（`postgres/sandbox_tasks.go:51-76`）。
- 429 5 秒快速重试不累计失败；失败退避 30s/2min/10min；达到 `max_attempts` 后 `failed`。

### 6.4 鉴权

- 管理 API：Bearer API Key 或会话 Cookie + CSRF + 单权限码 RBAC（`backend/internal/transport/http/middleware.go:38-132`）。
- **Backend → Runner 已有 mTLS**：TLS 1.3、CA、客户端证书、强制 https、禁重定向（`backend/internal/sandbox/client.go:59-84`）；Runner 侧 `RequireAndVerifyClientCert`（`backend/cmd/axivow-sandbox-runner/main.go:102`）。
- Agent ↔ Backend gRPC 仅 Bearer 令牌，无 mTLS（`backend/internal/transport/agentgrpc/server.go:60-61`）。
- 服务令牌先例：Gateway Bundle/凭据端点（`router.go:263-272`、`/api/v1/gateway/internal/credentials/`）。核心 Backend 无其他 `/internal` 路由。

### 6.5 审计

- 现有动作：`assessment.create`、`finding.triage`、`assessment.cancel`、`skill.disposition`、`assessment.sandbox_evidence.read`。
- 脱敏只在安全动作路径（`postgres/audit_ledger.go:596-648`，版本 `security-action-1`）；旧 `audit_records` 的 diff 原样写入，无脱敏。
- 没有 Sandbox 生命周期、执行命令、网络访问的独立审计表；证据里有命令/URL 摘要，且 URL 已脱敏。

## 7. 前端现状

- 路由：`/inventory/skills`（资产）、`/detection/skills`（检测任务列表）、`/detection/skills/tasks/:taskId`（详情）（`frontend/config/routes.ts:64-69,143-154`）。
- 列表页 `frontend/src/pages/skill-tasks/index.tsx` 使用 antd `Table`（非 ProTable），5 秒可见性感知轮询（`:62,808-824`）。
- 详情页 `frontend/src/pages/skills/detail/index.tsx:240-335`：`Tabs` 四页（检测报告/风险发现/结构/处置记录），报告页为 main+aside 两栏，含 `SandboxEvidencePanel`。
- 沙箱展示仅 `frontend/src/components/SandboxEvidence/index.tsx:217-571`：执行状态、scenario、工具调用、网络目标、canary、截断标记；**不展示镜像、容器、Worker、Guest Kernel、资源使用**。
- 全库无容器/Sandbox 实体列表或详情页。
- 可复用模式：`PageHeading` + `StatusTag` + `Tabs` + `Table`；状态色按域分散（`skills/detail/presentation.ts:40,652`、`components/SandboxEvidence/index.tsx:13-19`）；权限由 `frontend/src/access.ts:11-27` 从 `currentUser.permissions` 派生，菜单隐藏不等于授权。

## 8. 部署与配置现状

- Compose 服务：postgres、api、worker、web（`deployments/docker/compose.yaml`）；可选 gateway（`compose.gateway.yaml`）；**没有 sandbox 服务**。
- 无任何服务挂载 docker.sock；API/Worker 只读挂载 backend.yaml、secrets、agent-releases。
- Runner 是宿主机独立二进制，配置文件 `configs/sandbox-runner.yaml`；不在 Compose 中。
- 配置加载严格：`KnownFields(true)`、无环境变量覆盖（`backend/internal/config/config.go:407-415`、`agent/internal/config/config.go:582-590`、`backend/cmd/axivow-sandbox-runner/main.go:48-49`）。
- 全仓无 Kata 安装、Docker runtime 配置、KVM 检测或 Worker 安装脚本；无 KVM/嵌套虚拟化文档要求。
- `docs/operations/sandbox-runner.md:10` 明确：gVisor/隔离/逃逸验收**未执行**。
- 现有部署文档要求 Runner 为专用 Linux 主机，不得与 Backend/Worker/一般业务容器共用 Docker Engine（`docs/architecture/deployment.md:28,95`）。

## 9. 能力对照表（需求 vs 现状）

| 目标能力 | 现状 | 结论 |
| --- | --- | --- |
| VM 级隔离（Kata） | 无；使用 gVisor runsc | 未实现 |
| Task 一次性沙箱 | 有，但仅用于 Skill 评估 | 部分实现 |
| Session 沙箱 | 无 | 未实现 |
| Persistent 沙箱 | 无 | 未实现 |
| Sandbox Manager（生命周期/调度/配额） | 无；Runner 单进程 + PG 队列 | 未实现 |
| Sandbox Worker 多节点 | 无；一节点一 Runner 的限制 | 未实现 |
| 文件上传/下载 API | 无对外 API；Runner 内部 tar 注入 | 未实现 |
| 执行日志查询 | 证据内摘要；无独立日志接口 | 部分实现 |
| Egress Gateway / 出站白名单 | 无；`--network=none` + stdio 模型 relay | 未实现 |
| 依赖安装（npm/pip/git） | 被无网络阻断 | 未实现 |
| 资源配额 | 单容器 CPU/内存/PID/时长；无磁盘配额、无节点配额 | 部分实现 |
| 非 root / cap drop / 只读根 | 有 | 已实现 |
| seccomp / AppArmor / SELinux | 仅 Docker 默认 | 部分实现 |
| 生命周期审计 | 评估审计有；Sandbox 生命周期/命令/网络无独立审计 | 部分实现 |
| 前端 Sandbox 管理页 | 无 | 未实现 |
| 前端 Skill 检测页扩展 | 有证据面板，无 Runtime/资源信息 | 部分实现 |
| Kata 部署脚本/环境检查 | 无 | 未实现 |
| 真实容器/隔离测试 | 无；仅 fake docker 单测 | 未实现 |
| 性能测试 | 无 | 未实现 |

## 10. 风险清单（按优先级）

### P0（影响隔离或正确性）

1. **隔离等级不足**：gVisor 不是 VM 级边界；无法满足"独立 Guest Kernel"目标。
2. **单点故障**：单 Runner 进程；进程/节点故障时任务依赖 15 分钟租约恢复，期间无服务。
3. **清理与残留**：容器清理只在进程内 `defer`；SIGKILL 后残留至下次启动对账；无周期回收。
4. **取消语义缺陷**：`client.go:97-99` 把传输错误统一为 `ErrUnavailable`，使 `sandbox_worker.go:254` 的 `context.Canceled` 分支不可达，取消会累计失败并退避。
5. **无真实运行验证**：`server_test.go:110-138` 使用假 docker 脚本；仓库没有真实 Docker/runsc/Kata 测试。
6. **结果被清理失败覆盖**：清理失败无条件改 `failed`，可能丢掉已完成的观测证据。

### P1（影响目标能力）

7. 无 Egress Gateway，依赖安装不可用；无法满足网络白名单、DNS 审计、防 SSRF/DNS Rebinding。
8. 无 Session/Persistent 模式与文件 API。
9. 无磁盘配额与节点级并发配额（仅单容器限制）。
10. 无显式 seccomp/AppArmor/SELinux 配置。
11. 可入队但无消费者：Sweeper 入队不检查 `sandbox.url`，未配置时任务停在 `queued` 直到 `queue_limit`（`assessment_sweeper.go:280-333`、`app/api.go:854-878`）。
12. Worker 侧无独立执行超时（`sandbox_worker.go:243` 使用无 deadline 的 ctx），只依赖客户端 7 分钟与 Runner 5 分钟。
13. 清理失败/回写失败只记 WARN（`sandbox_worker.go:292-295,359,371,379`）。

### P2（可观测性/体验）

14. docker stderr 被丢弃，故障定位困难。
15. 证据在两次快照都成功时才记录 `FilesChanged`，否则静默降级（`runner.go:387,467`）。
16. 无 Sandbox 指标（创建/销毁耗时、并发、失败率、网络拦截计数）。

## 11. 测试与验收状态

- 单元测试较完整：`backend/internal/sandbox/*_test.go`（runner/server/client/validate/evidence/relay）、`jobs/sandbox_worker_test.go`（30+ 用例）、`postgres/sandbox_*_test.go`、`deployments/sandbox-runner/test_*.py`。
- `test/integration`、`test/e2e` **没有任何 Skill 沙箱/容器用例**。
- 真实 gVisor/Kata 启动、隔离逃逸、资源限制、并发、清理验收均未执行。
- 现有测试 VM 为 macOS，无法运行 Kata；仓库也未记录可用的 Linux KVM 测试节点。**Kata 验收必须在新增的专用 Linux KVM 节点完成，不能在本机或 macOS VM 替代。**

## 12. 对改造的直接含义

1. 不需要从零建设"防止 Backend 持有 Docker Socket"的边界——该边界已存在且必须保持；改造重点是 **Runner 的职责拆分与能力扩展**。
2. 现有 `sandbox_tasks/sandbox_runs` 可以保留，新架构以新增表和新 API 并行存在，通过配置切换执行后端。
3. gVisor 路径必须保留为 legacy 可回退项，但新 Sandbox 不得回退到 runc 或 gVisor 冒充 Kata；新路径的健康检查与每任务校验必须证明实际使用了 Kata。
4. 前端已有 Skill 检测详情与证据面板，可在其上增量增加 Runtime/资源/网络信息，并新增 Sandbox 管理页，不需要另起设计体系。
5. 在任何编码前，需要先确认 Kata 专用 Linux 节点（含 KVM 与嵌套虚拟化能力）作为验收环境；否则只能完成代码与模拟测试，验收项必须明确标记为未执行。
