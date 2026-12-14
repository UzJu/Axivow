# Axivow 部署与维护手册

- 适用范围：单机 Docker Compose 部署 Control Plane（web/api/worker/postgres），以及 macOS/Windows/Linux 端点 Agent 的签名、打包、发布、升级与日常维护。
- 关联文档：[自托管容器部署架构](../architecture/deployment.md)、[Docker 部署说明](../../deployments/docker/README.md)、[Agent 升级计划操作与运维](agent-rollout.md)、[Endpoint Agent 手动验收](agent-manual-test.md)、[Agent 分发与 Hook 架构](../architecture/agent-distribution-and-hooks.md)
- 说明：本手册命令与脚本行为以当前仓库为准；签名与部署流程最初基于 0.8.40/0.8.41 实机部署验证。

本手册覆盖四件事：

1. **从零首次部署 Control Plane**（空数据库、空数据卷）。
2. **日常更新与维护**（升级平台、发布 Agent 新版本、备份恢复、启停与测试重置）。
3. **Agent 签名场景**：未签名（ad-hoc）、macOS 本机自签名、Linux/ECS 自签名（rcodesign）。
4. **验证与排障**：服务健康、macOS 完全磁盘访问权限（FDA）与常见故障。

> 部署顺序：先部署 Control Plane，再构建并发布签名后的 Agent 制品，最后在测试端点安装验收，确认后再灰度升级。

## 一、部署前须知

### 1.1 服务与端口

| 服务 | 宿主机端口 | 说明 |
| --- | --- | --- |
| `web` | `80` → 容器 `8080` | 控制台静态页面 + NGINX，管理 API 与 Agent 注册同源反代 |
| `api` | `9443` | Agent gRPC（Bearer 令牌认证）；对外暴露时应由部署边界终止 TLS |
| `api` | 不发布 `8080` | 仅经 `web` 内部反代访问 |
| `postgres` | 不发布 | 仅在 Compose 内部网络使用 |
| `gateway`（可选） | `8443` | 仅启用 `compose.gateway.yaml` 时存在 |

推荐生产拓扑：浏览器/Agent → CLB 或反向代理（HTTPS 终止）→ 服务器 `80`（web）；Agent gRPC `9443` 推荐由前置代理终止 TLS 后明文回源，并使用 `deploy-local.sh --grpc-tls` 生成对应运行时配置。如果前置代理只能做 TCP 透传，则需要手工在 `backend.yaml` 配置后端 `grpc_tls` 并把证书/私钥放入 `secrets/`（见 2.2 节）；部署脚本不自动生成后端 TLS 证书配置。

### 1.2 配置与密钥约定

- Axivow 运行配置只来自只读 YAML（`deployments/docker/backend.yaml` 及脚本生成的运行时配置）和 `deployments/docker/secrets/` 中的密钥文件，不从环境变量读取业务配置。
- 私钥、密码、p12、安装密钥、控制令牌等敏感文件权限应为 `0600`；公钥（如 `bundle.pub`、`release-public.pem`）和公开证书可保存为 `0644` 或 `0600`，但 Linux 上 `secrets/` 内所有文件都必须能被容器用户 `65532` 读取（属主 `65532:65532`）。不要提交仓库、同步网盘或复制到运行环境。
- `--secure-cookies`、`--grpc-tls` 和 `--with-sandbox` 会生成不入库的 `deployments/docker/backend.runtime.yaml` 与 `compose.runtime.yaml`（`--with-sandbox` 还会生成 `skill-sandbox.runtime.yaml`）。**每次更新都必须带与首次部署相同的参数重新执行 `deploy-local.sh`**，包括 `--with-gateway`、`--with-sandbox`、`--sandbox-models-file`、`--grpc-tls`、`--secure-cookies`；漏掉参数会删除生成的运行时配置、恢复默认明文，或停用单机 Skill 沙箱。
- 全新数据库首次登录账号为 `admin / 123456`，登录后强制改密；已有数据库沿用现有账号，不要直接修改数据库中的密码。

## 二、首次部署（从零开始）

### 2.1 主机准备

- Linux 主机，Docker Engine + Compose v2，`openssl`、`curl`、`git`。
- 如需在服务器上打包 Agent：Go 工具链（`go.mod` 锁定版本，打包脚本会通过 `GOTOOLCHAIN` 拉起）、`python3` + PyYAML、`zip`、`shasum`/`sha256sum`；Linux 用 `rcodesign` 签名时还需第 4.5 节的 `rcodesign`。
- 端口准备：`80`（控制台与 REST）、`9443`（Agent gRPC），其余由 Compose 内部使用。
- 使用 `--grpc-tls`（代理终止 gRPC TLS）时，证书私钥由代理管理，Axivow 不保存 TLS 证书和私钥；若采用 TCP 透传到后端终止 TLS，则需按下文手工配置证书并放入 `secrets/`。
- 获取代码到部署目录：

```bash
sudo install -d -o "$USER" -m 0755 /opt/Axivow
git clone https://github.com/UzJu/Axivow.git /opt/Axivow
cd /opt/Axivow
```

如果目录已存在且是已有部署，参见第三节“更新与维护”，不要重复初始化。

### 2.2 启动 Control Plane

通过 HTTPS 访问控制台时执行：

```bash
cd /opt/Axivow
bash scripts/deploy-local.sh --secure-cookies
```

如果 Agent gRPC 也经前置代理以 TLS 对外、明文回源，追加 `--grpc-tls`：

```bash
bash scripts/deploy-local.sh --grpc-tls --secure-cookies
```

仅在本地或受控内网通过明文 HTTP 访问时（不要加 `--secure-cookies`）：

```bash
bash scripts/deploy-local.sh
```

参数说明：

- `--secure-cookies`：设置 `session.cookies_secure: true`，会话 Cookie 只在 HTTPS 下回传。**纯 HTTP 访问不要启用**，否则登录后无法保持会话。
- `--grpc-tls`：声明“Agent 经代理使用 TLS 后明文回源”，后端 gRPC 监听保持明文，安装脚本会为 Agent 生成 `grpc_tls.enabled: true`；证书由代理管理。
- 若代理只能 TCP 透传 `9443` 而由后端终止 TLS：手工编辑 `deployments/docker/backend.yaml`，把 `grpc_tls.enabled` 设为 `true` 并配置 `cert_file`/`key_file`（例如 `secrets/grpc-tls-cert.pem`、`secrets/grpc-tls-key.pem`），把证书和私钥放入 `deployments/docker/secrets/`（权限 `0600`、属主 `65532:65532`），证书 SAN 必须包含控制台域名。部署脚本不会生成这组证书配置，也不为 TCP 透传提供额外参数；安装脚本会根据后端实际 `grpc_tls` 配置为 Agent 生成 TLS 配置。
- 可选参数：`--with-gateway` 启动 AI Security Gateway；`--with-sandbox` 启用单机 Skill 沙箱；`--with-agent` 强制从源码重建全平台 Agent 制品；`--agent-bundle PATH` 导入发布包。`--with-gateway`、`--with-sandbox` 与上面的 TLS/Cookie 参数一样需要在后续更新时保持一致。
- 可选生产加固文件 `deployments/docker/compose.production.yaml` 不会被 `deploy-local.sh` 或 `upgrade-control-plane.sh` 自动加载；如需启用，请按裸 `docker compose` 方式显式叠加该文件，并在更新时自行保留。
- 首次执行会自动生成缺失的 `deployments/docker/secrets/postgres-password` 和 `policy-signing-key.pem`；已存在的文件不会覆盖。
- 脚本会构建镜像、启动 `postgres`，等待数据库健康，再启动 `api`、`worker`、`web`，等待 API 健康检查并确认四个服务均保持运行。
- Linux 上脚本会尝试把 `secrets/` 目录及其中文件属主调整为 `65532:65532`（容器内 nonroot 用户）；若失败会提示手工执行 `sudo chown -R 65532:65532 deployments/docker/secrets`。手工新增 secret（如 `gateway-kek`、`release-public.pem`、证书）后同样要重新 chown 并设为 `0600`（公开文件可 `0644`）。

### 2.3 准备 Agent 制品（生产环境注意）

`deploy-local.sh` 默认会同步仓库根目录 `agent-releases/` 的最新构建到 `deployments/docker/agent-releases/`；如果两个目录都没有制品且本机有 Go 工具链，会自动从源码构建全平台制品——**此时若未设置签名环境变量，darwin 制品就是未签名 ad-hoc 版本**。

生产环境要求在安装任何端点前确认制品已按第 4 节签名：

- 已在构建机/服务器生成签名制品时，确认 `deployments/docker/agent-releases/release-index.yaml` 存在且 darwin 条目的 `signing_identity` 是预期签名身份；
- 或在部署机上先导出签名环境变量，再执行 `bash scripts/deploy-local.sh --with-agent --secure-cookies`；
- 或先部署控制面，随后按第 4 节打包签名制品——Backend 每次请求都会重新读取发布索引，写入后**不需要重启容器**，刷新控制台即可看到新版本。

不要在未确认 `signing_identity` 时先给端点安装制品；从 ad-hoc 切换到签名版时每个 macOS 端点都需要重新授权一次完全磁盘访问权限。

### 2.4 验证服务与首次登录

```bash
cd /opt/Axivow
docker compose -f deployments/docker/compose.yaml -p axivow ps
curl -fsS http://127.0.0.1/api/v1/health
```

注意：`/healthz` 会命中控制台 SPA 回退并返回 200，**不能**作为 API 健康检查；请使用 `/api/v1/health`。

浏览器通过配置的 HTTPS 域名打开控制台，确认能登录、页面能加载、`/api/v1/` 请求正常。全新数据卷首次登录使用 `admin / 123456` 并立即修改密码；已有数据库沿用现有管理员账号。

### 2.5 安装第一台 Agent

1. 控制台进入「AI BOM → 终端 → 注册并安装 Agent」，按提示复制安装命令或安装密钥命令。
2. 控制台安装抽屉可选择组织或部门，并生成带对应安装密钥的安装命令。macOS/Linux：`curl -fsSL https://<control-plane>/api/v1/install/agent.sh | sudo sh -s -- --install-key <安装密钥>`；Windows 使用管理员 PowerShell 执行控制台给出的 `agent.ps1` 命令（含 `-InstallKey`）。实际命令以安装抽屉显示为准。
3. 安装脚本会校验制品 SHA-256（部署配置发布公钥时还会验签），安装二进制、配置与系统服务，然后使用安装密钥（或交互式隐藏输入的注册码）完成注册。安装密钥不会进入 URL、环境变量或日志，但会出现在安装命令行参数、shell 历史和进程列表中；共享机器建议使用交互式隐藏输入或 `--enrollment-code-file`（0400/0600 文件）并清理历史。重跑安装脚本时，如已有身份且令牌仍有效，默认只做升级；需要应用新的部门安装密钥范围时加 `--re-enroll`（Windows 为 `-ReEnroll`）。
4. 先在专用测试 VM 验证端点显示 `online`、心跳更新、探针事件上报正常，再批量安装。Agent 验收步骤见 [Endpoint Agent 手动验收](agent-manual-test.md)。

### 2.6 首次备份

首次部署并完成管理员初始化后立即做一次备份：

```bash
cd /opt/Axivow
bash scripts/backup-control-plane.sh --project axivow
```

同时单独备份 `deployments/docker/secrets/`、命名卷 `axivow_install_state`、`axivow_models_config`（使用控制台上传发布包时还有 `axivow_release_uploads`；使用 Gateway 时可一并备份 `axivow_gateway-state`），详见 3.3 节。

## 三、更新与维护

### 3.1 更新 Control Plane

1. 先备份数据库：

```bash
cd /opt/Axivow
bash scripts/backup-control-plane.sh --project axivow
```

2. 更新代码到目标版本（tag 或 main）：

```bash
git fetch --all --tags
git checkout <目标 tag 或分支>
# 或：git pull --ff-only origin main
```

3. 如需发布新的 Agent 版本，先按 3.2 节打包。
4. 用**与首次部署相同的参数**重新执行部署脚本（包括 `--with-gateway`、`--with-sandbox`、`--sandbox-models-file`、`--grpc-tls`、`--secure-cookies` 中实际启用的全部参数）：

```bash
bash scripts/deploy-local.sh --secure-cookies
# 示例：首次启用了 --grpc-tls --secure-cookies --with-sandbox 时
bash scripts/deploy-local.sh --grpc-tls --secure-cookies --with-sandbox
```

更新说明：

- API 与 Worker 启动时会自动执行数据库迁移；升级期间服务会重启，存在短暂维护窗口，不承诺零停机。
- 不要用不带相同参数的 `docker compose up` 代替：`--secure-cookies` / `--grpc-tls` / `--with-sandbox` 的配置在生成的 `compose.runtime.yaml` 与 `backend.runtime.yaml` 中，缺失时会恢复默认明文或停用单机沙箱。`scripts/upgrade-control-plane.sh` 会自动加载 `compose.runtime.yaml`、检测并重启已启用的单机 Skill 沙箱 Runner 与 Gateway；若运行时配置不存在、需要改参数或 Skill 评估镜像 `Dockerfile.eval` 有变更，请用 `deploy-local.sh` 带目标参数重新部署。
- `compose.production.yaml` 是手工叠加的可选加固文件，`deploy-local.sh` 与 `upgrade-control-plane.sh` 都不会自动加载。若启用了该加固，请用显式 `docker compose -f compose.yaml -f compose.production.yaml ...` 方式更新，或在脚本升级后重新叠加启动；否则加固参数会被重置。
- 数据库迁移不可逆时不能只回退旧镜像；回滚需要停止服务并恢复升级前数据库备份（见 3.3 节）。
- 更新后按 2.4 节检查容器状态与 `/api/v1/health`，并确认控制台登录和端点在线状态正常。

### 3.2 发布和更新 Agent 版本

Agent 升级只由控制面下发 upgrade offer，Agent 不会自行拉取版本。发布新版本步骤：

1. **版本号必须大于端点当前版本**，否则升级预检不会触发升级（例如端点 0.8.40，发布 0.8.41）。
2. 在部署机/构建机执行签名打包（生产当前使用 Linux/ECS 的 rcodesign 方案）：

```bash
cd /opt/Axivow

export AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases"
export AXIVOW_CODESIGN_IDENTITY="Axivow Agent Code Signing"
export AXIVOW_CODESIGN_TOOL=rcodesign
export AXIVOW_CODESIGN_P12_FILE=/etc/axivow/signing/agent-signing.p12
export AXIVOW_CODESIGN_P12_PASSWORD_FILE=/etc/axivow/signing/agent-signing.pass

bash scripts/package-agent.sh 0.8.41
```

- `AXIVOW_RELEASE_DIR` **必须 `export`**；只写当前 shell 变量会导致子进程读不到，制品写到默认 `agent-releases/`，容器目录看不到。
- 其他签名场景（未签名、macOS 本机自签名）的命令见第 4 节；不要把不同场景的环境变量混在同一个 shell 中。
- 仓库根目录 `agent-releases/` 与 `deployments/docker/agent-releases/` 同 version/os/arch 冲突时，`deploy-local.sh` 的自动同步会以根目录条目为准并复制其制品；团队统一使用 `AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases"` 可避免覆盖签名产物。

3. 验证发布索引与签名身份：

```bash
ls -l deployments/docker/agent-releases/axivow-agent-0.8.41-*
grep -n -A7 'version: 0.8.41' deployments/docker/agent-releases/release-index.yaml | head -40
```

darwin 条目 `signing_identity` 应为签名身份（例如 `Axivow Agent Code Signing` 或 `Axivow Agent Local Signing`）；linux/windows 条目的 `signing_identity` 保持 `local-unsigned` 属正常。

**制品签名校验（可选但生产推荐）**：如果 `backend.yaml` 未配置 `agent_releases.public_key_file`，安装脚本和控制台上传只校验 SHA-256（安装脚本会提示仅做 SHA-256 校验）。启用验签时需要：

1. 在构建机生成一对发布签名密钥，把公钥放到 `deployments/docker/secrets/release-public.pem`（`0644` 或 `0600`，Linux 属主 `65532:65532`），并在 `backend.yaml` 的 `agent_releases` 下取消 `public_key_file: "secrets/release-public.pem"` 注释：

```bash
sudo install -d -m 0700 -o "$USER" /etc/axivow/signing
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 \
  -out /etc/axivow/signing/release-signing-key.pem
chmod 600 /etc/axivow/signing/release-signing-key.pem
openssl pkey -in /etc/axivow/signing/release-signing-key.pem -pubout \
  -out /opt/Axivow/deployments/docker/secrets/release-public.pem
chmod 600 /opt/Axivow/deployments/docker/secrets/release-public.pem
sudo chown 65532:65532 /opt/Axivow/deployments/docker/secrets/release-public.pem
```
2. 每次执行 `package-agent.sh` 前设置 `export AXIVOW_RELEASE_SIGNING_KEY=/etc/axivow/signing/release-signing-key.pem`（私钥权限 `0600`，不要放进运行环境），脚本会用该私钥为制品生成 `file_signature`；
3. 配置公钥后，缺少或错误 `file_signature` 的发布索引会被安装脚本和控制台上传拒绝。发布签名私钥与对应公钥需一起离线备份。

4. 刷新控制台即可看到新版本，**不需要重启容器**；也可在控制台上传发布包（需要 `agent_releases:write`）。
5. 在「AI BOM → Agent 发布」创建升级计划，或在「AI BOM → 终端」执行单个终端手工升级。升级计划默认 `auto_advance=true`：创建后自动启动第 1 批并自动推进后续批次；范围内已在目标版本或更高版本的端点会自动跳过。先对测试端点验收，再按批次灰度、全量；只有 target 达到 `verified` 才视为升级完成。升级计划、暂停/恢复、失败阈值和回滚细节见 [Agent 升级计划操作与运维](agent-rollout.md)。
6. 回滚使用计划级回滚或重新发布正确版本；计划级回滚只纳入已 `verified` 且声明 `agent:upgrade_offer_v2` 能力的端点。换签名证书后所有 macOS 端点需要重新授权一次 FDA（见 4.6 节）。

### 3.3 备份与恢复

`backup-control-plane.sh` 只导出 PostgreSQL，以下内容需单独备份：

| 内容 | 位置 | 说明 |
| --- | --- | --- |
| PostgreSQL | `out/backups/<project>-postgres-<时间戳>.dump` 与 `.sha256` | `bash scripts/backup-control-plane.sh --project axivow`，权限 0600 |
| 控制面密钥 | `deployments/docker/secrets/` | 敏感文件：`postgres-password`、`policy-signing-key.pem`、启用 Gateway 时的 `gateway-control-token`、`gateway-kek`（可选手工生成）；公钥/公开材料：`bundle.pub`、启用发布验签时的 `release-public.pem` |
| 安装密钥封装秘密 | 命名卷 `axivow_install_state` | 丢失后控制台无法解密已保存安装密钥，需要轮换安装密钥 |
| 模型配置与凭据 | 命名卷 `axivow_models_config` | 控制台全局模型配置及 API Key 凭据文件（0600） |
| 控制台上传的发布包 | 命名卷 `axivow_release_uploads` | 上传的 Agent 发布包；未使用控制台上传可忽略 |
| Gateway 运行状态 | 命名卷 `axivow_gateway-state` | Bundle 缓存/LKG；可由控制面重新拉取，如需完整灾备可一并备份 |
| Agent 签名材料 | 构建机 `/etc/axivow/signing/` 或本地 keychain/p12 | 证书、私钥、p12、密码文件；不要放在运行环境或仓库，需离线受控备份 |

`gateway-kek` 不是部署脚本自动生成的必选文件：仅当启用 Gateway Provider 凭证或捕获正文、并在 `backend.yaml` 配置 `gateway.kek_file` 时，才手工生成 32 字节 KEK（`0600`）放入 `secrets/`。

恢复数据库：

```bash
cd /opt/Axivow
bash scripts/restore-control-plane.sh --project axivow \
  --file out/backups/axivow-postgres-<时间戳>.dump --yes
```

恢复脚本会在需要时停止 `api`/`worker`/`web`，使用 `pg_restore --clean` 覆盖数据库后重新启动并检查健康；脚本会自动沿用现有 `compose.runtime.yaml` 以及运行中的 Gateway、单机 Skill 沙箱配置。`deployments/docker/secrets/` 和所有命名卷（`install_state`、`models_config`、`release_uploads`、`gateway-state` 等）**不会**被恢复脚本修改或恢复；脚本也不会自动校验 backup 的 `.sha256`，恢复前请自行核对校验和与权限。

### 3.4 日常状态、日志与启停

```bash
cd /opt/Axivow
# 状态
docker compose -f deployments/docker/compose.yaml -p axivow ps
# 健康检查（不要用 /healthz）
curl -fsS http://127.0.0.1/api/v1/health
# 查看日志
docker compose -f deployments/docker/compose.yaml -p axivow logs -f api worker
docker logs --tail 200 axivow-backend
docker logs --tail 200 axivow-worker
# 停止并保留数据卷
bash scripts/deploy-local.sh --down
```

### 3.5 仅在测试环境重置本地部署

> **危险**：以下命令会删除数据库、安装密钥、模型配置卷和控制台上传的发布包，无法恢复。只能用于本地/测试环境，生产禁止直接执行；生产重置前必须先完成完整备份和确认。

```bash
cd /opt/Axivow
bash scripts/deploy-local.sh --down
docker compose -f deployments/docker/compose.yaml \
  -f deployments/docker/compose.gateway.yaml --profile gateway \
  -p axivow down -v --remove-orphans
# 如启用过单机 Skill 沙箱，再清理沙箱服务和运行配置卷
docker compose -f deployments/docker/compose.yaml \
  -f deployments/docker/compose.gateway.yaml \
  -f deployments/docker/compose.skill-sandbox.yaml \
  -p axivow down -v --remove-orphans
docker volume rm axivow_pgdata axivow_install_state axivow_models_config \
  axivow_release_uploads axivow_gateway-state \
  axivow_skill_sandbox_socket axivow_skill_sandbox_status 2>/dev/null || true
# 重新从零部署（按实际环境保留相同参数）
bash scripts/deploy-local.sh --secure-cookies
```

重置后数据库为空，首次登录恢复为 `admin / 123456` 并强制改密；`deployments/docker/secrets/` 与 `deployments/docker/agent-releases/` 不在上述删除范围内，会保留。

## 四、Agent 签名场景

### 4.1 为什么 macOS 必须使用稳定签名身份

macOS 把“完全磁盘访问权限”（Full Disk Access，FDA）等 TCC 授权绑定到二进制的代码签名**指定要求**（designated requirement）：

- Go 构建的 darwin 制品默认只有 linker 的 ad-hoc 签名，指定要求是 `cdhash`；每次构建 cdhash 变化，升级替换二进制后已授权权限立即失效，用户必须手动重新授权。
- 用固定证书重签后，指定要求变为证书型：

```text
identifier "com.axivow.agent" and certificate root = H"<证书 SHA-1>"
```

它与二进制内容无关，同一证书签名的后续升级无需重新授权。

`scripts/package-agent.sh` 对 darwin 制品在归档前执行重签；设置 `AXIVOW_CODESIGN_IDENTITY` 后，发布索引的 darwin 条目会记录真实代码签名身份。`AXIVOW_SIGNING_IDENTITY` 只是发布索引里的标签，**不参与代码签名**，不能代替 `AXIVOW_CODESIGN_IDENTITY`。

### 4.2 三种场景对比

| 场景 | 关键环境变量/工具 | 指定要求 | 升级后 FDA | 适用场景 |
| --- | --- | --- | --- | --- |
| 未签名（ad-hoc） | 不设置任何 `AXIVOW_CODESIGN_*`；Go linker 默认签名 | `cdhash H"..."` | 每次升级/替换都要重新授权 | 本地开发、临时验证；不能作为发布制品 |
| macOS 本机自签名 | `AXIVOW_CODESIGN_IDENTITY` + 专用 keychain（`AXIVOW_CODESIGN_KEYCHAIN`、`AXIVOW_CODESIGN_KEYCHAIN_PASSWORD_FILE`）；`codesign` | `certificate root = H"<证书哈希>"` | 首次从 ad-hoc 切换授权一次，同一证书后续免授权 | 本机/专用 VM/受控内网自托管构建 |
| Linux/ECS 自签名（rcodesign） | `AXIVOW_CODESIGN_IDENTITY` + `AXIVOW_CODESIGN_P12_FILE`/`AXIVOW_CODESIGN_P12_PASSWORD_FILE`；`AXIVOW_CODESIGN_TOOL=rcodesign` | `certificate root = H"<证书哈希>"` | 同上 | 生产自托管构建机（当前推荐方案） |
| Apple Developer ID（如可用） | 身份名以 `Developer ID Application:` 开头，脚本自动启用 hardened runtime 与 Apple 时间戳 | Apple 团队/证书链要求 | 同上 | 面向公开分发时使用；当前脚本不执行公证，公开分发需另行 notarize |

补充说明：

- 自签名证书不被 Apple 信任、不能通过 Gatekeeper/公证；仅用于内部自托管或受控测试环境。面向公开分发或终端策略严格的环境应使用 Developer ID，并另行完成 Apple 公证流程。
- 自签名身份名**不要**以 `Developer ID Application:` 开头：该前缀会触发 hardened runtime 和 Apple 时间戳；macOS 27 上自签名证书 + hardened runtime 实测会被执行系统直接 SIGKILL。
- 签名的指定要求与固定 `identifier`（`com.axivow.agent`）和证书挂钩；换证书/换签名身份后所有端点需要重新授权一次。证书有效期应覆盖部署周期。

### 4.3 场景一：未签名（ad-hoc，仅开发/测试）

不设置任何签名变量（如果当前 shell 曾 `export` 过签名变量，必须 `unset`，否则会被误认为签名构建）：

```bash
cd /opt/Axivow

unset AXIVOW_CODESIGN_IDENTITY AXIVOW_CODESIGN_TOOL \
  AXIVOW_CODESIGN_P12_FILE AXIVOW_CODESIGN_P12_PASSWORD_FILE \
  AXIVOW_CODESIGN_KEYCHAIN AXIVOW_CODESIGN_KEYCHAIN_PASSWORD_FILE \
  AXIVOW_CODESIGN_TIMESTAMP_URL \
  AXIVOW_RELEASE_SIGNING_KEY AXIVOW_SIGNING_IDENTITY \
  AXIVOW_MIN_SOURCE_VERSION AXIVOW_TARGETS

export AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases"
bash scripts/package-agent.sh <版本号>
```

行为与限制：

- 构建过程会输出警告：darwin 制品为 ad-hoc 签名，每次升级后 macOS 完全磁盘访问权限都会失效，需要用户重新授权。
- 发布索引中 darwin 条目 `signing_identity` 为 `local-unsigned`（除非显式设置 `AXIVOW_SIGNING_IDENTITY` 作为展示标签）。
- 仅适合本地开发或临时验证；**不要用于生产发布**。一旦端点装过签名版再退回未签名版，每次升级都需要重新授权。
- 在 macOS 上验证指定要求会看到 `designated => cdhash H"..."`；如果希望固定权限，请按 4.4 或 4.5 节签名。

### 4.4 场景二：macOS 本机自签名（codesign + 专用 keychain）

适合在 Mac 上构建并在本机/专用 VM/受控环境分发。前提是已在专用 keychain 中安装一张**自签名代码签名证书**：

- 证书带 `Code Signing` 扩展密钥用法（EKU），identifier 由脚本固定为 `com.axivow.agent`；
- 证书名称不能以 `Developer ID Application:` 开头；
- 私钥只放在专用 keychain 中，密码文件权限 `0600`；不要让 `codesign` 在构建时弹出交互授权。

典型配置（本机自签名示例）：

```bash
cd /opt/Axivow

export AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases"
export AXIVOW_CODESIGN_IDENTITY="Axivow Agent Local Signing"
export AXIVOW_CODESIGN_TOOL=codesign
export AXIVOW_CODESIGN_KEYCHAIN="$HOME/.axivow-signing/agent-signing.keychain-db"
export AXIVOW_CODESIGN_KEYCHAIN_PASSWORD_FILE="$HOME/.axivow-signing/keychain.pass"

bash scripts/package-agent.sh <版本号>
```

说明：

- `AXIVOW_CODESIGN_TOOL` 留空时默认 `auto`：macOS 存在 `codesign` 会优先使用 `codesign`；显式写 `codesign` 可避免在不同构建机行为不一致。若在 Mac 上使用 p12，可显式设置 `AXIVOW_CODESIGN_TOOL=rcodesign`、`AXIVOW_CODESIGN_P12_FILE` 与 `AXIVOW_CODESIGN_P12_PASSWORD_FILE`。
- 脚本会先解锁专用 keychain，再使用 `--identifier com.axivow.agent` 重签，并校验指定要求不是 `cdhash`。
- 验证本机 keychain 中的身份：

```bash
security find-identity -p codesigning "$AXIVOW_CODESIGN_KEYCHAIN"
```

- 在另一台 Mac/VM 上核对产物：

```bash
mkdir -p /tmp/axivow-check && cd /tmp/axivow-check
tar -xzf /path/to/axivow-agent-<版本号>-darwin-arm64.tar.gz
codesign -d -r- axivow-agent-<版本号>-darwin-arm64
```

期望看到 `designated => identifier "com.axivow.agent" and certificate root = H"..."`，而不是 `cdhash H"..."`。`Signed with <身份名>` 只在运行 `package-agent.sh` 的打包日志中输出，不是 `codesign -d -r-` 的输出；如需核对签名身份，可另行执行 `codesign -dv <二进制>` 查看 `Identifier`/`Authority`（自签名证书不在系统信任链中，`Authority` 可能显示为证书名或未受信任）。
- 本机自签证书不受 Apple 信任，也不能通过公证/Gatekeeper；只适合内部受控终端。证书、keychain 与密码文件需离线备份；更换证书会导致所有端点重新授权一次。

### 4.5 场景三：Linux/ECS 自签名（rcodesign + p12，生产当前方案）

在构建机（ECS）上一次性准备证书和 p12，私钥只留在构建机：

```bash
sudo install -d -m 0700 -o "$USER" /etc/axivow/signing
cd /etc/axivow/signing

openssl req -x509 -newkey rsa:3072 -sha256 -days 3650 -nodes \
  -keyout agent-signing.key.pem \
  -out agent-signing.cert.pem \
  -subj "/CN=Axivow Agent Code Signing/O=Axivow" \
  -addext "keyUsage=critical,digitalSignature" \
  -addext "extendedKeyUsage=critical,codeSigning" \
  -addext "basicConstraints=critical,CA:false"

openssl rand -base64 32 | tr -d '\n' > agent-signing.pass
chmod 600 agent-signing.key.pem agent-signing.pass
chmod 644 agent-signing.cert.pem

openssl pkcs12 -export -legacy \
  -inkey agent-signing.key.pem -in agent-signing.cert.pem \
  -out agent-signing.p12 -passout file:agent-signing.pass
chmod 600 agent-signing.p12
```

> `agent-signing.cert.pem` 是公开证书，可保持 `0644` 或设为 `0600`；私钥、密码文件和 p12 必须为 `0600`。

证书约束：

- 必须是**单证书自签名**，不要使用“内部 CA + 叶子证书”的 p12；`rcodesign 0.29.0` 会生成不可验证的 CMS 签名。
- 证书必须带 `Extended Key Usage: Code Signing`，否则 macOS 校验报 `Invalid Key Usage for policy`。
- 必须用 `-legacy` 导出 p12；OpenSSL 3 默认的 AES/PBES2 格式 `rcodesign 0.29.0` 读不了，会误报密码错误。
- 证书有效期建议 5–10 年；换证或私钥泄露只能换新证书，所有端点需重新授权一次。

核对证书与 p12：

```bash
openssl x509 -in agent-signing.cert.pem -noout -subject -dates -text \
  | grep -A2 -E 'Key Usage|Basic Constraints'
openssl pkcs12 -legacy -in agent-signing.p12 \
  -passin file:agent-signing.pass -noout -info
```

#### 安装 rcodesign（Linux/ECS）

固定使用 apple-codesign `0.29.0`。先确认架构：

```bash
uname -m
```

x86_64 使用 `ARCH=x86_64`，aarch64 使用 `ARCH=aarch64`；两种架构共用下面同一段命令（会自动选择校验值和解包目录）：

```bash
cd /tmp
ARCH=x86_64  # aarch64 机器改为 aarch64
case "$ARCH" in
  x86_64)  EXPECTED=dbe85cedd8ee4217b64e9a0e4c2aef92ab8bcaaa41f20bde99781ff02e600002 ;;
  aarch64) EXPECTED=4af92c87ddf52f5f2d1258a3b4e56c7dcb8f1b2468df744976c5f139e031961f ;;
  *) echo "unsupported arch: $ARCH"; exit 1 ;;
esac
DIR="apple-codesign-0.29.0-${ARCH}-unknown-linux-musl"
ASSET="${DIR}.tar.gz"
URL="https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign/0.29.0/${ASSET}"

for P in "https://ghproxy.net/" "https://gh-proxy.com/" "https://ghfast.top/" "https://mirror.ghproxy.com/"; do
  echo "trying $P"
  if curl -fL --connect-timeout 10 --max-time 300 -o "$ASSET" "${P}${URL}"; then break; fi
done

[ "$(sha256sum "$ASSET" | awk '{print $1}')" = "$EXPECTED" ] || {
  echo "checksum mismatch"; exit 1; }

tar -xzf "$ASSET"
sudo install -m 0755 "${DIR}/rcodesign" /usr/local/bin/rcodesign
rcodesign --version
```

代理只负责传输，校验值必须使用上面固定的值，不要使用代理站点提供的 `.sha256` 文件。GitHub 完全不可达时，也可以在有网络的机器下载后 `scp` 到 ECS，再核对同一校验值。

#### 构建与发布制品

版本号必须大于端点当前版本。生产维护命令：

```bash
cd /opt/Axivow

export AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases"
export AXIVOW_CODESIGN_IDENTITY="Axivow Agent Code Signing"
export AXIVOW_CODESIGN_TOOL=rcodesign
export AXIVOW_CODESIGN_P12_FILE=/etc/axivow/signing/agent-signing.p12
export AXIVOW_CODESIGN_P12_PASSWORD_FILE=/etc/axivow/signing/agent-signing.pass

bash scripts/package-agent.sh 0.8.41
```

关键点：

- `AXIVOW_RELEASE_DIR` **必须 `export`**。只写成 `AXIVOW_RELEASE_DIR=...` 是当前 shell 变量，子进程读不到，制品会写到默认 `agent-releases/`，Docker 容器看不到，控制台不会出现新版本。
- 也可以写成一次性环境变量：
  `AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases" bash scripts/package-agent.sh 0.8.41`
- `AXIVOW_CODESIGN_IDENTITY` 不要以 `Developer ID Application:` 开头；自签名证书使用普通名称。
- 自管证书默认禁用时间戳；不要手工设置 `AXIVOW_CODESIGN_TIMESTAMP_URL`。

成功输出应包含：

```text
Signed with rcodesign (Axivow Agent Code Signing, timestamp=none)
==> Done: /opt/Axivow/deployments/docker/agent-releases/release-index.yaml
```

发布到控制面：Backend 每次请求都会重新读取 `release-index.yaml`，制品写入 `deployments/docker/agent-releases` 后**不需要重启容器**，控制台刷新即可看到新版本。

验证制品：

```bash
ls -l deployments/docker/agent-releases/axivow-agent-0.8.41-*
grep -n -A7 'version: 0.8.41' deployments/docker/agent-releases/release-index.yaml | head -40
```

在 Mac 或测试 VM 上核对任意 darwin 制品：

```bash
scp root@<ECS公网IP>:/opt/Axivow/deployments/docker/agent-releases/axivow-agent-0.8.41-darwin-arm64.tar.gz /tmp/
cd /tmp && tar -xzf axivow-agent-0.8.41-darwin-arm64.tar.gz
codesign -d -r- axivow-agent-0.8.41-darwin-arm64
```

期望：

```text
designated => identifier "com.axivow.agent" and certificate root = H"<openssl x509 -in /etc/axivow/signing/agent-signing.cert.pem -outform der | sha1sum 的结果>"
```

如果仍是 `cdhash H"..."`，停止发布。

### 4.6 切换签名方式与 FDA 行为汇总

| 变更 | macOS 端点 FDA 行为 |
| --- | --- |
| 未签名 ad-hoc → 任意稳定证书签名 | 每个端点首次需要重新授权一次；之后同证书升级免授权 |
| 已签名（证书 A）→ 同证书 A 新版本 | 无需重新授权 |
| 已签名（证书 A）→ 不同证书 B / 换身份 | 所有端点重新授权一次 |
| 已签名 → 未签名 ad-hoc | 每次升级都无法保持，需重新授权 |
| 未签名 → 未签名 | 每次升级都需重新授权 |

首次从旧 ad-hoc 版本切换到签名版本后，在每个端点执行一次：

1. 打开“系统设置 → 隐私与安全性 → 完全磁盘访问权限”。
2. 如果 `/opt/axivow/axivow-agent` 已在列表中且开关是开的，先移除再重新添加；旧条目绑定的是旧二进制 cdhash，可能显示开启但实际不匹配。
3. 重启服务：

```bash
sudo launchctl bootout system/com.axivow.agent 2>/dev/null || true
sudo launchctl bootstrap system /Library/LaunchDaemons/com.axivow.agent.plist
```

4. 确认日志：

```bash
grep full_disk_access /var/log/axivow-agent.log | tail -3
```

出现 `full_disk_access_granted` 即完成。

后续同证书升级后执行：

```bash
/opt/axivow/axivow-agent version
codesign -d -r- /opt/axivow/axivow-agent
grep full_disk_access /var/log/axivow-agent.log | tail -1
```

期望：版本号更新，指定要求仍是同一个 `certificate root = H"<证书 SHA-1>"`，日志仍为 `full_disk_access_granted`。

全量推送前，先在一个端点完成“首次重授权 + 再升级一次”的验收，再灰度、全量。所有端点第一次从 ad-hoc 切到签名版都需要重新授权一次；之后同一证书的升级不再需要。

> macOS 27 上禁止原地 `cp` 覆盖已签名可执行文件（同一 inode），实测会导致进程以 `OS_REASON_CODESIGNING` 被 SIGKILL。升级必须写入临时文件后用 `mv` 原子替换；安装脚本和 Agent 自更新已按此实现。

## 五、验收清单

### 5.1 首次部署

- [ ] `/opt/Axivow` 代码版本正确，Docker Compose 四服务运行中。
- [ ] `curl -fsS http://127.0.0.1/api/v1/health` 返回正常（不是 `/healthz`）。
- [ ] 浏览器可通过 HTTPS 域名登录，登录 Cookie 正常回传（启用 `--secure-cookies` 时）。
- [ ] 全新数据库首次登录完成强制改密；已有数据库沿用原账号。
- [ ] `deployments/docker/secrets/`、`axivow_install_state`、`axivow_models_config`（以及使用控制台上传时的 `axivow_release_uploads`）已备份到受控位置。
- [ ] 控制台「注册并安装 Agent」命令可生成；测试 VM 安装后端点显示 `online`。
- [ ] 已完成一次 `backup-control-plane.sh` 备份并校验 `.sha256`。

### 5.2 日常更新

- [ ] 更新前执行 `backup-control-plane.sh`，确认备份文件存在且校验通过。
- [ ] 使用与首次部署相同的完整参数重新执行 `deploy-local.sh`（或确认升级脚本已保留运行时配置与可选服务），更新后健康检查通过、四服务 running；启用 Gateway/沙箱时对应服务也正常。
- [ ] 新 Agent 版本号大于旧版本，发布索引中 darwin `signing_identity` 为预期身份。
- [ ] 升级计划/手动升级端点的 target 达到 `verified`，端点版本正确。
- [ ] 同证书升级后 macOS 端点 FDA 日志仍为 `full_disk_access_granted`，无需重新授权。

### 5.3 签名制品

- [ ] darwin 制品的 `codesign -d -r-` 为证书型要求，不是 `cdhash`。
- [ ] 三种场景的环境变量与本手册一致，没有在未签名的 shell 中残留签名变量，或反之。
- [ ] 私钥、p12、密码文件和令牌权限 `0600`（公开证书/公钥可 `0644` 或 `0600`），已离线备份，未进入仓库。
- [ ] 首次切换签名身份的端点完成重新授权验收；换证前已评估全部端点重新授权窗口。

## 六、常见问题

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| 控制台看不到新版本 | `AXIVOW_RELEASE_DIR` 未 `export`，制品写到了默认 `agent-releases/`；或同版本条目被根目录旧制品覆盖 | 用 `export AXIVOW_RELEASE_DIR="$PWD/deployments/docker/agent-releases"` 重新打包；检查根目录 `agent-releases/` 是否有旧同版本制品 |
| 端点不升级 | 版本号没有增加；或端点已不低于目标版本 | 使用更高版本号；范围中已达标端点会自动跳过，属预期；检查升级计划 target 状态 |
| 登录后立即掉线 | 纯 HTTP 访问却启用了 `--secure-cookies` | 纯 HTTP 使用 `bash scripts/deploy-local.sh` 重新部署；HTTPS 环境保留 `--secure-cookies` |
| 健康检查看似 200 但 API 不可用 | 请求了 `/healthz`，命中 SPA 回退 | 使用 `/api/v1/health` |
| rcodesign 报 `incorrect password` | p12 使用 OpenSSL 3 默认加密 | 用 `openssl pkcs12 -export -legacy` 重新导出 |
| macOS 报 `Invalid Key Usage for policy` | 证书缺少 Code Signing EKU | 重新生成带 `extendedKeyUsage=critical,codeSigning` 的证书 |
| rcodesign 签名校验失败 | p12 含 CA 证书链 | 改用单证书自签名 p12 |
| 签名制品在 macOS 27 启动即被杀 | 自签名证书使用了 `Developer ID Application:` 前缀触发 hardened runtime | 自签名身份名不要使用该前缀 |
| 升级后 FDA 仍 denied | 首次从 ad-hoc 切换、换过证书，或制品仍是 cdhash | 先核对 `codesign -d -r-`；证书型要求则按 4.6 节重新授权一次 |
| 原地 `cp` 覆盖后进程被杀 | macOS 27 对同 inode 覆盖报 `OS_REASON_CODESIGNING` | 使用安装器或临时文件 + `mv` 原子替换 |
| 升级后证书/ Cookie 配置丢失 | 重部署时漏掉 `--secure-cookies`、`--grpc-tls`、`--with-sandbox` 或 `--with-gateway` 等参数，生成文件被删除或服务被停用 | 用与首次部署相同的完整参数重新执行 `deploy-local.sh` 生成运行时配置 |
| 使用 `compose.production.yaml` 后升级丢了加固参数 | `deploy-local.sh` / `upgrade-control-plane.sh` 不自动加载手工生产覆盖 | 改用显式叠加 `compose.production.yaml` 的 `docker compose` 命令更新，或在脚本升级后重新叠加启动 |

## 七、安全与证书生命周期

- 私钥、p12 和密码文件只放在构建机的受控目录，权限 `0600`；不要提交仓库、同步网盘或复制到运行环境。
- 备份证书和私钥。私钥丢失将无法为现有证书继续签名；证书到期或私钥泄露只能换证，换证会导致所有端点重新授权一次。
- 生产签名身份与自托管运行环境分离；签名机不运行端点业务。
- 不要使用 Developer ID 前缀模拟 Apple 身份；自管证书就用普通名称。
- 升级必须原子替换二进制；安装脚本和 Agent 自更新已使用临时文件 + `mv`，不要改成原地覆盖。
