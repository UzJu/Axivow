# Sandbox Runtime 迁移、升级与回滚

- 日期：2026-12-06
- 状态：流程已落地；**未在真实环境演练**，演练记录见 [sandbox-rollback-drill.md](sandbox-rollback-drill.md)。
- 适用组件：`axivow-sandbox-manager`、`axivow-sandbox-worker`、`axivow-egress-gateway`；Backend API/Worker 与其版本一起升级。

## 1. 升级前检查

1. 备份 PostgreSQL，尤其是 `sandbox` schema 与 `sandbox_tasks`、`sandbox_runs`。
2. 确认目标版本二进制与配置已归档：Manager、Worker、Egress Gateway 必须成套，不能混用版本。
3. runc 节点执行 `preflight.sh --profile runc`；Kata 节点执行 `--profile all`，确认 `/dev/kvm`、Kata runtime 注册与自检容器通过。
4. 确认 Manager/Worker `/healthz` 可达（需 mTLS 客户端证书）。
5. 记录当前 `sandbox` schema 版本与镜像 digest。

## 2. 升级步骤

1. 停止新建 Sandbox 任务，等待 `sandbox_tasks` 与 `sandbox.sandboxes` 中非终态记录排空。Session/Persistent 的 `stopped` 仍属非终态，需要显式销毁或确认保留。
2. 停止 Worker，再停止 Manager，最后按需停止 Egress Gateway。
3. 替换二进制与配置，保持证书、`workspace_root`、`egress_network`/`egress_proxy` 不变。
4. 启动 Manager，确认 `/healthz`。
5. 启动 Worker，确认注册、心跳与 runtime 能力。
6. 启动 Egress Gateway（如启用），确认策略查询可用。
7. 提交一次最小 Sandbox 任务，确认执行记录、生命周期与网络事件落库。

## 3. 回滚

回滚前提：上一发布版本的三个二进制齐全、可执行；数据库已备份；没有非终态 Sandbox。

```bash
scripts/sandbox-rollback-check.sh \
  --previous-release /opt/axivow/previous \
  --psql-dsn "postgres://axivow@db:5432/axivow" \
  --ca-file /etc/axivow/tls/ca.pem \
  --cert-file /etc/axivow/tls/rollback.pem \
  --key-file /etc/axivow/tls/rollback-key.pem
```

脚本输出 JSON，退出码 0 表示 `safe_to_rollback`，3 表示 `blocked` 或 `inconsistent`。健康检查缺少客户端证书时结果为 false，结论不会是安全。可用 `--require-gateway` 要求本地归档也包含 Egress Gateway 二进制。

回滚步骤：

1. 确认脚本结论为 `safe_to_rollback`。
2. 停止 Worker、Manager、Gateway。
3. 还原上一版本二进制与配置。
4. 先启动 Manager，再启动 Worker，最后启动 Gateway。
5. 验证一次最小任务与 Egress 策略查询。

## 4. 数据兼容

- `sandbox` schema 只做向前迁移；当前迁移为 `00123_sandbox_runtime.sql`。
- 回滚版本必须能读取当前 schema；不兼容变更必须单独制定迁移计划，不能靠删表回滚。
- 不得把 `sandbox` schema 删除作为回滚手段；不得恢复到已删除的 `axivow-sandbox-runner` 或 `sandbox.executor`。
- 请求的 `kata` 不可用时直接失败，不得静默降级为 `runc`。

## 5. 横向扩容

新 Worker 节点按 runc 或 Kata profile 准备，使用相同 Worker 版本、不同 `worker_id` 与 `advertise_url`，启动后自动注册并心跳；Manager 自动纳入调度，Backend 配置不变。容量为在线 Worker `max_sandboxes` 之和。

## 6. 回滚检查脚本的边界

`scripts/sandbox-rollback-check.sh` 只做本地只读检查：进程、mTLS 健康、队列/沙箱是否排空、上一版本二进制是否存在。它不执行回滚、不修改数据库、不验证业务功能。脚本结论不能替代演练记录与变更审批。
