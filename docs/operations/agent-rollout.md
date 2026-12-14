# Agent 升级计划操作与运维手册

本手册面向平台管理员与运维人员，说明如何在控制台完成 Agent 灰度升级计划的创建、
推进、暂停、中止和计划级回滚。

**日常操作全部在控制台完成，不需要手动执行 `curl` 或登录数据库：**

- 升级计划：侧边栏「**AI BOM → Agent 发布**」（`/inventory/rollouts`），页面标题为「升级计划」。
- 单个终端手工升级：「**AI BOM → 终端**」（`/inventory/endpoints`）→ 终端行「升级」。
- 操作与系统自动动作的审计记录：「**系统管理 → 审计日志**」。

管理 API 只用于自动化集成或排查，接口契约见 `api/openapi/axivow.yaml`，本手册不再给出手动请求命令。

> 升级计划只治理**控制面下发的 upgrade offer**。Agent 不会自行拉取版本；终端显示
> `offered`/已投递都不等于升级成功，只有目标状态达到 `verified`（已验证）才算该终端
> 升级确认完成。

## 1. 前置条件

- **Worker 必须运行**（Compose 中的 `worker` 服务）。自动启动、自动推进、失败率暂停和
  action 补物化都由 Worker 执行；只启动 API 不会自动推进计划。
- 发布索引 `release-index.yaml` 已包含目标版本（以及计划要使用的回滚版本）的制品，
  覆盖计划涉及的全部 OS/架构，并且制品已校验/签名。发布方法见
  [部署与维护手册](production-deployment.md)。
- 目标终端在控制台显示在线（心跳通常 30 秒一次，超过配置的离线阈值视为 `offline`）。
- 操作者权限：
  - 查看列表、详情、批次和终端回执需要 `endpoints:read`；
  - 创建计划、启动、推进、暂停、恢复、中止、回滚和单终端升级需要 `endpoints:update`；
  - 无权限时页面直接提示，按钮隐藏只是界面提示，后端仍会重新校验授权。
- 控制台创建向导当前只提供**设备组**范围选择；设备组即「系统管理 → 组织目录」中的
  部门。先在组织目录创建部门，再在「AI BOM → 终端」的终端详情「归属信息」中把终端
  指派到部门。向导不提供新建设备组入口；设备组范围按终端所属部门精确匹配，**不包含
  子部门**，需要子部门时请分别选择或调整归属。管理 API 还支持按标签和百分比抽样
  范围，用于自动化场景，界面暂未暴露。
- 目标终端不能同时属于另一个进行中的升级计划，否则预检报 `conflicting_rollout`。

## 2. 在控制台创建升级计划

### 2.1 打开创建向导

进入「AI BOM → Agent 发布」，点击右上角「创建升级计划」。向导分三步：

1. 版本与范围
2. 批次与推进
3. 预检与确认

### 2.2 第 1 步：版本与范围

- **目标版本**：必填，下拉选项来自发布索引中的版本。
- **设备组**：必填，可多选。创建时会保存目标终端快照，之后再调整设备组成员不会改变
  本次计划的终端范围。
- **回滚版本（可选）**：留空即「未指定」。填写后才能对计划执行「计划级回滚」；回滚版本
  必须有覆盖相关平台的制品，且只对已验证并上报 `agent:upgrade_offer_v2` 的终端生效。

点击「下一步」进入批次配置。

### 2.3 第 2 步：批次与推进

- **批次比例**：默认三批 `10% / 40% / 50%`。可添加/删除批次（最多 20 批），每批填写
  1–100 的整数百分比，界面要求合计严格等于 100%。比例按预检时的目标终端快照累计分配，
  最后一批取剩余终端；每批只在被激活时才投递。
- 预检完成后，本页与确认页会显示每批预计终端数；某批为 0 台会标记「无目标终端」并给出
  「改为两批各 50%」按钮。
- **自动推进**：开关**默认开启**。
  - 开启：计划创建后自动启动第 1 批（执行窗口未开始时由 Worker 在窗口开始后启动）；
    当前批全部终端结束后，由 Worker 按部署配置的停留间隔自动推进下一批。
  - 关闭：手动模式。创建后计划处于进行中但未启动，也不会自动投递；需要在详情页点击
    「启动」来启动第 1 批，之后手动点击「推进下一批」。
- **执行窗口（可选）**：按浏览器本地时区选择起止时间，留空表示不限制。窗口只约束自动
  推进：窗口开始前不会自动启动/推进；窗口结束后计划仍未完成时，Worker 自动暂停计划
  （原因显示「执行窗口已结束，已自动暂停」）。暂停后不再激活新批次或物化新 offer，但已
  物化的 offer 仍可能投递，已进入下载/替换的终端继续完成。手动推进、暂停和恢复不受窗口
  限制。创建后当前没有修改窗口的入口，需新建计划。
- **失败阈值（%）**：默认 `10%`。仅在自动推进开启且 Worker 运行时生效：失败率 =
  `failed ÷ (failed + verified + rolled_back + skipped)`，`restarted`/执行中不计入分母；
  失败率**严格大于**阈值时 Worker 自动暂停计划（原因显示「失败率超过阈值，已自动暂停」）。
  阈值会作为计划参数保存并展示。

修改任何字段都会清空已有预检结果。点击「下一步」触发预检并进入确认页。

### 2.4 第 3 步：预检与确认

页面实际分两处展示预检信息：

- **第 1 步「版本与范围」**：预检完成后（包括从第 3 步返回时）会在表单下方显示
  范围摘要：
  - 候选终端、可升级终端、排除终端台数；
  - 系统/架构/来源版本分布与目标包可用性（目标版本制品是否覆盖范围内全部平台）；
  - 排除原因（含已达标自动跳过和预检问题排除的终端）。
- **第 3 步「预检与确认」**：
  - 顶部显示「预检通过」或「预检未通过」及说明；未通过时不能创建计划，可点
    「重新预检」，或点「上一步」回到「批次与推进」；如需调整目标版本或设备组，
    再点一次「上一步」回到第 1 步；
  - 问题列表（错误码含义见第 7.5 节）；
  - 候选终端、可升级台数与确认字段：目标版本、设备组、批次构成、推进方式、
    执行窗口、失败阈值、回滚版本，以及按自动/手动模式区分的「创建后行为」说明；
  - 批次预览表（每批比例、实际台数与无目标终端提示）。

**版本已达标自动跳过**：设备组、标签、百分比范围都会自动排除当前版本已不低于目标版本的
终端，计入「排除终端」，并在原因中显示「端点已在目标版本 · N 台（当前版本已不低于目标
版本，自动跳过）」。这些终端不会进入批次，也不会作为端点级 `already_on_version` 预检
失败；如果排除后范围内没有任何可升级终端，则预检报计划级 `already_on_version`，不创建
空计划。

预检通过后点击「创建计划」，实际效果取决于推进方式：

| 场景 | 创建结果 |
| --- | --- |
| 自动推进，未设置窗口或当前时间在窗口内 | 立即自动启动第 1 批并投递升级 offer；提示「升级计划已创建并已启动第 1 批」，跳转详情页 |
| 自动推进，窗口开始时间在未来 | 创建成功但尚未启动，提示将在执行窗口开始后自动启动；Worker 在窗口开始后的扫描周期内启动第 1 批 |
| 自动推进，窗口结束时间已经过去 | 创建成功但不会启动；Worker 下一轮扫描会按窗口已结束自动暂停计划（`window_elapsed`），需要重新创建覆盖有效时间窗口的计划 |
| 手动推进 | 创建为「进行中 · 未启动」，不会投递；提示到详情页启动第 1 批 |

创建成功会写入审计 `agent.rollout.create`；Worker 之后自动启动未启动计划时写
`agent.rollout.start`。

## 3. 查看计划与执行进度

### 3.1 升级计划列表

「AI BOM → Agent 发布」列表展示：

- 目标版本；
- 目标设备组与目标终端数；
- 执行状态（计划状态标签，以及「尚未启动」「等待执行窗口开始」或当前批次提示）；
- 验证进度（进度条 + `已验证/总数`、待投递/执行中/已投递/待验证/失败计数）；
- 创建时间与「查看」入口。

顶部可按**计划状态**和**目标版本**筛选，列表采用服务端分页。

### 3.2 计划详情页

点击列表中的「查看」进入详情页 `/inventory/rollouts/:id`：

1. **计划摘要**：计划状态、目标版本、回滚版本、目标设备组、目标终端数、当前批次、
   推进方式、失败阈值、执行窗口、创建人、创建时间、启动时间。
2. **验证进度**：进度条显示 `已验证/总数`；下方给出进度明细、状态阶段标签和「下一步」
   说明（例如等待窗口开始、尚未启动、当前批进行中等待 Worker 自动推进或提示点击
   「推进下一批」等）。`已验证` 只来自后端确认回执，不能把已投递或已重启当成成功。
3. **批次进度**：每批的比例/实际台数、状态、已验证/失败数、开始/完成时间。点击某一批
   会筛选下方终端列表，再点一次取消筛选。
4. **终端执行**：可按终端状态与批次筛选，服务端分页。列包含终端、系统/架构、来源版本、
   批次、当前阶段（状态标签与 Agent 回报阶段如「下载中」「校验中」「替换中」「已重启」）、
   错误摘要、最近更新。点击任意终端行打开右侧「**终端执行回执**」抽屉，查看完整终端 ID、
   状态与阶段、`error_code`、`error_detail`、投递/重启/验证时间、关联动作 ID。日常排查
   优先看这里，无需查数据库。

页面右上角「刷新」会重新加载计划与终端列表；详情头部的操作按钮按当前计划状态动态显示。

## 4. 计划操作

所有操作都在计划详情页头部按钮完成，点击后在弹窗中确认；暂停、中止、回滚必须填写原因
（最多 2000 字符，写入审计）。提交成功后提示「请求已提交，端点回报后状态才会变化」，
不会立即把终端标记为成功或失败。

| 按钮 | 何时显示 | 是否必填原因 | 行为与注意点 |
| --- | --- | --- | --- |
| 启动 | 计划 `active` 且尚未启动（`started_at` 为空） | 否 | 激活第 1 批并向该批终端投递 upgrade offer。启动后仍可暂停或中止。手动启动不受执行窗口限制 |
| 推进下一批 | 计划 `active` 且已启动 | 否 | 仅在当前批全部终端进入终态后才允许；当前批仍有非终态终端时服务端返回冲突，界面提示失败并保留当前状态。手动推进**不检查**窗口和失败阈值，也不等待自动推进停留间隔 |
| 暂停 | 计划 `active` | 是 | 暂停后不再激活新批次，也不再物化新 offer；已物化但尚未投递的 offer 仍可能送达，已投递的升级由 Agent 完成当前升级 |
| 恢复 | 计划 `paused` | 否 | 重新激活当前批次。因执行窗口已结束而暂停的计划，恢复后 Worker 下一轮扫描会再次自动暂停，无法继续自动推进；需要继续升级请新建覆盖有效时间窗口的计划，不要依赖恢复或手动推进抢在下一轮扫描前执行 |
| 中止 | 计划 `active` 或 `paused` | 是 | 不再投递新 offer；未投递（`pending`）和已投递但未执行（`offered`）的终端标记为「已跳过」；其中 `pending` 直接跳过、不写错误码，`offered` 跳过时写入 `rollout_aborted` 与原因；已进入接收/下载/替换阶段的终端继续由 Agent 完成并回报。中止不可恢复 |
| 计划级回滚 | 计划配置了回滚版本，且状态为 `active`、`paused` 或 `completed` | 是 | 按回滚版本创建反向计划，见 4.1 |

补充：

- 计划进入 `completed` 后不再允许启动/推进/暂停/中止，但配置了回滚版本时仍可执行计划级回滚。
- 自动计划也可以手动暂停；恢复后继续按自动推进运行（受窗口/失败阈值约束）。
- 暂停不会撤回已物化的 upgrade action；已开始的升级由 Agent 继续完成并回报。
- 操作失败时界面直接展示服务端错误（例如批次未结束、状态冲突、无可用回滚终端），
  不会提示虚假成功。

### 4.1 计划级回滚

前提：创建源计划时填写了「回滚版本」，且该版本制品覆盖相关平台。

操作步骤：

1. 在源计划详情页点击「计划级回滚」，填写原因并确认。
2. 系统为源计划中**已 `verified`** 的终端创建反向计划：
   - 目标版本取源计划的回滚版本；
   - 单批 100%，`rollback=true`，关联源计划；
   - 固定为**手动启动且不自动推进**；
   - 只有上报 `agent:upgrade_offer_v2=supported` 的终端会进入反向计划；缺少该能力的
     终端会被排除（计入审计中的排除数量）。
3. 创建成功后页面提示「已创建反向回滚计划，请在反向计划中启动」并跳转到新计划详情页。
4. 在反向计划详情页点击「启动」，投递降级 offer；等待终端回报，只有达到 `verified`
   才算回滚确认完成。源计划状态不会因此自动修改。

常见失败原因：

| 现象/错误 | 原因 | 处理 |
| --- | --- | --- |
| 源计划未配置回滚版本 | `rollback_version_missing` | 新建计划时填写回滚版本 |
| 回滚版本缺制品 | `artifact_missing` / `rollback_version_missing` | 补齐回滚版本对应平台制品并刷新发布索引 |
| 没有可回滚的已验证终端 | 服务端返回「没有可回滚的已验证端点」（`no_verified_targets`） | 确认源计划中存在 `verified` 终端，且终端已上报 `agent:upgrade_offer_v2` 能力、未被撤销/卸载、不在回滚版本 |
| 终端仍属于其他进行中计划 | `conflicting_rollout` | 等冲突计划结束后重试 |
| 状态竞争或并发操作 | `rollout_conflict` / 状态冲突 | 刷新计划状态后重试 |

回滚操作写审计 `agent.rollout.rollback`，记录原因、新计划 ID、目标版本与排除数量。

## 5. 自动推进规则

自动推进由 Backend 配置文件的 `agent_rollout` 段控制（严格 YAML 校验，未知字段启动失败；
禁止环境变量覆盖）：

```yaml
agent_rollout:
  scan_interval_seconds: 15
  advance_interval_seconds: 300
```

- `scan_interval_seconds`（默认 15，范围 5–300）：Worker 扫描升级计划的周期。
- `advance_interval_seconds`（默认 300，范围 30–86400）：当前批全部终端进入终态后，到
  自动激活下一批的最小停留时间。
- 两个值都是部署级容量参数，修改后重启 Worker。

自动推进行为：

- 只处理 `status=active`、`auto_advance=true` 且窗口未阻止的计划；包含尚未启动的自动
  计划，窗口开始后由 Worker 自动启动第 1 批。
- 当前批全部终端终态且停留时间已到后自动推进下一批；最后一波结束后计划 `completed`。
- 到 `window_end` 仍未完成 → 自动暂停（`window_elapsed`）。
- 已结束终端的失败率**严格大于** `failure_threshold` → 自动暂停
  （`failure_threshold_exceeded`）。分母为 `failed + verified + rolled_back + skipped`，
  `restarted` 是中间态不计入；只有已结束终端非空时才计算。
- 每轮扫描还会对所有 `active` 计划（包括 `auto_advance=false` 的手动计划）执行幂等
  补物化：当前批中 `pending` 且没有关联 action 的终端会补建 upgrade action，恢复物化
  失败后的现场；**补物化不会推进批次**，手动计划仍需管理员点击「推进下一批」。
- 同一轮扫描会收敛无法完成的 `offered` 终端，释放终端占用让批次结束：
  - 关联 action 从未投递且计划已终态（`completed`/`aborted`/`rolled_back`），或
    `offered_at + agent.upgrade_offer_ttl` 已过 → 终端置 `skipped`；
  - 关联 action 已投递但实际投递时间（缺失时回退 `offered_at`）加
    `agent.upgrade_offer_ttl` 已过且 Agent 无任何回报 → 置 `failed`，
    `error_code=offer_expired`。迟到的 Agent 结果按终态幂等忽略。
  - 物化 action 时写入 `expires_at = now + agent.upgrade_offer_ttl`，投递时 offer
    deadline 取 `min(now + agent.upgrade_offer_ttl, action.expires_at)`。
- 自动推进复用状态机的启动/推进/暂停能力，并受状态 CAS 保护；多 Worker 并发扫描只有
  一个生效，重复调用按 no-op 处理。Worker 自动动作写审计：
  `agent.rollout.start`（窗口开始后自动启动）、`agent.rollout.promote`（自动推进）、
  `agent.rollout.complete`（自动完成）、`agent.rollout.pause`（自动暂停），
  Actor 为 `system/system`；审计写入失败只记日志，不回滚状态。

## 6. 单个终端手工升级

不经过升级计划的单终端操作：

1. 进入「AI BOM → 终端」。
2. 在目标终端行点击「升级」，打开「升级端点」弹窗。
3. 选择发布索引中与终端 OS/架构匹配的目标版本（发布索引不可用时才手动输入版本号）。
4. 提交后服务端执行与计划同等的只读预检：目标版本存在、终端有匹配制品、目标版本高于
   当前版本、不低于最低来源版本等。预检失败时弹窗保留并列出具体问题，不关闭弹窗。
5. 通过后提示「升级任务已下发（pending）」。终端列表版本列展示「已下发·等待回报」、
   「端点已接受」「下载中」「校验中」「应用中」、失败等阶段（带升级动作记录时以该
   阶段标签为准）；当升级动作记录清除且 Agent 重启后上报的实际版本等于目标版本时，
   才显示「已确认」。**已下发不等于已升级。**

手工升级没有计划批次、自动推进与回滚编排；批量、可暂停、可回滚的升级应使用升级计划。

## 7. 状态与字段参考

### 7.1 状态标签

- 计划：`active` 进行中（含尚未启动、等待窗口开始）、`paused` 已暂停、`completed`
  已完成、`aborted` 已中止、`rolled_back` 已回滚（历史枚举；计划级回滚现在通过新建
  反向计划表达，不把源计划改成该状态）。
- 批次：`pending` 待开始、`active` 进行中、`paused` 已暂停、`completed` 已完成、
  `failed` 失败。
- 终端：`pending` 待投递 → `offered` 已投递 → `acknowledged` 已接收 →
  `downloading` 下载中 → `applying` 替换中 → `restarted` 已重启待确认 →
  `verified` 已验证；另有 `failed` 失败、`rolled_back` 已回滚、`skipped` 已跳过。
  详情页展示分组把已接收/下载中/替换中归为「执行中」，已重启归为「待验证」。
- 暂停原因：系统自动暂停显示「失败率超过阈值，已自动暂停」或「执行窗口已结束，已自动
  暂停」；管理员手动暂停填写的原因原样显示。

### 7.2 错误码

`error_code` 优先使用 Agent 结果中精确匹配的稳定码；其他失败/回退原因统一记为
`upgrade_failed`。Agent 返回的原文保留在 `error_detail`（单行，截断 200 字符），可在
终端执行回执抽屉查看。

| 错误码 | 含义 |
| --- | --- |
| `below_min_source_version` | 终端当前版本低于目标版本要求的 `min_source_version` |
| `downgrade_rejected` | 非回滚场景尝试降级 |
| `signature_invalid` | offer 验签失败 |
| `offer_expired` | 超过 offer 有效期 |
| `artifact_digest_mismatch` | 制品摘要与发布索引不一致 |
| `upgrade_failed` | 其他升级/回退失败，具体原因看 `error_detail` |
| `rollout_aborted` | 因计划中止而被跳过；仅已投递（`offered`）的 target 写入该码与原因，未投递（`pending`）直接跳过且不写错误码 |
| `endpoint_revoked` / `endpoint_uninstalled` | 终端撤销或卸载导致非终态 target 被跳过 |

终端撤销（`revoked`）或卸载完成（`uninstalled`）时，控制面会在同一事务把该终端所有
非终态 target 置为 `skipped`，避免当前批次永久等待。

Unix 终端就绪超时回滚：新版本在 `ReadinessTimeout`（90 秒）内未连上控制面时，Agent
恢复 `.previous`、停止进程让服务管理器拉起旧版本；旧版本启动后上报失败
（原因 `health_check_failed`），控制面把 target 置为 `failed`。

### 7.3 offer 未投递（withheld）原因

控制面在签名/发送 upgrade offer 前会复核以下情况，命中时 target 保持非终态并记录日志：

- 回滚 offer 缺少 `agent:upgrade_offer_v2` 能力：不会降级到 v1 以免旧 Agent 误用；
- 计划已不再活跃（如已 `completed`/`aborted`）；
- target 已终态或已跳过。

### 7.4 offer 载荷版本与终端绑定

| 载荷 | 触发条件 | 绑定字段 |
| --- | --- | --- |
| v1 | 默认 | `version`、`os`、`arch`、`artifact_sha256`、`deadline`、`job_id` |
| v2 | 终端上报 `agent:upgrade_offer_v2=supported` | v1 + `min_source_version`、`rollout_id`、`rollback` |
| v3 | 终端上报 `agent:upgrade_offer_v3=supported` | v2 + 注册绑定的 `installation_id`、`endpoint_id` |

- v3 载荷追加安装/终端 ID，Agent 用本地 identity 重算并校验，ID 不符即拒绝，防止跨终端
  重放。
- 旧 Agent 继续接收字节不变的 v1/v2；新 Agent 先试 v3，再回退 v2/v1，兼容尚未升级的
  控制面。
- 只有本地 identity 同时能解析 `installation_id` 与 `endpoint_id` 时 Agent 才上报
  `agent:upgrade_offer_v3=supported`；缺少 `endpoint_id` 时使用 v2。

### 7.5 预检错误码

| 错误码 | 界面含义 | 处理 |
| --- | --- | --- |
| `release_index_invalid` | 发布索引缺少目标版本或目标版本为空 | 检查/补齐 `release-index.yaml` |
| `artifact_missing` | 目标版本缺少某些 OS/架构制品 | 补齐对应平台制品 |
| `below_min_source_version` | 终端版本低于最低升级来源版本 | 先升级到允许的中间版本 |
| `already_on_version` | 终端已不低于目标版本（普通升级不允许降级） | 已自动排除；若为计划级提示说明范围内没有可升级终端，调整范围或改用回滚 |
| `conflicting_rollout` | 终端已属于另一个非终态升级计划 | 等冲突计划结束后重试 |
| `rollback_version_missing` | 回滚版本缺制品或源计划未配置回滚版本 | 补齐制品或创建计划时填写回滚版本 |
| `no_selected_endpoints` | 仅百分比范围：候选非空但稳定哈希一个终端都没选中 | 提高抽样比例或调整目标版本（自动化场景）；控制台当前未收录对应中文标签，页面会直接显示原始错误码 |

`group`/`labels`/`percent` 均自动排除当前版本已不低于目标版本的终端并计数；已排除终端
不会产生端点级 `already_on_version` 问题。

## 8. 排障

| 现象 | 检查位置 | 处理 |
| --- | --- | --- |
| 自动计划不推进 | 计划详情推进方式、状态与「下一步」说明；窗口是否已开始；当前批是否还有非终态终端；是否仍在 `advance_interval_seconds` 停留期；Worker 容器/进程是否运行 | 启动 Worker；修正计划或等待终端终态 |
| 计划停在「已暂停」 | 计划详情状态副行与暂停原因 | `failure_threshold_exceeded`：先处理失败终端，再决定「恢复」或「计划级回滚」；`window_elapsed`：恢复后 Worker 下一轮扫描会再次自动暂停，继续升级请新建覆盖有效时间窗口的计划 |
| 终端一直「已投递」 | 终端是否在线；offer TTL（`agent.upgrade_offer_ttl`，默认 24h）；gRPC 连接；终端能力 `agent:upgrade_offer_v2`/`v3` | 恢复连接；从未投递的 offered 在计划终态或 `offered_at + TTL` 后由 Worker 置为已跳过；已投递但 `delivered_at + TTL` 后无回报置为失败（`offer_expired`） |
| 终端失败 | 点击终端行查看「终端执行回执」中的错误码、错误详情、投递/重启/验证时间；按第 7.2 节对照；查看 Agent 日志 `/var/log/axivow-agent.log` 与发布索引摘要/签名 | 修复制品或终端后重建计划；凭据与密钥不要写入文档或工单 |
| 回滚按钮不可见或失败 | 源计划是否配置回滚版本；状态是否在 `active`/`paused`/`completed`；错误提示按 4.1 表 | 补齐回滚版本或等冲突结束后重试 |
| 预检提示端点已达标 | 确认页排除终端数量与排除原因 | 属预期跳过；若全部被排除会提示范围内没有可升级终端，调整范围或改用计划级回滚 |
| 系统指标 `/metrics` 返回 503 `metrics_unavailable` | 数据库连通性；API/Worker 日志 | 该指标出口查询数据库失败时不会输出全 0；修复数据库后重试，不接受 503 当 0 健康 |

## 9. 指标与审计

### 9.1 指标出口

`GET /metrics` 是根路径、无会话认证的部署级聚合，每次抓取直接查询数据库；生产必须由
NGINX 等反向代理限制到运维网段访问，不在应用层提供匿名权限模型。相关指标：

- `agent_rollout_targets{status="failed"}`：失败终端数；
- `agent_rollout_paused{reason="failure_threshold_exceeded"}`：失败率触发暂停的计划数；
- `agent_rollout_upgrade_seconds{quantile="0.95"}`：升级耗时 P95。

完整指标：`agent_rollout_rollouts{status}`、`agent_rollout_targets{status}`、
`agent_rollout_waves{status}`、`agent_rollout_paused{reason}`、
`agent_rollout_upgrade_seconds{quantile="0.5"|"0.95"}`、`agent_rollout_upgrade_seconds_max`、
`agent_rollout_upgrade_verified_total`。

`agent_rollout_paused{reason}` 标签有界：只有系统写入的 `failure_threshold_exceeded`、
`window_elapsed` 保留原值，管理员自定义原因一律合并为 `manual`。查询失败返回
503 `metrics_unavailable`。

### 9.2 审计

控制台「系统管理 → 审计日志」可按操作人、动作、结果和时间查看记录。当前动作筛选
目录未收录 `agent.rollout.*`，这些动作会直接以原始 action 名称展示，也无法通过动作
下拉筛选；自动动作的 Actor 为 `system/system`，页面操作人列会显示为
「未知操作人 · system」。升级计划相关动作：

- `agent.rollout.create`、`agent.rollout.start`、`agent.rollout.promote`、
  `agent.rollout.complete`、`agent.rollout.pause`、`agent.rollout.resume`、
  `agent.rollout.abort`、`agent.rollout.rollback`；
- Worker 自动启动/推进/完成/暂停的审计 Actor 为 `system/system`，diff 中包含
  `trigger=auto`、批次序号或暂停统计等字段；
- `agent.rollout.create` 的 diff 只记录摘要字段：`target_version`、波次数量
  （`waves`）、`auto_advance` 与 `started`，不包含设备组、失败阈值、窗口和回滚版本
  等完整请求参数；回滚审计记录原因、新计划 ID、目标版本与排除数量。

## 10. 演练清单（测试环境）

> 演练只在测试组织/测试终端执行，不要在生产组织制造失败。所有失败状态按实际记录，
> 未验证项写「未确认」，不能视为通过。

1. 备份 `deployments/docker/agent-releases/release-index.yaml`，确认目标版本与回滚版本
   制品都存在。
2. 准备两台测试 VM 在控制台显示在线，并属于同一设备组。
3. 在「AI BOM → Agent 发布」创建两批计划：
   - 第 1 步选择目标版本、回滚版本和测试设备组；
   - 第 2 步配置两批比例（例如 50%/50%），自动推进保持开启，执行窗口留空，失败阈值
     按演练目标设置；
   - 第 3 步核对预检通过、排除终端符合预期后创建计划。
4. 自动计划在窗口未设置或已开始时创建后立即启动第 1 批。进入详情页确认：
   - 批次进度显示第 1 批为进行中；
   - 终端执行中两台测试 VM 从「待投递」先后进入「已投递」「执行中」「待验证」；
   - 最终变为「已验证」且进度条 `2/2 已验证`。
5. 等待 `advance_interval_seconds` 停留时间后，确认 Worker 自动推进第 2 批（第 1 批完成、
   第 2 批进入进行中）并最终完成。若配置为手动推进，则当前批全部终态后点击「推进下一批」。
   计划完成后，配置了回滚版本时可点击「计划级回滚」创建反向计划，在反向计划详情页点击
   「启动」，确认终端版本回落并再次达到 `verified`。
6. 手动推进验证：创建时将「自动推进」关闭，确认创建后提示到详情页启动；在详情页点击
   「启动」后第 1 批开始投递，当前批未结束时点击「推进下一批」应失败提示，全部终态后
   再推进成功。
7. 窗口演练（测试配置）：设置覆盖当前时间窗口且启用自动推进的计划，让计划至少留下一批
   在窗口结束后仍未完成，确认 Worker 自动暂停，暂停原因显示「执行窗口已结束，已自动
   暂停」。注意若窗口内计划已完成，不会再出现 `window_elapsed` 暂停。尝试「恢复」后应
   观察到 Worker 下一轮再次暂停；需要继续升级时新建一个覆盖有效时间窗口的计划。
8. 失败率演练：在**测试**发布目录篡改一台测试终端对应制品的 `file_sha256`，在控制台
   创建 `auto_advance=true`、窗口覆盖当前时间、失败阈值为 `0` 的计划。注意发布索引
   条目按 OS/架构共享而非单台终端专属，修改后该平台所有目标终端都会校验失败，应只用
   一台匹配该平台的测试终端或将计划范围限制在测试设备组。确认终端变为「失败」
   （回执中错误码为 `artifact_digest_mismatch`，详情含摘要不匹配说明）、计划自动暂停
   并显示「失败率超过阈值，已自动暂停」、审计日志出现 `agent.rollout.pause`、对应
   指标计数增加。演练后恢复发布索引。
9. 清理：对剩余未结束计划点击「中止」并填写原因；撤销或重装测试终端；删除测试用发布
   索引备份。

VM 侧版本核对（升级前后各执行一次；主机/用户为占位符，实际值维护在 `CLAUDE.local.md`，
凭据只从 `AXIVOW_VM_PASSWORD` 或 SSH 密钥读取，不写入文档或仓库）：

```bash
export AXIVOW_VM_HOST="<vm-host>"
export AXIVOW_VM_USER="<vm-user>"

# 升级前：只记录当前版本
scripts/vm-agent-verify.sh --host "$AXIVOW_VM_HOST" --user "$AXIVOW_VM_USER" \
  --agent-config /etc/axivow/agent.yaml \
  --service-label com.axivow.agent

# 升级/回滚后：断言版本等于目标版本
scripts/vm-agent-verify.sh --host "$AXIVOW_VM_HOST" --user "$AXIVOW_VM_USER" \
  --agent-config /etc/axivow/agent.yaml \
  --service-label com.axivow.agent \
  --expect-version 0.5.0
```

`--expect-version` 会断言 `axivow-agent version` 输出与给定版本一致；不带该参数只记录
版本。脚本的服务检查覆盖 macOS（`--service-label`）与 Linux（`--service-unit`，如
`axivow-agent.service`），Windows 需按 [Endpoint Agent 手动验收](agent-manual-test.md)
单独人工验证。

## 11. 相关文档

- [管理员操作手册](../product/axivow-admin-guide.md)：控制台页面与日常任务入口
- [部署与维护手册](production-deployment.md)：Agent 版本签名、发布与 Control Plane 升级
- [Endpoint Agent 手动验收](agent-manual-test.md)：三平台安装、权限、升级与卸载实机验收
