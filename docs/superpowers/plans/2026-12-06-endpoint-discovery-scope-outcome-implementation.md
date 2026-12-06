# 端点采集覆盖 Scope Outcome 实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 Agent 扫描范围上报中新增 `outcome` 字段，使控制台能区分「完整」「本次真实缺口」「平台不支持」「不适用」，修复采集覆盖列恒为「部分」的问题。

**Architecture:** proto `ScanScope` 新增枚举字段，Agent 逐 scope 标注语义并在组装时兜底推导；Backend 透传并存库（新迁移列），不做判定；前端按固定判定顺序聚合并分四态展示。`complete` 与快照级 tombstone 语义完全不变。

**Tech Stack:** Go 1.26（Agent/Backend）、Protobuf + Buf v2、PostgreSQL + goose、React + TypeScript + Umi Max + antd 6、Vitest。

**Spec:** `docs/superpowers/specs/2026-12-06-endpoint-discovery-scope-outcome-design.md`

## Global Constraints

- Go 代码必须 `gofmt`；验证命令为 `go test ./...`、`go vet ./...`。
- `api/gen/` 是生成代码，禁止手工编辑；生成命令在仓库根执行 `buf generate api/proto --template buf.gen.yaml`。
- 迁移文件编号接续现有最大编号；本计划使用 `00125_discovery_scope_outcome.sql`。
- 不修改任何资产 tombstone/移除逻辑；`outcome` 不参与任何安全判定。
- 前端只用 antd 6 组件，不手写 UI 原语；提交前 `npm run lint`、`npm run test`、`npx antd lint ./src` 必须通过。
- 所有新文案必须覆盖 8 个 locale（bn-BD、en-US、fa-IR、id-ID、ja-JP、pt-BR、zh-CN、zh-TW）。
- 旧 Agent（无 outcome）与新 Backend/前端组合必须保持保守语义：不完整即缺口，绝不显示「完整」。
- 不新增第三方依赖。

---

## 文件结构

| 层 | 文件 | 职责 |
| --- | --- | --- |
| 协议 | `api/proto/axivow/agent/v1/agent.proto` | `ScanScopeOutcome` 枚举与 `ScanScope.outcome` 字段 |
| 协议 | `api/openapi/axivow.yaml` | REST 契约 `DiscoveryScope.outcome`，修正 `kind` enum |
| Agent | `agent/internal/inventory/asset.go` | `ScopeOutcome` 类型常量、`ScopeResult.Outcome` |
| Agent | `agent/internal/app/discovery.go` | `toProtoSnapshot` 枚举映射与兜底 |
| Agent | `agent/internal/discovery/cline/discover.go` | cline 两个 scope 的结果分类 |
| Agent | `agent/internal/discovery/mcptools/mcptools.go` | MCP 工具 scope 的结果分类 |
| Backend | `backend/internal/inventory/discovery_scope.go` | 领域字段 `Outcome` |
| Backend | `backend/internal/transport/agentgrpc/assets.go` | proto 枚举 → 领域字符串 |
| Backend | `backend/migrations/00125_discovery_scope_outcome.sql` | 表加列 |
| Backend | `backend/internal/storage/postgres/discovery_scope.go` | 读写 `outcome` |
| Backend | `backend/internal/storage/postgres/inventory_summary.go` | 汇总查询返回 `outcome` |
| Frontend | `frontend/src/pages/endpoints/service.ts` | `DiscoveryScope.outcome` 类型 |
| Frontend | `frontend/src/components/AIInventory/model.ts` | 四态判定、缺口/限制统计 |
| Frontend | `frontend/src/pages/endpoints/index.tsx` | 采集覆盖列四态展示 |
| Frontend | `frontend/src/components/AIInventory/discovery-scopes.tsx` | 详情范围表格四态展示 |
| Frontend | `frontend/src/locales/*/pages/inventory.ts`、`gateway.ts` | 文案 |

---

### Task 1: 上报契约（Protobuf + OpenAPI）

**Files:**
- Modify: `api/proto/axivow/agent/v1/agent.proto`（`ScanScope` 定义约 130 行）
- Modify: `api/openapi/axivow.yaml:7694-7706`
- Generated: `api/gen/agent/v1/agent.pb.go`

**Interfaces:**
- Produces: `agentv1.ScanScopeOutcome` 枚举与 `ScanScope.Outcome` 字段，供 Task 2 映射、Task 5 反序列化。

- [ ] **Step 1: 在 proto 中新增枚举与字段**

在 `message ScanScope` 的 `string reason = 6;` 之后加：

```proto
  // 本次扫描的结果性质。UNSPECIFIED 表示旧 Agent 未上报，消费方按 complete 解释。
  ScanScopeOutcome outcome = 7;
```

在 `ScanScope` 消息之后、`enum SnapshotType` 之前加：

```proto
// ScanScopeOutcome 区分「扫描完成」「本次真实缺口」「平台不支持」与「不适用」，
// 让消费方不再把永久限制当成可修复的采集缺口。
enum ScanScopeOutcome {
  SCAN_SCOPE_OUTCOME_UNSPECIFIED = 0;
  SCAN_SCOPE_OUTCOME_COMPLETE = 1;
  SCAN_SCOPE_OUTCOME_PARTIAL = 2;
  SCAN_SCOPE_OUTCOME_UNSUPPORTED = 3;
  SCAN_SCOPE_OUTCOME_NOT_APPLICABLE = 4;
}
```

- [ ] **Step 2: 重新生成 Go 代码**

Run:
```bash
buf lint api/proto
buf generate api/proto --template buf.gen.yaml
```

Expected: 无 lint 错误；`api/gen/agent/v1/agent.pb.go` 出现 `ScanScopeOutcome` 与 `GetOutcome()`。

- [ ] **Step 3: 验证生成结果**

Run:
```bash
grep -n "SCAN_SCOPE_OUTCOME_UNSUPPORTED\|func (x \*ScanScope) GetOutcome" api/gen/agent/v1/agent.pb.go
```

Expected: 两个模式都能匹配。

- [ ] **Step 4: 更新 OpenAPI**

把 `DiscoveryScope` 的 `kind` 行替换为：

```yaml
        kind: { type: string, enum: [home, project, activity, install, mcp_tool] }
        path: { type: string }
        complete: { type: boolean }
        asset_count: { type: integer }
        reason: { type: string }
        outcome:
          type: string
          enum: [complete, partial, unsupported, not_applicable]
          description: 缺失表示旧 Agent/旧数据，消费方按 complete 解释
        observed_at: { type: string, format: date-time }
```

- [ ] **Step 5: 验证 OpenAPI 可解析**

Run:
```bash
python3 -c "import yaml,sys; yaml.safe_load(open('api/openapi/axivow.yaml')); print('ok')"
```

Expected: `ok`。

- [ ] **Step 6: Commit**

```bash
git add api/proto/axivow/agent/v1/agent.proto api/gen/agent/v1/agent.pb.go api/gen/agent/v1/agent_grpc.pb.go api/openapi/axivow.yaml
git commit -m "feat(api): add scan scope outcome to agent protocol"
```

---

### Task 2: Agent 领域类型与 proto 映射兜底

**Files:**
- Modify: `agent/internal/inventory/asset.go:66-73`
- Modify: `agent/internal/app/discovery.go`（`toProtoSnapshot`，约 660 行）
- Test: `agent/internal/app/discovery_scope_test.go`（新建）

**Interfaces:**
- Consumes: Task 1 的 `agentv1.ScanScopeOutcome`。
- Produces: `inventory.ScopeOutcome` 常量（`ScopeOutcomeComplete/Partial/Unsupported/NotApplicable`）与 `ScopeResult.Outcome`，供 Task 3、Task 4 使用。

- [ ] **Step 1: 写失败测试**

新建 `agent/internal/app/discovery_scope_test.go`：

```go
package app

import (
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestToProtoSnapshotScopeOutcome(t *testing.T) {
	snap := inventory.Snapshot{
		ScanID: "scan-1",
		Scopes: []inventory.ScopeResult{
			{ScopeKey: "home:/a", Complete: true},
			{ScopeKey: "home:/b", Complete: false},
			{ScopeKey: "cline-desktop", Complete: false, Outcome: inventory.ScopeOutcomeUnsupported},
			{ScopeKey: "cline-documents", Complete: false, Outcome: inventory.ScopeOutcomeNotApplicable},
			{ScopeKey: "mcp-tool:/x", Complete: false, Outcome: inventory.ScopeOutcomePartial},
		},
	}
	out := toProtoSnapshot(snap)
	want := map[string]agentv1.ScanScopeOutcome{
		"home:/a":          agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE,
		"home:/b":          agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL,
		"cline-desktop":    agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED,
		"cline-documents":  agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE,
		"mcp-tool:/x":      agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL,
	}
	for _, scope := range out.Scopes {
		if got := scope.GetOutcome(); got != want[scope.GetScopeKey()] {
			t.Fatalf("%s outcome = %v, want %v", scope.GetScopeKey(), got, want[scope.GetScopeKey()])
		}
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run:
```bash
go test ./agent/internal/app/ -run TestToProtoSnapshotScopeOutcome -v
```

Expected: 编译失败，`inventory.ScopeOutcomeUnsupported` 未定义。

- [ ] **Step 3: 实现领域类型**

在 `agent/internal/inventory/asset.go` 的 `ScopeResult` 之前加：

```go
// ScopeOutcome 描述一次范围扫描的结果性质。空值表示旧版本 Agent 未上报，
// 消费方按 Complete 解释。
type ScopeOutcome string

const (
	ScopeOutcomeComplete      ScopeOutcome = "complete"
	ScopeOutcomePartial       ScopeOutcome = "partial"
	ScopeOutcomeUnsupported   ScopeOutcome = "unsupported"
	ScopeOutcomeNotApplicable ScopeOutcome = "not_applicable"
)
```

给 `ScopeResult` 增加字段：

```go
	Outcome    ScopeOutcome `json:"outcome,omitempty"`
```

- [ ] **Step 4: 实现 proto 映射**

在 `agent/internal/app/discovery.go` 中加：

```go
func scopeOutcomeProto(outcome inventory.ScopeOutcome, complete bool) agentv1.ScanScopeOutcome {
	switch outcome {
	case inventory.ScopeOutcomeComplete:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE
	case inventory.ScopeOutcomePartial:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL
	case inventory.ScopeOutcomeUnsupported:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED
	case inventory.ScopeOutcomeNotApplicable:
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE
	}
	// Older reporters leave Outcome empty; derive it from Complete.
	if complete {
		return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE
	}
	return agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL
}
```

并在 `toProtoSnapshot` 的 scope 循环中增加：

```go
			Outcome:    scopeOutcomeProto(scope.Outcome, scope.Complete),
```

- [ ] **Step 5: 运行测试确认通过**

Run:
```bash
go test ./agent/internal/app/ -run TestToProtoSnapshotScopeOutcome -v
```

Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add agent/internal/inventory/asset.go agent/internal/app/discovery.go agent/internal/app/discovery_scope_test.go
git commit -m "feat(agent): map scan scope outcome to protocol"
```

---

### Task 3: cline scope 结果分类

**Files:**
- Modify: `agent/internal/discovery/cline/discover.go`（scopes 构造段，约 90-110 行）
- Test: `agent/internal/discovery/cline/discover_test.go`（追加）

**Interfaces:**
- Consumes: Task 2 的 `inventory.ScopeOutcome*` 常量。
- Produces: cline 快照中 `cline-desktop`、`cline-documents` 的 outcome 语义。

- [ ] **Step 1: 写失败测试**

在 `agent/internal/discovery/cline/discover_test.go` 末尾追加：

```go
func scopeByKey(snap inventory.Snapshot, key string) (inventory.ScopeResult, bool) {
	for _, s := range snap.Scopes {
		if s.ScopeKey == key {
			return s, true
		}
	}
	return inventory.ScopeResult{}, false
}

func TestDiscoverScopeOutcomesWithoutProductEvidence(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.GOOS = "windows"
	snap := discoverWith(context.Background(), opts)

	desktop, ok := scopeByKey(snap, "cline-desktop")
	if !ok {
		t.Fatal("非 darwin 应产生 cline-desktop scope")
	}
	if desktop.Outcome != inventory.ScopeOutcomeNotApplicable {
		t.Fatalf("未安装 cline 时 desktop outcome = %q, want not_applicable", desktop.Outcome)
	}
	documents, ok := scopeByKey(snap, "cline-documents")
	if !ok {
		t.Fatal("Windows 无 Documents 目录时应产生 cline-documents scope")
	}
	if documents.Outcome != inventory.ScopeOutcomeNotApplicable {
		t.Fatalf("未安装 cline 时 documents outcome = %q, want not_applicable", documents.Outcome)
	}
}

func TestDiscoverScopeOutcomesWithUsageEvidence(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".cline", "data", "globalState.json"), `{"hooksEnabled":true}`, 0o600)
	opts := testOptions(home)
	opts.GOOS = "windows"
	snap := discoverWith(context.Background(), opts)

	desktop, ok := scopeByKey(snap, "cline-desktop")
	if !ok {
		t.Fatal("非 darwin 应产生 cline-desktop scope")
	}
	if desktop.Outcome != inventory.ScopeOutcomeUnsupported {
		t.Fatalf("产品在用但平台不支持时 desktop outcome = %q, want unsupported", desktop.Outcome)
	}
	documents, ok := scopeByKey(snap, "cline-documents")
	if !ok {
		t.Fatal("Windows 无 Documents 目录时应产生 cline-documents scope")
	}
	if documents.Outcome != inventory.ScopeOutcomePartial {
		t.Fatalf("产品在用但定位不到 Documents 时 outcome = %q, want partial", documents.Outcome)
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run:
```bash
go test ./agent/internal/discovery/cline/ -run TestDiscoverScopeOutcomes -v
```

Expected: FAIL，outcome 为空字符串。

- [ ] **Step 3: 实现产品证据判定与分类**

在 `discover.go` 的 `discoverWith` 中、构造 scopes 之前加：

```go
	// Cline 的安装或使用证据决定「不适用」还是真实缺口：
	// 未安装时 scope 与产品无关；已安装时无法完整观测才是缺口或平台限制。
	hasEvidence := false
	for _, a := range assets {
		if a.AssetType == inventory.AssetAgent && strings.HasPrefix(a.SourceKey, "cline:") {
			hasEvidence = true
			break
		}
	}
```

把两个 scope 字面量改为：

```go
	if !env.documentsKnown {
		outcome := inventory.ScopeOutcomeNotApplicable
		if hasEvidence {
			outcome = inventory.ScopeOutcomePartial
		}
		scopes = append(scopes, inventory.ScopeResult{
			ScopeKey: "cline-documents",
			Kind:     "activity",
			Complete: false,
			Outcome:  outcome,
			Reason:   "无法确定用户 Documents 目录（Windows 下 ~/Documents 与 ~/OneDrive/Documents 均不存在）",
		})
	}
	if opts.GOOS != "darwin" {
		outcome := inventory.ScopeOutcomeNotApplicable
		if hasEvidence {
			outcome = inventory.ScopeOutcomeUnsupported
		}
		scopes = append(scopes, inventory.ScopeResult{
			ScopeKey: "cline-desktop",
			Kind:     "install",
			Complete: false,
			Outcome:  outcome,
			Reason:   "Desktop 安装路径仅在 macOS 核实；" + opts.GOOS + " 标为 unknown",
		})
	}
```

确认 `discover.go` 已导入 `strings`；未导入则补。

- [ ] **Step 4: 运行测试确认通过**

Run:
```bash
go test ./agent/internal/discovery/cline/ -v
```

Expected: 全部 PASS，包括既有测试。

- [ ] **Step 5: Commit**

```bash
git add agent/internal/discovery/cline/discover.go agent/internal/discovery/cline/discover_test.go
git commit -m "feat(agent): classify cline scope outcomes by product evidence"
```

---

### Task 4: MCP 工具 scope 结果分类

**Files:**
- Modify: `agent/internal/discovery/mcptools/mcptools.go`（`ScopeResult`，约 303 行）
- Test: `agent/internal/discovery/mcptools/mcptools_test.go`（追加）

**Interfaces:**
- Consumes: Task 2 的 `inventory.ScopeOutcome*` 常量。
- Produces: MCP 工具 scope 的 outcome；`Complete` 保持 false。

- [ ] **Step 1: 写失败测试**

在 `mcptools_test.go` 末尾追加：

```go
func TestScopeResultOutcome(t *testing.T) {
	base := Result{Assets: []inventory.Asset{{}}}
	scope := base.ScopeResult("")
	if scope.Outcome != inventory.ScopeOutcomeUnsupported {
		t.Fatalf("outcome = %q, want unsupported", scope.Outcome)
	}
	if scope.Complete {
		t.Fatal("MCP 工具 scope 的 Complete 必须保持 false")
	}

	base.Incomplete = true
	scope = base.ScopeResult("")
	if scope.Outcome != inventory.ScopeOutcomePartial {
		t.Fatalf("基线不完整时 outcome = %q, want partial", scope.Outcome)
	}
	if scope.Complete {
		t.Fatal("即使基线不完整，Complete 也必须保持 false")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run:
```bash
go test ./agent/internal/discovery/mcptools/ -run TestScopeResultOutcome -v
```

Expected: FAIL，outcome 为空。

- [ ] **Step 3: 实现分类**

把 `ScopeResult` 的 `return inventory.ScopeResult{...}` 改为先计算 outcome：

```go
	outcome := inventory.ScopeOutcomeUnsupported
	if r.Incomplete {
		outcome = inventory.ScopeOutcomePartial
	}
	return inventory.ScopeResult{
		ScopeKey:   key,
		Kind:       ScopeKind,
		Path:       path,
		Complete:   false,
		Outcome:    outcome,
		AssetCount: len(r.Assets),
		Reason:     r.scopeReason(),
	}
```

`Complete: false` 及其注释保持不变。

- [ ] **Step 4: 运行测试确认通过**

Run:
```bash
go test ./agent/internal/discovery/mcptools/ -v
```

Expected: 全部 PASS。

- [ ] **Step 5: Commit**

```bash
git add agent/internal/discovery/mcptools/mcptools.go agent/internal/discovery/mcptools/mcptools_test.go
git commit -m "feat(agent): classify mcp tool scope outcome"
```

---

### Task 5: Backend 领域字段与 gRPC 映射

**Files:**
- Modify: `backend/internal/inventory/discovery_scope.go:10-21`
- Modify: `backend/internal/transport/agentgrpc/assets.go:235-250`
- Test: `backend/internal/transport/agentgrpc/scope_outcome_test.go`（新建）

**Interfaces:**
- Consumes: Task 1 生成的 `agentv1.ScanScopeOutcome`。
- Produces: `inventory.DiscoveryScope.Outcome string`，值为 `complete/partial/unsupported/not_applicable/""`，供 Task 6 存储。

- [ ] **Step 1: 写失败测试**

新建 `backend/internal/transport/agentgrpc/scope_outcome_test.go`（包名与同目录一致，`package agentgrpc`）：

```go
package agentgrpc

import (
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestScopeOutcomeDomainMapping(t *testing.T) {
	cases := map[agentv1.ScanScopeOutcome]string{
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSPECIFIED:    "",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE:       "complete",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL:        "partial",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED:    "unsupported",
		agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE: "not_applicable",
		agentv1.ScanScopeOutcome(99):                               "",
	}
	for in, want := range cases {
		if got := scopeOutcomeDomain(in); got != want {
			t.Fatalf("scopeOutcomeDomain(%v) = %q, want %q", in, got, want)
		}
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run:
```bash
go test ./backend/internal/transport/agentgrpc/ -run TestScopeOutcomeDomainMapping -v
```

Expected: 编译失败，`scopeOutcomeDomain` 未定义。

- [ ] **Step 3: 实现领域字段与映射**

`backend/internal/inventory/discovery_scope.go` 的 `DiscoveryScope` 增加：

```go
	Outcome      string    `json:"outcome,omitempty"`
```

`backend/internal/transport/agentgrpc/assets.go` 中，在 scope 映射字面量里增加 `Outcome: scopeOutcomeDomain(scope.GetOutcome()),`，并新增：

```go
func scopeOutcomeDomain(outcome agentv1.ScanScopeOutcome) string {
	switch outcome {
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE:
		return "complete"
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL:
		return "partial"
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED:
		return "unsupported"
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE:
		return "not_applicable"
	default:
		return ""
	}
}
```

- [ ] **Step 4: 运行测试确认通过**

Run:
```bash
go test ./backend/internal/transport/agentgrpc/ -run TestScopeOutcomeDomainMapping -v
```

Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add backend/internal/inventory/discovery_scope.go backend/internal/transport/agentgrpc/assets.go backend/internal/transport/agentgrpc/scope_outcome_test.go
git commit -m "feat(backend): map scan scope outcome into inventory"
```

---

### Task 6: 数据库迁移与存储

**Files:**
- Create: `backend/migrations/00125_discovery_scope_outcome.sql`
- Modify: `backend/internal/storage/postgres/discovery_scope.go`
- Modify: `backend/internal/storage/postgres/inventory_summary.go:28-32`
- Test: `backend/internal/storage/postgres/discovery_scope_outcome_test.go`（新建）

**Interfaces:**
- Consumes: Task 5 的 `inventory.DiscoveryScope.Outcome`。
- Produces: `endpoint_discovery_scopes.outcome` 列与读写；`EndpointInventorySummaries` 返回 outcome。

- [ ] **Step 1: 写迁移**

新建 `backend/migrations/00125_discovery_scope_outcome.sql`：

```sql
-- +goose Up
-- ScanScopeOutcome 分类：区分本次真实缺口与平台/实现限制。
-- 空值表示旧 Agent/旧数据，消费方按 complete 解释。
ALTER TABLE endpoint_discovery_scopes
    ADD COLUMN outcome text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE endpoint_discovery_scopes DROP COLUMN IF EXISTS outcome;
```

- [ ] **Step 2: 写失败测试**

新建 `backend/internal/storage/postgres/discovery_scope_outcome_test.go`：

```go
package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestDiscoveryScopeOutcomeRoundTrip(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000031"
	bootstrapOrg(ctx, t, store, orgID, "org-scope-outcome", "admin")
	endpointID := newAssetTestEndpoint(t, store, ctx, orgID, "scope-outcome-host")

	err := store.ReplaceDiscoveryScopes(ctx, orgID, endpointID, "cline", []inventory.DiscoveryScope{
		{ScopeKey: "cline-desktop", Kind: "install", Complete: false, Outcome: "unsupported", Reason: "platform"},
		{ScopeKey: "home:/home/u", Kind: "home", Complete: true},
	}, true)
	if err != nil {
		t.Fatalf("ReplaceDiscoveryScopes: %v", err)
	}

	scopes, err := store.ListDiscoveryScopes(ctx, orgID, endpointID)
	if err != nil {
		t.Fatalf("ListDiscoveryScopes: %v", err)
	}
	got := map[string]string{}
	for _, s := range scopes {
		got[s.ScopeKey] = s.Outcome
	}
	if got["cline-desktop"] != "unsupported" {
		t.Fatalf("cline-desktop outcome = %q, want unsupported", got["cline-desktop"])
	}
	if got["home:/home/u"] != "" {
		t.Fatalf("未上报 outcome 应为空串，实际 %q", got["home:/home/u"])
	}

	summaries, err := store.EndpointInventorySummaries(ctx, orgID, []string{endpointID})
	if err != nil {
		t.Fatalf("EndpointInventorySummaries: %v", err)
	}
	if len(summaries) != 1 {
		t.Fatalf("summaries = %d, want 1", len(summaries))
	}
	for _, s := range summaries[0].Scopes {
		if s.ScopeKey == "cline-desktop" && s.Outcome != "unsupported" {
			t.Fatalf("summary outcome = %q, want unsupported", s.Outcome)
		}
	}
}
```

- [ ] **Step 3: 运行测试确认失败**

前置：本地 PostgreSQL 存在测试库（默认 `axivow_test`，可用 `AXIVOW_TEST_DB` 覆盖）。

Run:
```bash
go test ./backend/internal/storage/postgres/ -run TestDiscoveryScopeOutcomeRoundTrip -v
```

Expected: FAIL（列不存在或 outcome 未读写）。

- [ ] **Step 4: 实现存储读写**

`discovery_scope.go` 的 INSERT：

```go
INSERT INTO endpoint_discovery_scopes
  (organization_id, endpoint_id, agent_product, scope_key, kind, path, complete, outcome, asset_count, reason, observed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now())
ON CONFLICT (endpoint_id, agent_product, scope_key) DO UPDATE
  SET organization_id = EXCLUDED.organization_id,
      kind = EXCLUDED.kind,
      path = EXCLUDED.path,
      complete = EXCLUDED.complete,
      outcome = EXCLUDED.outcome,
      asset_count = EXCLUDED.asset_count,
      reason = EXCLUDED.reason,
      observed_at = now()
```

参数改为：

```go
			orgID, endpointID, agentProduct, scope.ScopeKey, scope.Kind, scope.Path,
			scope.Complete, scope.Outcome, scope.AssetCount, scope.Reason)
```

SELECT 增加 `outcome`：

```sql
SELECT agent_product, scope_key, kind, path, complete, outcome, asset_count, reason, observed_at
```

Scan 增加 `&scope.Outcome`（放在 `&scope.Complete` 之后）。

`inventory_summary.go` 的 `endpointInventoryScopesQuery` 改为：

```sql
SELECT endpoint_id, agent_product, scope_key, kind, path, complete, outcome, asset_count, reason, observed_at
FROM endpoint_discovery_scopes
WHERE organization_id = $1 AND endpoint_id = ANY($2::uuid[])
ORDER BY endpoint_id, kind ASC, path ASC, agent_product ASC
```

对应 `rows.Scan` 加 `&scope.Outcome`。

- [ ] **Step 5: 运行测试确认通过**

Run:
```bash
go test ./backend/internal/storage/postgres/ -run "TestDiscoveryScopeOutcomeRoundTrip|TestEndpointInventorySummaries" -v
```

Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add backend/migrations/00125_discovery_scope_outcome.sql backend/internal/storage/postgres/discovery_scope.go backend/internal/storage/postgres/inventory_summary.go backend/internal/storage/postgres/discovery_scope_outcome_test.go
git commit -m "feat(backend): persist discovery scope outcome"
```

---

### Task 7: 前端类型与覆盖聚合

**Files:**
- Modify: `frontend/src/pages/endpoints/service.ts:95-104`
- Modify: `frontend/src/components/AIInventory/model.ts`（`endpointCoverageState` 约 973-1015 行）
- Test: `frontend/src/components/AIInventory/model.test.ts`（追加）

**Interfaces:**
- Consumes: Task 6 的 REST `outcome` 字段（可选）。
- Produces:
  - `DiscoveryScope.outcome?: 'complete' | 'partial' | 'unsupported' | 'not_applicable'`
  - `scopeOutcomeState(scope): 'complete' | 'partial' | 'unsupported' | 'not_applicable'`
  - `endpointCoverageState(scopes?): 'complete' | 'limited' | 'partial' | 'unknown'`
  - `endpointCoverageLimitations(scopes?): { count: number; firstReason: string }`

- [ ] **Step 1: 写失败测试**

在 `model.test.ts` 的 coverage 测试组中追加（复用该文件已有的 `function scope(overrides)` 辅助；若不存在，按第 175 行现有字面量构造）：

```ts
  it('is limited when only unsupported scopes remain', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
          path: '', complete: false, asset_count: 0, reason: 'platform',
          observed_at: '', outcome: 'unsupported',
        },
        {
          agent_product: 'claude-code', scope_key: 'home:/a', kind: 'home',
          path: '/a', complete: true, asset_count: 2, reason: '',
          observed_at: '', outcome: 'complete',
        },
      ]),
    ).toBe('limited');
  });

  it('ignores not_applicable scopes', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
          path: '', complete: false, asset_count: 0, reason: 'not installed',
          observed_at: '', outcome: 'not_applicable',
        },
      ]),
    ).toBe('complete');
  });

  it('prefers a real gap over limitations', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
          path: '', complete: false, asset_count: 0, reason: 'platform',
          observed_at: '', outcome: 'unsupported',
        },
        {
          agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
          path: '', complete: false, asset_count: 0, reason: 'documents unknown',
          observed_at: '', outcome: 'partial',
        },
      ]),
    ).toBe('partial');
  });

  it('treats outcome=complete with complete=false as a gap', () => {
    expect(
      endpointCoverageState([
        {
          agent_product: 'x', scope_key: 'home:/a', kind: 'home',
          path: '/a', complete: false, asset_count: 0, reason: '',
          observed_at: '', outcome: 'complete',
        },
      ]),
    ).toBe('partial');
  });

  it('counts only unsupported scopes as limitations', () => {
    const result = endpointCoverageLimitations([
      {
        agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
        path: '', complete: false, asset_count: 0, reason: 'platform',
        observed_at: '', outcome: 'unsupported',
      },
      {
        agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
        path: '', complete: false, asset_count: 0, reason: 'not installed',
        observed_at: '', outcome: 'not_applicable',
      },
    ]);
    expect(result.count).toBe(1);
    expect(result.firstReason).toBe('platform');
  });
```

并在 import 列表中补 `endpointCoverageLimitations`。

- [ ] **Step 2: 运行测试确认失败**

Run:
```bash
cd frontend && npx vitest run src/components/AIInventory/model.test.ts
```

Expected: FAIL，`endpointCoverageLimitations` 未导出。

- [ ] **Step 3: 增加类型**

`frontend/src/pages/endpoints/service.ts` 的 `DiscoveryScope` 增加：

```ts
  outcome?: 'complete' | 'partial' | 'unsupported' | 'not_applicable';
```

- [ ] **Step 4: 实现聚合**

在 `model.ts` 中替换 `EndpointCoverageState`、`endpointCoverageState`、`endpointCoverageOverview`，并新增：

```ts
export type EndpointCoverageState = 'complete' | 'limited' | 'partial' | 'unknown';

/** Per-scope status used by the detail matrix and endpoint aggregation. */
export type ScopeOutcomeState =
  | 'complete'
  | 'partial'
  | 'unsupported'
  | 'not_applicable';

/**
 * Resolves one scope's status. Known limitations are honoured even when the
 * agent also reported complete=false; missing outcome falls back to complete,
 * so old agents keep the conservative "incomplete means gap" behaviour.
 */
export function scopeOutcomeState(scope: DiscoveryScope): ScopeOutcomeState {
  if (scope.outcome === 'unsupported') return 'unsupported';
  if (scope.outcome === 'not_applicable') return 'not_applicable';
  if (scope.outcome === 'partial' || !scope.complete) return 'partial';
  return 'complete';
}

export function endpointCoverageState(
  scopes: DiscoveryScope[] | undefined,
): EndpointCoverageState {
  if (!scopes || scopes.length === 0) return 'unknown';
  const states = scopes.map(scopeOutcomeState);
  if (states.includes('partial')) return 'partial';
  if (states.includes('unsupported')) return 'limited';
  return 'complete';
}

export function endpointCoverageOverview(
  scopes: DiscoveryScope[] | undefined,
): EndpointCoverageOverview {
  const all = scopes ?? [];
  const gaps = all.filter((scope) => scopeOutcomeState(scope) === 'partial');
  const firstReason =
    gaps
      .map((scope) => scope.reason?.trim())
      .find((reason): reason is string => Boolean(reason)) ||
    getIntl().formatMessage({
      id: 'component.aiInventory.coverage.noReason',
      defaultMessage: '未报告原因',
    });
  return { incomplete: gaps.length, total: all.length, firstReason };
}

export type EndpointCoverageLimitations = {
  count: number;
  firstReason: string;
};

/** Counts platform limitations. not_applicable scopes are not limitations. */
export function endpointCoverageLimitations(
  scopes: DiscoveryScope[] | undefined,
): EndpointCoverageLimitations {
  const limits = (scopes ?? []).filter(
    (scope) => scopeOutcomeState(scope) === 'unsupported',
  );
  const firstReason =
    limits
      .map((scope) => scope.reason?.trim())
      .find((reason): reason is string => Boolean(reason)) ||
    getIntl().formatMessage({
      id: 'component.aiInventory.coverage.noReason',
      defaultMessage: '未报告原因',
    });
  return { count: limits.length, firstReason };
}
```

- [ ] **Step 5: 运行测试确认通过**

Run:
```bash
cd frontend && npx vitest run src/components/AIInventory/model.test.ts
```

Expected: 全部 PASS，包括既有「partial when any scope is incomplete」。

- [ ] **Step 6: Commit**

```bash
git add frontend/src/pages/endpoints/service.ts frontend/src/components/AIInventory/model.ts frontend/src/components/AIInventory/model.test.ts
git commit -m "feat(frontend): aggregate endpoint coverage by scope outcome"
```

---

### Task 8: 前端展示与文案

**Files:**
- Modify: `frontend/src/pages/endpoints/index.tsx:682-745`
- Modify: `frontend/src/components/AIInventory/discovery-scopes.tsx:33-130,170-215`
- Modify: `frontend/src/locales/*/pages/inventory.ts`（8 个）
- Modify: `frontend/src/locales/*/pages/gateway.ts`（8 个）
- Test: `frontend/src/pages/endpoints/index.test.tsx`（追加）、`frontend/src/components/AIInventory/discovery-scopes.test.tsx`（若不存在则新建）

**Interfaces:**
- Consumes: Task 7 的 `scopeOutcomeState`、`endpointCoverageLimitations`。
- Produces: 列表列与详情表格的四态展示。

- [ ] **Step 1: 更新列表列**

`index.tsx` 的 coverage 列 render：

- import 增加 `endpointCoverageLimitations`；
- `partial` 分支的 Tooltip 改为只传 `incomplete` 与 `reason`（去掉 `total`）；
- 在 `partial` 分支之前增加 `limited` 分支：

```tsx
        if (state === 'limited') {
          const limits = endpointCoverageLimitations(host?.scopes);
          return (
            <Tooltip
              title={intl.formatMessage(
                {
                  id: 'pages.endpoints.coverage.limitedTooltip',
                  defaultMessage: '{count} 项平台限制，不是漏扫：{reason}',
                },
                { count: limits.count, reason: limits.firstReason },
              )}
            >
              <Typography.Text>
                {intl.formatMessage({
                  id: 'pages.endpoints.coverage.complete',
                  defaultMessage: '完整',
                })}
                <Typography.Text type="secondary">
                  {intl.formatMessage(
                    {
                      id: 'pages.endpoints.coverage.limitedSuffix',
                      defaultMessage: '（{count} 项平台限制）',
                    },
                    { count: limits.count },
                  )}
                </Typography.Text>
              </Typography.Text>
            </Tooltip>
          );
        }
```

- [ ] **Step 2: 更新详情范围表格**

`discovery-scopes.tsx`：

- import `scopeOutcomeState`；
- `ScopeStatus` 改为接收 `scope: DiscoveryScope`：

```tsx
function ScopeStatus({ scope }: { scope: DiscoveryScope }) {
  const intl = useIntl();
  const state = scopeOutcomeState(scope);
  const label =
    state === 'complete'
      ? { id: 'component.aiInventory.scopeStatus.complete', defaultMessage: '完整' }
      : state === 'unsupported'
        ? { id: 'component.aiInventory.scopeStatus.unsupported', defaultMessage: '平台不支持' }
        : state === 'not_applicable'
          ? { id: 'component.aiInventory.scopeStatus.notApplicable', defaultMessage: '不适用' }
          : { id: 'component.aiInventory.scopeStatus.partial', defaultMessage: '部分' };
  const className =
    state === 'complete' || state === 'not_applicable'
      ? 'inventory-signal is-ok'
      : 'inventory-signal is-gap';
  return (
    <span className={className}>
      <i />
      {intl.formatMessage(label)}
    </span>
  );
}
```

- 统计改为：

```ts
  const completeCount = rows.filter((scope) => scopeOutcomeState(scope) === 'complete').length;
  const gapCount = rows.filter((scope) => scopeOutcomeState(scope) === 'partial').length;
  const limitedCount = rows.filter((scope) => scopeOutcomeState(scope) === 'unsupported').length;
```

- 在 summary 中保留「X 个完整」，并追加两个统计项：

```tsx
        <span>
          <b>{gapCount}</b>{' '}
          {intl.formatMessage({
            id: 'component.aiInventory.scope.gap',
            defaultMessage: '个未完成',
          })}
        </span>
        <span>
          <b>{limitedCount}</b>{' '}
          {intl.formatMessage({
            id: 'component.aiInventory.scope.limited',
            defaultMessage: '项限制',
          })}
        </span>
```

- 渲染处改为 `<ScopeStatus scope={scope} />`。

- [ ] **Step 3: 更新 8 个 locale**

对每个 `frontend/src/locales/<lang>/pages/inventory.ts`：

- `pages.endpoints.coverage.partialTooltip` 改为 `'{incomplete} 个范围未完成：{reason}'`（zh-CN/zh-TW 中文；其余语言使用对应翻译或英文）；
- 新增：

```ts
  'pages.endpoints.coverage.limitedSuffix': '（{count} 项平台限制）',
  'pages.endpoints.coverage.limitedTooltip': '{count} 项平台限制，不是漏扫：{reason}',
```

对每个 `frontend/src/locales/<lang>/pages/gateway.ts` 新增：

```ts
  'component.aiInventory.scopeStatus.unsupported': '平台不支持',
  'component.aiInventory.scopeStatus.notApplicable': '不适用',
  'component.aiInventory.scope.gap': '个未完成',
  'component.aiInventory.scope.limited': '项限制',
```

en-US 对应文案：

```ts
  'pages.endpoints.coverage.partialTooltip': '{incomplete} scopes incomplete: {reason}',
  'pages.endpoints.coverage.limitedSuffix': ' ({count} limitations)',
  'pages.endpoints.coverage.limitedTooltip': '{count} platform limitations, not missed scans: {reason}',
  'component.aiInventory.scopeStatus.unsupported': 'Unsupported',
  'component.aiInventory.scopeStatus.notApplicable': 'Not applicable',
  'component.aiInventory.scope.gap': 'incomplete',
  'component.aiInventory.scope.limited': 'limitations',
```

其余 6 个语言：zh-TW 使用 `'{incomplete} 個範圍未完成：{reason}'`、`'（{count} 項限制）'`、`'{count} 項平台限制，不是漏掃：{reason}'`、`'平台不支援'`、`'不適用'`、`'個未完成'`、`'項限制'`；bn-BD、fa-IR、id-ID、ja-JP、pt-BR 先使用 en-US 的英文值并保持 key 完整。

- [ ] **Step 4: 写渲染测试**

在 `index.test.tsx` 追加两个用例（使用文件已有的 `endpoint()`、`api` mock 与 `render` 设施）：

```tsx
describe('EndpointsPage coverage column', () => {
  function summaryWith(scopes: unknown[]) {
    return [
      { endpoint_id: 'ep-1', assets: [], coverage: [], scopes },
    ];
  }

  it('shows limitations without marking the endpoint partial', async () => {
    api.listEndpointInventorySummaries.mockResolvedValue(
      summaryWith([
        {
          agent_product: 'cline', scope_key: 'cline-desktop', kind: 'install',
          path: '', complete: false, asset_count: 0, reason: 'platform',
          observed_at: '2026-12-06T00:00:00Z', outcome: 'unsupported',
        },
      ]),
    );
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );
    const row = page.getByRole('row', { name: /mac-studio-1/ });
    await expect.element(row.getByText(/完整/)).toBeVisible();
    await expect.element(row.getByText('（1 项限制）')).toBeVisible();
  });

  it('shows partial when a real gap is reported', async () => {
    api.listEndpointInventorySummaries.mockResolvedValue(
      summaryWith([
        {
          agent_product: 'cline', scope_key: 'cline-documents', kind: 'activity',
          path: '', complete: false, asset_count: 0, reason: 'documents unknown',
          observed_at: '2026-12-06T00:00:00Z', outcome: 'partial',
        },
      ]),
    );
    await render(
      <AntApp>
        <EndpointsPage />
      </AntApp>,
    );
    const row = page.getByRole('row', { name: /mac-studio-1/ });
    await expect.element(row.getByText('部分')).toBeVisible();
  });
});
```

新建 `frontend/src/components/AIInventory/discovery-scopes.test.tsx`：

```tsx
import { App as AntApp } from 'antd';
import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { DiscoveryScope } from '@/pages/endpoints/service';
import { DiscoveryScopeTable } from './discovery-scopes';

function scope(overrides: Partial<DiscoveryScope>): DiscoveryScope {
  return {
    agent_product: 'cline',
    scope_key: 'k',
    kind: 'home',
    path: '/home/u',
    complete: true,
    asset_count: 0,
    reason: '',
    observed_at: '2026-12-06T00:00:00Z',
    ...overrides,
  };
}

describe('DiscoveryScopeTable outcome labels', () => {
  it('renders platform limitations and gaps separately', async () => {
    await render(
      <AntApp>
        <DiscoveryScopeTable
          scopes={[
            scope({ scope_key: 'a', outcome: 'unsupported', complete: false, reason: 'platform' }),
            scope({ scope_key: 'b', outcome: 'not_applicable', complete: false, reason: 'not installed' }),
            scope({ scope_key: 'c', complete: false, reason: 'read failed' }),
          ]}
        />
      </AntApp>,
    );
    await expect.element(page.getByText('平台不支持')).toBeVisible();
    await expect.element(page.getByText('不适用')).toBeVisible();
    await expect.element(page.getByText('部分')).toBeVisible();
  });
});
```

- [ ] **Step 5: 运行测试与 lint**

Run:
```bash
cd frontend && npx vitest run src/pages/endpoints/index.test.tsx src/components/AIInventory/discovery-scopes.test.tsx
cd frontend && npm run lint
cd frontend && npx antd lint ./src
```

Expected: 全部通过。

- [ ] **Step 6: Commit**

```bash
git add frontend/src/pages/endpoints/index.tsx frontend/src/components/AIInventory/discovery-scopes.tsx frontend/src/locales frontend/src/pages/endpoints/index.test.tsx frontend/src/components/AIInventory/discovery-scopes.test.tsx
git commit -m "feat(frontend): show coverage limitations separately from gaps"
```

---

### Task 9: 全量验证与手动验收

**Files:**
- 无新增；验证既有改动。

- [ ] **Step 1: Go 格式化与静态检查**

Run:
```bash
gofmt -l agent backend
go vet ./...
```

Expected: `gofmt -l` 无输出；`go vet` 通过。

- [ ] **Step 2: Go 单元测试**

Run:
```bash
go test ./agent/... ./backend/... 
```

Expected: 全部 PASS（存储测试需要本地 PostgreSQL 测试库；如失败先确认 `AXIVOW_TEST_DB`）。

- [ ] **Step 3: 前端全量检查**

Run:
```bash
cd frontend && npm run test -- --run
cd frontend && npm run lint
cd frontend && npx antd lint ./src
```

Expected: 全部通过。

- [ ] **Step 4: 契约检查**

Run:
```bash
buf lint api/proto
git diff --exit-code api/gen
```

Expected: lint 通过；生成代码无未提交差异。

- [ ] **Step 5: 手动验收（本地环境）**

前置：本地 Backend（8080）与 Console（8000）运行，Agent 已上报。

1. 等待一次 Agent 扫描（或点击「立即扫描」）；
2. 打开 `/inventory/endpoints`，确认采集覆盖列：仅含 cline/MCP 限制的终端显示「覆盖完成（N 项平台限制）」，hover 显示限制原因；
3. 打开终端详情 → 发现范围表格，确认 `平台不支持`/`不适用`/`部分` 分开展示；
4. 用 admin 调 API 验证字段：

```bash
curl -s -b /tmp/axivow-cookie "http://localhost:8080/api/v1/endpoints/inventory-summary?endpoint_ids=<id>" | python3 -m json.tool | grep -A2 outcome | head -20
```

Expected: 出现 `"outcome": "unsupported"` 等值；无 outcome 的条目省略该键。

- [ ] **Step 6: Commit（如有验证期修正）**

```bash
git add -A
git commit -m "chore: verify scope outcome end to end"
```

---

## 自检结果

- 规格覆盖：状态模型与聚合（Task 7）、契约（Task 1）、Agent 分类（Task 2-4）、Backend 透传与存储（Task 5-6）、展示与文案（Task 8）、兼容与验收（Task 9 与各测试）均有对应任务。
- 类型一致性：`ScopeOutcome*` 常量、`scopeOutcomeState`、`endpointCoverageLimitations` 在定义任务与消费任务中名称一致。
- 已知依赖：存储测试需要本地 PostgreSQL；生成代码以 `buf generate` 为准，不手工编辑。
