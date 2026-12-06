# Sandbox Runtime 回滚演练记录

- 状态：**未执行**
- 日期：未执行
- 环境：未执行
- 操作人：未执行
- 版本对：未执行（上一发布版本 → 当前版本）
- 相关流程：[sandbox-migration-rollback.md](sandbox-migration-rollback.md)

## 演练步骤与结果

| 步骤 | 命令 | 结果 | 耗时 |
| --- | --- | --- | --- |
| 排空队列与 Sandbox | `psql ...` 查询非终态记录 | 未执行 | |
| 检查回滚条件 | `scripts/sandbox-rollback-check.sh --previous-release ... --psql-dsn ... --ca-file ...` | 未执行 | |
| 停止 Worker/Manager/Gateway | `systemctl stop ...` | 未执行 | |
| 还原上一版本二进制 | 复制归档并校验版本 | 未执行 | |
| 启动 Manager | `systemctl start axivow-sandbox-manager` | 未执行 | |
| 启动 Worker | `systemctl start axivow-sandbox-worker` | 未执行 | |
| 启动 Gateway | `systemctl start axivow-egress-gateway` | 未执行 | |
| 验证任务与策略 | 创建最小 Sandbox、检查执行记录与 `sandbox_network_events` | 未执行 | |

## 发现的问题

未执行。

## 结论

未执行，不能判定可回滚。完成演练后填写实际时间、命令输出摘要与问题项，不得补填推测结果。
