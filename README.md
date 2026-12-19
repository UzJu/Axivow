<div align="center">

[中文](README.md) · [English](README.en.md)

<img src="frontend/public/logo-mark.webp" width="88" alt="Axivow">

# Axivow

### 开源自托管的 AIDR（AI Detection & Response）平台

**保护 AI Agent、Skill、MCP 集成与 Prompt：AI BOM 资产发现、Skill/MCP 安全检测、运行时策略执行、AI Gateway DLP 与审计治理，一个 Control Plane 从开发管到生产。**

Axivow is a unified, self-hosted AI security platform (AIDR) designed to protect agents, skills, MCP integrations, and prompts.

### 🌐 官网 · 47 秒演示：**[axivow.io](https://axivow.io)**

[![GitHub stars](https://img.shields.io/github/stars/UzJu/Axivow?style=social&label=Star)](https://github.com/UzJu/Axivow/stargazers)
[![Release](https://img.shields.io/github/v/release/UzJu/Axivow?color=green)](https://github.com/UzJu/Axivow/releases)
[![License](https://img.shields.io/badge/license-MIT-green.svg)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.26.11-00ADD8?logo=go&logoColor=white)](go.mod)
[![Node.js](https://img.shields.io/badge/Node.js-%E2%89%A5%2022-339933?logo=node.js&logoColor=white)](frontend/package.json)
[![Docker Compose](https://img.shields.io/badge/Docker%20Compose-v2-2496ED?logo=docker&logoColor=white)](deployments/docker/compose.yaml)
[![Agent](https://img.shields.io/badge/Agent-macOS%20%7C%20Windows%20%7C%20Linux-lightgrey)](#支持的产品)

**[30 秒看懂](#30-秒看懂) · [界面预览](#界面预览) · [核心能力](#核心能力) · [快速开始](#快速开始) · [部署](#部署) · [架构](#架构) · [文档](#文档) · [FAQ](#faq)**

</div>

## 30 秒看懂

AI 编码 Agent（Claude Code、Codex、Cursor 等）能读写文件、执行命令、调用 MCP 工具与 Skill，但默认没有统一的安全边界。Axivow 由三部分组成：

- **端点 Agent**：通过各产品原生 Hook / Mods 采集事件，在本机同步放行或阻断，并向 Control Plane 上报。
- **Control Plane**：AI BOM 资产发现、Skill/MCP 检测、运行时会话回放与告警、策略管理、审计；Web 控制台可下钻到原始证据。
- **AI Security Gateway（可选）**：对实际经过网关的模型请求/响应做完整 DLP，覆盖端点看不到的流量。

```bash
git clone https://github.com/UzJu/Axivow.git axivow && cd axivow
bash scripts/deploy-local.sh   # 需要 Docker Engine + Compose v2；启动后访问 http://localhost
```

> 首次登录 `admin / 123456`（登录后强制改密）。看不到的字段标记为未知，策略下发、网关确认与端点实际执行分开记录。

## 演示

![Axivow 控制台演示](docs/product/screenshots/2026-12/axivow-demo.gif)

▶ [47 秒产品视频](https://axivow.io/axivow-intro.mp4) · [官网交互式演示](https://axivow.io/#demo) · [产品功能展示（含全部截图）](docs/product/axivow-product-guide.md)

## 为什么选择 Axivow

AI Agent 正在接管开发与运维，但 Agent、Skill、MCP 与 Prompt 缺少统一的安全边界。Axivow 把这些组件的发现、评估、运行时防护与治理放进同一个 Control Plane，同时保留每个产品原生的接入方式。

- **统一 Control Plane** — 资产、会话、事件、策略、DLP 与审计使用通用领域模型；首批适配 Claude Code，同时支持 Codex、Cursor、Cline、Kilo Code、OpenClaw、Qoder、WorkBuddy、Hermes、DeepSeek Harness。
- **端点与网关双层防护** — 端点 Agent 采集运行时事件并执行策略；AI Security Gateway 对经过它的模型请求/响应执行完整 DLP，控制台明确展示各自的可见范围。
- **覆盖缺口如实呈现** — 不可见字段标记为未知/未检查；策略下发、网关确认与端点实际执行分别记录，只有端点实际执行结果才表述为阻断成功。
- **可治理的评估链路** — Skill 静态与 AI 检测、沙箱运行证据（runc 或 Kata）绑定内容哈希，人工复核与审计贯通。
- **自托管优先** — Docker Compose 一键拉起 Control Plane；服务配置全部为严格校验的 YAML，密钥只通过受控 Secret 文件引用。

## 界面预览

<table>
<tr>
<td align="center" width="50%"><img src="docs/product/screenshots/2026-12/02-overview.jpg" alt="安全概览" width="420"><br>安全概览</td>
<td align="center" width="50%"><img src="docs/product/screenshots/2026-12/04-assets.jpg" alt="AI Agent 资产" width="420"><br>AI Agent 资产（AI BOM）</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/08-runtime-sessions.jpg" alt="运行时会话回放" width="420"><br>运行时会话回放</td>
<td align="center"><img src="docs/product/screenshots/2026-12/09-runtime-alerts.jpg" alt="运行时告警" width="420"><br>运行时告警</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/18-protection-sensitive-data.jpg" alt="敏感信息防护" width="420"><br>敏感信息防护</td>
<td align="center"><img src="docs/product/screenshots/2026-12/19-protection-runtime.jpg" alt="运行时 AI 研判" width="420"><br>运行时 AI 研判</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/10b-data-event-evidence.jpg" alt="敏感数据事件" width="420"><br>敏感数据事件</td>
<td align="center"><img src="docs/product/screenshots/2026-12/14-detection-mcp.jpg" alt="MCP 安全检测" width="420"><br>MCP 安全检测</td>
</tr>
<tr>
<td align="center"><img src="docs/product/screenshots/2026-12/13-detection-skills.jpg" alt="Skill 安全检测" width="420"><br>Skill 安全检测</td>
<td align="center"><img src="docs/product/screenshots/2026-12/21-gateway-apps.jpg" alt="AI Gateway" width="420"><br>AI Security Gateway</td>
</tr>
</table>

更多页面级截图与说明见[产品功能展示](docs/product/axivow-product-guide.md)。

## 核心能力

| 能力 | 说明 | 控制台入口 |
| --- | --- | --- |
| 安全概览 | 汇总 AI Agent 资产、风险、运行中会话、评估任务与待处理响应，所有卡片可下钻 | `/overview` |
| AI BOM | 终端、Agent 发布、AI Agent、Skill、MCP 与 AI 模型六类资产的发现、归属与风险治理 | `/inventory` |
| 运行时安全 | 会话回放、告警、敏感数据事件、可观测性与响应动作 | `/runtime` |
| 安全检测 | Skill 与 MCP 检测、静态/AI 阶段、沙箱运行时与证据 | `/detection` |
| 安全防护 | 敏感信息识别、运行时 AI 研判、模型访问控制 | `/protection` |
| AI Gateway | 模型流量接入、路由、请求记录、可观测与用量；可选独立部署 | `/gateway` |
| 系统管理 | 用户与角色、OpenAPI 密钥、系统配置、审计日志 | `/system` |

## 支持的产品

| Agent 产品 | 接入方式 |
| --- | --- |
| Claude Code | Settings Hooks + Mods 插件 |
| Codex | `hooks.json` |
| Cursor | `hooks.json` |
| Cline | 文件式 Hook 脚本 |
| Kilo Code | 插件 / Hook 接入 |
| OpenClaw | 插件与版本能力协商 |
| Qoder、WorkBuddy、Hermes | 产品 adapter |
| DeepSeek Harness | 产品 adapter |

逐产品、逐事件的能力与验证范围以 [agent/README.md](agent/README.md) 和对应 adapter 文档为准。Claude Code 是首批适配产品；通用策略、资产与事件核心通过 adapter 与具体产品解耦，可扩展到其他 Agent 产品。

## 快速开始

### 一键部署（推荐）

前置要求：Docker Engine + Docker Compose v2、`openssl`、`curl`。在 Debian/Ubuntu 上脚本会自动检查并用 apt 安装缺失依赖（含打包 Agent 时的 Go 1.26.11），也可用 `--no-install-deps` 关闭自动安装、`--check-deps` 只检查。

```bash
git clone https://github.com/UzJu/Axivow.git axivow
cd axivow

bash scripts/deploy-local.sh        # 或 make deploy-local
```

脚本会自动完成：

1. 生成缺失的 secret（数据库密码、策略签名私钥），已存在的文件不会覆盖；
2. 构建并启动 `web`、`api`、`worker`、`postgres`；
3. 等待 API 健康检查通过后输出控制台地址。

启动后访问 <strong>http://localhost</strong>（80 端口）。全新数据卷首次登录使用 `admin / 123456`，登录后强制修改密码；已有数据卷请使用既有管理员账号。

| 服务 | 宿主机端口 | 说明 |
| --- | --- | --- |
| `web` | `80` → 容器 `8080` | 控制台入口（NGINX），管理 API 同源反代 |
| `api` | `9443` | Agent gRPC（每 Agent Bearer 令牌认证） |
| `postgres` | 不发布 | 仅 Compose 内部网络可用 |
| `gateway`（可选） | `8443` | 叠加 `compose.gateway.yaml` 时存在 |

停止部署（保留数据卷）：

```bash
bash scripts/deploy-local.sh --down
```

脚本默认会自动同步仓库根目录 `agent-releases/` 的最新本地构建（没有制品时自动构建）；还支持 `--project NAME`、`--with-agent`（强制从源码构建全平台 Agent 制品）、`--with-gateway`（启用可选 Gateway）、`--with-sandbox`（启用单机 Skill 沙箱）、`--agent-bundle PATH`（导入已构建的发布包）、`--agent-version VER`、`--grpc-tls`（证书在代理终止，安装脚本为 Agent 生成 TLS 配置）、`--secure-cookies`（经 HTTPS 访问控制台）。后续更新需保持与首次部署相同的参数，完整说明见 [deployments/docker/README.md](deployments/docker/README.md)。

> 默认 Compose 面向本机或受控内网，使用明文 HTTP/gRPC。对外暴露时必须由 CLB/前置代理终止 TLS：使用 `--grpc-tls --secure-cookies` 生成对应配置；证书与私钥由 CLB/前置代理管理。

### 安装端点 Agent

控制台「AI BOM → 终端 → 注册并安装 Agent」会选择组织或部门并读取对应安装密钥，生成内嵌密钥的安装命令：

```bash
curl -fsSL http://localhost/api/v1/install/agent.sh | sudo sh -s -- --install-key <安装密钥>
```

默认一键部署会自动同步最新 Agent 制品（本机 `agent-releases/` 的构建；没有任何制品时自动构建），安装命令直接可用。也可用 `deploy-local.sh --with-agent` 强制重建、`--agent-bundle` 导入发布包，或在控制台上传发布包。制品是公开只读资源；安装密钥等同批量接入凭据，只从控制台复制到目标机执行或由脚本隐藏回显读取，不进入 URL 或环境变量；以 `--install-key`/`-InstallKey` 传入时会出现在命令行、shell 历史和进程列表中，共享机器请改用隐藏输入或 `--enrollment-code-file`（0400/0600 文件）。

> **macOS 生产环境必须使用稳定证书签名**：未签名的 ad-hoc 制品在每次升级后都会丢失“完全磁盘访问权限”，用户必须重新授权。证书生成、rcodesign/macOS 本机自签名/未签名打包、发布到控制台以及首次迁移的授权步骤见 [部署与维护手册](docs/operations/production-deployment.md)。首次从旧版本切换到签名版本时仍需重新授权一次；之后同一证书签名的升级不再需要。

### 本地开发

前置要求：Go 1.26.11、Node.js ≥ 22（npm）。本地开发固定端口为 Backend HTTP `8080`、Agent gRPC `9444`、控制台 `8000`。

```bash
make frontend-install        # 首次安装前端依赖（npm ci）
make build                   # 构建 Agent、Backend、Worker 和前端

cd frontend && npm run dev   # 开发服务器 http://localhost:8000；npm start 启用 Pro mock
go run ./agent/cmd/axivow-agent --config configs/agent.yaml
go run ./backend/cmd/axivow-backend --config configs/backend.yaml
```

## 部署

- **本地 / 受控内网**：使用上文一键脚本，控制台 `http://localhost`。
- **生产**：推荐域名 → CLB/反向代理（HTTPS 终止）→ `web:80`；Agent gRPC `9443` 推荐由代理终止 TLS 后明文回源，部署时加 `--grpc-tls`（证书由代理管理）。若代理只能 TCP 透传 9443，需手工在 `deployments/docker/backend.yaml` 启用 `grpc_tls` 并把证书放入 `deployments/docker/secrets/`，部署脚本不生成该证书配置。安全组只允许负载均衡访问 `80`/`9443`；NGINX 会透传 `X-Forwarded-Proto`，安装命令据此生成 `https://<域名>`。
- **Linux secret 权限**：API/Worker 以 distroless nonroot（uid `65532`）运行，bind mount 的 secret 需 `chown -R 65532:65532 deployments/docker/secrets`。
- **可选 Gateway**：`bash scripts/deploy-local.sh --with-gateway` 会生成 `gateway-control-token`、导出 `bundle.pub` 并随 Control Plane 一起启动 Gateway。手动叠加时：

  ```bash
  docker compose -p axivow -f deployments/docker/compose.yaml \
    -f deployments/docker/compose.gateway.yaml --profile gateway up -d gateway
  ```

  手动启动前需按 [deployments/docker/README.md](deployments/docker/README.md) 的 Gateway 一节准备 `gateway-control-token`、`bundle.pub` 等 secret。
- **生产加固**：叠加 [`compose.production.yaml`](deployments/docker/compose.production.yaml)，为 api/worker 启用 `no-new-privileges` 与 `cap_drop: ALL`，为 web 启用 `no-new-privileges`，并统一日志轮转。`deploy-local.sh` / `upgrade-control-plane.sh` 不会自动加载该文件，启用后需显式保留：

  ```bash
  docker compose -p axivow -f deployments/docker/compose.yaml \
    -f deployments/docker/compose.production.yaml up -d
  ```
- **备份与升级**：

  ```bash
  bash scripts/backup-control-plane.sh     # pg_dump 自定义格式，默认写入 out/backups
  bash scripts/upgrade-control-plane.sh    # 备份后重建并重启，检查服务状态
  ```

  恢复使用 `scripts/restore-control-plane.sh --file <备份>`；`deployments/docker/secrets/`、`install_state`、`models_config` 与使用控制台上传发布包时的 `release_uploads` 卷需按部署文档单独备份。`--secure-cookies`/`--grpc-tls`/`--with-sandbox` 会生成运行时配置，升级脚本会自动加载 `deployments/docker/compose.runtime.yaml` 并检测已启用的 Gateway/单机 Skill 沙箱 Runner；若该文件不存在、需调整参数或改了 Skill 评估镜像 `Dockerfile.eval`，请用首次部署的完整参数重新执行 `bash scripts/deploy-local.sh --secure-cookies`（或实际启用的参数组合）。升级脚本不自动加载手工 `compose.production.yaml`。完整步骤见[部署与维护手册](docs/operations/production-deployment.md)。
- **不可信评测**：Sandbox Manager/Worker 部署在独立隔离节点（默认 runc，可显式选择 Kata），不在 Control Plane Compose 内，见 [Sandbox Runtime 运维手册](docs/operations/sandbox-runtime.md)。

生产发布前仍需按发布流水线锁定镜像 digest（后端镜像需由发布仓库提供 digest 引用）；TLS、备份/回滚与升级验收的完整拓扑、端口边界与 Secret 流程见[自托管容器部署架构](docs/architecture/deployment.md)。

## 架构

```text
端点 Agent（macOS / Windows / Linux 原生服务）
  ├─ 每用户 helper（本机回环 HTTP，Hook 同步决策）
  ├─ 产品 adapter（Claude Code / Codex / Cursor / …）
  ├─ 本地状态（加密事件队列、身份、健康快照）
  └─ gRPC 控制流（事件上报、ACK、策略/命令下发）
        │
Backend Control Plane（Go）
  ├─ REST API（浏览器控制台）
  ├─ Agent gRPC（注册、事件流、策略分发、升级、同步研判）
  ├─ Worker（异步评估、研判、清理等任务）
  ├─ Gateway（模型请求/响应安全代理，可选）
  └─ PostgreSQL（元数据、事件、策略、审计）
        │
Sandbox Manager / Worker（独立隔离节点）
  ├─ Manager：生命周期、调度、心跳对账
  └─ Worker：runc 容器或 Kata 微虚拟机；默认无网络
        │
Web Console（React + Ant Design Pro）
```

Agent 与 Backend 独立运行、构建和发布，只通过 `api/` 中的版本化协议协作；Axivow 自有服务的配置来源唯一：严格校验的 YAML。

## 项目结构

```text
Axivow/
├── agent/          # 端点 Agent：adapter、发现、运行时、事件上报、平台探针
├── backend/        # Control Plane：REST API、Agent gRPC、Worker、Gateway、存储
├── api/            # 版本化协议：Protobuf/gRPC、OpenAPI、共享事件 Schema
├── frontend/       # Ant Design Pro 6 控制台（Umi Max + antd 6）
├── deployments/    # 自托管 Docker Compose 部署定义与部署配置
├── configs/        # 本地开发配置样例
├── docs/           # 产品、架构、设计、运维与前端文档
├── scripts/        # 构建、打包、部署与验证脚本
└── test/           # Agent-Backend/Gateway/Assessment 集成验证
```

模块边界与开发约定见 [CLAUDE.md](CLAUDE.md)、[agent/CLAUDE.md](agent/CLAUDE.md)、[backend/CLAUDE.md](backend/CLAUDE.md)、[frontend/CLAUDE.md](frontend/CLAUDE.md)。

## 文档

| 文档 | 内容 |
| --- | --- |
| [技术博客](https://axivow.io/blog/) | 发布公告与技术深挖：AIDR 定位、Hook 同步策略、覆盖缺口、Gateway DLP 与沙箱 |
| [文档总索引](docs/README.md) | docs 目录总入口：产品、架构、设计、运维、性能与计划 |
| [产品功能展示](docs/product/axivow-product-guide.md) | 带 2026-12 真实控制台截图的页面级功能展示 |
| [管理员操作手册](docs/product/axivow-admin-guide.md) | 按任务组织的控制台操作、端点接入、检测处置、Gateway 与日常巡检 |
| [Agent 升级计划操作与运维](docs/operations/agent-rollout.md) | 控制台创建向导、批次自动推进、暂停/中止/计划级回滚、状态与排障 |
| [产品文档索引](docs/product/README.md) | 产品说明、操作手册与性能报告 |
| [性能报告](docs/product/axivow-performance-report.md) | 容量压测与 24h soak 结果 |
| [自托管容器部署架构](docs/architecture/deployment.md) | 拓扑、镜像基线、网络、Secret、升级与备份 |
| [部署与维护手册](docs/operations/production-deployment.md) | 从零首次部署、日常更新/备份/恢复、Agent 签名场景（未签名、macOS 本机自签名、rcodesign）与 macOS FDA 授权 |
| [Docker 部署操作](deployments/docker/README.md) | 一键脚本、端口、CLB 拓扑、Agent 制品与 Gateway |
| [Agent 人工验收](docs/operations/agent-manual-test.md) | 三平台安装、权限、升级/卸载与探针行为 |
| [Gateway 运维](docs/operations/gateway-runbook.md) | Bundle/LKG、凭证与 KEK 运维 |
| [Sandbox Runtime 运维](docs/operations/sandbox-runtime.md) | 节点准备、故障处理、升级与扩容 |
| [开发协作流程](docs/architecture/development-workflow.md) | 文件所有权、接口先行与集成约定 |

## 安全说明

- Axivow 自有服务的业务配置全部来自严格校验的 YAML；环境变量、`.env` 与 Compose `environment:` 仅用于第三方组件；真实 secret 通过受控 Secret 文件引用，版本库只保存占位示例。
- 不要将 `80`、`9443` 直接暴露到公网：`80` 可被绕过协议校验伪造 `X-Forwarded-Proto`，`9443` 明文部署需在边界终止 TLS。
- Agent/Probe 无法观察的字段标记为未知或覆盖缺口；策略下发成功、Gateway 确认与端点实际执行分别记录，只有端点实际执行结果才表述为阻断成功。
- Skill、Prompt、Agent 名称、工具参数与事件正文均视为不可信内容；不可信代码只在具备隔离、资源限制与清理机制的沙箱中执行。

## FAQ

<details>
<summary><b>启动时提示端口被占用</b></summary>

`deploy-local.sh` 会在构建前检查 `80` 与 `9443`。先停止占用端口的容器；如果占用者是另一个 Compose 项目，可用 `--project NAME` 指定独立项目名。

</details>

<details>
<summary><b>登录失败 / 忘记密码</b></summary>

全新数据卷首次登录为 `admin / 123456`，登录后强制改密；已有数据卷请使用既有管理员账号。连续 5 次失败会触发登录限流（10 分钟窗口，锁定 15 分钟），等待窗口结束或由其他管理员处理，不要直接改数据库里的密码。

</details>

<details>
<summary><b>控制台提示“尚未发布 Agent 制品”</b></summary>

重新执行 `bash scripts/deploy-local.sh` 会默认自动同步仓库根目录 `agent-releases/` 的最新构建；`--with-agent` 强制从源码重建全平台制品，`--agent-bundle PATH` 导入发布包，也可以在控制台“上传发布包”；同一 version/os/arch 的制品会覆盖旧条目。

</details>

<details>
<summary><b>Linux 上 API 启动失败，日志提示读取 secret 失败</b></summary>

API/Worker 以 uid `65532` 运行，bind mount 会保留宿主机属主：

```bash
sudo chown -R 65532:65532 deployments/docker/secrets
sudo chmod 600 deployments/docker/secrets/postgres-password deployments/docker/secrets/policy-signing-key.pem
```

</details>

<details>
<summary><b>部署脚本显示完成后如何确认服务状态</b></summary>

脚本通过 `http://localhost/api/v1/health` 等待 API 就绪，并在结束前检查 `api`、`worker`、`web`、`postgres` 四个容器均处于 running；任一服务反复重启会直接报错并提示查看日志。健康端点只表示 API 进程存活，数据库与 Agent 链路仍需按部署文档验收。日常排查使用 `docker compose -p axivow ps` 与 `docker compose -p axivow logs -f api worker`。

</details>

<details>
<summary><b>Gateway 启动后 <code>/readyz</code> 持续 503</b></summary>

Gateway 需要从 Backend 拉取签名 Bundle。检查 `deployments/docker/secrets/gateway-control-token` 与 Backend 的 `gateway.token_file` 是否一致、`bundle.pub` 是否由 `policy-signing-key.pem` 导出，以及 Backend 是否已完成策略发布。缺少 Bundle 时不要把它当作 Gateway 已可用。

</details>

## 技术栈

### 前端（Console）
- React 19 + TypeScript
- Ant Design Pro 6 / Umi Max 4（`@umijs/max`）
- Ant Design 6 + ProComponents 3 + Ant Design X 2
- TanStack Query 5
- Tailwind CSS 4
- React Bits（GridScan 视觉组件，源码移植，见 [THIRD_PARTY_NOTICES](frontend/THIRD_PARTY_NOTICES.md)）
- d3、@xyflow/react、@ant-design/plots（图表、关系图与拓扑）
- Biome、Vitest、Playwright（Lint、单元与端到端测试）

### 后端与数据
- Go 1.26.11：gRPC/Protobuf、pgx/v5、goose、tree-sitter
- PostgreSQL 18
- Docker Engine + Compose v2
- Nginx Unprivileged（Console 静态资源与反向代理）

### 端点 Agent
- Go 原生服务（macOS / Windows / Linux）

## 参与贡献

- 如果 Axivow 对你有帮助，欢迎给仓库点一个 **Star**，让更多团队看到它。
- 遇到问题或有功能建议：提交 Issue；安全漏洞请按 [SECURITY.md](.github/SECURITY.md) 私密报告。
- 参与开发前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md) 与 [开发协作流程](docs/architecture/development-workflow.md)。

## 许可证

Axivow 以 [MIT](LICENSE) 许可证发布（© 2026 Axivow）。`frontend/src/components/GridScan/` 移植自 React Bits，按 MIT + Commons Clause License Condition v1.0（Copyright (c) 2026 David Haz）单独授权。第三方组件的来源与许可见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
