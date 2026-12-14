# Axivow 自托管部署

本目录提供 Control Plane 的本地 Compose 部署定义：`web`（静态控制台 + NGINX）、`api`（Backend API 与 Agent gRPC）、`worker`（异步评估/审计/保留期等任务，与 api 共用镜像、切换入口）、`postgres`（PostgreSQL 18）。AI Security Gateway 和单机 Skill 沙箱可按需叠加。通用 Sandbox Manager、Worker 与 Egress Gateway 的部署另见[沙箱节点手册](../sandbox-node/README.md)。

从零首次部署、日常更新维护、备份恢复，以及探针签名场景（含 `--secure-cookies`、macOS 本机自签名、未签名与 macOS 完全磁盘访问授权）见 [部署与维护手册](../../docs/operations/production-deployment.md)。

## 端口

| 服务 | 宿主机端口 | 说明 |
| --- | --- | --- |
| `web` | `80` → 容器 `8080` | 控制台入口（NGINX）；本地为明文 HTTP，生产由 CLB/NGINX 终止 TLS |
| `api` | `9443` | Agent gRPC（Bearer 令牌认证）；如直接对端点暴露，须在部署边界终止 TLS |
| `api` | 不发布 `8080` | 管理 API 与 Agent 注册/Skill 上传只经 `web` 的 NGINX 反代 |
| `postgres` | 不发布 | 仅 Compose 内部网络 `postgres:5432`，不映射宿主机端口（不存在 `5433` 映射）；本地排查用 `docker compose -p axivow exec postgres psql -U axivow` |
| `gateway`（可选） | `8443` | 仅启用 `compose.gateway.yaml` 时存在；本地为明文 HTTP，生产须在网关前终止 TLS |

## 启动

一键启动（自动生成缺失的 secret，然后构建并等待健康检查）：

```bash
bash scripts/deploy-local.sh
```

脚本使用 Compose 项目名 `axivow`（可用 `--project` 覆盖命名卷前缀），因此默认命名卷为 `axivow_pgdata`、`axivow_release_uploads` 等；手动执行 `docker compose` 时请显式加 `-p axivow`，否则项目名会取目录名 `docker`，卷名都会不同。容器名固定为 `axivow-frontend`、`axivow-backend`、`axivow-worker`、`axivow-postgres`（Gateway 为 `axivow-gateway`），便于在 Docker Desktop 中识别；固定名称意味着同一宿主机只能运行一个 Axivow Compose 项目，`--project` 只改变卷/网络前缀，不能用于并行部署第二套。

默认部署会自动同步仓库根目录 `agent-releases/`（`package-agent.sh` 的默认输出）
中的最新本地构建，并合并到部署制品目录；部署目录没有任何制品且本机具备 Go 工具链时，
会从当前源码自动构建全平台制品。因此首次部署后控制台的一键安装命令即可用，无需手动导入。

如需强制从当前源码重新构建全平台 Agent 制品：

```bash
bash scripts/deploy-local.sh --with-agent
```

`--with-agent` 会构建 darwin/amd64、darwin/arm64、linux/amd64、linux/arm64、
windows/amd64 并校验 `release-index.yaml` 中每个制品的 SHA-256。

如需同时启动可选 AI Security Gateway（自动生成 `gateway-control-token`、导出
`bundle.pub` 并启动 `gateway` 服务）：

```bash
bash scripts/deploy-local.sh --with-gateway
```

打包/导入 Agent 制品的前置依赖：

- `--with-agent`：Go 1.26.11 工具链、`python3` + PyYAML（读写 `release-index.yaml`）、`zip`（Windows 制品）、`shasum` 或 `sha256sum`（用于摘要校验；`package-agent.sh` 优先使用 `shasum`，缺失时回退 `sha256sum`）。
- `--agent-bundle`：`tar`、`shasum`/`sha256sum`（存在 `PATH.sha256` 时先校验发布包，再逐个校验制品）。
- 运行 `deploy-local.sh` 本身：Docker Engine、Compose v2、`openssl`、`curl`（健康检查）。

脚本启动时会按本次部署实际需要的依赖逐项检查；在 Debian/Ubuntu 上缺失项会直接用 `apt-get` 安装（Docker、Compose v2、`openssl`、`curl`、`zip`、`python3`/PyYAML，需要打包 Agent 时还包括 Go 1.26.11），安装后自动启动 Docker。使用 `--secure-cookies`、`--grpc-tls` 或 `--with-sandbox` 生成/更新运行时 YAML 也需要 `python3` + PyYAML。其他发行版只报告缺失清单，不修改系统。`--no-install-deps` 只检查不安装，`--check-deps` 检查后直接退出。

Go module 下载默认使用回退链 `goproxy.cn → mirrors.aliyun.com/goproxy → proxy.golang.org → direct`（`|` 分隔，任一源出错会尝试下一个）：`package-agent.sh` 仅在未显式配置 `GOPROXY` 时启用；后端镜像构建用同一链条作为 `GOPROXY_VALUE` 默认值，可用 `--build-arg GOPROXY_VALUE=...` 覆盖。

也可以导入发布流水线产物：

```bash
# 在发布环境构建发布包（含 release-index.yaml、全部制品与 .sha256）
bash scripts/package-agent-bundle.sh <version>
# 部署时导入并校验
bash scripts/deploy-local.sh --agent-bundle configs/agent-releases/axivow-agent-releases-<version>.tar.gz
```

### 单机 Skill 沙箱

在装有 Docker Engine 的 Linux ECS 上启动控制面和 Skill 沙箱：

```bash
bash scripts/deploy-local.sh --with-sandbox
```

脚本构建评估镜像并固定本次使用的镜像 ID，生成 Runner 配置，等待 Runner 与控制面健康检查通过。首次构建需要访问镜像、系统软件包、Go module 和 npm 源。已有部署重新执行同一命令会复用 PostgreSQL 和模型配置卷。

在控制台设置可用的 **Anthropic 协议默认模型**，然后在「检测 → Skill」创建任务时选择沙箱验证。在任务详情的「沙箱验证」查看检测结果和各次执行日志。需要让后续任务自动排队时，在 Skill 评估设置中启用自动沙箱检测。

当控制面默认使用其他模型协议时，可以在 `models_config` 卷中为 Runner 单独配置一个使用 Anthropic 协议的默认模型，并用 `--with-sandbox --sandbox-models-file /var/lib/axivow/models/skill-models.yaml` 部署。

Runner 通过 Compose 共享卷上的 Unix Socket 接收任务，并独占 Docker Socket。每次评估启动一个只读、断网的临时 `runc` 容器。评估容器与控制面共享宿主内核。生产环境需要宿主级隔离时，将执行面按[沙箱节点手册](../sandbox-node/README.md)部署到专用节点。

在「检测 → Sandbox Worker」可以查看本机 Runner 的心跳、Docker 运行时和并发槽位。控制台从独立的只读状态卷读取该信息。

使用 `bash scripts/deploy-local.sh --down` 停止服务并保留数据卷；已启用的 Gateway 与单机 Skill 沙箱容器也会一并停止。再次部署更新时，需保持与首次部署相同的 `--grpc-tls`、`--secure-cookies`、`--with-gateway`、`--with-sandbox` 等参数。

### 前置代理终止 TLS（CLB / NGINX）

证书由 CLB 或前置代理管理，Axivow 不保存证书或私钥。代理把 HTTPS 443 回源到
Compose 的 80，并把 gRPC 9443 以 TLS 对外、以明文回源时，使用：

```bash
bash scripts/deploy-local.sh --grpc-tls --secure-cookies
```

- `--grpc-tls` 只声明“Agent 经代理使用 TLS”：后端 gRPC 监听保持明文，安装脚本
  会为 Agent 生成 `grpc_tls.enabled: true`，不要求 ECS 侧配置证书。
- `--secure-cookies` 设置 `session.cookies_secure: true`，让会话 Cookie 只在
  HTTPS 下回传；纯 HTTP 本地访问不要启用，否则无法保持登录。
- `--secure-cookies`、`--grpc-tls` 和 `--with-sandbox` 会生成 `deployments/docker/backend.runtime.yaml` 与 `compose.runtime.yaml`（`--with-sandbox` 还会生成 `skill-sandbox.runtime.yaml`），均不入库，只读的 `backend.yaml` 不会被修改。重新部署漏掉这些参数会删除生成物、恢复默认明文或停用单机沙箱。
- 代理证书必须覆盖 Agent 实际连接的域名；推荐使用“代理终止 TLS 后明文转发到 9443”并配 `--grpc-tls`。如果代理只做 TCP 透传，需由 ECS 侧后端终止 TLS：手工编辑 `backend.yaml` 的 `grpc_tls`（`enabled: true`，配置 `cert_file`/`key_file`）并把证书私钥放入 `secrets/`；部署脚本不生成这组证书配置，安装脚本会按后端实际 `grpc_tls` 设置为 Agent 生成 TLS 配置。

停止：

```bash
bash scripts/deploy-local.sh --down
```

手动步骤仍然有效（脚本做的就是这些）：

```bash
cd deployments/docker
cp secrets/postgres-password.example secrets/postgres-password
# 填入自托管数据库密码（与 postgres 容器一致）
openssl genpkey -algorithm ed25519 -out secrets/policy-signing-key.pem
docker compose -p axivow up -d --build
# 健康检查走 NGINX 的 /api/ 反代；/healthz 会命中 SPA 回退并返回 200，不能作为探针
curl -fsS http://localhost/api/v1/health
```

启动后首次访问 `http://localhost`。全新数据卷使用 `admin / 123456` 登录并强制改密；已有数据卷请使用既有管理员账号，不要直接修改数据库中的密码。

> 本地 Compose 只提供明文 HTTP；`backend.yaml` 的 `session.cookies_secure` 因此为 `false`。生产必须启用 TLS（NGINX 或前端 CLB 终止）并改回 `true`，否则会话 Cookie 会以明文传输。

## secret 权限（macOS / Linux 差异）

API/Worker 容器以 distroless nonroot（uid `65532`）运行，secret 目录以 bind mount 只读挂载：

- **macOS（Docker Desktop）**：bind mount 由虚拟机转发，宿主机属主/权限不会被容器直接套用，无需额外处理。
- **Linux**：bind mount 保留宿主机属主。`deploy-local.sh` 生成 secret 后只在 Linux 上执行 `chown -R 65532:65532 deployments/docker/secrets`；若非 root 无法 chown，脚本会打印 `sudo chown -R 65532:65532 ...` 提示并继续，实际权限不足会在 API 启动/健康检查阶段暴露。
- 手动部署或生产环境同样需要：

  ```bash
  sudo chown -R 65532:65532 deployments/docker/secrets
  sudo chmod 600 deployments/docker/secrets/postgres-password deployments/docker/secrets/policy-signing-key.pem
  ```

## 安装 Agent（一条命令）

控制台「AI BOM → 终端 → 注册并安装 Agent」会自动读取所选组织或部门的安装密钥并生成内嵌密钥的安装命令（可在抽屉切换部门）：

```bash
curl -fsSL https://<control-plane>/api/v1/install/agent.sh | sudo sh -s -- --install-key <安装密钥>
```

Windows（管理员 PowerShell，以抽屉显示的命令为准）：

```powershell
irm https://<control-plane>/api/v1/install/agent.ps1?download=1 -OutFile agent.ps1
powershell -ExecutionPolicy Bypass -File .\agent.ps1 -InstallKey <安装密钥>
```

脚本会检测系统/架构，下载已发布制品并校验 SHA-256，安装二进制、配置与系统服务，
然后使用安装密钥（或交互式隐藏输入的注册码）完成注册。制品是公开只读资源。
安装密钥等同批量接入凭据，不要写入工单、聊天记录或仓库；它会以 `--install-key` /
`-InstallKey` 出现在命令行、shell 历史和进程列表中，共享机器建议使用隐藏输入或
`--enrollment-code-file`（0400/0600 文件）。注册成功后平台为该 Agent 生成独立令牌，
由 Agent 保存在端点本机身份目录（0600），控制台不回显。

### 发布 Agent 制品

一键部署默认会自动同步最新 Agent 制品（本机 `agent-releases/` 的构建；没有制品时自动构建）。也可显式选择：

1. **默认自动同步**：`deploy-local.sh` 会导入仓库根目录 `agent-releases/` 的最新构建并合并索引；若目录为空且本机有 Go 工具链，则自动构建全部五个目标平台。
2. **随部署构建**（需要 Go 工具链）：`deploy-local.sh --with-agent` 强制重新构建全部五个目标平台。
3. **导入发布包**：`scripts/package-agent-bundle.sh <version>` 生成
   `axivow-agent-releases-<version>.tar.gz`（`release-index.yaml` + 全部制品）与
   `.sha256`；部署时用 `--agent-bundle` 导入，脚本会校验包完整性和每个制品的哈希。
4. **控制台上传**：platform_admin 在「AI BOM → 终端 → 注册并安装 Agent」点击
   “上传发布包”。服务端校验包结构、每个制品的 SHA-256（部署配置发布公钥时还验签），
   全部通过后才原子写入可写卷 `release_uploads`；同一 version/os/arch 覆盖只读目录
   中的条目，无需重启。上传上限 512 MiB。

只读制品目录是 `deployments/docker/agent-releases/`（compose 以 `:ro` 挂载）；
控制台上传写入命名卷 `axivow_release_uploads`（容器内 `/var/lib/axivow/agent-releases`，
对应 `backend.yaml` 的 `agent_releases.uploads_dir`）。

> 生产发布建议设置 `AXIVOW_RELEASE_SIGNING_KEY`（发布签名私钥路径）生成 `file_signature`，
> 并在 `backend.yaml` 配置 `agent_releases.public_key_file`；配置公钥后安装脚本与控制台
> 上传都会强制验签（支持 RSA/ECDSA）。未配置公钥时只校验 SHA-256；当前本地打包默认
> 产出 `local-unsigned` 身份。发布签名私钥、公钥与证书需按部署手册离线备份。
> Agent 安装、系统权限、升级/卸载与三平台探针行为需按 `docs/operations/agent-manual-test.md` 人工验收。

## 域名 → CLB → ECS 部署

生产推荐拓扑：

```text
浏览器 / Agent
  ├─ 443  → CLB HTTPS 监听（证书在 CLB）→ ECS:80（web）
  ├─ 80   → CLB 重定向到 443（或用于证书签发验证）
  └─ 9443 → CLB 终止 gRPC TLS 后明文回源 → ECS:9443（api gRPC，--grpc-tls）
             或 CLB TCP 透传 → ECS:9443（后端 `backend.yaml` 手工启用 grpc_tls）
```

关键配置：

- **安全组**：ECS 只允许 CLB 访问 `80` 和 `9443`，不要直接对公网暴露。
- **协议透传**：web 的 NGINX 会把 CLB 带来的 `X-Forwarded-Proto` 透传给后端；
  后端据此生成 `https://<域名>` 的安装命令。不要把 ECS 的 80 直接开放给公网，
  否则客户端可以伪造该头。

- **gRPC 方案 A（推荐，部署脚本支持）**：CLB/前置代理终止 TLS 后以明文转发到
  ECS:9443，部署时使用：
  ```bash
  bash scripts/deploy-local.sh --grpc-tls --secure-cookies
  ```
  后端保持 `grpc_tls.enabled: false`，通过运行时配置
  `installer.external_grpc_tls: true` 让安装脚本为 Agent 生成
  `grpc_tls.enabled: true`；不需要在 ECS 放置证书。

- **gRPC 方案 B（TCP 透传，需手工配置后端 TLS）**：CLB 只把 9443 按 TCP 透传，
  由后端终止 TLS。手工修改 `deployments/docker/backend.yaml`：
  ```yaml
  grpc_tls:
    enabled: true
    cert_file: "secrets/grpc-tls-cert.pem"
    key_file: "secrets/grpc-tls-key.pem"
  ```
  把证书与私钥放入 `deployments/docker/secrets/`（`0600`，Linux 属主
  `65532:65532`）。安装脚本用控制台的 Host 作为 gRPC 地址，所以证书 SAN 必须包含
  控制台域名，端点默认用系统根证书校验；私有 CA 需要在端点 `agent.yaml` 配置
  `ca_file`。证书可以使用与 CLB HTTPS 相同的域名证书（从证书服务下载 PEM 后放到
  ECS）。部署脚本不生成这组证书配置，也不会自动修改 `backend.yaml`。

- **ALB / 边缘终止 gRPC TLS**：上面方案 A 即“代理终止 TLS + 明文回源”，部署脚本
  `--grpc-tls` 会正确写入 `external_grpc_tls`，安装脚本为 Agent 生成 TLS 配置，
  **不会**要求 Agent 设置 `allow_insecure`。只有后端实际关闭 TLS 且控制面为明文
  HTTP 时，安装脚本才会生成 `allow_insecure: true`（实验场景）。
- **健康检查**：HTTPS 监听用 `GET /api/v1/health`；9443 用 TCP 健康检查。
- **secret 文件权限**：API/Worker 容器以 distroless nonroot（uid 65532）运行，
  Linux 上 bind mount 的 0600 文件如果属于部署用户，容器会读不到并启动失败。
  处理方式见上文“secret 权限（macOS / Linux 差异）”。

### 安装密钥（批量安装）

控制台打开「注册并安装 Agent」时会自动读取所选组织或部门的安装密钥并生成内嵌密钥的部署命令（可在抽屉切换部门），不需要生成或输入注册码：

```bash
curl -fsSL http://<控制台地址>/api/v1/install/agent.sh | sudo sh -s -- --install-key <KEY>
```

- 密钥不限设备台数，可随时在抽屉中轮换；轮换只影响新安装，已注册设备保持在线。
- 安装密钥用 AES-GCM 加密存储在数据库；封装密钥位于 `install_state` 卷的 `secret` 文件（首次启动自动生成，0600）。备份该卷；丢失后需要在控制台轮换安装密钥。
- 重装/升级复用设备本地的 `installation.id`，控制台不会新增设备记录；需要应用新部门范围的安装密钥时重跑安装脚本加 `--re-enroll`（Windows 为 `-ReEnroll`）。
- 一次性注册码仍可通过 API `POST /api/v1/enrollment-tokens` 创建，作为高安全场景的替代（控制台安装抽屉不提供生成入口）；脚本可隐藏回显读取或通过 `--enrollment-code-file` 读取 0400/0600 文件。
- 安装密钥以 `--install-key`/`-InstallKey` 出现在命令行、shell 历史和进程列表中，共享机器请使用交互式隐藏输入或 `--enrollment-code-file`。

## 配置与 secret

- Axivow 进程只读取只读挂载的 YAML（`backend.yaml`）与 secret 文件（`secrets/`），不使用环境变量或 Compose `environment:` 注入配置。
- `postgres` 是第三方组件，使用其原生 `POSTGRES_PASSWORD_FILE` 引导（读同一 secret 文件）。
- 真实 secret 文件不入库；仓库只提交 `*.example`。
- `secrets/` 以只读方式挂载：`secrets/policy-signing-key.pem`（ed25519 私钥 PEM）必须在首次启动前预置，进程无法在只读目录中自动生成；缺失会导致 API 启动失败。
- 全局模型配置默认可在控制台「系统设置 → AI 模型」编辑：`backend.yaml` 的 `models_file` 指向命名卷 `models_config`（容器内 `/var/lib/axivow/models/models.yaml`），镜像首次挂载时预置合法的空配置，控制台保存的新 revision 会原子替换该文件，API/Worker 按内容哈希热加载。控制台添加供应商时生成的 API Key 文件也保存在该卷的 `secrets/` 子目录（0600）；备份此卷，删除后会丢失模型配置与凭据。
- 端口边界：`web` 发布 80；`api` 的 8080 只在内网由 NGINX 反代（管理 API、Agent 注册与 Skill 上传同源）；`api` 发布 9443 作为 Agent gRPC 入口，使用每 Agent Bearer 令牌认证。如 9443 直接对端点暴露，须由部署边界终止 TLS。

## Gateway（可选，独立 compose 文件）

Gateway 不随默认 `compose.yaml` 启动；需要企业接入模型流量治理时，叠加 `compose.gateway.yaml`：

```bash
docker compose -p axivow -f deployments/docker/compose.yaml \
  -f deployments/docker/compose.gateway.yaml --profile gateway up -d gateway
```

它使用部署专用配置 [`gateway.yaml`](gateway.yaml)（`controlPlane.baseURL` 为 Compose 网络内的 `http://api:8080`），并挂载与 api 相同的 `secrets/`。也可以直接执行 `bash scripts/deploy-local.sh --with-gateway`，脚本会生成下表中的 `gateway-control-token` 并导出 `bundle.pub`，然后启动 Gateway。启动前必需：

| 文件（`deployments/docker/secrets/`） | 用途 |
| --- | --- |
| `gateway-control-token` | 0600，高熵随机串；与 `backend.yaml` 的 `gateway.token_file` 一致 |
| `policy-signing-key.pem` | 已由部署脚本生成；网关 `secrets.keyHMACFile` 与 Backend 共用 |
| `bundle.pub` | 由 `policy-signing-key.pem` 导出的公钥：`openssl pkey -in secrets/policy-signing-key.pem -pubout -out secrets/bundle.pub` |
| `gateway-kek`（可选） | 32 字节 KEK；仅在启用 Provider 凭证/捕获正文时，取消 `backend.yaml` 的 `gateway.kek_file` 注释并放置 |
| 证书/私钥（可选） | 启用 `gateway.yaml` 的 `listen.tls` 时放到 `deployments/docker/tls/` 并挂载 |

- 本地 Compose 的网关监听明文 HTTP `8443`，仅适合本机/受控内网；生产必须在网关前用 TLS 终止，或启用 `listen.tls` 并只读挂载证书。
- 详细启动、健康检查、Bundle/LKG、凭证与 KEK 运维见 [`docs/operations/gateway-runbook.md`](../../docs/operations/gateway-runbook.md)。
- 缺少上述 secret 时网关会启动失败或 `readyz` 持续 503（无 Bundle），不要把它当作 Gateway 已可用。

## 生产加固、备份与升级

- **生产加固**：叠加 `compose.production.yaml`，为 api/worker 启用 `no-new-privileges` 并丢弃 capabilities，为 web 启用 `no-new-privileges`，并统一日志轮转；不改变端口、卷与 Axivow 配置。容器运行边界仍需在目标主机验收。`deploy-local.sh` 与 `upgrade-control-plane.sh` 不会自动加载该文件；启用后请用显式 `docker compose -f compose.yaml -f compose.production.yaml ...` 命令更新，或在脚本升级后重新叠加，避免加固参数被重置。
- **备份**：`bash scripts/backup-control-plane.sh --project axivow` 导出 PostgreSQL 自定义格式 dump 到 `out/backups/`（0600，附 SHA-256）。`deployments/docker/secrets/` 与命名卷 `axivow_install_state`、`axivow_models_config`、`axivow_release_uploads` 不在 dump 内，需要单独备份；Gateway 的 `axivow_gateway-state` 为运行缓存，可按需备份。
- **恢复**：`bash scripts/restore-control-plane.sh --project axivow --file <dump> --yes` 会停止 api/worker/web，`pg_restore --clean` 后重新启动并检查健康；只恢复数据库，会沿用现有 `compose.runtime.yaml` 与运行中的 Gateway/Skill 沙箱配置，不改动 `secrets/` 和任何命名卷，也不自动校验 `.sha256`。
- **升级**：`bash scripts/upgrade-control-plane.sh --project axivow`（默认 `--build`；使用镜像仓库时加 `--pull`）先备份，再重建/拉取并重启，最后检查服务状态。`--pull` 会拉取声明了 `image` 的服务，并重建仅本地构建的 web / Skill 沙箱 Runner。脚本自动加载 `compose.runtime.yaml` 保留运行时配置，并检测、重启已启用的单机 Skill 沙箱 Runner 与 Gateway；`compose.production.yaml` 不会被自动加载。若修改了 Skill 评估镜像 `Dockerfile.eval`，仍需用 `deploy-local.sh --with-sandbox` 重新部署以重建评估镜像并刷新 `skill-sandbox.runtime.yaml`。
- **镜像 digest**：第三方镜像与 `axivow/backend` 的 digest 锁定需在发布流水线完成；发布镜像必须提供可复现的 `image@sha256:` 引用。

## 校验

```bash
docker compose -p axivow -f deployments/docker/compose.yaml config --quiet
docker compose -p axivow -f deployments/docker/compose.yaml -f deployments/docker/compose.gateway.yaml --profile gateway config --quiet
docker compose -p axivow -f deployments/docker/compose.yaml -f deployments/docker/compose.production.yaml config --quiet
```

## 说明

- 本地 Compose 只提供明文 HTTP（控制台 `http://localhost`，可选网关 `http://localhost:8443`）；生产必须启用 TLS 并在 `backend.yaml` 中恢复 `session.cookies_secure: true`。
- 生产部署的 TLS 终止、镜像 digest 锁定、备份/升级/回滚与迁移，按 `docs/architecture/deployment.md` 在发布前完成。
- 端点 Agent 是原生安装程序（macOS/Windows/Linux），不在容器内运行。
- Gateway 是可选能力，使用独立的 `compose.gateway.yaml`；默认 Control Plane 不依赖它。
