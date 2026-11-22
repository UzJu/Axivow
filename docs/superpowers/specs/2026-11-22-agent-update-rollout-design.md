# Agent 探针更新与灰度发布设计

- 状态：已评审（2026-11-22）
- 范围：Endpoint Agent 新版本从构建发布到端点确认的完整链路
- 决策：采用控制面 Rollout 对象；默认手动逐批推进，可开启自动；P1 只做设备组范围

## 1. 目标与非目标

### 目标

1. 新版本制品产出后，管理员能在控制台选择目标版本与设备范围，按批次灰度下发。
2. 平台区分「已投递」「已替换」「已确认运行新版本」，不把下发当成成功。
3. 失败可见：预检失败、端点失败阶段、回滚结果都能在控制台查询并审计。
4. 支持暂停、继续、中止，以及按计划的整体回滚。
5. 不要求端点访问公网；全部制品由自托管 Control Plane 提供。
6. 旧版本 Agent 仍能接收升级（协议向后兼容）。

### 非目标（本次不做）

- 端点自主检查更新或自动升级。
- 发布通道（stable/canary）作为制品属性。
- 按百分比/标签的复杂范围（P3 再扩展）。
- 制品签名算法统一（保持两套签名，见第 9 节）。
- Windows/Linux/macOS 实机验收自动化（仍按 VM 手工流程）。

## 2. 现状与差距

| 能力 | 现状 | 差距 |
|---|---|---|
| 制品目录 | `release-index.yaml` + 制品文件，只读挂载 | 无 `min_source_version` 语义消费方 |
| 下发 | 单端点 upgrade action → signed `UpgradeOffer` | 无批次、无目标集合、无预检 |
| 执行 | 验签、下载、原子替换、`.previous` 回滚、重启确认 | offer 不含最低来源版本；降级无条件禁止 |
| 结果 | `UpgradeResult` stage/outcome，SUCCEEDED 才成功 | 无「心跳版本匹配」的 verified 终态绑定 |
| 控制台 | 单端点选版本升级 | 无发布/计划/批次/进度页面 |
| 审计 | action 时间线 | 无计划级审计与失败率 |

## 3. 角色与权限

- 查看发布与升级计划：`endpoints:read`
- 创建、推进、暂停、中止、回滚计划：`endpoints:update`
- 回滚必须填写原因并写审计；不允许修改已完成计划的状态。

## 4. 端到端流程

### 阶段 0：构建与发布

1. `scripts/package-agent.sh <version>` 产出各平台制品、SHA-256、`release-index.yaml`。
2. 新增索引字段：`min_source_version`、`release_notes`、`signing_identity`（后两者已存在时保持）。
3. 发布 = 制品与索引放入 `agent-releases/`（自托管目录只读挂载）。控制面只读取，不重建。

### 阶段 1：创建升级计划与预检

管理员输入：目标版本、设备组、波次（每波比例或数量）、失败阈值、可选窗口、是否自动推进、回滚版本。

服务端预检（失败返回 400 + issues 列表）：

1. 范围内每个端点的 `os/arch` 都有目标版本制品；缺失按平台列出。
2. 当前版本满足目标版本的 `min_source_version`；不满足的端点标记 `needs_intermediate` 并给出可用中间版本。
3. 端点不在其他 active 计划中。
4. 目标版本区别于当前版本；回滚版本（若有）必须存在制品。
5. 返回 dry-run 预览：总数、按 OS/架构、按当前版本、每波端点清单。

### 阶段 2：计划与波次

- 创建计划时快照目标端点，后续设备组变化不影响本次计划。
- 仅当前波次的 target 物化为 `runtime.Actions` 的 upgrade 动作（幂等键含 rollout_id），复用现有 gRPC 投递、能力门禁与命令时间线。
- 默认手动推进；开启自动后由 worker 在窗口内按间隔推进。
- 失败率 = 已结束 target 中失败数 / 已结束总数；超过阈值自动暂停并写审计告警。
- 中止只停止物化新 offer；已收到的 offer 允许完成；未连接端点按 offer TTL 置 `skipped`。

### 阶段 3：端点执行

复用现有链路：验 offer 签名 → 期限 → 平台 → SHA-256 → 下载 → 原子替换 + `.previous` → 重启 → `ConsumePending` 确认或回滚。

新增：

1. Offer 增加 `min_source_version`、`rollout_id`、`rollback` 字段。
2. 端点侧校验 `min_source_version`，不满足则 `failed(stage=verifying)`，作为服务端预检的第二道防线。
3. `rollback=true` 时允许降级；普通 offer 仍拒绝 `target <= current`。

### 阶段 4：确认

- 收到 `UpgradeResult SUCCEEDED`：target → `restarted`，端点 → `upgrading`。
- 随后心跳/Hello 上报 `agent_version == 目标版本`：target → `verified`，端点 → `online`。
- FAILED / ROLLED_BACK：target → `failed` / `rolled_back`，端点 → `upgrade_failed` / `rollback`。
- 全部 target 终态：wave → `completed`；失败率超阈值：计划 → `paused`。

### 阶段 5：回滚

- 单端点：本地自动回滚（已有）。
- 计划级：对已 `verified` 的 target 创建反向计划（版本为回滚版本，`rollback=true`），复用同一流程，必须填写原因并审计。

### 阶段 6：审计与可观测

- 审计事件：计划创建/启动/推进/暂停/恢复/中止/回滚，target 关键状态变更。
- 控制台：发布列表、创建向导（含预览）、计划详情（波次进度、端点表、失败原因）、端点页显示实际/目标版本。
- 指标：按版本端点分布、波次成功率、平均耗时、回滚次数。

## 5. 数据模型

新增迁移（`backend/migrations/`）：

```sql
CREATE TABLE agent_rollouts (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    target_version text NOT NULL,
    rollback_version text NOT NULL DEFAULT '',
    status text NOT NULL,              -- active|paused|completed|aborted|rolled_back
    scope jsonb NOT NULL,              -- 创建时快照 {"type":"group","group_ids":[...]}
    failure_threshold numeric NOT NULL, -- 0..1
    auto_advance boolean NOT NULL DEFAULT false,
    window_start timestamptz,
    window_end timestamptz,
    pause_reason text NOT NULL DEFAULT '',
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    completed_at timestamptz
);

CREATE TABLE agent_rollout_waves (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    rollout_id uuid NOT NULL REFERENCES agent_rollouts(id) ON DELETE CASCADE,
    seq integer NOT NULL,
    percent numeric NOT NULL,          -- 0..100，最后一波可为剩余
    status text NOT NULL,              -- pending|active|paused|completed|failed
    started_at timestamptz,
    completed_at timestamptz,
    UNIQUE (rollout_id, seq)
);

CREATE TABLE agent_rollout_targets (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    rollout_id uuid NOT NULL REFERENCES agent_rollouts(id) ON DELETE CASCADE,
    wave_id uuid NOT NULL REFERENCES agent_rollout_waves(id) ON DELETE CASCADE,
    endpoint_id uuid NOT NULL REFERENCES endpoints(id) ON DELETE CASCADE,
    os text NOT NULL,
    arch text NOT NULL,
    from_version text NOT NULL,
    status text NOT NULL,              -- pending|offered|acknowledged|downloading|applying|restarted|verified|failed|rolled_back|skipped
    stage text NOT NULL DEFAULT '',
    error_code text NOT NULL DEFAULT '',
    error_detail text NOT NULL DEFAULT '',
    action_id text NOT NULL DEFAULT '',
    offered_at timestamptz,
    restarted_at timestamptz,
    verified_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (rollout_id, endpoint_id)
);

CREATE INDEX agent_rollout_targets_wave_status_idx ON agent_rollout_targets (wave_id, status);
CREATE INDEX agent_rollout_targets_endpoint_idx ON agent_rollout_targets (endpoint_id);
```

## 6. REST API

所有接口按组织隔离，写操作要求 `endpoints:update`，读取要求 `endpoints:read`；写操作写审计。

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/v1/agent-rollouts` | 创建；`dry_run=true` 只返回预检与预览 |
| GET | `/api/v1/agent-rollouts` | 列表，支持 status/cursor/limit |
| GET | `/api/v1/agent-rollouts/{id}` | 详情（含波次统计） |
| GET | `/api/v1/agent-rollouts/{id}/targets` | 目标分页，支持 status/os/cursor |
| POST | `/api/v1/agent-rollouts/{id}/start` | active 启动第一波 |
| POST | `/api/v1/agent-rollouts/{id}/promote` | 手动推进下一波 |
| POST | `/api/v1/agent-rollouts/{id}/pause` | 暂停（reason 必填） |
| POST | `/api/v1/agent-rollouts/{id}/resume` | 恢复 |
| POST | `/api/v1/agent-rollouts/{id}/abort` | 中止（reason 必填） |
| POST | `/api/v1/agent-rollouts/{id}/rollback` | 生成反向回滚计划（reason 必填） |

创建请求体：

```json
{
  "target_version": "0.5.0",
  "scope": {"type": "group", "group_ids": ["..."]},
  "waves": [{"percent": 10}, {"percent": 40}, {"percent": 50}],
  "failure_threshold": 0.1,
  "auto_advance": false,
  "window_start": "2026-11-23T01:00:00Z",
  "window_end": "2026-11-23T05:00:00Z",
  "rollback_version": "0.4.6",
  "dry_run": false
}
```

预检失败返回 `400 rollout_preflight_failed`，`details.issues` 为 `{code, message, endpoint_ids?}` 列表。

错误码：`artifact_missing`、`below_min_source_version`、`already_on_version`、`conflicting_rollout`、`release_index_invalid`、`rollback_version_missing`。

## 7. Agent 协议变更

`api/proto/axivow/agent/v1/agent.proto`：

```proto
message UpgradeOffer {
  string job_id = 1;
  string version = 2;
  string os = 3;
  string architecture = 4;
  string artifact_sha256 = 5;
  bytes signature = 6;
  int64 deadline_unix_nano = 7;
  // v2 additions
  string min_source_version = 8;
  string rollout_id = 9;
  bool rollback = 10;
}
```

签名载荷版本化：

- v1：现有行格式，逐字节不变（老 Agent 兼容）。
- v2：首行 `axivow-upgrade-v2`，字段依次为 version/os/arch/sha/deadline/job_id/min_source_version/rollout_id/rollback。
- 控制面按端点上报的能力 `agent:upgrade_offer_v2` 选择载荷；老 Agent 始终收 v1，`min_source_version` 仅服务端预检生效。

`UpgradeResult` 不新增枚举：继续用现有 stage/outcome，失败原因放 `reason`，端点确认由心跳版本匹配完成。

## 8. 状态机

Rollout：`active → paused ⇄ active`；`active → completed | aborted | rolled_back`。

Wave：`pending → active → completed | failed`；`active ⇄ paused`。

Target：`pending → offered → acknowledged → downloading → applying → restarted → verified`；失败分支 `→ failed | rolled_back`；未连接超时 `→ skipped`。只有 `verified` 计入成功。

服务端不变量：

- target 只有在 `restarted` 且心跳版本匹配时才可进入 `verified`。
- 计划状态变更必须走显式动作并写审计；数据库层禁止直接 UPDATE 状态。
- 一个端点同一时间最多属于一个非终态 target。

## 9. 安全设计

1. **两套签名，职责分离**：制品签名（安装脚本用 openssl 验签）防发布链篡改；upgrade offer 用 policy Ed25519 签名防控制面注入任意版本。本次不统一算法。
2. **防降级**：普通 offer 拒绝 `target <= current`；只有 `rollback=true` 的 offer 允许降级，且必须来自显式回滚计划并写审计。
3. **旧 Agent 兼容**：v1 载荷字节不变；新能力通过 `agent:upgrade_offer_v2` 能力声明协商。
4. **预检即门禁**：缺制品、冲突计划、低于最低来源版本在创建阶段全部拒绝，不允许进入 pending 静默状态。
5. **失败原因最小化**：错误码使用枚举，`error_detail` 截断且不包含文件系统路径、密钥或事件正文。

## 10. 审计与指标

审计动作：

- `agent.rollout.create` / `start` / `promote` / `pause` / `resume` / `abort` / `rollback`
- `agent.rollout.target.failed` / `rolled_back`（关键失败才写，避免高频噪声）

指标（复用现有 metrics 出口，不新增外部依赖）：

- `agent_rollout_targets{status}` 计数
- 每波成功/失败/跳过数
- 升级耗时（offered → verified）分位数

## 11. 兼容与迁移

- 新增三张表，不改现有 `endpoints`/`agent_installations` 结构。
- 现有单端点升级 API 保留；内部改为创建一个单端点计划或继续走旧 action（实现阶段二选一，优先复用计划以统一审计）。
- 旧 Agent 收到 v1 offer，服务端负责兼容性；新 Agent 同时接受 v1/v2。
- 控制台旧升级入口保留到 P2 结束，之后收敛到计划页。

## 12. 分阶段交付

### P1（先交付可用闭环）

- 迁移与存储层：三张表 + 查询/状态更新。
- 预检与计划 API（创建/列表/详情/start/promote/pause/resume/abort）。
- 波次物化：复用 actions，投递 v1/v2 offer。
- target 状态回写：UpgradeResult + 心跳版本匹配。
- 控制台：发布列表、创建向导（含预检预览）、计划详情、端点目标版本展示。
- 审计事件。
- 验收：一个设备组分两批手动升级；失败端点可见并可单端点回滚；缺少平台制品时创建被拒绝。

### P2

- 窗口内自动推进、失败率自动暂停与告警。
- 计划级回滚。
- 旧单端点入口收敛。

### P3

- 标签/百分比范围。
- 发布通道约定。
- 指标面板与趋势。

## 13. 测试策略

- 单元测试：预检规则、波次划分、状态机不变量、v1/v2 签名载荷兼容、降级拦截。
- 存储测试：按项目约定使用测试库；并发推进/重复 promote 幂等。
- 集成测试（`test/integration`）：fake Agent 走 gRPC，覆盖 offer → result → heartbeat → verified；失败与回滚路径。
- 前端：创建向导校验、计划详情渲染、权限门控组件测试。
- VM 验收：macOS/Windows/Linux 各跑一次安装、升级、失败回滚、卸载（按 `docs/operations/agent-manual-test.md`）。

## 14. 未纳入

- 自动更新（端点自主拉取）。
- 多租户跨组织共享制品。
- 制品签名算法统一与密钥轮换自动化。
- Windows MSI 分发与 Intune 集成。
