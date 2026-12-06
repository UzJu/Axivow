# 端点采集覆盖状态语义修复（ScanScope Outcome）设计

- 状态：修订版（2026-12-06），待审阅
- 范围：Agent 扫描范围（discovery scope）的上报语义、Backend 存储与透传、控制台采集覆盖聚合与展示
- 决策：在上报契约中新增 scope 结果枚举，区分「完整」「本次真实缺口」「平台不支持」「不适用」；`complete` 继续保留并保持既有 tombstone 语义
- 不包含：资产移除推断逻辑变更、策略/安全判定变更、组织级覆盖报表、历史数据回填

## 1. 背景与问题

终端列表的「采集覆盖」列当前恒为「部分」，失去区分度。已确认的原因：

- 前端判定规则是「任意 `scope.complete=false` → 端点部分」（`frontend/src/components/AIInventory/model.ts` 的 `endpointCoverageState`）；
- Agent 每台终端都会上报两类设计上必然不完整的 scope：
  - `cline-desktop`：非 macOS 平台无法核实 Desktop 安装路径（`agent/internal/discovery/cline/discover.go`）；
  - `mcp-tool:*`：工具清单来自被动 `tool.describe`，不构成完整 `tools/list`（`agent/internal/discovery/mcptools/mcptools.go`）；
- 这两类 scope 表达的是「平台/实现无法完整观测」的永久限制，而不是「本次扫描有文件读失败或漏扫」。当前 `complete: bool` 一个字段承载两种含义，消费方（前端、未来的报表与合规视图）无法正确区分；
- 实际数据验证：4 台终端的 `inventory-summary` 均包含上述 `complete=false` 条目，因此全部显示「部分」。

快照级 `complete` 承担安全职责：Backend 只在 `complete=true` 的资产快照上推断移除（tombstone）。需要明确：Backend 当前**不读取 scope 级 `complete`** 做任何推断（tombstone 依据快照级 `complete` 与资产来源作用域），scope 字段只服务于控制台可观测性。本次修复不改变这些语义，`outcome` 也不参与任何资产移除判断。

## 2. 目标与非目标

### 目标

1. 每条 scope 能无损表达四种状态：完整、本次真实缺口、平台/实现不支持、不适用。
2. 端点级采集覆盖按固定判定顺序聚合：未上报 → 真实缺口（部分）→ 仅平台限制（覆盖完成）→ 完整。
3. 控制台能分别展示「N 项已知限制」与「N/M 个范围未完成」，后者才代表可修复的采集问题。
4. 旧 Agent 与旧数据保持保守语义（不完整即缺口），不会被误报为完整或安全通过。
5. 新 Agent → 旧 Backend、旧 Agent → 新 Backend 均不破坏现有行为。

### 非目标

- 不修改 `complete` 控制资产 tombstone 的逻辑，也不让 `outcome` 参与资产移除推断。
- 不新增策略、告警、合规评分或组织级覆盖率指标。
- 不为存量 scope 行回填状态；下一次扫描自然覆盖。
- 不把「未安装产品」从扫描范围中移除（"checked and empty" 语义保持不变）。

## 3. 状态模型

`ScanScope` 新增 `outcome` 字段：

| outcome | 含义 | complete 约定 |
| --- | --- | --- |
| `complete` | 本次扫描完成，结果可信 | true |
| `partial` | 扫描执行了，但存在读取失败/权限不足/解析不完整 | false |
| `unsupported` | 平台或实现不支持完整观测（如非 macOS 的 cline Desktop、被动 MCP 工具观测） | false（但不算真实缺口） |
| `not_applicable` | 产品未安装，或扫描根不适用于该产品 | false（不参与端点聚合） |
| `""`（未上报） | 旧 Agent 不发送该字段 | 沿用 `complete` |

端点级聚合规则（前端与未来消费方统一口径）：

1. 没有任何 scope → `unknown`（未上报；**不等于完整**）；
2. 存在真实缺口 → `partial`
   - `outcome == partial`，或
   - `complete == false` 且 `outcome` 不是 `unsupported`/`not_applicable`
   - 该规则保证矛盾数据（如 `outcome=complete` 但 `complete=false`）按缺口处理；
3. 否则存在 `unsupported` → `limited`（完整，含已知限制）；`not_applicable` 不参与聚合，既不构成缺口也不构成限制；
4. 否则 → `complete`。

判定顺序固定为：无 scope → `unknown`；存在真实缺口 → `partial`；否则存在 `unsupported` → `limited`；否则 → `complete`。该矩阵写入单元测试。

### 3.1 展示口径

- 真实缺口：显示 `{incomplete} 个范围未完成`（用绝对值，避免分母包含未安装产品的 scope 造成噪音），原因取第一条非空 `reason`；
- 已知限制：只统计 `unsupported`，显示 `{count} 项平台限制`；`not_applicable` 不进入限制计数，也不进入「未完成」分母；
- `partial` 使用橙色（需要处理）；`limited` 使用绿色，主文案为「覆盖完成」，列表单元格不显示限制数量；限制数量与原因只在 Tooltip 中展示。不得使用警告色，也不得把限制文案写成失败。主文案不得使用「完整」，避免与「有限制」自相矛盾。

## 4. 上报契约

### 4.1 Protobuf

`api/proto/axivow/agent/v1/agent.proto` 中 `ScanScope` 增加：

```proto
message ScanScope {
  string scope_key = 1;
  string kind = 2;
  string path = 3;
  bool complete = 4;
  int64 asset_count = 5;
  string reason = 6;
  // 本次扫描的结果性质。UNSPECIFIED 表示旧 Agent 未上报，消费方按 complete 解释。
  ScanScopeOutcome outcome = 7;
}

enum ScanScopeOutcome {
  SCAN_SCOPE_OUTCOME_UNSPECIFIED = 0;
  SCAN_SCOPE_OUTCOME_COMPLETE = 1;
  SCAN_SCOPE_OUTCOME_PARTIAL = 2;
  SCAN_SCOPE_OUTCOME_UNSUPPORTED = 3;
  SCAN_SCOPE_OUTCOME_NOT_APPLICABLE = 4;
}
```

通过 `buf generate`（`buf.gen.yaml`）重新生成 `api/gen/agent/v1`，不手工编辑生成物。该变更为 additive，旧 Backend 忽略未知字段。

### 4.2 OpenAPI

`api/openapi/axivow.yaml` 的 `DiscoveryScope` schema：

- 新增可选 `outcome`：`{ type: string, enum: [complete, partial, unsupported, not_applicable] }`；缺失表示旧数据/旧 Agent；
- 修正 `kind` 的 enum：当前契约写 `[home, project]`，实际上报值还包括 `activity`、`install`、`mcp_tool`，同步补齐，避免契约与实现不一致。

## 5. Agent 改动

### 5.1 领域类型

`agent/internal/inventory/asset.go` 的 `ScopeResult` 增加 `Outcome ScopeOutcome`，并定义带类型的字符串常量（`complete`/`partial`/`unsupported`/`not_applicable`）。

`agent/internal/app/discovery.go` 的 `toProtoSnapshot`：

- `Outcome` 为空时按 `Complete` 推导（true → COMPLETE，false → PARTIAL），保证未显式标注的既有扫描自动获得正确语义；
- 显式 `Outcome` 映射到 proto 枚举；`Complete` 原样传递。

wire 映射（两端必须一致，均由测试覆盖）：

| 领域常量 / DB / JSON | proto 枚举 |
| --- | --- |
| `complete` | `SCAN_SCOPE_OUTCOME_COMPLETE` |
| `partial` | `SCAN_SCOPE_OUTCOME_PARTIAL` |
| `unsupported` | `SCAN_SCOPE_OUTCOME_UNSUPPORTED` |
| `not_applicable` | `SCAN_SCOPE_OUTCOME_NOT_APPLICABLE` |
| `""`（未上报） | `SCAN_SCOPE_OUTCOME_UNSPECIFIED` |

### 5.2 cline

`agent/internal/discovery/cline/discover.go`：

- `cline-desktop`（`opts.GOOS != "darwin"`）：`Complete` 保持 false；有 cline 产品证据 → `Outcome = unsupported`（产品在用，但该平台无法核实 Desktop 安装），无产品证据 → `Outcome = not_applicable`（产品未安装）。与 `cline-documents` 共用同一「产品证据」判定，不增加额外探测；
- `cline-documents`（`documentsKnown=false`）：
  - 本次扫描发现 cline 安装证据或活动证据（安装资产或 `~/.cline` 活动资产）→ `Outcome = partial`（产品在用，但无法定位 Documents，属真实缺口）；
  - 无任何产品证据 → `Outcome = not_applicable`（产品未安装，不构成缺口）。
  - 实现依据：在 assets 去重排序后，检查是否存在 cline 的 install 资产（`source_key` 前缀 `install:`）或 `~/.cline` 活动资产；两者皆无才判 `not_applicable`。单测必须覆盖「有安装无 Documents」「有活动无 Documents」「完全无证据」三种情况。

### 5.3 mcptools

`agent/internal/discovery/mcptools/mcptools.go` 的 `ScopeResult`：

- 基线读取/解析不完整（`r.Incomplete=true`）→ `Outcome = partial`（本次真实缺口）；
- 否则 → `Outcome = unsupported`（被动观测不是权威清单，属永久限制）；
- `Complete` 保持 false。该字段控制「不得据此推断工具移除」，与 outcome 无关，修复不得改变。

### 5.4 其他产品

claude-code、codex、cursor 等现有 discovery 包生成的 scope 默认留空，由 5.1 的兜底按 `complete` 推导；后续需要细分时可逐产品显式标注，不影响契约。

## 6. Backend 改动

1. `backend/internal/inventory/discovery_scope.go`：`DiscoveryScope` 增加 `Outcome string`（JSON `outcome,omitempty`；空值不输出，与 OpenAPI 可选字段一致）。
2. `backend/internal/transport/agentgrpc/assets.go`：proto 枚举 → 领域字符串；`UNSPECIFIED` → 空字符串；未知枚举值 → 空字符串（保守退回 `complete` 语义）。
3. 迁移 `backend/migrations/00125_discovery_scope_outcome.sql`：

```sql
-- +goose Up
ALTER TABLE endpoint_discovery_scopes
    ADD COLUMN outcome text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE endpoint_discovery_scopes DROP COLUMN IF EXISTS outcome;
```

4. `backend/internal/storage/postgres/discovery_scope.go`：INSERT/UPDATE/SELECT 增加 `outcome`。
5. `backend/internal/storage/postgres/inventory_summary.go`：`endpointInventoryScopesQuery` 增加 `outcome` 列与扫描字段。
6. Backend 不做聚合判定、不回填、不改变 tombstone；**快照级** `complete` 仍是资产移除的唯一依据（scope 级字段只用于展示）。

## 7. 前端改动

1. `frontend/src/pages/endpoints/service.ts`：`DiscoveryScope` 增加 `outcome?: 'complete' | 'partial' | 'unsupported' | 'not_applicable' | ''`。
2. `frontend/src/components/AIInventory/model.ts`：
   - `EndpointCoverageState` 扩展为 `'complete' | 'limited' | 'partial' | 'unknown'`；
   - `endpointCoverageState` 按第 3 节判定顺序实现；
   - `endpointCoverageOverview` 只统计真实缺口（现状不变，但需排除 unsupported/not_applicable）；
   - 新增 `endpointCoverageLimitations(scopes)` 返回 `unsupported` 的数量、scope kind 与首条原因（`not_applicable` 不计入）。
3. `frontend/src/pages/endpoints/index.tsx`「采集覆盖」列：
   - `complete`：绿色「完整」；
   - `limited`：绿色「覆盖完成」，列表单元格不显示限制数量，Tooltip 列出限制数量与原因，说明这些是平台/实现限制而非漏扫；不得写成「完整」；
   - `partial`：橙色「部分」，Tooltip 显示 `{incomplete} 个范围未完成：{reason}`（绝对值，见 3.1）；
   - `unknown`：「未上报」。
4. i18n：新增 `pages.endpoints.coverage.limited`、`limitedTooltip` 等 key；按现有模式同步全部 8 个 locale（至少保证 key 完整，文案先以中文/英文为准，其余语言回退英文或按现有翻译习惯补齐）。
5. `frontend/src/components/AIInventory/discovery-scopes.tsx`（终端详情的发现范围表格）必须同步四态，不能继续只按 `complete` 显示「完整/不完整」：
   - `complete` → 完整；`partial` → 部分（附原因）；`unsupported` → 平台不支持；`not_applicable` → 不适用；旧数据（无 outcome）按 `complete` 显示；
   - 顶部统计从「X 完整」改为分别展示完整、缺口、限制数量，旧数据仍按 `complete` 归类；
   - 对应 i18n key 在 `component.aiInventory.scopeStatus.*` 下新增，8 个 locale 同步。

不改动部门列、库存汇总或风险标签。

## 8. 兼容性

| Agent 版本 | Backend 版本 | 行为 |
| --- | --- | --- |
| 旧（无 outcome） | 新 | outcome 为空，前端按 `complete` 旧语义：不完整即缺口（保守，不误报安全） |
| 新 | 旧 | proto 新字段被忽略；`complete` 语义不变，行为与今天一致 |
| 新 | 新 | 按四态语义正确聚合 |

发布顺序建议：Backend + 迁移 → 前端 → Agent。Agent 升级前，控制台仍显示「部分」，属预期；新 Agent 上报后自动收敛，无需数据回填。

## 9. 测试

- Agent：
  - cline：非 darwin 时 `cline-desktop` 按有无产品证据得到 `unsupported`/`not_applicable`（darwin 不产生该 scope）；Documents 缺失时按有无产品证据得到 `partial`/`not_applicable`；
  - mcptools：`Incomplete` 真/假分别得到 `partial`/`unsupported`，且 `Complete` 恒为 false；
  - `toProtoSnapshot`：空 outcome 的兜底推导、显式 outcome 映射、UNSPECIFIED 往返。
- Backend：
  - agentgrpc 映射矩阵（含 UNSPECIFIED 与未知枚举）；
  - 存储 round-trip 与旧行默认空串；
  - `EndpointInventorySummaries` 返回 outcome。
- 前端：
  - `endpointCoverageState` 全矩阵：无 scope、全 complete、仅 unsupported、仅 not_applicable（应判 complete）、真实缺口、缺口+限制混合、旧数据（无 outcome 且 complete=false）、矛盾数据；
  - `endpointCoverageOverview`/`endpointCoverageLimitations` 计数与原因；
  - 列表列渲染与 Tooltip 文案（含 i18n key 完整性）；
  - `DiscoveryScopeTable` 四态渲染与统计口径（含旧数据）。
- 集成：旧版本 Agent 上报到新 Backend，确认列表仍显示「部分」且原因可解释。

## 10. 涉及文件（预估）

- 协议：`api/proto/axivow/agent/v1/agent.proto`、`api/gen/agent/v1/*`（生成）、`api/openapi/axivow.yaml`
- Agent：`agent/internal/inventory/asset.go`、`agent/internal/app/discovery.go`、`agent/internal/discovery/cline/discover.go`、`agent/internal/discovery/mcptools/mcptools.go` 及对应测试
- Backend：`backend/internal/inventory/discovery_scope.go`、`backend/internal/transport/agentgrpc/assets.go`、`backend/migrations/00125_discovery_scope_outcome.sql`、`backend/internal/storage/postgres/discovery_scope.go`、`backend/internal/storage/postgres/inventory_summary.go` 及对应测试
- Frontend：`frontend/src/pages/endpoints/service.ts`、`frontend/src/components/AIInventory/model.ts`、`frontend/src/components/AIInventory/discovery-scopes.tsx`、`frontend/src/pages/endpoints/index.tsx`、`frontend/src/locales/*/pages/inventory.ts`、`frontend/src/locales/*/pages/gateway.ts` 及对应测试

## 11. 风险与取舍

### 11.1 备选方案

| 方案 | 取舍 |
| --- | --- |
| A. 新增 `outcome` 枚举（选定） | 语义无损、可扩展；需要改 proto 与三层适配，改动面最大 |
| B. 不适用 scope 不上报 | 零契约变更，但丢失已知限制信息，破坏 "checked and empty" 语义，各版本行为不一致 |
| C. 前端按 `scope_key`/reason 白名单排除 | 改动最小，但把业务语义硬编码进 UI，新增产品即失效 |
| D. 仅新增 `applicable bool` | 能区分「不适用」，但无法区分「平台不支持」与「产品不适用」，也无法表达「产品在用但平台无法完整观测」 |

### 11.2 主要风险

- 旧 Agent 在升级前仍显示「部分」：接受，属于真实的信息缺失，不以展示层假装修复。
- `outcome` 不参与 tombstone：避免一次展示层修复改变资产移除的安全语义。

## 12. 验收标准

1. 新 Agent 上报后，仅存在 `cline-desktop`/`mcp-tool` 限制的终端显示绿色「覆盖完成」，hover 显示限制数量与原因；
2. 人为制造读取失败（或 MCP 基线 `Incomplete=true`）时，该终端显示「部分」，Tooltip 给出未完成范围与原因；
3. 旧 Agent（无 outcome）上报时仍显示「部分」，不会被误报为完整；
4. 没有任何 scope 上报时显示「未上报」，不显示「完整」；
5. `curl /api/v1/endpoints/inventory-summary` 返回的 scope 含 `outcome`，空值被省略；数据库旧行读出为空串。
