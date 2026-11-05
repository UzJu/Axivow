# 运行时检测灰度演练（rollout drill）

本目录提供一个可重复执行的 S1–S4 灰度/回滚演练脚本，用于验证当前 e2e Backend 的
rollout 配置、detection-quality、rollout gate、回滚与审计链行为。它只操作 e2e 测试库，
不代表生产灰度已经完成。

## 文件

- `scripts/rollout-drill.sh`：演练入口。
- `test/rollout-drill/seed.sql`：合成 findings/alerts 数据；由脚本参数化执行。
- 本 README：使用说明、断言口径与已观察到的问题。

## 前置条件

- Backend 已运行（默认 `http://127.0.0.1:28080`），数据库为测试库（默认 `axivow_e2e`），
  PostgreSQL 容器为 `axivow-postgres`。
- 迁移版本至少 78（`goose_db_version`，包含 `00078_rollout_arm_buckets.sql`）。
- 测试用户文件第一行用户名、第二行密码；用户需要
  `policies:read`、`policies:draft`、`runtime:judgment_read`、`runtime:read`、`audit:verify`。
- 本机有 `curl`、`jq`、`docker`、`uuidgen`、`awk`；容器内有 `psql`。

脚本拒绝在 `axivow`、`axivow_test` 数据库上运行，也不修改 admin 密码。
脚本不打印密码、Cookie、CSRF 或会话 token；报告中的登录响应已脱敏。

## 用法

```bash
# 没有任何参数时只打印用法并退出 2
./scripts/rollout-drill.sh --backend http://127.0.0.1:28080

# 显式指定测试库
./scripts/rollout-drill.sh \
  --backend http://127.0.0.1:28080 \
  --db-container axivow-postgres \
  --db-name axivow_e2e \
  --user-file /tmp/axivow-e2e/e2e-user.txt

# 保留本次 drill 行，便于手工核对；之后需按报告中的 experiment_id 自行清理
./scripts/rollout-drill.sh --backend http://127.0.0.1:28080 --keep
```

退出码：

- `0`：演练执行完成，且没有阻塞性断言或基础设施错误；产品缺陷记录在报告 `findings` 中。
- `1`：基础设施错误或阻塞性断言失败。
- `2`：用法错误、缺少依赖、容器/数据库不可访问，或拒绝在非 e2e 库运行。

报告写入 `/tmp/rollout-drill-<ts>.json`，包含 `steps`、`assertions`、`findings`、`cleanup`
和 `summary`。默认清理 drill 数据，报告保留。

## 演练步骤

1. 登录并调用 `/api/v1/auth/me` 获取组织、权限和轮换后的 CSRF。
2. 用不重叠 bucket 创建同一 experiment/organization scope 的四个 arm：
   - `control_no_alert`：0-24，`alert_projection=off`
   - `shadow`：25-49，`alert_projection=count_only`
   - `canary`：50-74，`percentage=100`，`alert_projection=on`
   - `primary`：75-99，`alert_projection=on`
3. 验证四行共存、bucket 范围正确；再提交一个与 canary 重叠的 shadow 范围，
   断言返回 409 `rollout_bucket_overlap` 且原行不变。
4. 插入合成数据：每个 arm 2 条 findings（confirmed/false_positive 各 1）；control
   无 alert，shadow 一条 `shadow=true` alert，canary/primary 各一条正常 alert；
   另建第二组织数据验证跨组织隔离。
5. 校验 `GET /api/v1/runtime/detection-quality?experiment=...&arm=...`：
   control alerts=0；shadow/canary/primary 计数与 precision=0.5。
6. 通过告警列表确认 shadow alert 的 `shadow=true`，并确认第二组织告警不可见。
7. 校验 `GET /api/v1/runtime/detection-rollouts/<experiment>/gate`：control 不可提升；
   shadow/canary precision 0.5 低于阈值；primary already_primary；空实验
   `insufficient_data=true`。
8. 回滚：对同一个 canary arm 行做同 arm upsert，保持 scope/bucket 不变，
   `percentage=0`、`alert_projection=count_only`；验证仍只有 1 行 canary 且该行不再
   满足执行条件。
9. 校验 `GET /api/v1/audit/verify`，并分别检查 rollout 变更在
   `audit_records`（`/api/v1/audit`，action `runtime.detection_rollout.upsert`）与
   `audit_events`（`/api/v1/audit/events`，action `runtime.rollout.upsert`）中的落点。
10. 默认按 `experiment_id` 和本次生成的固定 ID 清理 drill 行。

## 分桶与 percentage 语义

- `bucket_start`/`bucket_end` 是包含端点的 0-99 稳定分桶范围；同一 experiment/scope
  下不同 arm 的范围不能重叠，重叠返回 409。
- `percentage` 是**全局** bucket 阈值（`bucket < percentage`），不是相对 arm 范围的
  百分比。canary 范围从 50 开始时，`percentage=25` 永不执行。演练因此使用
  `percentage=100`；API 当前不会因为这种“死配置”拒绝或警告。

## 当前实现下观察到的关键问题（2026-11-05，迁移 78 后）

1. **canary percentage 与 bucket 范围语义不直观（中）**
   `percentage` 是全局阈值而非相对范围。`bucket_start=50, bucket_end=74,
   percentage=25` 的 canary 配置合法但永不执行，创建 API 不校验也不提示。
2. **回滚只到配置层，不能证明端点停止执行（中）**
   回滚把同一 canary 行改为 `percentage=0`、`alert_projection=count_only`，按
   `ResolveArm` 语义不再阻断或产生真实告警；但 API 不暴露会话级执行状态。已落库
   findings/alerts 仍保留 `arm=canary`，gate 继续展示历史 canary 质量，因此“不再执行”
   只能验证到配置层，不能表述为端点已停止执行。
3. **advisory lock 曾使用 NUL 分隔 key（已修复，保留记录）**
   迁移 78 后的首版 storage 在 `lockDetectionRolloutScope` 用 `\x00` 拼接 key，
   PostgreSQL 报 `invalid byte sequence for encoding "UTF8": 0x00`，导致所有 rollout
   upsert 返回 500。现改为 sha256 hex key，演练已通过。

迁移 78 后已验证修复的点：

- 同一 experiment/scope 下四个 arm 可以按不重叠 bucket 共存，唯一键包含 arm。
- 重叠 bucket 返回 409 `rollout_bucket_overlap`，失败请求不修改已有行。
- rollout 变更除 legacy `audit_records` 外，也会写入 `audit_events` 哈希链
  （action `runtime.rollout.upsert`），`/audit/verify` 覆盖这些事件。
- gate 对不存在的 experiment 返回 404 `experiment_not_found`，不再把 rollout UUID
  误报为 `insufficient_data`。
- 告警列表已支持 `experiment_id`/`experiment` 与 `arm` 过滤，演练直接按过滤查询
  验证 shadow 标记与跨组织隔离。
- gate 的 control/primary arm 级 `insufficient_data` 已为 false。

## 清理边界

- 只删除本次唯一 `experiment_id` 的 findings/alerts/rollouts，以及脚本生成并记录在
  报告中的 session/endpoint/第二组织 ID。
- 不删除、不修改任何非 drill 实验的数据。
- 审计记录与审计账本是 append-only，脚本不删除；它们是审计证据，不是 drill 业务数据。
- 清理 SQL 在脚本内部固定，限定 `experiment_id LIKE 'drill-exp-%'`、本次组织 UUID 和
  本次生成的其他 UUID。`--keep` 时完全跳过业务数据清理。

## 与生产 S1–S4 的差距

本演练只验证当前 e2e Backend 的配置/聚合/门禁/审计行为，不能替代生产灰度。生产放量仍缺：

- 真实端点 Agent、Hook/Mods 或同步 gRPC 路径产生的真实 findings、would_block、
  告警与执行结果证据；本演练的 findings/alerts 是合成数据。
- 已启用语义检测和模型 profile 的组织，以及真实模型调用的 token、延迟、错误率数据。
- S1 至少约 2 周的 control/shadow 对照与人工复核，而非单次脚本。
- S2 的 5/10/25% 分档观察、误报预算、告警量/token/p95 延迟门禁，以及
  bucket 未命中会话 `enforceable=false` 的真实证据。
- S3 的 50/100% 放量、on-call 与回滚脚本就绪确认。
- S4 的多产品 VM 阻断矩阵；`capabilities.pending_review` 的产品不得进入 canary。
- 上述每阶段的配置快照、质量报告、审计校验和回滚记录留档。
