# 开发脚本

存放可重复执行的本地开发、代码生成和打包脚本。脚本应在失败时返回非零状态。

- `deploy-local.sh`：本地一键部署 Control Plane（生成缺失 secret → `docker compose up --build` → 健康检查），可选 `--with-agent` 打包当前平台 Agent 制品。
