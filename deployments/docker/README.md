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
