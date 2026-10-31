# Axivow 自托管部署

本目录提供 Control Plane 的 Docker Compose 自托管骨架：`web`（静态控制台 + NGINX）、`api`（Backend API）、`postgres`（PostgreSQL 18）。首阶段不含 Gateway 服务；Skill 沙箱 runner 是独立 Linux 主机（gVisor `runsc`），不在此 Compose 中。

## 启动

```bash
cd deployments/docker
cp secrets/postgres-password.example secrets/postgres-password
# 填入自托管数据库密码（与 postgres 容器一致）
docker compose up -d --build
```

启动后首次访问 `http://localhost:8081`，用 `admin / 123456` 登录，首次登录强制改密。

## 安装 Agent（一条命令）

控制台「资产与端点 → 端点 → 注册并安装 Agent」会生成一次性注册码并显示：

```bash
curl -fsSL https://<control-plane>/api/v1/install/agent.sh | sudo sh
```

Windows（管理员 PowerShell）：

```powershell
irm https://<control-plane>/api/v1/install/agent.ps1 | iex
```

脚本会检测系统/架构，下载已发布制品并校验 SHA-256，安装二进制、配置与系统服务，
然后提示粘贴一次性注册码完成注册。制品是公开只读资源；注册码只从终端读取，
不进入 URL、环境变量或命令行参数。注册成功后平台为该 Agent 生成独立令牌，
由 Agent 保存在端点本机身份目录（0600），控制台不回显。

发布制品由发布流水线生成并放入 `deployments/docker/agent-releases/`：

```bash
AXIVOW_TARGETS="darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64" \
  bash scripts/package-agent.sh <version>
```

> 当前 `scripts/package-agent.sh` 产出 `local-unsigned` 身份。生产发布必须使用签名制品；
> Agent 安装、系统权限、升级/卸载与三平台探针行为需按 `docs/operations/agent-manual-test.md` 人工验收。

## 配置与 secret

- Axivow 进程只读取只读挂载的 YAML（`backend.yaml`）与 secret 文件（`secrets/`），不使用环境变量或 Compose `environment:` 注入配置。
- `postgres` 是第三方组件，使用其原生 `POSTGRES_PASSWORD_FILE` 引导（读同一 secret 文件）。
- 真实 secret 文件不入库；仓库只提交 `*.example`。

## 校验

```bash
docker compose config --quiet   # 校验 Compose 语法
```

## 说明

- 生产部署的 TLS 终止、镜像 digest 锁定、备份/升级/回滚与迁移，按 `docs/architecture/deployment.md` 在发布前完成。
- 端点 Agent 是原生安装程序（macOS/Windows/Linux），不在容器内运行。
