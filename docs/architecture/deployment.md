# 自托管容器部署架构

- 状态：已确认的部署基线
- 日期：2026-10-31
- 适用范围：Axivow Control Plane、Console、Gateway、数据库及隔离评测执行器

本文是完整产品部署拓扑的规范来源。产品路线图、模块 README 和各 `CLAUDE.md` 引用本设计，不另行定义通用容器清单或运行拓扑。表中的 Gateway 是后续阶段可选能力；首阶段明确不构建、不部署 Gateway，其实际发布清单以[首阶段功能实现细节](phase-1-implementation-details.md)为准。以下描述是目标部署设计；在 `deployments/docker/compose.yaml`、镜像 Dockerfile 和迁移器真实落地前，不得称其为可直接部署的发行包。

Axivow 自有 Go 服务配置统一使用严格校验的 YAML。NGINX/PostgreSQL 等第三方组件的固定运行配置可按其原生格式只读维护；这不构成 Axivow 服务配置来源。数据库凭据只从 secret 文件读取，不使用官方 PostgreSQL entrypoint 的 `POSTGRES_*` 环境变量路径。

## 部署选择

- **容器运行时：**Docker Engine，使用 Docker Compose v2 / Compose Specification 编排单机或小规模自托管部署。不以 Swarm 或 Kubernetes 作为首发安装前置条件；高可用与多节点后续另行设计。
- **制品格式：**发布 OCI 镜像。Axivow 自有镜像在发布清单中锁定版本和 digest，禁止生产部署使用 `latest` 或其他可漂移标签。每次发布生成镜像 SBOM、签名和兼容的数据库迁移版本。
- **应用配置：**Axivow 自有服务只读取挂载到容器内的 YAML 文件，命令只指定 `--config /etc/axivow/<service>.yaml`。Compose 不用 `environment:`、`.env`、`${VAR}` 或 `env_file` 配置 Axivow 服务。
- **秘密：**Compose 用文件源 `secrets` 按服务授权并只读挂载到 `/run/secrets/`；YAML 仅填写秘密文件引用。单机 Compose 的文件型 secret 本质是宿主机文件挂载，不等于加密的远程 Secret Store；宿主机需限制文件权限，规模化环境接入企业凭证存储。
- **第三方基础服务：**Nginx、PostgreSQL 等使用其原生配置格式或固定的只读默认配置；这些内容不替代 Axivow 应用 YAML，也不得通过环境变量覆盖 Axivow 的应用配置。第三方镜像需要环境变量才能初始化时，Axivow 维护的封装入口必须直接读取 secret 文件，不把变量写入 Compose 或交给 Axivow Go 进程。

## 容器与进程

| Compose 服务/执行边界 | 镜像与职责 | 网络和数据边界 |
| --- | --- | --- |
| `web` | Vite 构建静态产物，复制到 NGINX Unprivileged 镜像；单一 Web 入口，提供 Console，并将 `/api/v1/` 转发给 API | 运行非 root；只发布 HTTPS Web 端口；不接数据库 |
| `api` | `axivow/backend` 镜像中的 Go API Server；提供管理 REST 和 Agent gRPC | REST 只允许 `web` 内网访问；Agent gRPC 独立监听并发布，每个 RPC 以每 Agent Bearer 令牌认证；不挂 Docker Socket |
| `worker` | 与 API 共用同一 `axivow/backend` OCI 镜像，但以独立命令和容器启动 Go Worker | 无公开入站端口；连接 PostgreSQL 和受控评测服务；绝不直接执行不可信 Skill/Agent 内容 |
| `gateway`（可选 Compose profile） | 同一 Backend 源码和发布版本中的独立 Gateway 进程/容器；仅企业选择 Gateway 接入时启动 | 独立模型流量入口和受控上游出口；凭证按 secret 单独授权；不与管理 REST 共用外部路由 |
| `migrator`（一次性任务） | 使用 Backend 镜像中的迁移命令按版本执行 SQL migrations | 只在发布/升级时运行；连接 PostgreSQL；完成后退出，不作为常驻服务 |
| `postgres` | Axivow 维护的 PostgreSQL 18.6 镜像，基于 Docker Official `postgres:18.6-bookworm`；数据库文件放在 PostgreSQL 18 的 `/var/lib/postgresql` 数据卷 | 仅后端私有网络；不发布宿主机端口；持久卷、备份和恢复由运维管理 |
| `sandbox-runner`（独立隔离主机） | 专用 Linux runner 使用 Docker Engine + gVisor `runsc` 创建每次评测的短生命周期容器 | 不属于 Control Plane 默认 Compose 主机；API/Worker 不挂载 Docker Socket；runner 只经认证的任务协议连接平台 |

API、Worker、Gateway、Migrator 来自同一 Backend 源码和 OCI 镜像，但使用不同入口命令和独立容器。这保持模块化单体及统一发布版本，同时隔离进程生命周期、公开端口和资源限制。Gateway 是可选部署能力；Agent 接入不依赖 Gateway。

## 镜像基线

- **Backend、Worker、Gateway、Migrator：**多阶段 Docker build。Builder 使用与仓库一致的 Go 1.26.10；设置 `CGO_ENABLED=0` 构建 Linux 静态二进制。运行镜像选 Google Distroless `static-debian13:nonroot`，采用 exec-form `ENTRYPOINT`，不包含 shell、包管理器或编译工具。自定义根 CA/企业证书通过只读证书文件挂载并由 YAML 显式引用。
- **Web：**多阶段构建，Node.js 26 LTS 只参与构建，不进入生产运行层；静态资源放入 NGINX Unprivileged 镜像，以非 root 用户监听容器 8080 端口。NGINX 配置作为受版本控制的静态配置文件构建入镜像，不做环境变量模板替换。
- **PostgreSQL：**锁定 PostgreSQL 18.6；基于官方 Bookworm 变体构建 Axivow 初始化入口。初始化入口从 `/run/secrets/` 文件获取数据库初始化凭据并直接调用 PostgreSQL 工具；Compose 不提供 `POSTGRES_*` 环境变量，也不把任何数据库凭据放入 YAML。PostgreSQL 原生参数使用受版本控制的只读 `postgresql.conf`，数据路径和版本升级须按 PostgreSQL 18 官方镜像布局处理。
- **评测工作负载：**基于受控的 Agent Harness/测试工具镜像，每个任务新建、结束即销毁，禁止复用带前一租户状态的容器。工作负载必须以 `runsc` 运行，非 root、只读根文件系统、丢弃所有 Linux capabilities、启用 `no-new-privileges`、限制 CPU/内存/PID/执行时长，默认禁网且不挂载宿主机数据、真实凭证、浏览器会话或 Docker Socket。

基础应用容器不使用 `privileged`、host PID/network、宿主机源码挂载或 Docker Socket。按容器设置只读文件系统、临时目录、资源配额、`no-new-privileges` 和最少 capabilities；PostgreSQL 数据卷是唯一必须持久化的 Compose 服务卷。Backend 日志写标准输出，由部署环境采集轮转。

## 网络与 TLS

1. Compose 划分 `edge`、`control`、`database` 内部网络；PostgreSQL 仅加入 `database` 私网，Worker/API 按需要连接，不为数据库映射宿主机端口。
2. Web 的 HTTPS 由 NGINX Unprivileged 挂载的证书 Secret 或企业已有反向代理终止；浏览器 REST 请求只经 Web 入口转发到 API，不向浏览器公开 Backend 内部监听地址。
3. Agent gRPC 是独立接入端口（默认部署端口 9443），每个 RPC 以每 Agent Bearer 令牌认证；不使用 CA 或客户端证书。如直接对端点暴露，须在部署边界终止 TLS，HTTP/2 和代理透传必须纳入部署验收。
4. Gateway 仅在启用时发布独立模型流量入口；上游访问按组织配置的模型端点 allowlist 出站。Gateway 不改变 Agent 本机 Hook 的可见范围定义。
5. Sandbox runner 默认无互联网出口。确需调用模型的评测任务通过平台控制的 broker 和低权限短期凭据访问允许的 Provider；不把生产凭证交给被测 Agent/Skill。
6. 端点 Agent 不在 Docker 中运行；按 macOS、Windows、Linux 原生安装包部署，连接企业发布的 gRPC 入口。

## Compose 发布与运维流程

目标目录 `deployments/docker/` 应维护以下发布资产：`compose.yaml`、`compose.production.yaml`、Backend/Web/PostgreSQL Dockerfile、只读 Web 配置、非秘密 YAML 样例、secret 文件样例（内容为空或假值）、镜像 digest 清单、初始化和升级脚本。Compose 配置始终是 YAML；禁止 `.env` 和环境插值。

发布安装顺序：

1. 准备支持 Docker Engine、Compose v2 和持久卷的 Linux 主机；为 YAML、证书与 secret 源文件设置最小文件权限。
2. 将非秘密服务配置放到 `/etc/axivow/`，将凭证和证书放入受控 secret 目录；挂载只读，不提交真实文件到仓库。
3. 获取并校验发布镜像的签名、SBOM 和 digest；离线部署通过企业镜像仓库导入相同 digest。
4. 运行 `docker compose -f compose.yaml -f compose.production.yaml config --quiet` 校验 Compose，执行一次性 migrator，再启动 `web`、`api`、`worker`；`gateway` 按需通过 Compose profile 启动。
5. 验证 Web/API 健康状态、Agent gRPC Bearer 认证与连接（若 9443 直接暴露，同时验证部署边界 TLS）、数据库持久化、策略和事件链路；首次配置阶段不得把健康探针成功误报为业务功能可用。

### 边缘负载均衡（CLB/ALB）

典型生产拓扑是域名 → CLB（HTTPS 监听）→ ECS 的 web 容器，CLB 终止浏览器侧 TLS；Agent gRPC 使用独立 TCP 监听透传到 api 的 9443，由后端 `grpc_tls` 终止 TLS。web 的 NGINX 必须把 `X-Forwarded-Proto` 透传给后端，安装脚本据此生成 `https://<域名>` 的一键安装命令；安装脚本的 gRPC 地址取自控制台 Host，因此 gRPC 证书 SAN 必须包含该域名。ECS 安全组只允许负载均衡访问 8081/9443，避免公网直连绕过协议校验。

### Agent 制品交付

控制面镜像不包含端点 Agent 制品；安装页依赖 `agent_releases.dir` 中的 `release-index.yaml` 与制品。发布部署必须同时交付制品，否则一键安装不可用：

- 随部署交付：发布流水线构建并签名全平台制品（`scripts/package-agent.sh`），用 `scripts/package-agent-bundle.sh` 打成发布包随发行物提供；`deploy-local.sh --with-agent` 构建全部目标平台，`--agent-bundle` 导入发布包并校验每个制品的 SHA-256。
- 控制台上传：`POST /api/v1/agent-releases`（`agent_releases:write`，仅 platform_admin）接收 tar.gz 发布包，校验包结构、每个制品的 SHA-256 及（配置公钥时的）签名，全部通过后才原子写入独立的可写卷（`agent_releases.uploads_dir`）；同一 version/os/arch 覆盖只读目录条目。制品下载仍是公开只读资源。
- 签名：生产制品必须携带 `file_signature`，部署配置 `agent_releases.public_key_file`；安装脚本与控制台上传都会拒绝缺失或不匹配的签名（支持 RSA/ECDSA 公钥）。

升级顺序：先备份 PostgreSQL（含完整 Skill 内容），验证镜像签名/digest，再运行该版本 migrator，最后更新相同版本的 API/Worker/Web/Gateway 容器并执行健康和兼容检查。Compose 单机升级可能有短暂维护窗口，不承诺零停机。数据库迁移不可逆时禁止只回退旧镜像；使用兼容迁移或恢复升级前备份。`docker compose down` 默认保留 named volume；删除数据库卷是破坏性操作，必须通过单独的人工数据清理流程。

该部署目标是单 Linux 主机的自托管基线，不包含高可用、自动水平扩缩、跨区域复制或备份目标系统；后续部署规模与 RPO/RTO 确认后再设计集群化方案。

## 沙箱信任边界

Skill、Agent 及其依赖都视为不可信。生产评测运行在专用 Linux runner 主机的 Docker Engine `runsc` runtime 中；每任务隔离、默认无网络、无宿主机敏感挂载、有限资源、任务后销毁。Runner 的 Docker Engine 控制权属于隔离节点的高权限边界，不得把 `/var/run/docker.sock` 暴露给 API、Worker、Gateway 或一般业务容器。普通 `runc` 容器不作为不可信代码沙箱。需在不同 Linux 内核/发行版上执行兼容性与逃逸测试后，才可对沙箱能力作生产承诺。

## Skill 沙箱 Runner 容量与升级

Runner 是独立入口 `backend/cmd/axivow-sandbox-runner`，只支持专用 Linux 节点。其 YAML 配置包含 `listen`、`cert_file`、`key_file`、`client_ca_file`、`docker`、`image`、`models_file`、`model_profile`、`concurrency`（1–8，默认 2）；`image` 必须是带 `@sha256` 的固定 digest，Runner 不接受可漂移标签，也不提供 runc 回退。Runner 以 mTLS（`client_ca_file` 校验 Backend 客户端证书）暴露 `GET /healthz` 与 `POST /evaluate`。`/healthz` 成功返回 `{status, runtime, image_digest, concurrency, model_profile, version}`；Docker 不可用、runtimes 无法解析或 `runsc` 未注册时返回 503 与 `reason`。该响应只覆盖 Runner/Docker/runsc 注册状态，不代表 Runner 可达性或任务成功。禁止把 Docker Socket 挂给 API/Worker。

容量公式：

```text
Runner 总槽位数 = Σ(每个 Runner 进程的 concurrency)
assessment_auto.sandbox.concurrency ≤ Runner 总槽位数
```

每个 Runner 进程的 `concurrency` 可配置 1–8（默认 2），启动时用 `docker info` 校验节点至少提供 `concurrency × 1 CPU` 与 `concurrency × 512 MiB`，不足或无法读取时启动失败。单容器限制为 `--cpus=1`、`--memory=512m`、`--pids-limit=128`、`--runtime=runsc`、`--network=none`、只读根文件系统、`--cap-drop=ALL`、`no-new-privileges`，容器执行窗口 5 分钟、Backend 客户端超时 7 分钟。槽位已满时 Runner 立即返回 429；Backend 视为 `busy`，5 秒后重试且不累计失败。把 `assessment_auto.sandbox.concurrency` 配置得高于总槽位不会提高吞吐，只会产生 429 重试。

容器内 `AXIVOW_CANARY` 是 Runner 每次 `docker exec` 注入的合成观测参数，由任务哈希派生，仅用于读取/写入/模型 sink 的 canary 证据；它不是 Axivow 服务配置，不从宿主机环境读取，也不允许运维通过 YAML 或环境变量设置。Harness/Relay 所需的其它运行时变量同样封装在 Runner 内部。

Runner 镜像在构建时把 `collect.py` 与 `model-relay.py` 复制进镜像，基础镜像 digest 与 `CLAUDE_CODE_VERSION` 必须显式固定。修改 `collect.py`、`model-relay.py`、场景或 Harness 后必须重建镜像、重新固定 digest，并在 Backend `sandbox.eval_revision` 显式递增；否则已完成快速阶段的 run 不会按新观测语义重扫。升级流程见 [`docs/operations/sandbox-runner.md`](../operations/sandbox-runner.md)。

沙箱持久化使用迁移 `00074_skill_sandbox_auto.sql` 中的表：

| 表 | 用途 |
| --- | --- |
| `skill_assessment_settings` | 组织级自动/沙箱开关、触发模式与最低严重度；无行时使用 YAML 默认值 |
| `sandbox_tasks` | 沙箱队列；`state` 为 `queued`/`retry_wait`/`running`/`completed`/`failed`/`cancelled`，唯一键 `(assessment_run_id, policy_revision)`，含 attempt、failures、available_at 与 15 分钟租约 |
| `sandbox_runs` | 每次执行尝试的证据摘要，唯一键 `(assessment_run_id, policy_revision, attempt)`；由 `/api/v1/skill-assessments/{id}/sandbox` 读取，随 `skill_contents.retention_until` 到期由 `RetentionWorker` 清理 |

`assessment_runs` 同时扩展 `origin`（manual/auto/backfill）与 `policy_revision`。启动配置校验只在 YAML 默认 `assessment_auto.sandbox.enabled=true` 时要求顶层 `sandbox.url` 非空；证书由 Worker 构造 `sandbox.NewClient` 时读取，读取失败会使 Worker 启动失败。组织保存的沙箱开关由 `PUT /skill-assessment-settings` 校验，并由 SandboxWorker 在领取任务时重新读取；`sandbox.configured` 只表示 `sandbox.url` 已配置，不代表 Runner 可达或证书有效。Runner 运行期不可达没有全局队列熔断，每个任务按 30 秒 / 2 分钟 / 10 分钟退避重试，达到 `max_attempts` 后任务失败并按已有阶段聚合终态，不阻止 Backend 启动。

## 决策依据

- Docker Compose v2 使用 Compose Specification 描述服务、网络、卷和秘密；其单机部署定位符合 Axivow 首个自托管拓扑：[Compose Specification](https://docs.docker.com/reference/compose-file/)、[生产使用 Compose](https://docs.docker.com/compose/how-tos/production/)。
- Docker Compose secret 以按服务授权的只读文件挂载提供凭据；本地 Compose 文件源 secret 的宿主机保护责任仍由部署方承担：[Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/)。
- Distroless 静态镜像为静态 Go 服务提供 CA 证书和 nonroot 变体，适合作为运行时镜像：[Distroless static images](https://github.com/GoogleContainerTools/distroless/blob/main/base/README.md)。
- NGINX 官方维护 unprivileged 镜像，默认非 root 并使用容器 8080 端口：[NGINX Unprivileged](https://github.com/nginx/docker-nginx-unprivileged)。
- PostgreSQL 18 官方镜像采用新数据卷目录 `/var/lib/postgresql`；官方入口初始化默认依赖环境变量，因此 Axivow 必须以读取 secret 文件的自定义初始化入口避免配置注入环境变量：[PostgreSQL Official Image](https://hub.docker.com/_/postgres)。
- gVisor 的 `runsc` 实现 OCI Runtime 并可集成 Docker；禁用网络可使用 `--network=none`：[gVisor overview](https://gvisor.dev/docs/)、[Docker quick start](https://gvisor.dev/docs/user_guide/quick_start/docker/)、[禁用 sandbox 外部网络](https://gvisor.dev/docs/user_guide/networking/)。
