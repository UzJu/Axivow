# Docker 部署

Axivow 自托管容器部署的唯一设计依据是[自托管容器部署架构](../../docs/architecture/deployment.md)。该文档定义 Docker Engine/Compose v2、Web/API/Worker/可选 Gateway/PostgreSQL 服务、应用镜像、隔离评测 runner、配置/Secret、网络、升级和备份流程。

此目录目前尚无 Compose 文件、Dockerfile、数据库初始化器或发行镜像。后续实现必须按架构文档落地，并在 Docker Engine/Compose、PostgreSQL 持久化、升级恢复和 gVisor runner 环境完成部署验证后，才可标记为可部署。
