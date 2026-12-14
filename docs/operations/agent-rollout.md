# Agent 升级计划运维手册

本手册面向运维与平台管理员，说明如何用控制面「Agent 升级计划」（rollout）对已签名
的 Agent 发布做灰度、暂停、中止和计划级回滚。命令与状态码以当前实现的
`backend/internal/transport/http/agent_rollouts.go`、`agent_rollout_actions.go`、
`backend/internal/rollout/` 和迁移 `backend/migrations/00089_agent_rollouts.sql`、
`00090_agent_rollout_rollback.sql` 为准。

> 升级计划只治理**控制面下发的 upgrade offer**。Agent 仍只按控制面物化的 upgrade
> action 升级，不会自行拉取版本；`offered`、`sent` 都不等于升级成功，只有 target 达到
> `verified` 才算该端点升级确认完成。

## 1. 前置条件

- Backend API 与 Worker 均已部署并运行。**Worker 必须运行**（compose 中的 `worker`
  服务，与 API 同一镜像、不同入口），否则 `auto_advance=true` 的计划不会被自动推进。
- `agent_releases.dir`（默认 `agent-releases`）中的 `release-index.yaml` 同时包含
  **目标版本**与**回滚版本**的制品，且覆盖计划涉及的所有 OS/架构；制品需带
  `file_sha256` 与签名。索引由 `scripts/package-agent.sh` 生成。
- 至少一台端点在控制台显示 `online`（心跳通常 30 秒一次，90 秒未更新视为 `offline`）。
- 操作者具备 `endpoints:update` 权限：`POST /api/v1/agent-rollouts`、
  `.../{id}/start|promote|pause|resume|abort|rollback`。
  只读查看（`GET /api/v1/agent-rollouts`、`.../{id}`、`.../{id}/targets`）需要
  `endpoints:read`。
- 本地具备 `curl`、`jq`。下面的命令默认 Backend 地址为
  `http://127.0.0.1:8080`，与仓库示例配置的 `http_addr: "0.0.0.0:8080"` 一致；控制台
  开发服务器是 `8000`，只代理 `/api/`，`/metrics` 等根路径必须直连 Backend。请按实际
  部署修改 `CP`。

## 2. 配置与生效

自动推进由 Backend 配置文件的 `agent_rollout` 段控制（严格 YAML 校验，未知字段启动
失败；**禁止环境变量覆盖**）：

```yaml
agent_rollout:
  scan_interval_seconds: 15
  advance_interval_seconds: 300
```

- `scan_interval_seconds`（默认 15，范围 5–300）：Worker 轮询升级计划的周期。
- `advance_interval_seconds`（默认 300，范围 30–86400）：上一波全部 target 结束后，
  到激活下一波的最小停留时间。
- 自动推进只在 `window_start`/`window_end` 之间生效：
  - `window_start` 之前不推进（`auto_advance=true` 计划若创建时窗口未开始，保持未
    启动，Worker 在窗口开始后自动 `start` 并激活第 1 批）；
  - `auto_advance=true`（创建请求省略 `auto_advance` 时的默认值）的计划创建后自动
    启动第 1 批，后续波次由 Worker 自动推进，无需管理员逐批 `promote`；显式
    `auto_advance=false` 才是手动模式；
  - 到 `window_end` 仍未完成 → 自动 `paused`，`pause_reason=window_elapsed`；
  - 已结束 target 的失败率**严格大于**计划 `failure_threshold` → 自动 `paused`，
    `pause_reason=failure_threshold_exceeded`。失败率分母为
    `failed + verified + rolled_back + skipped`，`restarted` 是中间态、不计入。
- 两值都是部署级容量参数，**修改后重启 Worker**（Axivow 配置不走环境变量）。
- 每轮扫描还会对所有 `active` 计划（含 `auto_advance=false`）执行幂等补物化：当前波
  中 `pending` 且没有 `action_id` 的 target 会被补建 upgrade action；**补物化不会推进
  波次**，手动计划仍需管理员显式 `promote`。
- 同一轮扫描会收敛无法完成的 `offered` target，释放端点占用让波次结束：
  - 关联 action **从未投递**（`delivered_at` 为空）且计划已终态
    （`completed`/`aborted`/`rolled_back`）或 `offered_at + agent.upgrade_offer_ttl`
    已过 → target 置 `skipped`；
  - 关联 action **已投递**但实际投递时间（`delivered_at`，缺失时回退
    `offered_at`）加 `agent.upgrade_offer_ttl` 已过且 Agent 没有任何回报 →
    target 置 `failed`，`error_code=offer_expired`（`error_detail` 说明已投递但
    无结果）。过期口径以实际投递时间为准，**不是**物化时间 `offered_at`：计划
    暂停很久后才投递的 offer 不会在投递后立即被判失败，也不会误伤进行中的升级。
    迟到的 Agent 结果按终态幂等忽略。

  `MaterializeWave` 创建 action 时即写入 `expires_at = now +
  agent.upgrade_offer_ttl`，动作过期 Worker 也会清理长期未下发的残留命令。
  投递层在签名 offer 时把 deadline 取 `min(now + agent.upgrade_offer_ttl,
  action.expires_at)`，因此已物化 action 的 offer 不会比 action 活得更久。

## 3. 创建计划（dry-run）

先用同一个请求体做 `dry_run=true` 预览，确认预检通过后再提交真实计划。预览返回
`{ok, issues, preview}`，`preview` 含 `total`、`by_os`、`by_arch`、`by_version`、
`excluded_already_on_version`，以及每波的 `{seq, endpoints}`（端点数量，不是端点清单）。

```bash
CP=http://127.0.0.1:8080
read -r -s AXIVOW_ADMIN_PASSWORD
LOGIN=$(jq -n --arg u admin --arg p "$AXIVOW_ADMIN_PASSWORD" \
  '{username:$u,password:$p}' |
  curl -fsS -c /tmp/axivow.cookies -H 'Content-Type: application/json' \
    --data-binary @- "$CP/api/v1/auth/login")
unset AXIVOW_ADMIN_PASSWORD
CSRF=$(jq -r '.csrf_token' <<<"$LOGIN")
[ -n "$CSRF" ] && [ "$CSRF" != "null" ] || { echo "登录失败，未取得 CSRF" >&2; exit 1; }

GROUP_ID=$(curl -fsS -b /tmp/axivow.cookies "$CP/api/v1/endpoint-groups" | jq -r '.items[0].id')
jq -n --arg g "$GROUP_ID" '{
  target_version: "0.5.0",
  scope: {type: "group", group_ids: [$g]},
  waves: [{percent: 10}, {percent: 40}, {percent: 50}],
  failure_threshold: 0.1,
  auto_advance: true,
  rollback_version: "0.4.6",
  dry_run: true
}' >/tmp/agent-rollout.json

# 不带 -f：预检失败时保留 400 响应体中的 details.issues 供排查
curl -sS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' --data-binary @/tmp/agent-rollout.json \
  "$CP/api/v1/agent-rollouts" | jq .
```

`scope` 支持三种类型（`scope.type`）：

| type | 字段 | 说明 |
| --- | --- | --- |
| `group` | `group_ids: [uuid, ...]` | 按设备组选择，`group_ids` 不能为空 |
| `labels` | `match: {k:v, ...}` | 按端点标签匹配，1–10 个键值，键值各 ≤64 字符 |
| `percent` | `percent: 1..100` | 按目标版本做稳定哈希抽样（同一版本+端点固定分桶） |

`window_start`/`window_end` 可选，示例未设置；需要限制自动推进时间时补充 RFC 3339
时间且确保窗口尚未结束（已过期窗口会由 Worker 立即 `paused(window_elapsed)`）。

`waves` 为 `[{percent}]` 数组，1–20 波，每波 `(0,100]`，总和不得超过 100（最后一波
取剩余端点）。检查预检结果后生成真实请求再提交：

```bash
jq '.dry_run = false' /tmp/agent-rollout.json >/tmp/agent-rollout.real.json
# 同样不带 -f，失败时打印 issues；成功时计划 ID 在 rollout.id
CREATED=$(curl -sS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' --data-binary @/tmp/agent-rollout.real.json \
  "$CP/api/v1/agent-rollouts")
echo "$CREATED" | jq .
ROLLOUT_ID=$(jq -r '.rollout.id // empty' <<<"$CREATED")
[ -n "$ROLLOUT_ID" ] || { echo "创建失败，见响应 issues" >&2; exit 1; }
```

创建成功的自动计划（默认 `auto_advance=true`）：执行窗口已开始或未配置窗口时立即
自动 `start` 并物化第一波 upgrade action，响应中 `started_at` 非空、第一波为
`active`；`window_start` 在未来时保持 `started_at` 为空、第一波 `pending`，由 Worker
在窗口开始后自动启动。显式 `auto_advance=false` 的手动计划创建后 `started_at` 为空，
需要 `start` 才真正开始第一波。创建会写审计 `agent.rollout.create`。

### 3.1 手动单端点升级

不经计划、只给单个端点下发升级时，使用 `POST /api/v1/endpoints/{id}/upgrade-jobs`
（`endpoints:update`）：

```bash
curl -sS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' \
  -d '{"release_version":"0.5.0"}' \
  "$CP/api/v1/endpoints/$ENDPOINT_ID/upgrade-jobs" | jq .
```

创建前执行与计划预检等价的只读门禁；失败返回 HTTP 400
`code=upgrade_preflight_failed`，`details.issues[].code` 取值：

| code | 含义 |
| --- | --- |
| `release_index_invalid` | `release-index.yaml` 中没有该版本 |
| `artifact_missing` | 该端点 OS/架构没有对应制品 |
| `already_on_version` | 端点当前版本已不低于目标版本（禁止降级） |
| `below_min_source_version` | 端点版本低于目标版本要求的最低来源版本 |

通过后创建 `upgrade` action（HTTP 202，`pending`），并写入
`expires_at = now + agent.command_ttl`；超过该时间仍未下发的动作由过期 Worker
清理，不会长期滞留。创建成功只表示命令已排队，端点仍需验签、下载、重启并由心跳
确认版本；`202`/`pending`/`offered` 都不是升级成功。

## 4. 推进 / 暂停 / 恢复 / 中止

所有动作返回刷新后的计划详情 `{rollout, waves, target_counts}`，HTTP 200：

| 动作 | 端点 | 请求体 |
| --- | --- | --- |
| 开始第一波 | `POST /api/v1/agent-rollouts/{id}/start` | 可空 |
| 推进下一波 | `POST /api/v1/agent-rollouts/{id}/promote` | 可空 |
| 暂停 | `POST /api/v1/agent-rollouts/{id}/pause` | `{"reason":"..."}` 必填 |
| 恢复 | `POST /api/v1/agent-rollouts/{id}/resume` | 可空 |
| 中止 | `POST /api/v1/agent-rollouts/{id}/abort` | `{"reason":"..."}` 必填 |
| 计划级回滚 | `POST /api/v1/agent-rollouts/{id}/rollback` | `{"reason":"..."}` 必填 |

```bash
curl -fsS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -X POST "$CP/api/v1/agent-rollouts/$ROLLOUT_ID/start"
```

- `promote` 要求当前波 target 全部终态，否则返回 409 `rollout_conflict`（当前波仍有非
  终态 target）；最后一波全部终态后 `promote` 使计划 `completed`。
- `pause` 只停止激活新波次和新 offer 的物化；**已物化的 upgrade action 仍可投递**，
  已开始的升级由 Agent 继续完成。
- `abort` 把 `pending` target 与**所有仍在 `offered` 的 target**（无论 action 是否
  已投递）同步置 `skipped`，写入 `error_code=rollout_aborted` 与中止原因，释放
  端点占用；已进入 `acknowledged`/`downloading`/`applying` 的 target 保持原状，
  已开始的升级由 Agent 继续完成或回报。迟到的 Agent 结果按终态幂等忽略。
- `pause`/`abort` 的 `reason` 上限 2000 字符；暂停审计为 `agent.rollout.pause`，
  中止为 `agent.rollout.abort`。
- 自动计划由 Worker 的 `AutoAdvance` 启动与推进：`auto_advance=true` 的首波在创建
  时自动 `start`（窗口未开始则等窗口开始后由 Worker 启动），后续波次在上一波全部终态
  并等待 `advance_interval_seconds` 后自动 `promote`；窗口（`window_start`/`window_end`）与
  `failure_threshold` 只在自动推进时生效。手动 `promote` 直接调用 `Service.Promote`，
  **只检查当前波 target 是否全部终态**，不受窗口和失败率门禁约束，也不等待
  `advance_interval_seconds`——因此管理员可在窗口外或失败率已超阈值时手动推进，需自行判断。
- **`window_elapsed` 暂停不能靠 `resume` 恢复自动推进**：窗口已过期时下一轮自动扫描会
  再次暂停。运维处理方式是手动 `promote` 剩余波次（手动推进不受窗口门禁），或新建
  覆盖新时间窗口的计划；当前没有修改已有计划窗口的 API。

## 5. 计划级回滚

计划级回滚为源计划中**已 `verified`** 的 target 生成一个新计划：目标版本取源计划的
`rollback_version`，单波 100%，`rollback=true`，`parent_rollout_id` 指向源计划。只有
已上报 `agent:upgrade_offer_v2=supported` 的端点会进入反向计划；缺少该能力的端点无法
接收降级 offer，会被排除（计入 `excluded_targets` 与 `capability_excluded_targets`），
若过滤后没有任何端点则返回 409 `no_verified_targets`。源计划状态不被隐式改写。返回的
是新计划的详情 `{rollout, waves, target_counts}`（HTTP 200），随后必须对新计划 `start`
才会投递回滚 offer。

```bash
NEW=$(curl -sS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' \
  -d '{"reason":"0.5.0 在 macOS 上启动失败率过高"}' \
  "$CP/api/v1/agent-rollouts/$ROLLOUT_ID/rollback")
echo "$NEW" | jq .
RB_ID=$(jq -r '.rollout.id // empty' <<<"$NEW")
[ -n "$RB_ID" ] || { echo "回滚创建失败，见响应 issues" >&2; exit 1; }
jq -e '.rollout.rollback == true and .rollout.parent_rollout_id != null' <<<"$NEW"

curl -fsS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -X POST "$CP/api/v1/agent-rollouts/$RB_ID/start"
```

预检失败统一返回 HTTP 400 顶层 `code=rollout_preflight_failed`，具体原因在
`details.issues[].code`；只有「无可回滚端点」和状态冲突单独成码：

| 情况 | HTTP | 顶层 code | 处理 |
| --- | --- | --- | --- |
| 源计划未配置 `rollback_version` | 400 | `rollout_preflight_failed` | `details.issues[].code=rollback_version_missing`；创建计划时补 `rollback_version` |
| 回滚目标版本缺制品等预检失败 | 400 | `rollout_preflight_failed` | `details.issues` 列出 `artifact_missing`/`rollback_version_missing` 等；补齐制品或修复索引后重试 |
| 端点仍属于另一个非终态计划 | 400 | `rollout_preflight_failed` | `details.issues[].code=conflicting_rollout`；等冲突计划结束后重试 |
| 源计划没有可回滚的 verified target | 409 | `no_verified_targets` | 端点已撤销/卸载、已在回滚版本，或未上报 `agent:upgrade_offer_v2`；确认存在可接收降级 offer 的 verified target |
| 并发/状态冲突 | 409 | `rollout_conflict` | 刷新计划状态后重试 |

回滚 `reason` 必填并写审计 `agent.rollout.rollback`（diff 含 `reason`、新计划 ID、
`target_version`、`excluded_targets` 总数与只统计能力排除的
`capability_excluded_targets`）。

## 6. 只读核查 SQL

在部署机执行（compose 的 `postgres` 服务、库 `axivow`、用户 `axivow`）：

```bash
docker compose -p axivow -f deployments/docker/compose.yaml exec -T postgres \
  psql -U axivow -d axivow -c \
  "SELECT id, target_version, rollback_version, status, auto_advance, pause_reason,
          started_at, completed_at
   FROM agent_rollouts ORDER BY created_at DESC LIMIT 10;"

docker compose -p axivow -f deployments/docker/compose.yaml exec -T postgres \
  psql -U axivow -d axivow -c \
  "SELECT w.rollout_id, w.seq, w.status, w.percent,
          count(*) FILTER (WHERE t.status='pending')     AS pending,
          count(*) FILTER (WHERE t.status='offered')     AS offered,
          count(*) FILTER (WHERE t.status='restarted')   AS restarted,
          count(*) FILTER (WHERE t.status='verified')    AS verified,
          count(*) FILTER (WHERE t.status='failed')      AS failed,
          count(*) FILTER (WHERE t.status='rolled_back') AS rolled_back,
          count(*) FILTER (WHERE t.status='skipped')     AS skipped
   FROM agent_rollout_waves w
   JOIN agent_rollout_targets t ON t.wave_id = w.id
   WHERE w.rollout_id = '$ROLLOUT_ID'
   GROUP BY w.rollout_id, w.seq, w.status, w.percent ORDER BY w.seq;"

docker compose -p axivow -f deployments/docker/compose.yaml exec -T postgres \
  psql -U axivow -d axivow -c \
  "SELECT created_at, actor_type, action, target_id, result, diff
   FROM audit_records WHERE action LIKE 'agent.rollout.%'
   ORDER BY created_at DESC LIMIT 20;"

# 单端点状态（含 error_code/error_detail）用管理 API 更直观：
# curl -fsS -b /tmp/axivow.cookies \
#   "$CP/api/v1/agent-rollouts/$ROLLOUT_ID/targets?status=offered"
```

这三条都是只读查询。`audit_records` 是普通审计表（不是哈希链账本）；Worker 自动启动/推进写
`agent.rollout.start`/`agent.rollout.promote`/`agent.rollout.complete`/`agent.rollout.pause`，`actor_type` 为
`system`。append-only 约束在哈希链 `audit_events` 上，不在 `audit_records`。

## 7. 指标

`GET /metrics` 为根路径、**无会话认证**的部署级聚合（每次抓取直接查库）。生产必须由
NGINX 等反向代理限制到运维网段，不在应用层做匿名权限模型。

```bash
curl -fsS "$CP/metrics" | grep -E '^agent_rollout_'
```

关注：

- `agent_rollout_targets{status="failed"}`：失败端点数。
- `agent_rollout_paused{reason="failure_threshold_exceeded"}`：失败率触发暂停的计划数。
- `agent_rollout_upgrade_seconds{quantile="0.95"}`：升级耗时 P95（秒）。

完整指标名：`agent_rollout_rollouts{status}`、`agent_rollout_targets{status}`、
`agent_rollout_waves{status}`、`agent_rollout_paused{reason}`、
`agent_rollout_upgrade_seconds{quantile="0.5"|"0.95"}`、`agent_rollout_upgrade_seconds_max`、
`agent_rollout_upgrade_verified_total`。

`agent_rollout_paused{reason}` 标签有界：只有系统写入的 `failure_threshold_exceeded`、
`window_elapsed` 保留原值，管理员自定义备注一律合并为 `manual`。查询数据库失败时
端点返回 **503 `metrics_unavailable`**，不会输出全 0 伪装成功——**看到 503 不能当成 0
健康**。

## 8. 排障

### 8.1 预检错误码（`details.issues[].code`）

| code | 含义 | 处理 |
| --- | --- | --- |
| `no_selected_endpoints` | 仅 `percent` scope：候选非空但稳定哈希一个端点都没选中 | 提高 `scope.percent` 或更换目标版本 |
| `artifact_missing` | 目标版本缺少某些 OS/架构制品（`endpoint_ids` 列出受影响端点） | 用 `package-agent.sh` 补齐制品 |
| `below_min_source_version` | 端点版本低于目标版本要求的 `min_source_version` | 先升级到允许的中间版本 |
| `already_on_version` | 端点已不低于目标版本（普通升级不允许降级） | 从范围排除或改用计划级回滚 |
| `conflicting_rollout` | 端点已属于另一个非终态计划 | 等冲突计划结束后重试 |
| `release_index_invalid` | 索引缺失目标版本或 `target_version` 为空 | 检查 `release-index.yaml` |
| `rollback_version_missing` | 回滚版本缺制品或源计划未配 `rollback_version` | 补齐制品/配置 |

注意：`group`/`labels`/`percent` 都在快照中自动排除当前版本已不低于目标版本的端点
（计入 `excluded_already_on_version`）；排除后范围内没有任何候选时报计划级
`already_on_version` 而不是创建空计划。已排除端点不会产生端点级 `already_on_version`
问题，提交前应在 dry-run 里核对排除数量与波次分布。

### 8.2 常见现象

| 现象 | 检查 | 处理 |
| --- | --- | --- |
| 自动计划不推进 | Worker 进程是否运行；`auto_advance=true`；窗口是否已开始（未启动的自动计划在窗口开始后由 Worker 自动启动）；当前波次是否仍有非终态 target；`advance_interval_seconds` 停留是否未到 | 启动 Worker；修正窗口/计划；等待 target 终态 |
| 计划停在 `paused` | `pause_reason` 与审计 `agent.rollout.pause` | `window_elapsed`：`resume` 不会恢复自动推进（下一轮扫描会再次暂停），应手动 `promote` 剩余波次或新建覆盖新窗口的计划；`failure_threshold_exceeded`：先处理失败端点，再决定 `resume` 或计划级回滚 |
| 端点一直 `offered` | Agent 是否在线；offer TTL（`agent.upgrade_offer_ttl`，默认 24h）；gRPC 连接；能力 `agent:upgrade_offer_v2`/`v3` | 恢复连接；从未投递的 offered target 在计划终态或 `offered_at + TTL` 后由 Worker 置 `skipped`；已投递但 `delivered_at + TTL` 后仍无回报的置 `failed(offer_expired)`（不以物化时间 `offered_at` 计算已投递 target）；重连后过期 offer 按 `EXPIRED` 上报时 `error_code=offer_expired`，按 `FAILED` 上报且原因不含稳定码时为 `upgrade_failed`，原文保留在 `error_detail`/日志 |
| target `failed` | `error_code`/`error_detail`；Agent 日志 `/var/log/axivow-agent.log`；release index 的 SHA/签名 | 修复制品或端点后重新创建计划 |
| 回滚 400/409 | `rollback_version_missing`、`rollout_preflight_failed`、`no_verified_targets`、`conflicting_rollout` | 见 §5 表 |
| `/metrics` 503 | 数据库连通性；API/Worker 日志 | 修复数据库后重试，不接受全 0 |

### 8.3 offer 未投递（withheld）原因

控制面在签名/发送 upgrade offer 前会复核，命中以下情况时 target 保持非终态、日志记录
未投递原因：

- **回滚 offer 缺少 v2 能力**：`回滚 offer 需要端点能力 agent:upgrade_offer_v2，未投递`。
  v1 载荷无语义表达降级，旧 Agent 会因版本不升反降而拒绝，因此不回退到 v1。
- **计划已不再活跃**：`升级计划 <id> 状态为 <status>，已不再投递 upgrade offer`
  （计划已 `completed`/`aborted`/等）。
- **target 已终态或已跳过**：`升级计划 <id> 的端点目标状态为 <status>，未投递 upgrade offer`。

### 8.4 offer 载荷版本与端点绑定

控制面按端点上报的能力选择签名载荷，字段顺序固定、逐字节校验：

| 载荷 | 触发条件 | 绑定字段 |
| --- | --- | --- |
| v1 | 默认 | `version`、`os`、`arch`、`artifact_sha256`、`deadline`、`job_id` |
| v2 | 端点上报 `agent:upgrade_offer_v2=supported` | v1 + `min_source_version`、`rollout_id`、`rollback` |
| v3 | 端点上报 `agent:upgrade_offer_v3=supported` | v2 + enrollment 绑定的 `installation_id`、`endpoint_id` |

- v3 载荷在 v2 字段之后追加两行安装/端点 ID（取自 authenticated enrollment，不新增
  proto 字段）；Agent 用本地 identity 重算并验签，ID 不符即拒绝，因此 v3 offer 不能
  被重放到另一端点。
- 老 Agent 继续收到字节不变的 v1/v2；新 Agent 先试 v3，再回退 v2/v1，兼容尚未升级
  的控制面。
- **生产前提**：Agent 本地 identity 必须能提供 `installation_id` 与 `endpoint_id`；
  只有两者都可解析时 Agent 才上报 `agent:upgrade_offer_v3=supported`。缺少
  `endpoint_id` 时能力保持 `unknown`，升级继续使用 v2，不会声明本机无法验证的载荷。

### 8.5 target / 计划状态

- target：`pending → offered → acknowledged → downloading → applying → restarted →
  verified`；失败 `failed`；Agent 回退旧版本报 `rolled_back`；计划 `abort` 时把
  `pending` 及所有仍在 `offered` 的 target（含已投递未执行）置 `skipped` 并记录
  `rollout_aborted`，已进入执行阶段的 target 保持原状，由 Agent 回报或 offer TTL
  收敛。
- `error_code` 优先使用 Agent 结果中精确匹配的稳定码：`below_min_source_version`、
  `downgrade_rejected`、`signature_invalid`、`offer_expired`、
  `artifact_digest_mismatch`；其他失败/回退原因统一记为 `upgrade_failed`。Agent 原文
  始终保留在 `error_detail`（截断为单行 200 字符），不把自由文本当错误码。
- wave：`pending`、`active`、`paused`、`completed`、`failed`。
- 计划：`active`（创建后未 `start` 时 `started_at` 为空）、`paused`、`completed`、
  `aborted`、`rolled_back`（状态枚举，含指标固定标签；当前计划级回滚流程不把源计划改成
  该状态，而是新建反向计划）。
- `rolled_back` 结局：计划级回滚或显式回滚 offer 成功后 Agent 回报 `ROLLED_BACK`，
  target 置 `rolled_back`；`error_code` 同样取稳定码（如 `artifact_digest_mismatch`），
  无稳定码时为 `upgrade_failed`，回退原因保留在 `error_detail`。
- **Unix 就绪超时回滚**：新版本在 `ReadinessTimeout`（90 秒）内没有连上控制面时，
  Agent 先把 `.previous` 恢复到可执行文件路径、删除 pending 并写入失败标记，再停止
  进程让服务管理器拉起旧版本；旧版本启动后上报 `FAILED`
  （`reason=health_check_failed`），控制面把 target 置 `failed`。运行版本与 pending
  不一致的 `ConsumePending` 分支同样会回滚并上报失败，且不再被启动门禁屏蔽。

## 9. 演练清单（可复制，测试环境专用）

> 演练期间**不得在生产组织执行**。所有失败状态按实际记录，未验证项写「未确认」，
> 不能视为通过。

1. 备份 `agent-releases/release-index.yaml`，确认目标版本与回滚版本制品都存在。
2. 两台测试 VM 在线（控制台 `online`，心跳 90 秒内）。
3. 登录并保存 `CSRF`（§3 的登录命令）。
4. 创建 `dry_run=true` 的两波计划，记录预检通过和端点计数。
5. 生成真实 body 并提交：
   ```bash
   jq '.dry_run = false' /tmp/agent-rollout.json >/tmp/agent-rollout.real.json
   CREATED=$(curl -sS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
     -H 'Content-Type: application/json' --data-binary @/tmp/agent-rollout.real.json \
     "$CP/api/v1/agent-rollouts")
   echo "$CREATED" | jq .
   ROLLOUT_ID=$(jq -r '.rollout.id // empty' <<<"$CREATED")
   [ -n "$ROLLOUT_ID" ] || { echo "创建失败，见响应 issues" >&2; exit 1; }
   ```
6. 自动计划无需手工 `start`：窗口已开始时创建响应即应带 `started_at`、第一波
   `active`，target 从 `offered` 到 `verified`（窗口未开始时保持未启动，等窗口开始
   后由 Worker 自动启动）；手动计划（`auto_advance=false`）仍需 `start`。用 §6 的
   SQL 核对计划与波次状态。
7. 自动计划等待 `advance_interval_seconds` 停留后由 Worker 自动推进第二波（也可
   手动 `promote` 立即推进）；确认第二波 `active` 且第一波 `completed`。
8. 开启 `auto_advance=true` 的新计划（窗口 10 分钟、`advance_interval_seconds=60`
   的测试配置），确认 Worker 在窗口内自动推进、窗口结束后 `paused(window_elapsed)`。
   注意：若计划在窗口内先 `completed`，就不会再出现 `paused(window_elapsed)`；需让计划
   至少留下一波在窗口结束后仍未完成。
9. 失败演练：在**测试** release 目录篡改一台端点对应制品的 `file_sha256`，创建
   `failure_threshold=0` 的计划。该计划必须满足 `auto_advance=true` 且窗口覆盖当前
   时间（窗口未开始的未启动自动计划会在窗口开始后由 Worker 自动启动）；否则 Worker
   对非自动或窗口外计划 no-op，`failure_threshold_exceeded` 永不触发。确认该端点 `failed`（`error_code`
   多为 `upgrade_failed`，`error_detail` 含摘要不匹配原因）、计划自动暂停、`audit_records`
   有 `agent.rollout.pause`、日志有「Agent 灰度计划自动暂停」、`/metrics` 的 paused
   计数增加。
10. 回滚演练：对已 `verified` 端点调用 `.../{id}/rollback`（带 reason），`start`
    反向计划，确认端点版本回落并再次 `verified`；SQL 确认 `rollback=true`、
    `parent_rollout_id` 正确。
11. 清理：`abort` 剩余计划（带 reason），恢复 release index，撤销测试端点或重装
    Agent，删除 `/tmp/axivow.cookies`、`/tmp/agent-rollout*.json`。

VM 侧版本核对（升级前后各跑一次，记录报告路径与版本；主机/用户为占位符，实际值维护在
`CLAUDE.local.md`，凭据只从 `AXIVOW_VM_PASSWORD` 或 SSH 密钥读取，不写入文档或仓库）：

```bash
export AXIVOW_VM_HOST="<vm-host>"
export AXIVOW_VM_USER="<vm-user>"

# 升级前：只记录当前版本，不要带目标版本，否则会断言失败退出
scripts/vm-agent-verify.sh --host "$AXIVOW_VM_HOST" --user "$AXIVOW_VM_USER" \
  --agent-config /etc/axivow/agent.yaml \
  --service-label com.axivow.agent

# 升级/回滚后：断言版本等于目标版本
scripts/vm-agent-verify.sh --host "$AXIVOW_VM_HOST" --user "$AXIVOW_VM_USER" \
  --agent-config /etc/axivow/agent.yaml \
  --service-label com.axivow.agent \
  --expect-version 0.5.0
```

`--expect-version` 会断言 `axivow-agent version` 输出与给定版本一致；不带该参数时只记录
版本。`vm-agent-verify.sh` 的服务检查只覆盖 macOS（`--service-label`）与 Linux
（`--service-unit`，如 `axivow-agent.service`），**Windows 记为 `unknown`**，需按
`agent-manual-test.md` 的 Windows 清单单独人工验证。
