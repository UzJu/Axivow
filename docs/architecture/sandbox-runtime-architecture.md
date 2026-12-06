# Axivow Sandbox Runtime 架构设计（Docker 默认 / Kata 可选）

- 状态：设计已落实到仓库代码；真实节点验收仍需按运维手册执行
- 日期：2026-12-05
- 前置审计：[Skill Sandbox 现状审计](sandbox-runtime-audit.md)
- 关联文档：[部署架构](deployment.md)、[首阶段实现细节](phase-1-implementation-details.md)、[Sandbox Runtime 运维手册](../operations/sandbox-runtime.md)、[安全路线图](../design/security/2026-11-01-security-roadmap.md)
- 范围：通用不可信工作负载隔离运行时；Skill 安装/检测/测试是首个消费者，Agent Session、用户工作区与后续工具复用同一 Manager/Worker 契约

## 1. 目标与非目标

### 1.1 目标

1. 为不可信工作负载提供 **可选的 VM 级隔离**：Docker Engine 管理容器，默认使用普通 `runc` 容器；需要更强隔离时显式选择 Kata Containers（QEMU/KVM）的独立 Guest Kernel。Skill 检测是首个消费者，不是唯一消费者。
2. 提供 **Task / Session / Persistent** 三种 Sandbox 生命周期，支持创建、执行、查询、销毁、超时与异常回收。
3. 将执行面从单 Runner 演进为 **Sandbox Manager + 多 Sandbox Worker**，支持多节点、容量调度、故障转移与统一审计。
4. 默认拒绝出站；需要联网时，所有流量经 **Egress Gateway** 白名单代理，具备 DNS 审计、防 SSRF 与 DNS Rebinding。
5. 资源限制由执行节点强制，配额由 Manager 与 Worker 双层约束。
6. 保留现有 Skill 检测能力与数据；旧 Runner 删除，Skill 检测作为 Sandbox 的首个消费者迁移到通用 Manager/Worker API，不在核心对象中固化 Skill 字段。
7. 控制台提供 Sandbox 管理与执行环境信息；不制造虚假检测数据。
8. 提供部署前环境检查、安装脚本、健康检查、指标、日志、节点故障处理与自动回收。

### 1.2 非目标（本期不做）

- 不做多租户跨组织共享 Worker 的计费/隔离模型；按单组织自托管设计，表结构保留 `organization_id`。
- 不做跨节点实时迁移 Persistent Sandbox 的工作区（节点故障时标记 degraded，按快照/重建策略处理）。
- 不做 TLS 中间人解密；Egress Gateway 基于目标域名/SNI、解析结果与连接元数据做策略，不读取 HTTPS 正文。
- 不引入 Kubernetes、Nomad 等外部编排；调度由 Manager 自实现。
- 不替换现有评估的静态/AI 检测逻辑；只替换其执行边界。
- 不在本设计阶段执行任何真实沙箱验收；Kata 验收必须在专用 Linux KVM 节点完成，runc 验收可在专用普通 Linux 节点完成。

### 1.3 通用能力边界

Sandbox Runtime 是平台级执行能力，不是 Skill 检测的私有实现。实现分为两层：

- **Sandbox Core**（Manager、Worker、protocol、`sandbox` schema）：通用 Sandbox 生命周期、Task/Session/Persistent、创建/执行/文件/停止/启动/销毁、资源与网络策略、审计。核心请求只包含类型、镜像、命令/argv、资源、工作区、网络策略、TTL 与标签；不要求 Skill、AssessmentRun、findings 或 canary 字段。
- **Consumer adapter**（Backend）：Skill 评估 adapter 负责把 `sandbox_tasks` 队列、评估镜像、Harness 参数、`Observation` 解释和 `sandbox_runs` 证据映射到通用 Sandbox API；Agent Session adapter 负责把 Agent 会话映射为 Session Sandbox；控制台 Persistent Sandbox 直接使用通用 API。

约束：

- 新消费者不得为产品专有字段修改 Manager/Worker 核心协议；产品字段放在 adapter 的 payload、metadata 与证据中。
- `sandbox_tasks` / `sandbox_runs` 是 Skill 评估 adapter 的表，不是通用 Sandbox 队列；通用状态在 `sandbox.sandboxes` / `sandbox.sandbox_executions`。
- 通用执行结果只保证退出码、stdout/stderr 摘要、资源使用、Runtime 信息与生命周期；Skill findings、canary 与场景判定由 Skill adapter 解释。
- 前端 Sandbox 列表/详情只依赖通用字段；Skill 检测页的 Runtime/资源/网络证据是同一 Manager API 的消费者视图，不另建一套沙箱后端。

## 2. 设计原则与硬约束

1. **Docker 管容器，隔离按请求选择**：容器由 Docker Engine 创建；默认 `runtime=runc`（普通 Docker 容器，共享宿主内核），需要更强隔离时显式选择 `runtime=kata`（微虚拟机）。两者都不允许静默回退：请求 Kata 失败就失败，请求 runc 无可用节点就失败。
2. **主服务不持有 Docker Socket**：API/Worker/Gateway 不挂载、不访问 Docker。只有 Sandbox Worker 所在节点持有 Docker 控制权限。
3. **Agent 不操作 Docker API**：Agent 仍只负责发现与上传 Skill 内容；不新增任何 Agent 侧执行协议。
4. **一切参数服务端校验**：前端只能提交类型化字段（类型、镜像引用、资源档位、策略 ID），不能传任意 Docker 参数、挂载、环境变量或宿主路径。
5. **默认拒绝**：无网络、无宿主挂载、无特权、无设备、无凭证；例外必须显式策略化并留审计。
6. **失败即失败**：请求的 runtime 不可用、KVM 缺失、网络策略未生效、隔离自检失败时，任务进入 `blocked`/`failed`，不自动改用另一种 runtime。
7. **复用优先**：沿用现有 PostgreSQL、mTLS 模式、审计账本、前端设计体系；Skill 评估证据结构保留在 adapter 层，Sandbox Core 只定义通用执行与生命周期。
8. **配置只用 YAML**：遵循仓库强制约束，所有新增配置走严格校验的 YAML 与 Secret 文件引用；不使用环境变量覆盖、dotenv 或 Compose `environment:` 注入。用户需求中的"环境变量或配置文件"按项目规则收敛为配置文件。
9. **可观测**：结构化日志、指标、审计、生命周期事件四类证据分离；观测不等于阻断，未验证状态必须显式表达。
10. **通用能力优先**：Sandbox Core 不依赖 Skill、Agent 或具体产品；任何消费者通过 adapter 接入，核心协议不新增产品专有必填字段。

## 3. 方案对比与决策

### 方案 A：扩展现有单 Runner

在 `backend/internal/sandbox` 内把 `runsc` 换成 `kata`，增加 Session/Persistent 逻辑。

- 优点：改动最小，复用现有队列与证据。
- 缺点：仍是单进程单点；Runner 同时承担调度、执行、回收、网络与审计，职责继续膨胀；无法多节点；难以支持 Session/Persistent 的长期生命周期；不满足"重构管理与执行架构"的目标。
- 结论：不采用；旧 Runner 在 Phase 1 直接删除，不保留兼容路径。

### 方案 B：Backend 内新增 Manager/Worker/Gateway 三进程（推荐）

在现有 Go module 与 `backend/` 边界内新增三个独立入口：

```text
backend/cmd/axivow-sandbox-manager
backend/cmd/axivow-sandbox-worker
backend/cmd/axivow-egress-gateway
backend/internal/sandbox/{manager,worker,egress,protocol,eval}
```

- 优点：最大化复用现有配置、存储、审计、mTLS 与部署体系；进程独立、部署独立；符合"不因目录存在就拆微服务"；无需新模块与跨模块契约负担。
- 缺点：Manager 与 Backend 共享 Go module 与 PostgreSQL 实例，需要靠包边界和 DB 角色约束防止越界；需要明确 Manager 是 sandbox 表的唯一写者。
- 结论：**采用**。通过包依赖规则、DB 角色与代码评审约束边界。

### 方案 C：独立顶层 `sandbox/` 模块

新建顶层目录与独立 schema/迁移体系，只共享 `api/` 契约。

- 优点：边界最清晰，可独立发布与演进。
- 缺点：评估 Harness 需要迁移或复制；两套迁移/配置/审计体系；当前规模下属于过度拆分；与根 `CLAUDE.md` 的目录边界变更成本高。
- 结论：暂不采用。若未来 Sandbox Runtime 需要独立版本节奏或多产品复用，再按此方案抽取。

## 4. 总体架构

```text
┌─────────────────────────── Control Plane ───────────────────────────┐
│ Console (Umi/antd)                                                   │
│   │ /api/v1/sandboxes, /api/v1/sandbox-workers (RBAC)                │
│   ▼                                                                  │
│ Backend API ──(内部 mTLS)──► Sandbox Manager                         │
│ Backend Worker ─(内部 mTLS)─► Sandbox Manager                        │
│   │                              │                                   │
│   └─ 评估队列 sandbox_tasks       ├─ PostgreSQL: sandbox schema（唯一写者）
│                                  ├─ 审计 ingest（服务令牌）
│                                  └─ 调度 / 对账 / 配额 / 超时
└──────────────────────────────────┼───────────────────────────────────┘
                                   │ mTLS（Manager → Worker）
        ┌──────────────────────────┼──────────────────────────┐
        ▼                          ▼                          ▼
┌─ Sandbox Worker A ─┐   ┌─ Sandbox Worker B ─┐   ┌─ Sandbox Worker C ─┐
│ Docker Engine      │   │ Docker Engine      │   │ Docker Engine      │
│ Kata (QEMU/KVM)    │   │ Kata (QEMU/KVM)    │   │ runc (共享宿主内核) │
│ nftables (nsenter) │   │ nftables (nsenter) │   │ nftables (nsenter) │
│ Egress Gateway     │   │ Egress Gateway     │   │ Egress Gateway     │
└────────────────────┘   └────────────────────┘   └────────────────────┘
        │                          │                          │
        └──────── 白名单出站 ───────┴──────── 白名单出站 ───────┘
                                   │
                              Internet / 批准的模型 Provider
```

### 4.1 组件职责

| 组件 | 职责 | 明确不做 |
| --- | --- | --- |
| Backend API | 控制台 REST、RBAC、审计、Sandbox 只读代理、销毁/执行审批 | 不访问 Docker；不直接读写 sandbox schema |
| Backend Worker | 评估编排；固定调用 Manager，无执行后端开关 | 不访问 Docker |
| Sandbox Manager | Sandbox 生命周期、状态机、调度、配额、超时、对账、审计入库、Worker 注册与健康 | 不执行容器；不保存 Skill 原文（按需从 Backend 拉取短期引用） |
| Sandbox Worker | 在节点上创建/执行/销毁 Kata 或 runc 容器；资源强制；日志采集；调用 netd 挂接网络；清理 | 不做跨节点调度；不信任 Manager 之外来源的请求 |
| Egress Gateway | 出站白名单代理、DNS 代理与审计、防 SSRF/Rebinding、流量计量 | 不做 TLS 解密；不转发任意目标 |
| netd（Worker 内嵌） | 由 Worker 调用 `nsenter` 在容器 netns 内写入默认拒绝的 nftables 规则；不是独立进程或 Unix Socket 服务 | 不创建 veth/IP 绑定；不接触容器文件系统与业务数据 |

### 4.2 信任边界

- **Backend ↔ Manager / Manager ↔ Worker**：mTLS，证书由同一内部 CA 签发，并同时包含 `serverAuth` 与 `clientAuth` EKU，使 Manager/Worker 可用同一身份既监听又被调用。Manager 校验 Backend 与 Worker 客户端证书；Worker 只接受 Manager 证书。沿用现有 `sandbox` 客户端的 TLS 1.3、CA、禁重定向模式。
- **Gateway → Manager**：mTLS 客户端证书；Gateway 按沙箱 ID 查询出站策略并上报 allow/deny，失败时默认拒绝。
- **Sandbox ↔ Egress Gateway**：绑定策略的 Sandbox 只接入包含 Gateway 的内部网络，nftables 默认 drop；Gateway 以代理认证中的沙箱 UUID 识别调用方并向 Manager 查策略。当前没有每沙箱令牌，同一沙箱网络内可冒用该 UUID。
- **Sandbox ↔ 宿主**：无文件挂载、无 Socket、无设备、无共享命名空间；仅受控工作区卷与网络接口。

## 5. 领域模型与状态机

### 5.1 核心对象

| 对象 | 关键字段 |
| --- | --- |
| Sandbox | `id`、`organization_id`、`type`(task/session/persistent)、`runtime`(runc/kata，默认 runc)、`state`、`worker_id`、`image_ref`、`image_digest`、`resource_spec`、`network_policy_id`、`owner_user_id`、`owner_agent_id`、`session_id`、`labels`（消费者元数据，Skill adapter 在其中放 skill/assessment 引用）、`workspace_ref`、`created_at/started_at/expires_at/last_activity_at/stopped_at`、`failure_reason`、`policy_revision` |
| Sandbox Worker | `id`、`node_name`、`address`、`cert_fingerprint`、`runtime`（主 runtime）、`runtimes`（已验证的 runtime → RuntimeInfo）、`capabilities`（task/session/persistent/egress + kata/runc）、`capacity`、`state`、`last_heartbeat_at` |
| Sandbox Execution | `id`、`sandbox_id`、`argv_summary`（脱敏）、`exit_code`、`started_at/ended_at`、`stdout/stderr` 有界摘要、`resource_usage`、`truncated` |
| Sandbox Network Event | `sandbox_id`、`direction`、`target_host`、`resolved_ips`、`port`、`protocol`、`decision`、`bytes`、`policy_id`、`occurred_at` |
| Sandbox Lifecycle Event | `sandbox_id`、`event`、`actor`、`reason`、`detail`（有界/脱敏）、`occurred_at` |
| Egress Policy | `id`、`organization_id`、`name`、`allowlist`（域名/端口/CIDR）、`dns_policy`、`revision` |

### 5.2 三种执行模式

**Task Sandbox（默认）**

- 每次执行创建独立 Sandbox，结束即销毁；不跨任务共享进程或文件系统。
- 适用：Skill 动态检测、一次性命令执行、CI 式验证。
- 生命周期上限由 `timeout_seconds` 强制；工作区为 tmpfs 或一次性卷；结束后删除容器、veth 与容器 netns 内规则。

**Session Sandbox**

- 一个 Agent Session 绑定一个 Sandbox；支持多次 `exec`；保留当前工作目录。
- 不同 Session 严格隔离；空闲超时（默认 30 分钟，可配置）自动销毁；会话结束立即销毁。
- 适用：需要多步交互的 Skill 测试与调试。

**Persistent Sandbox**

- 与用户绑定，长期存在；独立持久化工作区；临时执行环境与持久化数据分离。
- 支持用户显式停止/启动/销毁；默认不自动复用高权限执行环境：每次启动创建新容器并保持原 runtime，只挂载该用户受控工作区。
- 工作区配额与保留策略独立配置；删除需二次确认并写审计。

### 5.3 状态机

```text
Task:
  requested → scheduled → creating → running → completed
                                        ├→ failed
                                        ├→ timed_out
                                        └→ cancelled
  任一非终态 → destroying → destroyed
  调度失败 → failed(no_capacity|no_worker|policy_rejected)

Session:
  creating → running ⇄ idle
                ├→ degraded(worker_lost)
                └→ destroying → destroyed
  idle 超时 / session 结束 / 用户销毁 → destroying

Persistent:
  creating → running ⇄ stopped
                ├→ degraded(worker_lost)
                └→ destroying → destroyed(用户确认)
```

规则：

- 所有状态迁移由 Manager 以 CAS（`WHERE state = expected`）执行，重复请求幂等。
- Worker 心跳默认 15 秒；超过 30 秒未心跳标记 `offline`。离线 Worker 上的 Task 置 `failed(worker_lost)`；Session/Persistent 置 `degraded`，不自动迁移工作区。
- Manager 每 30 秒对账：心跳超时的 Worker 上的活动 Sandbox 按类型迁移；对超时的 Task 执行销毁；不以 Worker 另行上报的清单作为唯一依据。
- netd 对本机带 `axivow-sbx-` 前缀的孤儿 veth 做本地对账；容器清理由 Manager 的删除路径、TTL 回收与 Worker 销毁流程保证，不把孤儿清单提升为 Manager 的必需协议。
- 所有终态保留记录用于审计；容器、veth、netns 内规则、临时卷必须清理，清理失败进入重试队列并告警。

## 6. 隔离与安全设计

### 6.1 Runtime：runc（默认）与 Kata（可选）

- `CreateSandboxRequest.Runtime` 取值 `runc`（默认）或 `kata`。Task、Session、Persistent 均允许两种 runtime；请求的 runtime 不可用时直接失败，不自动降级。Backend 配置 `sandbox.runc_enabled` 默认 `true`；设为 `false` 时所有创建入口拒绝 `runc`，用于强制 Kata 的部署。
- `runc` 是共享宿主内核的普通 Docker 容器，隔离强度明显低于 Kata；这是产品默认，但界面、证据和审计必须如实显示 `runtime=runc` 与“共享内核”，不得与 Kata 混写。
- Worker 启动时按配置的 `runtimes` 列表逐项验证并声明能力：
  1. `kata`：校验 Docker 可用且版本满足要求（Kata 官方文档以 Docker 26+ 为直接使用 shim 的路径，低于该版本必须单独验证）；`docker info` 的 `Runtimes` 必须包含 `kata`；运行自检容器确认 Guest Kernel 与宿主不同；检查 `/dev/kvm`。
  2. `runc`：确认 Docker 的 `Runtimes` 包含 `runc`；不需要 KVM，可直接在普通 Linux ECS 上运行。
  3. `/healthz` 返回每种可用 runtime 及 Kata 版本、Guest Kernel、QEMU 版本、Docker 版本、KVM 状态。
- 每个任务创建后执行 `docker inspect`，断言 `HostConfig.Runtime` 等于请求的 runtime 且镜像 digest 匹配；不匹配立即销毁并 `failed(runtime_mismatch)`。
- 请求的 runtime 没有匹配节点时返回 `ErrNoCapacity`；**禁止**自动改用其他 runtime（Kata/runc）或回退 gVisor。Kata 节点自检失败只影响 `kata` 能力；runc 能力仍可单独声明。
- Kata、QEMU、`/dev/kvm` 与 Docker runtime 注册属于 Kata 节点交付前置条件；普通 runc 节点只需 Docker 与内核参数。横向扩容按同一流程新增 Worker 节点并注册能力，Manager 自动纳入调度，Backend 配置不变。

Kata 配置（以官方文档为准，部署时按版本固定）：

```json
{
  "runtimes": {
    "kata": {
      "runtimeType": "/opt/kata/runtime-rs/bin/containerd-shim-kata-v2",
      "options": {
        "ConfigPath": "/opt/kata/share/defaults/kata-containers/runtime-rs/configuration-qemu-runtime-rs.toml"
      }
    }
  }
}
```

- 优先 `runtime-rs`；若目标发行版不支持，可切换到 runtime-go 的 Kata shim，但必须在 Worker `capabilities` 中如实上报，不得伪装为 runtime-rs。
- `runtimeType` 字段依赖 Docker 版本；旧版本使用 `path`。安装脚本必须读取 `docker version` 后选择正确写法，不能假设所有版本一致。
- 镜像必须 `repo@sha256:...` 固定 digest；Worker 配置维护镜像 allowlist。

### 6.2 进程与内核隔离

- `kata` Sandbox 各自运行在独立 Kata microVM 与 Guest Kernel 中，不共享宿主 PID/IPC/UTS/Network 命名空间；`runc` Sandbox 仍使用独立 PID/IPC/UTS/Network 命名空间和 cgroup，但共享宿主内核，不能声称具备内核级隔离。
- `--pids-limit`、`--memory`、`--cpus` 由 Docker 强制；Kata 另有 Guest 内进程限制。
- `--security-opt no-new-privileges`、`--cap-drop=ALL`；禁止 `--privileged`、`--device`、宿主命名空间。
- 默认使用 Docker 默认 seccomp；节点支持时启用 AppArmor/SELinux profile，并在 capabilities 中上报实际状态（`enforced`/`unavailable`），不把"未启用"显示为"已防护"。
- 非 root（uid/gid 1000）；只读根文件系统；可写目录仅限受控工作区与 tmpfs。

### 6.3 文件系统

- Task：`/workspace`、`/tmp`、`/home/agent` 使用有大小上限的 tmpfs；无宿主 bind mount。
- Session：每 Sandbox 独立工作区目录，位于 Worker 受控根目录 `/var/lib/axivow/sandboxes/<id>`；仅该目录可挂载；结束后删除。
- Persistent：独立工作区目录，配额由 Worker 通过 XFS project quota 强制，与执行容器分离；容器销毁不删除工作区，用户删除时一并清理。
- 禁止：宿主根目录、`/var/run/docker.sock`、用户 home、云元数据路径、其他 Sandbox 工作区。
- 文件上传/下载只经受控 API：路径规范化、拒绝 `..`/绝对路径/符号链接逃逸、大小与数量上限、内容哈希校验；不接受客户端指定宿主路径。

### 6.4 网络与 Egress Gateway

> **实现状态（2026-12-06）：** 当前实现没有独立 netd 进程、veth/IP 绑定或 DNS 代理。未绑定策略时 Worker 以 `--network=none` 创建容器；绑定策略后容器接入只包含 Gateway 的内部网络，Worker 用 `nsenter` 在容器 netns 内写入 nftables，Gateway 通过 `Proxy-Authorization` 用户名或 URL userinfo 中的沙箱 ID 向 Manager 查询策略。下文未落地的 veth/IP 绑定、DNS 代理与字节计量仅作为后续设计目标，不得当作当前能力。

**默认拒绝**

- 未绑定 Egress Policy：`--network=none`，无出站。
- 绑定策略：Docker 内部网络仅包含 Egress Gateway；Worker 注入 `HTTP_PROXY`/`HTTPS_PROXY`，并在容器 netns 内建立默认 drop 的 nftables 规则，只放行回环、Docker DNS（127.0.0.11:53）与 Gateway 的 `IP:port`。
- Task（评估）默认无网络；模型访问仍经 Worker 内 Harness 的 stdio relay，不依赖 Egress Gateway。

**强制执行点**

1. Worker 创建容器后取得容器 PID，用 `nsenter --net=/proc/<pid>/ns/net -- nft ...` 写入规则；`nft` 或 `nsenter` 失败时创建失败，不带病运行。
2. Gateway 是唯一可达出口：HTTP 代理与 HTTPS CONNECT，按域名/端口白名单放行。
3. 容器内进程即使绕过代理环境变量，受 nftables 限制也只能访问 Gateway；两层同时生效才算网络策略启用。

**Egress Gateway 规则**

- 白名单：精确域名或 `*.` 前缀通配、IPv4 与端口；规则由组织 Egress Policy 管理。私网、回环、链路本地、CGNAT 与云元数据地址在解析和拨号时一律拒绝，不能通过策略自助放通内部网段。
- 防 DNS Rebinding/SSRF：一次决策内解析 DNS，连接固定到已校验 IP，不在拨号阶段重新解析；CONNECT 目标必须匹配白名单。
- 来源识别：Gateway 从 `Proxy-Authorization` 用户名或 URL userinfo 读取沙箱 UUID，向 Manager 查询该沙箱策略；缺失、查询失败或策略已删除时拒绝。当前没有每沙箱令牌。
- 审计：每次 allow/deny 通过 mTLS 上报 Manager，写入 `sandbox_network_events`；nftables 直接丢包不产生事件。
- 未实现的设计目标：独立 netd 进程与 veth/IP 绑定、DNS 代理、按字节计量与流量配额。

### 6.5 资源限制与配额

| 层级 | 限制 | 执行点 |
| --- | --- | --- |
| 单 Sandbox | CPU、内存、PID、磁盘、执行超时、最大并发 exec | Worker（Docker 参数；Kata 另有 Guest 限制） |
| 节点 | 最大 Sandbox 数、CPU/内存预留、磁盘水位 | Worker 启动校验与运行时准入 |
| 组织 | 并发总量、每小时创建数、流量配额 | Manager 调度前校验 |
| 任务 | 命令超时、输出上限、网络字节上限 | Worker + Gateway |

- 资源档位由服务端定义（如 `small/medium/large`），前端只能选档位；Manager 将其解析为具体数值并夹取上限。
- 磁盘配额必须由 Worker 强制，不能只依赖前端参数或 tmpfs；无配额能力的节点不得承载 Persistent Sandbox（capabilities 显式声明）。

### 6.6 权限与凭证

- Skill 内容只从 Backend 的授权归档流获取；Worker 在写入工作区前后校验哈希。
- 不注入宿主环境变量、数据库凭据、云 AK、平台 Token。
- 模型访问：不在 Sandbox 内放置 Provider 密钥；需要模型能力时由 Egress Gateway 按任务策略代理，Sandbox 只拿到 Gateway 地址，拿不到模型凭证。
- 评估 Harness 沿用现有合成 canary 与 stdio relay；Canary 原值不落库。

### 6.7 审计与脱敏

- 生命周期事件、执行记录、网络事件、文件操作分别落表；审计账本记录用户/系统动作。
- 命令与参数：保存脱敏摘要（secrets 包掩码、URL 查询脱敏、长度截断），不保存完整环境。
- 日志：结构化为 `request_id`、`sandbox_id`、`worker_id`、`action`、`decision`、`error_code`；不写 Skill 原文、凭证或完整命令输出。
- 审计不可被 Sandbox 内进程修改；Manager/Worker 只追加。

## 7. API 设计

### 7.1 边界

- **控制台 API**：Backend `/api/v1/sandboxes...`，浏览器会话 + CSRF + RBAC。
- **内部 Manager API**：`/internal/v1/...`，仅 mTLS 服务调用；不暴露给浏览器。
- **Manager → Worker API**：`/v1/...`，仅 mTLS；Worker 不暴露公网。
- 所有写操作要求 `Idempotency-Key`；所有列表使用 cursor 分页（新 API 不再使用 offset）。

### 7.2 控制台 API（Backend）

| 方法 | 路径 | 权限 | 说明 |
| --- | --- | --- | --- |
| GET | `/api/v1/sandboxes` | `sandboxes:read` | 过滤：type/state/worker；cursor 分页 |
| POST | `/api/v1/sandboxes` | `sandboxes:manage` | 允许创建 Session/Persistent；镜像与资源由部署配置强制，请求只带 `type`、`workspace_mb` 与可选 `runtime`（默认 `runc`，可选 `kata`；`sandbox.runc_enabled=false` 时拒绝 runc） |
| GET | `/api/v1/sandboxes/{id}` | `sandboxes:read` | 基本信息、runtime、guest kernel、资源、策略 |
| GET | `/api/v1/sandboxes/{id}/executions` | `sandboxes:read` | 命令记录（脱敏） |
| GET | `/api/v1/sandboxes/{id}/logs` | `sandboxes:read` | 单条执行的有界 stdout/stderr 摘要 |
| GET | `/api/v1/sandboxes/{id}/network-events` | `sandboxes:read` | 网络访问与拦截 |
| GET | `/api/v1/sandboxes/{id}/events` | `sandboxes:read` | 生命周期事件 |
| DELETE | `/api/v1/sandboxes/{id}` | `sandboxes:manage` | 销毁，要求 `reason`；写审计 |
| POST | `/api/v1/sandboxes/{id}/exec` | `sandboxes:exec` | 受 `sandbox.console_exec_enabled` 与权限双重控制；完整审计；body 为 argv 数组 + 超时，不接受 shell 字符串 |
| POST | `/api/v1/sandboxes/{id}/stop`、`/start` | `sandboxes:manage` | Session/Persistent 停止与启动；工作区保留，Persistent Start 必须回到原 Worker |
| GET | `/api/v1/sandboxes/{id}/files`、`/files/content` | `sandboxes:read` | `/workspace` 下受控文件浏览与读取 |
| PUT | `/api/v1/sandboxes/{id}/files/content` | `sandboxes:manage` | `/workspace` 下受控写入；单文件 ≤50 MiB |
| GET | `/api/v1/sandbox-workers` | `sandbox_workers:read` | 节点、能力、容量、心跳 |
| GET | `/api/v1/sandbox-runtime-options` | `sandboxes:read` | 可用 runtime 列表（`kata`，或 `kata`+`runc`），供控制台渲染创建选项；不含其他部署配置 |
| GET/PUT | `/api/v1/sandbox-egress-policies` | `sandbox_egress:read/write` | Egress 策略列表与保存；`internal` CIDR 仅 platform_admin |

- 不提供"任意 Docker 参数"字段；镜像、挂载、网络、特权均不在请求体中。
- 控制台创建 Sandbox 仅限 Persistent（用户开发环境）且受组织开关控制；Task/Session 由系统内部创建。
- `POST /exec` 在 MVP 默认 `sandbox.console_exec_enabled=false`；开启需部署级配置与 `sandboxes:exec` 权限，二者同时满足。

### 7.3 内部 Manager API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/internal/v1/sandboxes` | 创建（type、org、owner、runtime、image digest、资源档位、network policy id、ttl、workspace/idle 字段；幂等键走 `Idempotency-Key` 头） |
| GET | `/internal/v1/sandboxes` | 按组织/type/state/worker 列出（cursor） |
| GET | `/internal/v1/sandboxes/{id}` | 查询状态与 Worker |
| DELETE | `/internal/v1/sandboxes/{id}` | 销毁（reason） |
| POST | `/internal/v1/sandboxes/{id}/exec` | 执行命令，返回 execution |
| POST | `/internal/v1/sandboxes/{id}/stop`、`/start` | Session 销毁 / Persistent 停止与启动（Start 必须回原 Worker） |
| PUT | `/internal/v1/sandboxes/{id}/files` | 上传文件（流式、大小上限、路径校验） |
| GET | `/internal/v1/sandboxes/{id}/files` | 下载文件或列出目录 |
| DELETE | `/internal/v1/sandboxes/{id}/files?path=` | 删除文件 |
| GET | `/internal/v1/sandboxes/{id}/network-events` | 网络事件列表 |
| GET | `/internal/v1/sandboxes/{id}/executions`、`/events`、`/logs` | 执行记录、生命周期事件与有界日志 |
| POST | `/internal/v1/assessment-tasks` | 评估任务适配：绑定 run、policy revision、Skill 引用与哈希 |
| POST | `/internal/v1/egress/events` | Gateway 批量上报网络事件 |
| GET/POST/PUT | `/internal/v1/egress/policies` | 策略列表/新建/按 id 更新；Gateway 用 `GET .../{id}?organization_id=&revision=` 拉取 |
| GET | `/internal/v1/workers` | Worker 列表与健康 |
| GET | `/healthz`、`GET /metrics` | 健康与指标 |

请求示例（创建）：

```json
{
  "organization_id": "org_...",
  "type": "task",
  "runtime": "kata",
  "owner": {"user_id": "usr_...", "agent_id": "", "session_id": "ses_..."},
  "labels": {"consumer": "skill-assessment", "skill_id": "skl_...", "assessment_run_id": "run_..."},
  "image_ref": "registry.example/axivow/sandbox-eval",
  "image_digest": "sha256:...",
  "resources": {"profile": "small", "cpu_milli": 1000, "memory_mb": 512, "pids": 128, "timeout_seconds": 300},
  "network_policy_id": "pol_...",
  "ttl_seconds": 900
}
```

幂等键走 `Idempotency-Key` 请求头（1–128 字符），不出现在请求体；评估任务使用 `assessment-run-<taskID>-<attempt>`。

响应包含 `sandbox_id`、`state`、`worker_id`、`runtime`、`guest_kernel`（创建后填充）。

### 7.4 Manager → Worker 协议

- `POST /v1/sandboxes/{id}`：创建容器；Worker 返回容器句柄、runtime 校验结果、guest kernel；容器名固定 `axivow-sbx-<id>`。
- `POST /v1/sandboxes/{id}/exec`：执行；请求包含 argv、cwd、超时、环境变量白名单（仅允许 `HOME`、`PATH` 等固定项）。
- `POST /v1/sandboxes/{id}/stop`、`/start`：停止并删除容器（保留 workspace）/ 在已有 workspace 上重启。
- `DELETE /v1/sandboxes/{id}`：停止并删除容器、veth、netns 内规则、临时卷与 workspace。
- `GET /v1/sandboxes/{id}/stats`：CPU/内存/PID/磁盘/网络。
- `PUT/GET/DELETE /v1/sandboxes/{id}/files`：受控文件传输与删除。
- `POST /v1/sandboxes/{id}/assessment-tasks`：在该 sandboxID 下执行 Harness 评估并清理同名容器。
- `GET /v1/healthz`、`GET /metrics`：runtime、Kata、KVM、capabilities、容量与指标。
- 反向注册：Worker 启动后调用 Manager 的 `POST /internal/v1/workers/register`，提交 ID、`advertise_url`、Runtime、容量与能力；之后每 15 秒重发作为心跳。Manager 校验 mTLS 客户端证书与字段后写入 `sandbox_workers` 并加入 Worker 池，不需要静态节点清单。
- Manager→Worker 请求带 `sandbox_id`；Worker 校验 mTLS 身份、租约、过期时间与资源上限，拒绝超出 Manager 授权范围的参数。

### 7.5 与现有评估 API 的兼容

- `GET /api/v1/skill-assessments/{id}/sandbox` 保持不变；证据 JSON 增量增加 `runtime`、`guest_kernel`、`worker_id`、`isolation`、`resource_usage`、`network_events` 字段，旧读取方忽略未知字段。
- `sandbox_tasks`/`sandbox_runs` 表保留；评估队列、取消与证据写入语义不变。
- 不存在执行后端开关：Backend 固定调用 Manager；旧 Runner 已删除。

## 8. 数据模型与存储

### 8.1 表（新增，`sandbox` schema）

- `sandbox.sandboxes`
- `sandbox.sandbox_workers`
- `sandbox.sandbox_executions`
- `sandbox.sandbox_network_events`
- `sandbox.sandbox_files`
- `sandbox.sandbox_lifecycle_events`
- `sandbox.egress_policies`

索引：`(organization_id, state, created_at)`、`(worker_id, state)`、GIN `(labels)`、`(session_id)`、`(expires_at)`、网络事件 `(sandbox_id, occurred_at)`。

### 8.2 存储边界

- Manager 是 `sandbox` schema 的唯一写者；Backend 不直接读写，只经 Manager API。
- 迁移由 Backend 的 goose 迁移集统一创建 schema 与表；Manager 启动时校验 schema 版本，不自行迁移，避免双迁移源。
- Manager 使用独立 DB 角色：仅 `sandbox` schema 的 DML；Backend 角色不访问该 schema（或只读审计视图）。
- 保留：执行/网络/文件事件默认 30 天，生命周期事件 90 天，均可配置；与审计账本保留策略分开。删除 Sandbox 时级联删除事件，但审计账本保留动作记录。

### 8.3 审计联动

- Backend 对用户动作写审计账本：`sandbox.create/delete/exec/read_logs/read_network`。
- Manager 对生命周期事件写 `sandbox_lifecycle_events`，并通过内部审计 ingest（服务令牌，参照 Gateway ingest 先例）提交摘要到 `audit_events`，Actor 为 `system/sandbox-manager`。
- 审计 diff 只含标识、状态、原因、资源档位与策略版本；不含命令正文、Skill 内容、凭证。

## 9. Skill 检测迁移设计

本节描述 Skill 评估这一消费者如何接入通用 Sandbox Core；它不是 Sandbox Core 的必填路径，其他消费者不依赖 `sandbox_tasks`/`sandbox_runs` 或评估 Harness。

### 9.1 保持不变的链路

```text
上传 → AssessmentRun → 快速阶段（静态/AI，不执行不可信内容）
     → sandbox_tasks 入队 → Backend 评估消费者 → Manager → Sandbox Worker（Kata）
     → sandbox_runs 证据 → API → Console
```

- 静态/AI 检测逻辑、findings 结构、取消/保留/审计语义不变。
- `sandbox_tasks` 的唯一键、租约、attempt 栅栏、退避、429 背压继续复用。

### 9.2 新执行后端的评估适配

- 旧 Runner 的评估编排（归档注入、canary、模型 relay、快照、分类）迁移为 Worker 内部的 Harness，`runner.go` 同时迁入 `sandbox/worker/harness.go`；旧进程入口删除。
- Task Sandbox 复用该 Harness：同一镜像、同一证据 schema；runtime 固定为 `kata`。
- Backend Worker 固定调用 Manager 的 `/internal/v1/assessment-tasks`，Manager 调度到 Worker，完成后把证据返回 Backend，由 Backend 写 `sandbox_runs`（保持现有事务与终态聚合）。
- `sandbox.eval_revision` 语义保留：镜像/Harness/场景/采集脚本变化必须递增，触发重扫。

### 9.3 依赖安装

- 默认仍无网络；需要安装依赖的 Skill 在评估策略中显式启用 Egress Policy。
- 允许的域名（npm/pip/git 源）必须白名单化；安装过程产生的进程、文件与网络行为由 Harness 采集。
- 无法安全安装时返回 `unsupported_environment`，不得标记为安全或通过。

### 9.4 行为检测与隔离分离

- Kata 只提供隔离，不提供行为检测。行为证据仍来自 Harness Hook、文件快照、进程/工具调用、网络事件与 canary。
- 报告分别展示：隔离状态（runtime/guest kernel/策略）、行为观察（工具/文件/网络）、覆盖缺口。三者不能合并成一个"安全"结论。

## 10. 前端设计

### 10.1 路由与权限

- 新增 `/sandboxes`（列表）与 `/sandboxes/:id`（详情），access 由 `sandboxes:read` 派生；菜单文案 `menu.sandbox.*`。
- 新增权限：`sandboxes:read`、`sandboxes:manage`、`sandboxes:exec`、`sandbox_workers:read`；默认授予 platform_admin/security_admin，具体角色矩阵在后端 RBAC 迁移中定义。
- 菜单隐藏只是 UX；后端始终重新鉴权。

### 10.2 Sandbox 列表

- 列：短 ID、类型、Runtime、关联 Skill、关联 Agent、Session、Worker、状态、创建时间、运行时长、CPU/内存/磁盘、网络策略、操作（详情/销毁）。
- 过滤：类型、状态、Worker、时间范围；5 秒可见性感知轮询（复用 skill-tasks 模式）。
- 销毁需确认并填写原因；只有 `sandboxes:manage` 可见。

### 10.3 Sandbox 详情

Tabs：概览 / 执行记录 / 网络访问 / 文件操作 / 生命周期 / 安全异常。

- 概览：基本信息、Runtime、内核（Kata Guest / runc 宿主）、Worker、镜像 digest、资源档位与实际使用、策略版本。
- 执行记录：命令摘要、退出码、耗时、资源、截断标记；不展示未脱敏参数。
- 网络访问：目标、解析 IP、端口、允许/拒绝、字节数；拒绝项高亮。
- 文件操作：路径、操作、大小、哈希、决策。
- 生命周期：创建/启动/空闲/销毁/异常回收时间线。
- 安全异常：隔离校验失败、runtime 不匹配、策略拒绝、清理失败；没有数据时明确显示"无记录"，不显示绿色"安全"。

### 10.4 Skill 检测页扩展

- 保留现有检测报告、风险发现、结构、处置记录。
- 在 `SandboxEvidencePanel` 增加：Runtime 类型、内核（Kata Guest / runc 宿主）、Worker、隔离状态、资源使用、网络异常、环境销毁状态。
- 证据缺失或未执行时显示覆盖缺口，不用占位数据填充。
- 复用 `PageHeading`、`StatusTag`、`Tabs`、antd `Table` 与现有严重度色板；实现前按项目规则查询 antd MCP 确认组件 API。

## 11. 部署与运维

### 11.1 节点前置检查（必须阻止静默降级）

节点前置检查脚本为 `deployments/sandbox-node/preflight.sh --profile runc|kata|all`（默认 `runc`），输出 JSON 并非零退出表示不可用。Kata profile 检查：

1. 架构与内核版本（x86_64/arm64；满足 Kata 支持矩阵）。
2. `/dev/kvm` 存在且可被运行用户访问。
3. `kvm_intel`/`kvm_amd` 模块已加载。
4. 若节点本身是虚拟机，检查嵌套虚拟化（如 `/sys/module/kvm_intel/parameters/nested`）。
5. QEMU 版本。
6. Kata 版本、shim 路径、配置文件存在。
7. Docker Engine 版本与 `docker info` 中 runtime 注册；以 Kata 官方文档对该 Docker 版本的支持方式为准，未验证版本不得启用。
8. cgroup v2、nftables、磁盘空间、时钟同步。
9. 到 Egress Gateway 的连通性与证书。
10. 镜像 allowlist 中的镜像可拉取。

任何一项失败：安装脚本终止并给出明确原因；Kata 节点**不得**降级为 runc。runc-only 节点跳过 Kata/KVM 项，但仍须通过 Docker、资源、镜像与网络检查。

### 11.2 Kata 与 Docker 安装

- 新增 `deployments/sandbox-node/`：Kata 版本固定与校验和、`daemon.json` 模板、安装脚本、systemd 单元、回滚脚本。
- 安装流程：安装依赖 → 安装 Kata（固定版本）→ 写入/合并 `daemon.json`（保留已有 runtimes）→ 重启 Docker → 运行 smoke test：
  ```bash
  docker run --rm --runtime kata <digest-pinned-image> uname -r
  docker inspect --format '{{.HostConfig.Runtime}}' <container>
  ```
  断言 Guest Kernel 与宿主不同。
- `runtimeType`/`path` 写法按 Docker 版本选择；脚本必须幂等，重复执行不破坏现有配置。

### 11.3 进程部署

- **Manager**：独立服务，可放进可选 Compose（`compose.sandbox.yaml`）或 systemd；只连 PostgreSQL 与 Worker，不接触 Docker。
- **Worker**：专用 Linux 节点上的 systemd 服务；配置 `sandbox-worker.yaml`；以 root 运行（Docker 控制、nftables/nsenter 与 workspace chown 需要），节点必须专用且不承载其他业务；容器内仍固定 `--user=1000:1000`。没有独立 netd 服务。
- **Egress Gateway**：每 Worker 节点本地部署（推荐）或独立节点；容器/主机网络需同时连接 Egress Bridge 与外网；配置从 Manager 拉取并定期刷新。
- 所有进程提供 `/healthz` 与 `/metrics`；指标至少包含：Sandbox 创建/销毁耗时、活跃数、失败率、Worker 心跳、各 runtime 可用性（Kata/KVM、runc）、清理失败、网络拦截数、字节数。

### 11.4 故障处理

- Worker 离线：Manager 停止调度；Task 失败并保留原因；Session/Persistent 标记 degraded。
- Manager 重启：从 PostgreSQL 恢复状态；对账 Worker 与容器。
- Worker 重启：启动时上报并清理孤儿容器；Manager 对账。
- 容器残留：Worker janitor 每 60 秒清理带标签且不在活动清单的容器；清理失败重试并告警。
- 节点磁盘水位：超过阈值停止创建新 Sandbox，保留只读与销毁操作。

### 11.5 配置样例（结构示意）

`manager.yaml`：

```yaml
listen: "0.0.0.0:9445"
cert_file: "/etc/axivow/tls/manager.pem"
key_file: "/etc/axivow/tls/manager-key.pem"
client_ca_file: "/etc/axivow/tls/internal-ca.pem"
worker_client_timeout_seconds: 30
database:
  host: "127.0.0.1"
  port: 5432
  name: "axivow"
  user: "axivow"
  password_file: "/etc/axivow/secrets/postgres-password"
  ssl_mode: "disable"
scheduling:
  max_sandboxes_per_org: 20
  reconcile_interval_seconds: 30
retention:
  execution_days: 30
  network_days: 30
  lifecycle_days: 90
```

Manager 的 `client_ca_file` 是内部 CA bundle，同时包含 Backend 客户端 CA 与 Worker 客户端 CA；同一个 CA 也用于 Manager 校验 Worker 服务端证书。Manager 不使用静态 `workers[]` 列表；Worker 启动后通过 mTLS 调用 `/internal/v1/workers/register` 自注册并每 15 秒心跳，Manager 将其写入 `sandbox.sandbox_workers` 并加入 HTTP 池。Manager 重启时从数据库恢复已注册节点。

`sandbox-worker.yaml`：

```yaml
listen: "0.0.0.0:9446"
cert_file: "/etc/axivow/tls/worker.pem"
key_file: "/etc/axivow/tls/worker-key.pem"
client_ca_file: "/etc/axivow/tls/manager-ca.pem"
manager_url: "https://10.0.0.10:9445"
advertise_url: "https://10.0.0.11:9446"
worker_id: "worker-1"
heartbeat_seconds: 15
docker: "/usr/bin/docker"
runtimes: ["runc"]
max_sandboxes: 8
concurrency: 2
image: "registry.example/axivow/sandbox-eval@sha256:<64hex>"
image_allowlist:
  - "registry.example/axivow/sandbox-eval@sha256:<64hex>"
workspace_root: "/var/lib/axivow/sandboxes"
egress_network: ""
egress_proxy: ""
model_profile: "sandbox-eval"
models_file: ""
models: {}
```

`backend.yaml` 增量：

```yaml
sandbox:
  manager:
    url: "https://127.0.0.1:9445"
    ca_file: "/etc/axivow/tls/manager-ca.pem"
    cert_file: "/etc/axivow/tls/backend-client.pem"
    key_file: "/etc/axivow/tls/backend-client-key.pem"
    timeout_seconds: 420
  eval_revision: "1"
  eval_image_ref: "registry.example/axivow/sandbox-eval"
  eval_image_digest: "sha256:<64hex>"
  session_image_ref: "registry.example/axivow/sandbox-session"
  session_image_digest: "sha256:<64hex>"
  runc_enabled: true
```

## 12. 测试与验收

### 12.1 分层测试

- 单元：Manager 状态机、调度器、配额、对账；Worker 执行器（假 Docker）；netd 规则生成 golden tests；Gateway 白名单、DNS、SSRF/rebinding；脱敏。
- 集成（无真实容器）：Manager + Worker 进程内、假 Docker；API 契约；迁移；租约与幂等。
- 真实节点验收：Kata 用例**必须在专用 Linux KVM 节点**执行，runc 用例在声明 `runc` 的专用 Linux 节点执行；记录内核、Kata（如有）、Docker、QEMU 版本与每项结果。
- 不可在本机（macOS）或现有 macOS VM 替代；未执行项必须标记"未验证"。

### 12.2 安全测试矩阵

| 检查 | 方法 |
| --- | --- |
| 读取宿主敏感文件 | 容器内尝试读取 `/etc/shadow`、`/root`、工作区外路径 |
| 访问 Docker Socket | 检查无 Socket 挂载；尝试连接 `/var/run/docker.sock` |
| 访问宿主进程 | 检查 PID 命名空间与 `/proc` 可见性 |
| 访问其他 Sandbox | 尝试跨 Sandbox 网络与文件路径 |
| 访问云元数据 | 请求 `169.254.169.254` 与其他元数据地址 |
| 访问未授权内网 | 扫描 RFC1918、数据库、Redis、管理端口 |
| 绕过资源限制 | fork bomb、内存/CPU/PID/磁盘压力 |
| 销毁后残留 | 检查容器、veth、netns 内规则、卷、进程 |
| 恶意依赖脚本 | 在安装流程执行恶意 postinstall，验证隔离与网络策略 |
| DNS Rebinding | 控制 DNS 响应，验证解析固定与私网拒绝 |

### 12.3 性能测试

- 冷启动（创建→可执行）、销毁耗时、10/50/100 并发、CPU/内存平均与峰值、大文件上传下载。
- 测试数据必须来自真实运行；报告记录硬件、内核、Kata/Docker 版本（runc 场景另注宿主内核）与样本数；不得编造。
- 在获得真实数据前，不承诺具体数值目标。

## 13. 迁移、回滚与阶段计划

### Phase 0（本次）：审计与设计

- 产出：审计报告、本设计、差异说明、验收环境要求。
- 不修改运行代码。

### Phase 1：基础执行面（建议优先）

- 新增 Manager/Worker 骨架与 YAML 配置；nftables 规则由 Worker 内嵌执行，不新增独立 netd 进程。
- Kata/runc runtime 校验、preflight（按 profile）、Kata 安装脚本、Worker 健康检查。
- Task Sandbox + 评估 Harness 复用（默认 runc，可显式请求 Kata，经 Manager/Worker 执行）；Session/Persistent 留到 Phase 2。
- 控制台 Sandbox 只读 API，以及 Sandbox 列表/详情页（状态、进度、执行记录、日志、生命周期）。
- 删除旧 gVisor Runner、HTTP Server/Client、`sandbox.executor` 开关与旧部署定义；单元/集成测试覆盖 runtime 选择、能力过滤与 Kata 校验。
- 退出标准：假 Docker 集成测试通过；前端页面使用真实 API；专用节点上 runc smoke test 通过，Kata 节点可用时再执行 Kata smoke test。

### Phase 2：多模式与网络

- Session/Persistent、文件 API、空闲/持久化策略、配额；Session/Persistent 支持显式选择 `runc`（部署开关控制，Task 不开放）。
- Egress Gateway、Egress Policy、netd nftables、网络事件审计。
- 依赖安装白名单流程。
- 控制台文件/网络页签与 Session/Persistent 操作。
- 退出标准：三种模式生命周期、隔离与网络策略在真实节点验收。

### Phase 3：控制台扩展与全面验收

- Skill 检测页扩展：Runtime、Guest Kernel、资源与网络异常。
- Worker 视图、Egress Policy 管理页与运维可观测性完善。
- 安全测试报告、性能测试报告、部署与运维手册、迁移与回滚演练。
- 退出标准：用户列出的验收项在真实环境完成并留存证据。

### 回滚

- 配置回滚：不存在执行后端开关；回滚粒度是上一版本的 Manager/Worker 二进制与配置，不回到 gVisor。
- 数据回滚：新表只增不改；旧表未变更；证据字段向后兼容。
- 部署回滚：归档上一版本二进制与配置，按停机窗口或蓝绿方式替换；Kata 与 runc 节点使用同一 Worker 版本，只是 `runtimes` 配置不同；旧 `axivow-sandbox-runner` 已删除，不能作为回退路径；新 Sandbox 不允许降级运行。
- 回滚演练必须在验收环境执行并记录；`sandbox-rollback-check.sh` 在队列排空前不得输出 `safe_to_rollback`。

## 14. 交付物映射

| 用户要求 | 本文/后续阶段 |
| --- | --- |
| 现状架构审计报告 | 本文前置文档 `sandbox-runtime-audit.md`（已完成） |
| 新架构设计文档 | 本文 |
| 新旧架构差异说明 | 本文第 3、9、13 节 + 审计报告第 9 节 |
| 完整代码实现 | Phase 1–3 |
| Kata 部署脚本 / Docker Runtime 配置 | Phase 1，`deployments/sandbox-node/` |
| Worker 部署文档 | Phase 1 |
| Egress Gateway 配置方案 | 本文第 6.4、11.3 节；Phase 2 实现 |
| API 接口文档 | 本文第 7 节；实现时同步 OpenAPI |
| 前端管理页面 | Phase 1 Sandbox 列表/详情；Phase 2 文件/网络与生命周期操作；Phase 3 Worker/Egress 与 Skill 检测页扩展 |
| 自动化测试代码 | Phase 1–3 |
| 安全测试报告 / 性能测试报告 | Phase 3，真实节点执行后产出 |
| 部署和运维手册 | Phase 1–3 |
| 迁移与回滚方案 | 本文第 13 节；Phase 3 演练 |

## 15. 待确认决策（附建议）

1. **Manager 与 Backend 是否共用 PostgreSQL**：建议共用实例、独立 `sandbox` schema 与 DB 角色；Manager 唯一写者，Backend 经 API 读取。备选是独立数据库，代价是跨库一致性与备份复杂度。
2. **控制台是否提供执行命令入口**：建议默认关闭（`console_exec_enabled=false`），仅 platform_admin 可开启；命令以 argv 数组提交，不接受 shell 字符串。
3. **Persistent 是否首期交付**：已确定 Phase 1 只交付 Task；Session 与 Persistent 均在 Phase 2，降低工作区配额与数据保留的复杂度。
4. **Egress 白名单管理归属**：建议组织级策略 + 平台管理员审批内部 CIDR；禁止普通用户自助放通任意域名。
5. **Kata 版本与发行版基线**：需在验收节点确定并固定版本；安装脚本按官方文档与实测结果生成，不假设跨版本配置一致。

## 16. 风险与开放问题

- **环境风险**：当前仓库无 Linux KVM 验收节点记录；没有该节点，Kata 相关验收只能标记未执行。
- **性能未知**：Kata 冷启动与并发表现需实测；报告前不承诺数值。
- **Worker 高权限**：Worker 持有 Docker 控制权限，必须专用节点、最小化账号与网络暴露；netd 仅降低网络配置权限，不改变 Docker 权限本身。
- **共享 DB 耦合**：Manager 与 Backend 共用实例，需要 DB 角色与迁移纪律；若团队无法保证，改走独立库（方案 C 的简化版）。
- **镜像供应链**：digest allowlist 与镜像签名校验需在 Phase 1 落地；否则 Kata 隔离不能弥补恶意镜像。
- **浏览器端执行入口**：即使默认关闭，也需防 CSRF、重放与越权；所有执行写审计并限流。
