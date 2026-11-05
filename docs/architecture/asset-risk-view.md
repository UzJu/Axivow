# AI BOM 资产风险视图（P0–P2）实施契约

本文是实现「资产列表/详情显示风险」的共享契约。所有并行实现的 Agent/Backend/Frontend 以此为准；字段语义、权限边界和关联键不得各自另立。

## 目标与边界

- AI BOM 的资产台账不改变：`assets` / `asset_versions` / 观测模型仍是权威清单。
- 风险只在资产读路径上聚合，不复制风险原文，不把未检查写成安全。
- 组件评估风险与运行时风险**分来源展示**，不把不同来源的数量相加，不用端点级证据冒充资产级事实。
- 不在本阶段引入物化视图或异步 rollup。

## 风险来源与关联语义

| source | 证据存储 | 关联键 | 权限 | 关联性质 |
|---|---|---|---|---|
| `skill_findings` | `findings` | `asset_id`（直接） | `findings:read` | 直接、已存储 |
| `mcp_config` | `assets` + 观测 + 工具目录实时计算 | `mcp_server.asset_id`（直接） | `assets:read` | 直接、读时计算 |
| `runtime_alerts` | `runtime_alerts` | `asset_id`（P2 新增）；缺失时按 Skill 名称 + 同端点 + 会话证据推断 | `runtime:read` | 直接或 `inferred` |
| `sensitive_events` | `runtime_events._axivow_dlp` | `runtime_events.asset_id`（P2 新增）；缺失时同上推断 | `runtime:read` | 直接或 `inferred` |

推断关联的 `link_basis` 只能是 `skill_name_endpoint`、`session_endpoint` 或 `endpoint`，且必须 `inferred: true`。歧义（同名多个资产）时不得任选一个：不返回该来源，或返回 `limitations` 说明未归属。

## API

`GET /api/v1/assets/risk-summary?asset_ids=<id,id>&sources=skill_findings,mcp_config`

- `asset_ids` 1–200 个，逗号分隔；其他筛选（`asset_type`、`agent_product`、`endpoint_id`）可选。
- 基础权限 `assets:read`；`skill_findings` 额外要求 `findings:read`，`runtime_alerts` / `sensitive_events` 额外要求 `runtime:read`。
- 无权的来源不返回数据，资产条目写入 `unauthorized_sources`，顶层汇总同样列出；**不得返回 `none`**。
- 响应信封：

```json
{
  "items": [
    {
      "asset_id": "…",
      "asset_type": "skill",
      "name": "…",
      "agent_product": "claude-code",
      "risk_state": "assessed",
      "risk_level": "high",
      "sources": [
        {
          "source": "skill_findings",
          "risk_level": "high",
          "finding_count": 3,
          "open_finding_count": 2,
          "coverage_gap_count": 1,
          "by_severity": {"critical":0,"high":2,"medium":1,"low":0,"info":0},
          "last_seen_at": "2026-11-01T10:00:00Z",
          "last_assessed_at": "2026-11-01T09:58:00Z",
          "assessment_state": "completed",
          "link_basis": "asset_id",
          "inferred": false,
          "limitations": []
        }
      ],
      "unauthorized_sources": ["runtime_alerts"],
      "limitations": []
    }
  ],
  "summary": {
    "assets_total": 20,
    "assets_with_risk": 5,
    "assets_assessed_none": 7,
    "assets_not_assessed": 8,
    "assets_unknown": 0,
    "by_severity": {"critical":0,"high":2,"medium":3,"low":0,"info":0}
  },
  "unauthorized_sources": ["runtime_alerts"]
}
```

## 风险等级与状态

- 等级顺序：`critical > high > medium > low > info > none`；无法得出结论用 `unknown`。
- 单一来源：取该来源有效证据的最高严重度。
- 资产：取所有**已授权且有结论**来源的最高等级；不跨来源相加计数。
- `risk_state`：
  - `assessed`：至少一个来源完成检查，`risk_level` 为 `none` 或具体等级；
  - `not_assessed`：所有来源都未执行；
  - `unknown`：有来源执行但结论不完整/失败/无可判定数据；
  - `not_authorized`：所有请求来源都因权限被过滤。
- `coverage.*` 只计入 `coverage_gap_count`，不进入 `finding_count` 或等级。
- 已处置的 `false_positive`、`resolved` 不计入风险；`open`、`triaged`、`remediation_requested`、`accepted_risk` 计入，`open_finding_count` 只统计 `open`。
- Skill findings 按 `asset_id` 聚合；若最新 `asset_version` 没有检测而旧版本有，返回旧版本风险并写入 `limitations: ["latest_version_not_assessed"]`，不隐藏历史证据。
- MCP 风险直接复用 `AssessMCPServerRisk` 的 `risk_level` / `finding_count` / `findings`，列表只返回摘要，不返回完整 findings。

## P2：事件与资产的稳定关联

新增列（迁移）：

- `runtime_events.asset_id`、`asset_version_id`、`asset_link_source`。
- `runtime_alerts.asset_id`、`asset_version_id`、`asset_link_source`。
- 索引：`(organization_id, asset_id, observed_at desc)`、`(organization_id, asset_id, last_seen desc)`，以及告警会话反查的表达式索引。

摄入顺序：

1. Agent 上报了 `asset_id` 且该资产属于当前组织：采用，`asset_link_source=agent`；版本由 Backend 从该端点观测补全。
2. Agent 未上报：Backend 用事件字段解析——
   - Skill：`normalized_fields.tool_name='Skill'` 且 `normalized_fields.tool_input.skill` 等于资产名；要求同端点 `state='observed'`，产品一致（双方都有产品时）。
   - MCP：工具名按 `mcp__<server>__<tool>` 解析到 `mcp_server` / `mcp_tool` 资产；无法唯一匹配不写入。
   - 唯一匹配：写 `asset_id`，`asset_link_source=backend`；多个匹配：不写资产，`asset_link_source=ambiguous`；没有匹配：留空，`asset_link_source=none`。
3. `asset_version_id` 只有在同端点观测恰好给出一个版本时写入。
4. 运行时告警从触发事件继承资产字段；同一告警后续命中只补充空值，不覆盖已有直接关联。
5. 敏感事件 DTO 增加 `asset_id`、`tool_name`、`tool_input_skill` 只读投影；不新增正文。

历史数据：迁移只加列与索引，不回填；历史事件保持 `asset_link_source=''`（未知），由 P1 的推断来源在读取时补充，不把空值当“无资产”。

## 分层与文件所有权

- 契约：`api/openapi/axivow.yaml`、`api/proto/…/agent.proto`、`api/events/v1/runtime-event.schema.json`、`api/gen/` 由契约负责人单写。
- Backend P0：`backend/internal/inventory/risk*.go`、`backend/internal/storage/postgres/risk_summary*.go`、`backend/internal/transport/http/asset_risk*.go`、`router.go`。
- Backend P1/P2：`backend/internal/runtime/{alerts,sensitive,runtime}.go`、`backend/internal/storage/postgres/{alerts,sensitive_events,runtime,mcp_risk}.go`、`backend/internal/transport/http/{alerts,sensitive_events}.go`、`backend/internal/transport/agentgrpc/events.go`、`backend/internal/inventory/mcp_risk.go`、`backend/migrations/00029_*.sql`。
- Agent P2：`agent/internal/app/{app,events,discovery}.go`、`agent/internal/runtime/event_record*.go`（如需要）。
- Frontend：`frontend/src/services/axivow/asset-risk.ts`、`frontend/src/components/AssetRisk/`、`frontend/src/pages/assets/index.tsx`、`frontend/src/components/AssetCatalog/index.tsx`、`frontend/src/components/AIInventory/model.ts`。

## 验收

- `gofmt`、`go build ./...`、相关包 `go test` 通过。
- OpenAPI 与 Go handler 字段一致；`buf generate` 无额外未提交生成差异。
- 前端 `npm run tsc`、`npm run lint` 通过。
- 手工验证：无权限用户看到 `not_authorized` 而不是 `none`；未检测资产显示 `not_assessed`；同名 Skill 不误归属；不同来源计数不相加。

## 列表页加载策略

- 列表页先加载主数据（资产/终端 inventory），风险作为独立读模型并行补齐；风险列在等待期间必须显示「风险加载中」，不得显示「未检测」或「无风险」。
- 只为实际存在风险来源的资产请求风险（`skill`、`mcp_server`）；插件、指令、Hook、模型端点直接显示「—」，避免把上千个无检测器资产送进风险聚合。
- 风险查询失败时显示「风险未加载」和重试入口；页面其余数据保持可用，且错误文案说明「未加载不代表无风险」。
- 不把风险查询串行放在整页加载之后阻塞首屏；实测单端点风险请求约 300ms，主数据仍是首屏耗时的决定因素。

## 实现状态（本轮）

- P0：`GET /api/v1/assets/risk-summary`、Skill findings / MCP 风险批量聚合、权限过滤、AI Agent/Skill/终端列表风险列与资产详情风险面板已实现。
- P1：MCP tool finding 带 `asset_id`；运行时告警与敏感事件支持直接列聚合和 Skill 会话推断，来源标注 `inferred` / `link_basis`。
- P2：`runtime_events` / `runtime_alerts` 新增资产列与索引；Agent 事件可上报共享资产 ID；Backend 摄入时按 Skill/MCP 名称、端点和产品解析唯一资产，歧义不归属；告警从触发事件继承资产。
- 已知限制：
  - 历史事件不回填；历史 Skill 证据由 P1 读取推断覆盖，历史 MCP 事件保持未知（新事件在摄入时解析）。
  - 模型端点风险仍未进入资产风险汇总，继续使用地址类别展示。
  - 真实浏览器/端点联调未在本轮执行；已完成 Go 测试、PostgreSQL 测试库用例、前端 tsc/lint/单测。
