# 配置样例

Axivow 所有运行时配置统一使用 YAML。当前样例包括 `agent.yaml`、`backend.yaml`、`gateway.yaml`、`models.yaml`、`sandbox-manager.yaml`、`sandbox-worker.yaml` 和 `egress-gateway.yaml`；`secrets/` 存放本地开发使用的受控 Secret 文件（不提交密钥原文）。Docker Compose 编排位于 `../deployments/docker/`：`compose.yaml` 定义 web/api/worker/postgres，可选 `compose.gateway.yaml` 以 `gateway` profile 启动 AI Gateway。

此约束适用于 Axivow 自有进程。第三方容器（如 NGINX、PostgreSQL）可使用其原生配置格式，并以固定只读文件维护；不得用环境变量向 Axivow 进程注入或覆盖配置。部署及 Secret 边界见[容器部署架构](../docs/architecture/deployment.md)。

- 配置必须通过明确的 YAML 文件路径加载；禁止从环境变量读取配置，也禁止用环境变量覆盖 YAML 值。
- CLI 参数只可指定配置文件路径或执行操作，不可用参数散装覆盖业务配置字段。
- 不支持 `${ENV_VAR}` 等环境变量插值。配置需要敏感凭据时只保存外部 Secret 文件/受控凭证存储的引用，不把密钥原文放进 YAML。
- 每个服务启动时校验 YAML 格式、未知字段、必填项和字段范围；错误需包含配置文件路径及字段名，不打印秘密值。
- 提交安全的默认配置样例，不提交真实令牌、密钥、Skill 原文或用户数据。

本地入口示例（从仓库根目录执行）：

```sh
go run ./agent/cmd/axivow-agent --config configs/agent.yaml
go run ./backend/cmd/axivow-backend --config configs/backend.yaml
```
