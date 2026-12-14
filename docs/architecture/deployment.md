# 自托管容器部署架构

- 状态：本地 Compose 已可运行；生产发布前仍需锁定镜像版本/digest、启用 TLS 并完成端到端验收
- 日期：2026-12-05（更新；原始基线 2026-10-31）
- 适用范围：Axivow Control Plane、Console、Gateway、数据库及隔离评测执行器

本文记录 `deployments/docker/` 现有部署资产和运行拓扑。产品路线图、模块 README 和各 `CLAUDE.md` 引用本设计，不另行定义通用容器清单或运行拓扑。面向运维的逐步命令（首次部署、日常更新维护、探针签名场景与 macOS FDA 授权）见 [部署与维护手册](../operations/production-deployment.md)。AI Security Gateway 已实现 P0–P3，使用独立 `compose.gateway.yaml`（文件内服务声明 `profiles: ["gateway"]`，需显式 `-f` 引入并启用 profile），不再作为主 Compose 中的可选服务；其运行与排障见 [`docs/operations/gateway-runbook.md`](../operations/gateway-runbook.md)。`compose.production.yaml` 与备份/恢复/升级脚本已提供（见 [Docker 部署说明](../../deployments/docker/README.md)），其余发布前 TODO 为镜像 digest 锁定、生产 TLS 完整验收等。

Axivow 自有 Go 服务配置统一使用严格校验的 YAML。NGINX/PostgreSQL 等第三方组件的固定运行配置可按其原生格式只读维护；这不构成 Axivow 服务配置来源。Axivow 服务不读取环境变量；PostgreSQL 使用官方镜像原生的 `POSTGRES_*` 引导变量与 `POSTGRES_PASSWORD_FILE`，属于第三方组件配置路径。

## 部署选择

- **容器运行时：**Docker Engine，使用 Docker Compose v2 / Compose Specification 编排单机或小规模自托管部署。不以 Swarm 或 Kubernetes 作为首发安装前置条件；高可用与多节点后续另行设计。
- **制品格式：**发布 OCI 镜像。生产部署必须锁定版本和 digest，禁止使用 `latest` 或其他可漂移标签；当前 Compose 仍使用浮动 `postgres:18` 与未固定 digest 的本地构建镜像，发布前必须补齐。每次发布生成镜像 SBOM、签名和兼容的数据库迁移版本。
- **应用配置：**Axivow 自有服务只读取挂载到容器内的 YAML 文件，命令只指定 `--config /etc/axivow/<service>.yaml`。Compose 不用 `environment:`、`.env`、`${VAR}` 或 `env_file` 配置 Axivow 服务。
- **秘密：**Axivow 服务把宿主机 `deployments/docker/secrets/` 目录以只读 bind mount 挂到 `/etc/axivow/secrets`，YAML 只填写秘密文件引用；PostgreSQL 使用 Compose `secrets` 与 `POSTGRES_PASSWORD_FILE`。单机 Compose 的文件型 secret 本质是宿主机文件挂载，不等于加密的远程 Secret Store；宿主机需限制文件权限，规模化环境接入企业凭证存储。
- **第三方基础服务：**Nginx、PostgreSQL 等使用其原生配置格式或固定的只读默认配置；这些内容不替代 Axivow 应用 YAML，也不得通过环境变量覆盖 Axivow 的应用配置。

## 容器与进程

| Compose 服务/执行边界 | 镜像与职责 | 网络和数据边界 |
| --- | --- | --- |
| `web` | Umi Max 构建静态产物，复制到 NGINX Unprivileged 镜像；单一 Web 入口，提供 Console，并将 `/api/v1/` 转发给 API | 运行非 root；发布宿主机 80 映射容器 8080；不接数据库 |
| `api` | `axivow/backend` 镜像中的 Go API Server；提供管理 REST 和 Agent gRPC | REST 只允许 `web` 内网访问（容器 8080，不发布宿主机）；Agent gRPC 发布 9443，每个 RPC 以每 Agent Bearer 令牌认证；不挂 Docker Socket |
| `worker` | 与 API 共用同一 `axivow/backend` 镜像，以独立命令和容器启动 Go Worker；启动时同样执行 goose 迁移 | 无公开入站端口；连接 PostgreSQL 和受控评测服务；绝不直接执行不可信 Skill/Agent 内容 |
| `gateway`（独立 `compose.gateway.yaml`） | 同一 Backend 源码和发布版本中的独立 Gateway 进程/容器；仅企业选择 Gateway 接入时启动，暴露 8443 | 独立模型流量入口和受控上游出口；凭证按 secret 单独授权；不与管理 REST 共用外部路由 |
| `postgres` | 官方 `postgres:18` 镜像；使用 `POSTGRES_USER`、`POSTGRES_DB` 与 `POSTGRES_PASSWORD_FILE` 引导 | 仅后端私有网络；不发布宿主机端口；持久卷 `pgdata` 挂到 `/var/lib/postgresql` |
| `sandbox-manager` / `sandbox-worker`（独立隔离节点） | Manager 负责生命周期、调度与对账；Worker 在预装 Docker 的节点创建沙箱：默认 runc 节点（普通 Linux ECS）创建普通容器，Kata 节点（需 `/dev/kvm`）可创建微虚拟机 | Manager/Worker 不部署在 Control Plane Compose 主机；API 只经 mTLS 调用 Manager；Control Plane 默认服务与 Manager 均不挂载 Docker Socket。可选单机 Skill 沙箱 Runner（`compose.skill-sandbox.yaml`）为独立受控例外，独占宿主机 Docker Socket，见下文 |
| `axivow-egress-gateway`（沙箱内部网络） | 默认拒绝的出站 HTTP/CONNECT 代理；按沙箱策略放行并上报 allow/deny | 不部署在 Control Plane Compose 主机；Worker 的容器网络只能到达该代理 |

当前没有独立的一次性 `migrator` 服务：API 和 Worker 启动时都通过 goose 对 PostgreSQL 应用 `backend/migrations/` 中的迁移。API、Worker、Gateway 来自同一 Backend 源码和 OCI 镜像，但使用不同入口命令和独立容器；Compose 中三者声明同一 `axivow/backend:1.0.0` 镜像标签（发布前仍需按 digest 锁定）。Gateway 是可选部署能力；Agent 接入不依赖 Gateway。

Compose 持久卷：

| 卷 | 用途 |
| --- | --- |
| `pgdata` | PostgreSQL 数据目录 |
| `release_uploads` | 控制台上传的 Agent 发布包（`release-index.yaml` 与制品）；API 可写，Worker 只读 |
| `install_state` | 安装密钥封装密钥（首次启动自动生成 32 字节 0600 文件） |
| `models_config` | 控制台可编辑的全局模型配置 `models.yaml` 与 0600 凭据；镜像首次挂载预置合法空配置，API/Worker 共享并热加载 |

Gateway 另有 `gateway-state` 卷保存 Bundle 等运行状态。

## 镜像基线

- **Backend、Worker：**多阶段 Docker build，Builder 使用 `golang:1.26.11`；静态扫描的 AST 检测依赖 tree-sitter 的 CGO bindings，因此显式 `CGO_ENABLED=1` 并保留 gcc；运行镜像选 `gcr.io/distroless/base-debian12:nonroot`（含 glibc），采用 exec-form `ENTRYPOINT`，不包含 shell、包管理器或编译工具。迁移文件复制到镜像内 `/app/backend/migrations`。
- **Gateway：**同一 Dockerfile 中 `CGO_ENABLED=0` 构建纯 Go 静态二进制，与 Backend/Worker 共用发布镜像和版本。
- **Web：**多阶段构建，Node.js 26 LTS 只参与构建（`npm ci` + `npm run build`），不进入生产运行层；静态资源放入 `nginx/nginx-unprivileged:1.31-alpine`，以非 root 用户监听容器 8080 端口。NGINX 配置作为受版本控制的静态配置文件构建入镜像，不做环境变量模板替换。
- **PostgreSQL：**当前直接使用官方 `postgres:18` 镜像；版本与 digest 锁定、自定义初始化入口仍是发布前 TODO。数据路径和版本升级须按 PostgreSQL 18 官方镜像布局处理。
- **评测工作负载：**基于受控的 Agent Harness/测试工具镜像，每个任务新建、结束即销毁，禁止复用带前一租户状态的容器。默认以 `runc` 运行（普通 Docker 容器），可通过请求显式使用 `kata`（Docker + Kata Containers / QEMU-KVM）；两者都必须非 root、只读根文件系统、丢弃所有 Linux capabilities、启用 `no-new-privileges`、限制 CPU/内存/PID/执行时长，默认禁网且不挂载宿主机数据、真实凭证、浏览器会话或 Docker Socket。runc 共享宿主内核，界面与证据必须如实标注。

基础应用容器不使用 `privileged`、host PID/network、宿主机源码挂载或 Docker Socket。Gateway 容器额外启用 `read_only`、`no-new-privileges` 与 `cap_drop: ALL`。可选单机 Skill 沙箱 Runner（`compose.skill-sandbox.yaml`）是唯一挂载 `/var/run/docker.sock` 的 Compose 服务，用于执行单机 Skill 评估容器，属于受控例外，不应与一般业务容器边界混同。Backend 日志写标准输出，由部署环境采集轮转。

## 网络与 TLS

1. 当前 `compose.yaml` 使用 Docker Compose 默认网络，未显式划分 `edge`/`control`/`database`；PostgreSQL 不映射宿主机端口。生产设计需要按前述网络分段落地，属于发布前 TODO。
2. 生产 Web 的 HTTPS 应由 NGINX Unprivileged 挂载证书 Secret 或企业已有反向代理终止；浏览器 REST 请求只经 Web 入口转发到 API，不向浏览器公开 Backend 内部监听地址。当前本地 `nginx.conf` 只做 HTTP 反代，TLS 属发布前 TODO。
3. Agent gRPC 是独立接入端口（Compose 发布 9443），每个 RPC 以每 Agent Bearer 令牌认证；不使用 CA 或客户端证书。推荐由部署边界（CLB/前置代理）终止 TLS 后明文回源，并设置 `installer.external_grpc_tls: true`（`deploy-local.sh --grpc-tls` 会写入运行时配置）：后端 gRPC 监听保持明文，安装脚本为 Agent 生成 `grpc_tls.enabled: true`，该模式下证书/私钥不进入 Axivow 配置或卷。若代理只做 TCP 透传，则需在 `backend.yaml` 手工启用后端 `grpc_tls`（`cert_file`/`key_file`）并把证书放入 `deployments/docker/secrets/`；部署脚本不自动生成该证书配置。
4. Gateway 启用时发布独立模型流量入口（示例端口 8443）；上游访问按组织配置的模型端点 allowlist 出站。本地 `compose.gateway.yaml` 使用 `deployments/docker/gateway.yaml`（明文 8443，仅本机/受控内网联调）；生产必须由外部 TLS 终止，或在 `gateway.yaml` 启用 `listen.tls` 并只读挂载证书。Gateway 不改变 Agent 本机 Hook 的可见范围定义。
5. Sandbox 默认无互联网出口。确需访问模型或依赖源的 Sandbox 必须经 Worker nftables 与 Egress Gateway 的白名单代理；不把生产凭证交给被测 Agent/Skill。
6. 端点 Agent 不在 Docker 中运行；按 macOS、Windows、Linux 原生安装包部署，连接企业发布的 gRPC 入口。

本地端口约定：直接运行进程时 Backend HTTP 8080、Agent gRPC 9444、控制台 8000；Docker Compose 中 web 发布 80（映射容器 8080）、api 仅发布 gRPC 9443（REST 8080 只在 Compose 内网由 `web` 反代）。

本地 Compose 默认是 HTTP，`deployments/docker/backend.yaml` 当前设置 `session.cookies_secure: false`，否则浏览器不会回传 Secure Cookie。生产必须启用 TLS（CLB、NGINX 或前置负载均衡终止），并用 `deploy-local.sh --secure-cookies`（或直接把 `cookies_secure` 改为 `true`）启用安全 Cookie；Agent gRPC 的对外 TLS 由 `--grpc-tls` 声明，证书仍由部署边界管理。

## Compose 发布与运维流程

`deployments/docker/` 当前维护：`compose.yaml`、`compose.gateway.yaml`、`compose.production.yaml`、`compose.skill-sandbox.yaml`、`Dockerfile.backend`、`Dockerfile.frontend`、`backend.yaml`、`gateway.yaml`、`nginx.conf`、`secrets/` 样例与 `agent-releases/`；仓库还提供 `scripts/deploy-local.sh`、`backup-control-plane.sh`、`restore-control-plane.sh`、`upgrade-control-plane.sh`。镜像 digest 清单仍属发布前 TODO。Compose 配置始终是 YAML；禁止 `.env` 和环境插值。

发布安装顺序：

1. 准备支持 Docker Engine、Compose v2 和持久卷的 Linux 主机；为 YAML、证书与 secret 源文件设置最小文件权限。
2. 将非秘密服务配置放到 `/etc/axivow/`（Compose 从 `deployments/docker/backend.yaml` 只读挂载），将凭证和证书放入受控 secret 目录（Compose 挂载 `deployments/docker/secrets/` 到 `/etc/axivow/secrets`）；不提交真实文件到仓库。全局模型配置是控制台管理的运行期状态，保存在 `models_config` 卷（`/var/lib/axivow/models/`），不写入只读配置目录。
3. 获取并校验发布镜像的签名、SBOM 和 digest；离线部署通过企业镜像仓库导入相同 digest。
4. 运行 `docker compose -p axivow -f compose.yaml config --quiet` 校验 Compose，然后启动 `web`、`api`、`worker`（API/Worker 启动时自动迁移）；Gateway 按需执行 `docker compose -p axivow -f compose.yaml -f compose.gateway.yaml --profile gateway up -d gateway`。如需生产加固，再以 `-f compose.yaml -f compose.production.yaml` 叠加；注意部署与升级脚本不会自动加载该加固文件，需显式保留。
5. 验证 Web/API 健康状态、Agent gRPC Bearer 认证与连接（若 9443 直接暴露，同时验证部署边界 TLS）、数据库持久化、策略和事件链路；首次配置阶段不得把健康探针成功误报为业务功能可用。

### 边缘负载均衡（CLB/ALB）

典型生产拓扑是域名 → CLB（HTTPS 监听）→ ECS 的 web 容器，CLB 终止浏览器侧 TLS。Agent gRPC 推荐由 CLB/前置代理终止 TLS 后明文转发到 api 的 9443，并配合 `deploy-local.sh --grpc-tls`；若必须 TCP 透传到 9443 由后端终止 TLS，需手工在 `backend.yaml` 启用 `grpc_tls` 并放置证书，部署脚本不生成该配置。web 的 NGINX 必须把 `X-Forwarded-Proto` 透传给后端，安装脚本据此生成 `https://<域名>` 的一键安装命令；安装脚本的 gRPC 地址取自控制台 Host，因此 gRPC 证书 SAN 必须包含该域名。ECS 安全组只允许负载均衡访问 80/9443，避免公网直连绕过协议校验。

### Agent 制品交付

控制面镜像不包含端点 Agent 制品；安装页依赖 `agent_releases.dir` 中的 `release-index.yaml` 与制品。发布部署必须同时交付制品，否则一键安装不可用：

- 随部署交付：发布流水线构建并签名全平台制品（`scripts/package-agent.sh`），用 `scripts/package-agent-bundle.sh` 打成发布包随发行物提供；`deploy-local.sh` 默认自动同步仓库根目录 `agent-releases/` 的最新构建（没有制品且本机有 Go 工具链时自动构建），`--with-agent` 强制从源码构建全部目标平台，`--agent-bundle` 导入发布包并校验每个制品的 SHA-256。
- 控制台上传：`POST /api/v1/agent-releases`（`agent_releases:write`，仅 platform_admin）接收 tar.gz 发布包，校验包结构、每个制品的 SHA-256 及（配置公钥时的）签名，全部通过后才原子写入独立的可写卷（`agent_releases.uploads_dir`，即 `release_uploads`）；同一 version/os/arch 覆盖只读目录条目。制品下载仍是公开只读资源。
- 签名：生产部署建议生成 `file_signature` 并配置 `agent_releases.public_key_file`；配置后安装脚本与控制台上传都会拒绝缺失或不匹配的签名（支持 RSA/ECDSA 公钥）。未配置时只校验每个制品的 SHA-256。

升级顺序：先备份 PostgreSQL（含完整 Skill 内容），验证镜像签名/digest，再更新相同版本的 API/Worker/Web/Gateway 容器（API/Worker 启动时自动应用该版本迁移）并执行健康和兼容检查。Compose 单机升级可能有短暂维护窗口，不承诺零停机。数据库迁移不可逆时禁止只回退旧镜像；使用兼容迁移或恢复升级前备份。`docker compose down` 默认保留 named volume；删除数据库卷是破坏性操作，必须通过单独的人工数据清理流程。

该部署目标是单 Linux 主机的自托管基线，不包含高可用、自动水平扩缩、跨区域复制或备份目标系统；后续部署规模与 RPO/RTO 确认后再设计集群化方案。

## 沙箱信任边界

Skill、Agent 及其依赖都视为不可信。不可信工作负载默认运行在专用 Linux 节点的普通 Docker 容器（`runc`）中，共享宿主内核，隔离弱于微虚拟机；每个 Task 仍拥有独立命名空间、cgroup、只读根、非 root、默认无网络、无宿主机敏感挂载、有限资源，结束即销毁。需要更强隔离时，调用方显式请求 `kata`，由 Docker Engine + Kata Containers（QEMU/KVM）创建独立 Guest 内核的微虚拟机；Kata 节点必须提供 `/dev/kvm`。部署配置 `sandbox.runc_enabled=false` 时可强制只允许 Kata。控制台、证据与审计必须如实标注 runtime，不得把 runc 结果表述为微虚拟机隔离。节点 Docker Engine 控制权属于高权限边界，只由该节点的 `axivow-sandbox-worker` 持有；不得把 `/var/run/docker.sock` 暴露给 API、Backend Worker、Manager、Gateway 或一般业务容器。可选单机 Skill 沙箱 Runner（`compose.skill-sandbox.yaml`）是独立可选的受控例外：它只在显式 `--with-sandbox` 启用时运行，并独占宿主机 Docker Socket 执行评估容器；生产要求更强隔离时应改用专用沙箱节点。请求的 runtime 不可用时直接失败，不自动切换；Kata/KVM 校验失败只使该节点失去 `kata` 能力。需在不同 Linux 内核/发行版上执行兼容性与逃逸测试后，才可对沙箱能力作生产承诺。

## Sandbox Runtime 运行时与容量

- `axivow-sandbox-manager`：`sandbox` schema 唯一写者，负责生命周期状态机、调度、心跳与对账；不执行容器，不访问 Docker。
- `axivow-sandbox-worker`：部署在预装 Docker 的 Linux 节点。默认 `runtimes: ["runc"]`，普通 Linux ECS 即可；Kata 节点追加 `kata` 并需要 Kata + `/dev/kvm`。启动时按配置逐项校验：`runc` 校验 Docker 与 `runc` 注册；`kata` 校验 runtime 注册、自检容器 Guest Kernel 与 `/dev/kvm`。某项失败只禁用对应能力，不阻止其他能力；没有可用 runtime 时拒绝启动。Worker 只接受 Manager 的 mTLS 请求。
- Backend 固定通过 `sandbox.manager` 调用 Manager；不存在 `sandbox.executor`，也没有旧 Runner 回退路径。配置包含 `manager.url`、`ca_file`、`cert_file`、`key_file`、`timeout_seconds` 与 `eval_revision`。Manager/Worker 的内部 mTLS 证书由同一 CA 签发并同时包含 `serverAuth`、`clientAuth` EKU。
- 节点准备在交付时完成：`deployments/sandbox-node/` 提供 preflight、systemd 单元、验收脚本与运维说明；Kata 的安装与 `daemon.json` 按 Kata 官方文档在节点镜像中完成，不在首次任务时安装或切换 runtime。Kata 节点需 KVM/裸金属或支持嵌套虚拟化的实例；runc 节点可用普通 Linux ECS，但仍须专用、可重置。Worker 以 root 运行（Docker、nftables/nsenter 与 workspace chown 需要），节点必须专用；容器内仍固定 `--user=1000:1000`。Persistent 工作区的磁盘硬配额需部署侧用 XFS project quota 或其他存储策略保证。
- 横向扩容：按同一流程新增 Worker 节点；Worker 启动后向 Manager 自注册并心跳，Manager 自动纳入调度，不需要静态节点清单或修改 Backend 配置。容量为所有在线 Worker `max_sandboxes` 之和，Manager 按能力与剩余容量调度。
- 单沙箱限制由 Manager 下发、Worker 强制：CPU、内存、PID、执行时长与磁盘配额；Task 使用 tmpfs，Session/Persistent 使用 XFS project quota 工作区。
- 评估证据仍写 `sandbox_tasks` / `sandbox_runs`；Sandbox 生命周期、执行与网络事件写入 `sandbox` schema，由 Manager 管理。`sandbox_runs` 读取接口与保留策略不变。
- 镜像必须固定 `@sha256` digest；修改 Harness、场景或采集脚本后递增 `sandbox.eval_revision` 并重建镜像。
- 运维、故障处理、升级/回滚与横向扩容见 [`docs/operations/sandbox-runtime.md`](../operations/sandbox-runtime.md)、[`docs/operations/sandbox-migration-rollback.md`](../operations/sandbox-migration-rollback.md)；代码完成度与未验证项以代码和测试为准。

## 决策依据

- Docker Compose v2 使用 Compose Specification 描述服务、网络、卷和秘密；其单机部署定位符合 Axivow 首个自托管拓扑：[Compose Specification](https://docs.docker.com/reference/compose-file/)、[生产使用 Compose](https://docs.docker.com/compose/how-tos/production/)。
- Docker Compose secret 以按服务授权的只读文件挂载提供凭据；本地 Compose 文件源 secret 的宿主机保护责任仍由部署方承担：[Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/)。
- Distroless 镜像为 Go 服务提供 glibc 与 nonroot 变体；CGO 构建的 Backend/Worker 需要 `base-debian12` 而非 static 变体：[Distroless base images](https://github.com/GoogleContainerTools/distroless/blob/main/base/README.md)。
- NGINX 官方维护 unprivileged 镜像，默认非 root 并使用容器 8080 端口：[NGINX Unprivileged](https://github.com/nginx/docker-nginx-unprivileged)。
- PostgreSQL 18 官方镜像采用新数据卷目录 `/var/lib/postgresql`；官方入口支持 `POSTGRES_PASSWORD_FILE` 从文件读取初始化密码：[PostgreSQL Official Image](https://hub.docker.com/_/postgres)。
- Kata Containers 以 OCI Runtime 方式集成 Docker，使用 QEMU/KVM 提供独立 Guest 内核的微虚拟机隔离：[Kata Containers](https://katacontainers.io/)、[Kata Containers repository](https://github.com/kata-containers/kata-containers)。
