# Agent 探针更新与灰度发布 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让管理员在控制台把新版本 Agent 按设备组和波次灰度下发到端点，以心跳版本确认升级结果，失败可回滚，全程可审计。

**Architecture:** 控制面新增 rollout/wave/target 状态机，复用现有签名 `UpgradeOffer` 与 runtime action 投递；Agent 侧在现有原子替换与 pending 回滚之上增加 v2 载荷、最低来源版本与回滚标记；控制台新增发布、计划、详情页面。端点不自主升级，自动推进只推进波次。

**Tech Stack:** Go 1.26、pgx v5、net/http、gRPC（bufconn 测试）；PostgreSQL 18；protobuf/buf；React 19 + Ant Design Pro（Umi Max）+ vitest。

**Spec:** `docs/superpowers/specs/2026-11-22-agent-update-rollout-design.md`（执行前先读 spec，本计划从 spec 推导）

## Global Constraints

- 权限：读 `endpoints:read`，写 `endpoints:update`；所有写操作写审计，回滚/暂停/中止必须填写原因。
- Axivow 运行时配置只来自 YAML；禁止环境变量覆盖、dotenv 或 Compose `environment:` 注入；新增配置必须严格校验未知字段与范围。
- 迁移编号：Part 1 使用 `00089`，Part 5 使用 `00090`；并发新增迁移时由集成负责人重排编号。
- proto 字段 1–7 冻结；新增字段 8/9/10；`api/gen/` 不得手改，生成命令 `buf generate api/proto --template buf.gen.yaml`。
- v1 升级 offer 载荷逐字节不变；老 Agent 永远收 v1 offer。
- 端点不自主升级；自动推进仅由控制面推进波次。
- Go 文件保持单一职责、通常 `<500` 行；测试与包同目录；代码必须 `gofmt`。
- 前端提交前必须通过 `npx tsc --noEmit`、`npx antd lint ./src`、`npx vitest run`。
- 禁止 `git add -A`；每一步只提交本步骤涉及的文件。
- Agent 安装/升级/卸载的实机验收只在专用 VM 执行；开发机不安装或运行 Agent。

## 执行顺序与依赖

1. Tasks 1→2→3→4→5：后端数据层、预检与计划服务。
2. Task 10：proto 与能力声明（Task 6 的前置）。
3. Tasks 6→7→8/8A→9：Offer v2、结果回写、HTTP API、集成测试。
4. Task 11：Agent 执行侧（依赖 Task 10 生成物）。
5. Tasks 12→13→14→15：控制台（依赖 Task 8 的 API 契约）。
6. Tasks 16→17→18→19→20：自动推进、回滚、指标、范围扩展与运维文档。

同一文件被多个任务修改时按上表顺序执行；`api/proto/`、`api/gen/`、`api/openapi/axivow.yaml` 是共享契约文件，由契约负责人单写。

## 接口对齐（合并时统一，实现必须遵守）

1. 服务方法以 Part 1 为准：`Create(ctx, orgID, createdBy string, in CreateInput) (CreateResult, error)`、`Start/Promote/Pause/Resume/Abort`、`ConfirmTargetVerified(ctx, orgID, rolloutID, endpointID, observedVersion string) error`、`RecordTargetResult(ctx, orgID, rolloutID, endpointID string, outcome TargetOutcome, stage, errorCode, errorDetail string) error`、`MarkTargetOffered`。
2. 传输层使用以下三个追加方法（在 Part 1 Task 4 中实现；Part 2 的 `rolloutTracker` 就是这三个签名）：

```go
type TargetProgress struct {
    Status      string // acknowledged|downloading|applying|restarted|failed|rolled_back
    Stage       string // offered|downloading|verifying|applying
    ErrorCode   string
    ErrorDetail string
}

func (s *Service) MarkTargetOffered(ctx context.Context, orgID, actionID string) (bool, error)
func (s *Service) RecordTargetResultByAction(ctx context.Context, orgID, actionID string, p TargetProgress) (bool, error)
func (s *Service) ConfirmTargetVerifiedByEndpoint(ctx context.Context, orgID, endpointID, observedVersion string) (int, error)
```

3. Part 2 的 HTTP handler 使用窄接口 `rolloutAPI`，由适配层转换到 Part 1 的 `Create` 签名；不要在 handler 内复制业务规则。
4. Part 2 假设块中的 `PreflightReport`、`PreflightIssue`、`Detail`、`CreateInput` 是 HTTP 适配层结构，**不得在 `rollout` 包重复定义**；handler 从 Part 1 的 `rollout.PreflightResult`、`rollout.CreateInput` 与 `inventory.AgentRollout` 转换。HTTP wire shape 以本计划 Global Constraints 与 spec §6 的 `{ok, issues, preview}` 为准。
4. `deployments/docker/compose.yaml` 当前没有 `worker` 服务；Task 16 必须新增同一镜像的 worker 服务。
5. 端点列表 `target_agent_version` 由 Task 8A 交付；前端 Task 15 依赖该字段，缺失时显示“—”。

---

## Part 1：后端数据层与计划服务（Tasks 1-5）

本部分覆盖 `docs/superpowers/specs/2026-11-22-agent-update-rollout-design.md` 的 P1 后端数据层、预检与计划服务。范围只包含：

- Task 1：`release-index.yaml` 增加 `min_source_version`，发布脚本写入。
- Task 2：三张表的迁移、`inventory` 领域类型与 Store 接口、PostgreSQL 实现。
- Task 3：`backend/internal/rollout` 的波次划分与预检纯函数。
- Task 4：`rollout.Service` 的创建与状态流转（start/promote/pause/resume/abort、verified 不变量）。
- Task 5：当前波次物化为 `runtime` upgrade action，回写 `action_id`。

本部分**不包含**：REST handler、路由注册、OpenAPI、审计写入、gRPC offer 投递（v1/v2 载荷）、心跳/UpgradeResult 的传输层接入、控制台。这些由其他部分实现。

跨部分固定契约（不得改名）：

| 项 | 值 |
|---|---|
| 权限 | 读 `endpoints:read`，写 `endpoints:update` |
| REST 前缀 | `/api/v1`，创建体 `{target_version, scope:{type:"group",group_ids:[]}, waves:[{percent}], failure_threshold, auto_advance, window_start?, window_end?, rollback_version?, dry_run?}` |
| Go 类型 | `inventory.AgentRollout`、`RolloutWave`、`RolloutTarget`、`RolloutScope`、`RolloutStatus`、`WaveStatus`、`RolloutTargetStatus` |
| 服务 | `backend/internal/rollout`：`Service.Create/Start/Promote/Pause/Resume/Abort/Preflight/PlanWaves/MaterializeWave` |
| 预检错误码 | `artifact_missing`、`below_min_source_version`、`already_on_version`、`conflicting_rollout`、`release_index_invalid`、`rollback_version_missing` |
| 能力名 | `agent:upgrade_offer_v2`（本部分不使用，后续部分消费） |

跨部分实现假设（需要其他部分遵守）：

1. 审计（`agent.rollout.*`）由传输层在调用 Service 成功后写入，Service 不依赖 `audit` 包。
2. REST 层负责认证/授权（`endpoints:read` / `endpoints:update`），Service 只接收已认证的 `orgID` 与 `actorID`。
3. 心跳与 `UpgradeResult` 接入部分直接调用本部分的 `Service.ConfirmTargetVerified` / `Service.RecordTargetResult`，不得绕过它们直接 UPDATE 目标状态。
4. 波次物化生成的是现有 `runtime` 的 `type=upgrade` action（`a.Reason` 为目标版本，与现有 agentgrpc 投递路径兼容）；offer 载荷的 v2 字段由投递部分根据 `target`/`rollout` 补充。
5. 迁移编号为 `00089`（当前最新为 `00088`）；若其他部分同时新增迁移，按仓库协作约定由集成负责人重排编号，SQL 内容不变。

通用环境：

- 模块路径 `github.com/UzJu/Axivow`，Go 1.26，pgx v5，`net/http`。
- PostgreSQL 存储测试依赖本机测试库 `axivow_test`；不可用时测试自动 `t.Skipf`，这是既有约定（见 `backend/internal/storage/postgres/testutil_test.go`）。
- 所有新文件保持单一职责、< 500 行；代码必须 `gofmt`。
- 每一步的提交命令只 `git add` 本步骤涉及的文件；当前工作区已有其他改动，禁止 `git add -A`。

---

### Task 1: 发布索引增加 min_source_version

**Files**

- Modify: `backend/internal/inventory/endpoint.go`（只在 `AgentRelease` 上新增字段）
- Modify: `backend/internal/inventory/release.go`（索引校验与 `MinSourceVersionFor`）
- Test: `backend/internal/inventory/release_test.go`
- Modify: `scripts/package-agent.sh`

**Interfaces**

- Consumes：无。
- Produces：
  - `inventory.AgentRelease.MinSourceVersion string`（YAML/JSON 标签 `min_source_version,omitempty`）
  - `inventory.MinSourceVersionFor(releases []AgentRelease, version string) string`
  - `release-index.yaml` 支持可选字段 `min_source_version`；同版本跨平台必须一致，否则 `LoadReleaseIndex` 返回错误。

- [ ] **Step 1: 写失败测试**

创建 `backend/internal/inventory/release_test.go`：

```go
package inventory

import (
	"os"
	"path/filepath"
	"testing"
)

func writeReleaseIndex(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "release-index.yaml"), []byte(body), 0o644); err != nil {
		t.Fatalf("写入 release-index: %v", err)
	}
	return dir
}

func TestLoadReleaseIndexParsesMinSourceVersion(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.6"
  - version: "0.5.0"
    os: linux
    arch: amd64
    artifact: axivow-agent-0.5.0-linux-amd64.tar.gz
    file_sha256: "cccc"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.6"
`)
	releases, err := LoadReleaseIndex(dir)
	if err != nil {
		t.Fatalf("LoadReleaseIndex: %v", err)
	}
	if len(releases) != 2 {
		t.Fatalf("releases 数量 = %d，期望 2", len(releases))
	}
	if got := MinSourceVersionFor(releases, "0.5.0"); got != "0.4.6" {
		t.Fatalf("MinSourceVersionFor = %q，期望 0.4.6", got)
	}
	if got := MinSourceVersionFor(releases, "0.9.9"); got != "" {
		t.Fatalf("未知版本应返回空约束，得到 %q", got)
	}
}

func TestLoadReleaseIndexRejectsInvalidMinSourceVersion(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "v0.4.6"
`)
	if _, err := LoadReleaseIndex(dir); err == nil {
		t.Fatal("非法 min_source_version 应返回错误")
	}
}

func TestLoadReleaseIndexRejectsInconsistentMinSourceVersion(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.6"
  - version: "0.5.0"
    os: linux
    arch: amd64
    artifact: axivow-agent-0.5.0-linux-amd64.tar.gz
    file_sha256: "cccc"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
    min_source_version: "0.4.0"
`)
	if _, err := LoadReleaseIndex(dir); err == nil {
		t.Fatal("同一版本 min_source_version 不一致应返回错误")
	}
}

func TestLoadReleaseIndexWithoutMinSourceVersionIsUnconstrained(t *testing.T) {
	dir := writeReleaseIndex(t, `
releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "aaaa"
    signing_identity: local-unsigned
    min_agent_version: "0.5.0"
    mods_bundle_sha256: "bbbb"
    release_notes: ""
`)
	releases, err := LoadReleaseIndex(dir)
	if err != nil {
		t.Fatalf("LoadReleaseIndex: %v", err)
	}
	if got := MinSourceVersionFor(releases, "0.5.0"); got != "" {
		t.Fatalf("缺省 min_source_version 应为空约束，得到 %q", got)
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./backend/internal/inventory/ -run 'TestLoadReleaseIndex|TestMinSourceVersionFor' -v
```

预期：编译失败（`AgentRelease` 无 `MinSourceVersion`，`MinSourceVersionFor` 未定义）。

- [ ] **Step 3: 最小实现**

在 `backend/internal/inventory/endpoint.go` 的 `AgentRelease` 中、`MinAgentVersion` 之后新增字段（不得改动其他字段）：

```go
	// MinSourceVersion is the oldest installed Agent version allowed to
	// upgrade directly to this release. Empty means no constraint. Entries for
	// the same Version across OS/arch must declare the same value.
	MinSourceVersion string `yaml:"min_source_version,omitempty" json:"min_source_version,omitempty"`
```

在 `backend/internal/inventory/release.go` 的 `LoadReleaseIndex` 循环内补充校验，并新增辅助函数：

```go
func validReleaseVersion(v string) bool {
	if v == "" {
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) > 4 {
		return false
	}
	for _, part := range parts {
		if part == "" || len(part) > 9 {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// MinSourceVersionFor returns the min_source_version declared for version, or
// "" when the index imposes no constraint. LoadReleaseIndex guarantees that all
// entries for one version agree.
func MinSourceVersionFor(releases []AgentRelease, version string) string {
	for _, r := range releases {
		if r.Version == version {
			return r.MinSourceVersion
		}
	}
	return ""
}
```

`LoadReleaseIndex` 循环改为（保留原有必填字段与 artifact 校验，新增最后两段）：

```go
	seenMinSource := make(map[string]string, len(idx.Releases))
	for _, r := range idx.Releases {
		if r.Version == "" || r.OS == "" || r.Arch == "" || r.Artifact == "" || r.FileSHA256 == "" {
			return nil, fmt.Errorf("release-index 条目缺少必填字段: %+v", r)
		}
		if strings.ContainsAny(r.Artifact, `/\`) || filepath.Base(r.Artifact) != r.Artifact {
			return nil, fmt.Errorf("release artifact 名称非法: %q", r.Artifact)
		}
		if r.MinSourceVersion != "" && !validReleaseVersion(r.MinSourceVersion) {
			return nil, fmt.Errorf("release-index 条目 min_source_version 非法: %q", r.MinSourceVersion)
		}
		if prev, ok := seenMinSource[r.Version]; ok && prev != r.MinSourceVersion {
			return nil, fmt.Errorf("release-index 同一版本 %s 的 min_source_version 不一致: %q vs %q",
				r.Version, prev, r.MinSourceVersion)
		}
		seenMinSource[r.Version] = r.MinSourceVersion
	}
```

- [ ] **Step 4: 运行确认通过**

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/inventory/
go test ./backend/internal/inventory/ -run 'TestLoadReleaseIndex|TestMinSourceVersionFor' -v
```

预期：`gofmt -l` 无输出；4 个测试 PASS。

- [ ] **Step 5: 修改发布脚本**

`scripts/package-agent.sh`：在 `SIGNING_IDENTITY` 定义之后新增变量；Python heredoc 参数增加一项；条目按需写入字段。改动如下（其余行不动）：

```bash
SIGNING_IDENTITY="${AXIVOW_SIGNING_IDENTITY:-local-unsigned}"
# 目标版本允许从哪些旧版本直接升级；空表示无下限约束。服务端预检消费
# release-index 的同名字段，不读取环境变量。
MIN_SOURCE_VERSION="${AXIVOW_MIN_SOURCE_VERSION:-}"
```

```bash
  python3 - "$OUT_DIR" "$VERSION" "$os" "$arch" "$artifact" "$sum" "$SIGNING_IDENTITY" "$mods_sha" "$sig" "$MIN_SOURCE_VERSION" <<'PY'
import sys, os, yaml
out_dir, version, os_name, arch, artifact, sha, identity, mods_sha, sig, min_source = sys.argv[1:11]
```

```python
if min_source:
    entry['min_source_version'] = min_source
if sig:
    entry['file_signature'] = sig
```

- [ ] **Step 6: 验证脚本**

```bash
cd /Users/kye/Desktop/code/Axivow
bash -n scripts/package-agent.sh
tmpdir="$(mktemp -d)"
AXIVOW_RELEASE_DIR="$tmpdir" AXIVOW_TARGETS="darwin/arm64" \
  AXIVOW_MIN_SOURCE_VERSION="0.4.6" scripts/package-agent.sh 0.5.0-min-source-test
grep -q 'min_source_version: 0.4.6' "$tmpdir/release-index.yaml" && echo OK
rm -rf "$tmpdir"
```

预期：`bash -n` 无输出，最后输出 `OK`。（该命令会交叉编译一次 darwin/arm64 Agent，耗时数十秒；失败时如实报告，不得伪造结果。）

- [ ] **Step 7: 提交**

```bash
cd /Users/kye/Desktop/code/Axivow
git add backend/internal/inventory/endpoint.go backend/internal/inventory/release.go \
  backend/internal/inventory/release_test.go scripts/package-agent.sh
git commit -m "feat(inventory): add min_source_version to agent release index"
```

---

### Task 2: 迁移、领域类型与存储层

**Files**

- Create: `backend/migrations/00089_agent_rollouts.sql`
- Create: `backend/internal/inventory/rollout.go`
- Modify: `backend/internal/inventory/endpoint.go`（`Store` 接口新增 rollout 方法）
- Create: `backend/internal/storage/postgres/rollout.go`
- Test: `backend/internal/storage/postgres/rollout_test.go`

**Interfaces**

- Consumes：`inventory.Endpoint`、`inventory.AgentRelease`、`inventory.MinSourceVersionFor`（Task 1）。
- Produces（与共享契约一致，其他部分不得改名）：

```go
// inventory/rollout.go
type RolloutStatus string      // active|paused|completed|aborted|rolled_back
type WaveStatus string         // pending|active|paused|completed|failed
type RolloutTargetStatus string // pending|offered|acknowledged|downloading|applying|restarted|verified|failed|rolled_back|skipped
type RolloutScope struct { Type string; GroupIDs []string }
type AgentRollout struct { /* 见 Step 4 */ }
type RolloutWave struct { /* 见 Step 4 */ }
type RolloutTarget struct { /* 见 Step 4 */ }
type RolloutTargetDraft struct { WaveSeq int; EndpointID, OS, Arch, FromVersion string }
type RolloutFilter struct { Status string; Cursor string; Limit int }
type RolloutTargetFilter struct { Status string; OS string; WaveID string; Cursor string; Limit int }
type RolloutTransition struct { /* 见 Step 4 */ }
var ErrRolloutConflict, ErrRolloutStateConflict error
func RolloutTargetTerminal(status RolloutTargetStatus) bool

// inventory.Store 新增
CreateRollout(ctx context.Context, orgID string, r AgentRollout, waves []RolloutWave, targets []RolloutTargetDraft) (AgentRollout, error)
GetRollout(ctx context.Context, orgID, rolloutID string) (AgentRollout, error)
ListRollouts(ctx context.Context, orgID string, filter RolloutFilter) ([]AgentRollout, string, error)
ListRolloutWaves(ctx context.Context, orgID, rolloutID string) ([]RolloutWave, error)
ListRolloutTargets(ctx context.Context, orgID, rolloutID string, filter RolloutTargetFilter) ([]RolloutTarget, string, error)
GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (RolloutTarget, error)
ApplyRolloutTransition(ctx context.Context, orgID string, t RolloutTransition) error
ListGroupEndpoints(ctx context.Context, orgID string, groupIDs []string) ([]Endpoint, error)
ActiveRolloutEndpointIDs(ctx context.Context, orgID string) (map[string]string, error)
```

- [ ] **Step 1: 写迁移**

`backend/migrations/00089_agent_rollouts.sql`（按仓库 goose 格式）：

```sql
-- +goose Up
-- +goose StatementBegin
-- Agent 升级计划：rollout -> wave -> target 三层。target 的 verified 只能由
-- restarted + 心跳版本匹配推进（服务层不变量）；数据库用部分唯一索引保证
-- 一个端点同一时间最多属于一个非终态 target。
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
CREATE INDEX agent_rollouts_org_created_idx ON agent_rollouts (organization_id, created_at DESC, id DESC);

-- 服务层不变量：一个端点同一时间最多一个非终态 target。终态集合与服务层
-- RolloutTargetTerminal 保持一致。
CREATE UNIQUE INDEX agent_rollout_targets_endpoint_active_uniq
    ON agent_rollout_targets (endpoint_id)
    WHERE status NOT IN ('verified', 'failed', 'rolled_back', 'skipped');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS agent_rollout_targets;
DROP TABLE IF EXISTS agent_rollout_waves;
DROP TABLE IF EXISTS agent_rollouts;
-- +goose StatementEnd
```

- [ ] **Step 2: 写存储测试**

创建 `backend/internal/storage/postgres/rollout_test.go`：

```go
package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func rolloutTestSetup(t *testing.T) (*Store, context.Context, string) {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000009"
	bootstrapOrg(ctx, t, store, orgID, "org-rollout", "admin")
	return store, ctx, orgID
}

func seedRolloutEndpoint(t *testing.T, store *Store, ctx context.Context, orgID, hostname, osName, arch, version string) string {
	t.Helper()
	ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: hostname, OS: osName, Architecture: arch, Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash)
VALUES ($1, $2, $3, $4, $5)`,
		orgID, ep.ID, "installation-"+hostname, version, "hash-"+hostname); err != nil {
		t.Fatalf("插入安装记录: %v", err)
	}
	return ep.ID
}

func seedRollout(t *testing.T, store *Store, ctx context.Context, orgID string, endpoints []string) inventory.AgentRollout {
	t.Helper()
	rollout := inventory.AgentRollout{
		TargetVersion:    "0.5.0",
		RollbackVersion: "0.4.6",
		Status:          inventory.RolloutActive,
		Scope:           inventory.RolloutScope{Type: "group", GroupIDs: []string{"00000000-0000-4000-8000-0000000000aa"}},
		FailureThreshold: 0.1,
		CreatedBy:       "",
	}
	waves := []inventory.RolloutWave{
		{Seq: 1, Percent: 50, Status: inventory.WavePending},
		{Seq: 2, Percent: 50, Status: inventory.WavePending},
	}
	var drafts []inventory.RolloutTargetDraft
	for i, endpointID := range endpoints {
		drafts = append(drafts, inventory.RolloutTargetDraft{
			WaveSeq: i%2 + 1, EndpointID: endpointID, OS: "darwin", Arch: "arm64", FromVersion: "0.4.6",
		})
	}
	created, err := store.CreateRollout(ctx, orgID, rollout, waves, drafts)
	if err != nil {
		t.Fatalf("CreateRollout: %v", err)
	}
	return created
}

func TestCreateRolloutPersistsWavesAndTargets(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-2", "linux", "amd64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep1, ep2})

	if created.ID == "" || created.Status != inventory.RolloutActive {
		t.Fatalf("创建结果不完整: %+v", created)
	}
	if created.Scope.Type != "group" || len(created.Scope.GroupIDs) != 1 {
		t.Fatalf("scope 未正确往返: %+v", created.Scope)
	}
	if created.FailureThreshold != 0.1 {
		t.Fatalf("failure_threshold = %v，期望 0.1", created.FailureThreshold)
	}
	waves, err := store.ListRolloutWaves(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	if len(waves) != 2 || waves[0].Seq != 1 || waves[1].Seq != 2 {
		t.Fatalf("波次不完整: %+v", waves)
	}
	targets, _, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("target 数量 = %d，期望 2", len(targets))
	}
	for _, target := range targets {
		if target.Status != inventory.RolloutTargetPending || target.WaveID == "" {
			t.Fatalf("target 初始状态错误: %+v", target)
		}
	}
}

func TestCreateRolloutRejectsSecondActiveTargetForEndpoint(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	seedRollout(t, store, ctx, orgID, []string{ep})

	_, err := store.CreateRollout(ctx, orgID, inventory.AgentRollout{
		TargetVersion: "0.6.0", Status: inventory.RolloutActive,
		Scope: inventory.RolloutScope{Type: "group", GroupIDs: []string{"g"}},
		FailureThreshold: 0.2,
	}, []inventory.RolloutWave{{Seq: 1, Percent: 100, Status: inventory.WavePending}},
		[]inventory.RolloutTargetDraft{{WaveSeq: 1, EndpointID: ep, OS: "darwin", Arch: "arm64", FromVersion: "0.4.6"}})
	if !errors.Is(err, inventory.ErrRolloutConflict) {
		t.Fatalf("err = %v，期望 ErrRolloutConflict", err)
	}
}

func TestApplyRolloutTransitionIsCompareAndSet(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep})
	waves, _ := store.ListRolloutWaves(ctx, orgID, created.ID)
	targets, _, _ := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})

	now := time.Now().UTC()
	err := store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive, StartedAt: &now,
		Waves:   []inventory.WaveTransition{{WaveID: waves[0].ID, From: inventory.WavePending, To: inventory.WaveActive, StartedAt: &now}},
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetOffered}},
	})
	if err != nil {
		t.Fatalf("ApplyRolloutTransition: %v", err)
	}
	got, err := store.GetRollout(ctx, orgID, created.ID)
	if err != nil || got.StartedAt == nil {
		t.Fatalf("started_at 未写入: %+v, err=%v", got, err)
	}

	// 同一 from 状态重复迁移必须冲突，而不是无条件覆盖。
	err = store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutPaused, To: inventory.RolloutAborted,
	})
	if !errors.Is(err, inventory.ErrRolloutStateConflict) {
		t.Fatalf("err = %v，期望 ErrRolloutStateConflict", err)
	}
}

func TestActiveRolloutEndpointIDsOnlyReturnsNonTerminalTargets(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep})

	got, err := store.ActiveRolloutEndpointIDs(ctx, orgID)
	if err != nil {
		t.Fatalf("ActiveRolloutEndpointIDs: %v", err)
	}
	if got[ep] != created.ID {
		t.Fatalf("映射 = %+v，期望 %s -> %s", got, ep, created.ID)
	}

	targets, _, _ := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})
	if err := store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetSkipped}},
	}); err != nil {
		t.Fatalf("标记 skipped: %v", err)
	}
	got, err = store.ActiveRolloutEndpointIDs(ctx, orgID)
	if err != nil {
		t.Fatalf("ActiveRolloutEndpointIDs: %v", err)
	}
	if _, ok := got[ep]; ok {
		t.Fatalf("终态 target 不应再占用端点: %+v", got)
	}
}

func TestListGroupEndpointsExcludesRevoked(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	group, err := store.CreateEndpointGroup(ctx, orgID, inventory.EndpointGroupCreate{Name: "fleet"})
	if err != nil {
		t.Fatalf("CreateEndpointGroup: %v", err)
	}
	groupID := group.ID
	var endpoints []inventory.Endpoint
	for _, host := range []string{"host-1", "host-2"} {
		ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
			Hostname: host, OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline, GroupID: &groupID,
		})
		if err != nil {
			t.Fatalf("CreateEndpoint: %v", err)
		}
		endpoints = append(endpoints, ep)
	}
	if err := store.SetEndpointStatus(ctx, orgID, endpoints[1].ID, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus: %v", err)
	}
	got, err := store.ListGroupEndpoints(ctx, orgID, []string{groupID})
	if err != nil {
		t.Fatalf("ListGroupEndpoints: %v", err)
	}
	if len(got) != 1 || got[0].ID != endpoints[0].ID {
		t.Fatalf("结果 = %+v，期望只返回未撤销端点", got)
	}
}
```

- [ ] **Step 3: 运行确认失败**

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./backend/internal/storage/postgres/ -run 'TestCreateRollout|TestApplyRolloutTransition|TestActiveRolloutEndpointIDs|TestListGroupEndpoints' -v
```

预期：编译失败（`inventory.AgentRollout` 等类型与 Store 方法不存在）。

- [ ] **Step 4: 实现 inventory 领域类型与接口**

创建 `backend/internal/inventory/rollout.go`：

```go
package inventory

import (
	"errors"
	"time"
)

// 升级计划（rollout）领域对象。状态集合与
// docs/superpowers/specs/2026-11-22-agent-update-rollout-design.md 第 5、8 节
// 一致；传输层不得另起别名或做语义不同的映射。
var (
	// ErrRolloutConflict 表示目标端点已属于另一个非终态 target。
	ErrRolloutConflict = errors.New("inventory: endpoint already has an active rollout target")
	// ErrRolloutStateConflict 表示条件状态迁移的期望状态与数据库不一致。
	ErrRolloutStateConflict = errors.New("inventory: rollout state conflict")
)

type RolloutStatus string

const (
	RolloutActive     RolloutStatus = "active"
	RolloutPaused     RolloutStatus = "paused"
	RolloutCompleted  RolloutStatus = "completed"
	RolloutAborted    RolloutStatus = "aborted"
	RolloutRolledBack RolloutStatus = "rolled_back"
)

type WaveStatus string

const (
	WavePending   WaveStatus = "pending"
	WaveActive    WaveStatus = "active"
	WavePaused    WaveStatus = "paused"
	WaveCompleted WaveStatus = "completed"
	WaveFailed    WaveStatus = "failed"
)

type RolloutTargetStatus string

const (
	RolloutTargetPending      RolloutTargetStatus = "pending"
	RolloutTargetOffered      RolloutTargetStatus = "offered"
	RolloutTargetAcknowledged RolloutTargetStatus = "acknowledged"
	RolloutTargetDownloading  RolloutTargetStatus = "downloading"
	RolloutTargetApplying     RolloutTargetStatus = "applying"
	RolloutTargetRestarted    RolloutTargetStatus = "restarted"
	RolloutTargetVerified     RolloutTargetStatus = "verified"
	RolloutTargetFailed       RolloutTargetStatus = "failed"
	RolloutTargetRolledBack   RolloutTargetStatus = "rolled_back"
	RolloutTargetSkipped      RolloutTargetStatus = "skipped"
)

// RolloutTargetTerminal reports whether the target reached a final state and
// no longer occupies its endpoint.
func RolloutTargetTerminal(status RolloutTargetStatus) bool {
	switch status {
	case RolloutTargetVerified, RolloutTargetFailed, RolloutTargetRolledBack, RolloutTargetSkipped:
		return true
	default:
		return false
	}
}

// RolloutScope is the endpoint selection snapshot taken at creation time.
// P1 only supports type "group".
type RolloutScope struct {
	Type     string   `json:"type"`
	GroupIDs []string `json:"group_ids"`
}

type AgentRollout struct {
	ID               string        `json:"id"`
	OrganizationID   string        `json:"-"`
	TargetVersion    string        `json:"target_version"`
	RollbackVersion  string        `json:"rollback_version,omitempty"`
	Status           RolloutStatus `json:"status"`
	Scope            RolloutScope  `json:"scope"`
	FailureThreshold float64       `json:"failure_threshold"`
	AutoAdvance      bool          `json:"auto_advance"`
	WindowStart      *time.Time    `json:"window_start,omitempty"`
	WindowEnd        *time.Time    `json:"window_end,omitempty"`
	PauseReason      string        `json:"pause_reason,omitempty"`
	CreatedBy        string        `json:"created_by,omitempty"`
	CreatedAt        time.Time     `json:"created_at"`
	StartedAt        *time.Time    `json:"started_at,omitempty"`
	CompletedAt      *time.Time    `json:"completed_at,omitempty"`
}

type RolloutWave struct {
	ID          string     `json:"id"`
	RolloutID   string     `json:"rollout_id"`
	Seq         int        `json:"seq"`
	Percent     float64    `json:"percent"`
	Status      WaveStatus `json:"status"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type RolloutTarget struct {
	ID          string              `json:"id"`
	RolloutID   string              `json:"rollout_id"`
	WaveID      string              `json:"wave_id"`
	EndpointID  string              `json:"endpoint_id"`
	OS          string              `json:"os"`
	Arch        string              `json:"arch"`
	FromVersion string              `json:"from_version"`
	Status      RolloutTargetStatus `json:"status"`
	Stage       string              `json:"stage,omitempty"`
	ErrorCode   string              `json:"error_code,omitempty"`
	ErrorDetail string              `json:"error_detail,omitempty"`
	ActionID    string              `json:"action_id,omitempty"`
	OfferedAt   *time.Time          `json:"offered_at,omitempty"`
	RestartedAt *time.Time          `json:"restarted_at,omitempty"`
	VerifiedAt  *time.Time          `json:"verified_at,omitempty"`
	UpdatedAt   time.Time           `json:"updated_at"`
}

// RolloutTargetDraft is the creation-time target; WaveSeq is resolved to a
// wave ID inside the creating transaction.
type RolloutTargetDraft struct {
	WaveSeq     int
	EndpointID  string
	OS          string
	Arch        string
	FromVersion string
}

type RolloutFilter struct {
	Status string
	Cursor string
	Limit  int
}

type RolloutTargetFilter struct {
	Status string
	OS     string
	WaveID string
	Cursor string
	Limit  int
}

// RolloutTransition is an atomic state change across the rollout, one or more
// waves and one or more targets. Every row is updated compare-and-set on its
// From status; a stale expectation returns ErrRolloutStateConflict.
type RolloutTransition struct {
	RolloutID   string
	From        RolloutStatus
	To          RolloutStatus
	PauseReason string
	StartedAt   *time.Time
	CompletedAt *time.Time
	Waves       []WaveTransition
	Targets     []TargetTransition
}

type WaveTransition struct {
	WaveID      string
	From        WaveStatus
	To          WaveStatus
	StartedAt   *time.Time
	CompletedAt *time.Time
}

type TargetTransition struct {
	TargetID    string
	From        RolloutTargetStatus
	To          RolloutTargetStatus
	Stage       string
	ErrorCode   string
	ErrorDetail string
	RestartedAt *time.Time
	VerifiedAt  *time.Time
}
```

在 `backend/internal/inventory/endpoint.go` 的 `Store` 接口末尾（`ConsumeEnrollmentToken` 之后）追加 Task 2 的 9 个方法签名（无注释也可，保持 gofmt）。

- [ ] **Step 5: 实现 PostgreSQL 存储（创建与查询）**

创建 `backend/internal/storage/postgres/rollout.go`：

```go
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const rolloutColumns = `id, organization_id, target_version, rollback_version, status,
  scope, failure_threshold, auto_advance, window_start, window_end, pause_reason,
  COALESCE(created_by::text, ''), created_at, started_at, completed_at`

const rolloutWaveColumns = `id, rollout_id, seq, percent, status, started_at, completed_at`

const rolloutTargetColumns = `id, rollout_id, wave_id, endpoint_id, os, arch, from_version,
  status, stage, error_code, error_detail, action_id, offered_at, restarted_at, verified_at, updated_at`

func scanRollout(row rowScanner) (inventory.AgentRollout, error) {
	var r inventory.AgentRollout
	var status string
	var scope []byte
	if err := row.Scan(&r.ID, &r.OrganizationID, &r.TargetVersion, &r.RollbackVersion, &status,
		&scope, &r.FailureThreshold, &r.AutoAdvance, &r.WindowStart, &r.WindowEnd, &r.PauseReason,
		&r.CreatedBy, &r.CreatedAt, &r.StartedAt, &r.CompletedAt); err != nil {
		return inventory.AgentRollout{}, err
	}
	r.Status = inventory.RolloutStatus(status)
	if len(scope) > 0 {
		if err := json.Unmarshal(scope, &r.Scope); err != nil {
			return inventory.AgentRollout{}, err
		}
	}
	return r, nil
}

func scanRolloutWave(row rowScanner) (inventory.RolloutWave, error) {
	var w inventory.RolloutWave
	var status string
	if err := row.Scan(&w.ID, &w.RolloutID, &w.Seq, &w.Percent, &status, &w.StartedAt, &w.CompletedAt); err != nil {
		return inventory.RolloutWave{}, err
	}
	w.Status = inventory.WaveStatus(status)
	return w, nil
}

func scanRolloutTarget(row rowScanner) (inventory.RolloutTarget, error) {
	var t inventory.RolloutTarget
	var status string
	if err := row.Scan(&t.ID, &t.RolloutID, &t.WaveID, &t.EndpointID, &t.OS, &t.Arch, &t.FromVersion,
		&status, &t.Stage, &t.ErrorCode, &t.ErrorDetail, &t.ActionID,
		&t.OfferedAt, &t.RestartedAt, &t.VerifiedAt, &t.UpdatedAt); err != nil {
		return inventory.RolloutTarget{}, err
	}
	t.Status = inventory.RolloutTargetStatus(status)
	return t, nil
}

func isRolloutConflict(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	switch pgErr.ConstraintName {
	case "agent_rollout_targets_endpoint_active_uniq", "agent_rollout_targets_rollout_id_endpoint_id_key":
		return true
	}
	return false
}

func (s *Store) CreateRollout(ctx context.Context, orgID string, r inventory.AgentRollout, waves []inventory.RolloutWave, targets []inventory.RolloutTargetDraft) (inventory.AgentRollout, error) {
	scope, err := json.Marshal(r.Scope)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var rolloutID string
	if err := tx.QueryRow(ctx, `
INSERT INTO agent_rollouts
  (organization_id, target_version, rollback_version, status, scope, failure_threshold,
   auto_advance, window_start, window_end, pause_reason, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, '')::uuid)
RETURNING id`,
		orgID, r.TargetVersion, r.RollbackVersion, string(r.Status), scope,
		r.FailureThreshold, r.AutoAdvance, r.WindowStart, r.WindowEnd, r.PauseReason, r.CreatedBy,
	).Scan(&rolloutID); err != nil {
		return inventory.AgentRollout{}, err
	}

	waveIDs := make(map[int]string, len(waves))
	for _, w := range waves {
		var waveID string
		if err := tx.QueryRow(ctx, `
INSERT INTO agent_rollout_waves (rollout_id, seq, percent, status)
VALUES ($1, $2, $3, $4) RETURNING id`,
			rolloutID, w.Seq, w.Percent, string(w.Status)).Scan(&waveID); err != nil {
			return inventory.AgentRollout{}, err
		}
		waveIDs[w.Seq] = waveID
	}
	for _, t := range targets {
		waveID, ok := waveIDs[t.WaveSeq]
		if !ok {
			return inventory.AgentRollout{}, fmt.Errorf("target 引用了不存在的波次 %d", t.WaveSeq)
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agent_rollout_targets
  (rollout_id, wave_id, endpoint_id, os, arch, from_version, status)
VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			rolloutID, waveID, t.EndpointID, t.OS, t.Arch, t.FromVersion,
			string(inventory.RolloutTargetPending)); err != nil {
			if isRolloutConflict(err) {
				return inventory.AgentRollout{}, inventory.ErrRolloutConflict
			}
			return inventory.AgentRollout{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.GetRollout(ctx, orgID, rolloutID)
}

func (s *Store) GetRollout(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	r, err := scanRollout(s.pool.QueryRow(ctx,
		`SELECT `+rolloutColumns+` FROM agent_rollouts WHERE organization_id = $1 AND id::text = $2`,
		orgID, rolloutID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.AgentRollout{}, inventory.ErrNotFound
	}
	return r, err
}

func (s *Store) ListRollouts(ctx context.Context, orgID string, filter inventory.RolloutFilter) ([]inventory.AgentRollout, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + rolloutColumns + ` FROM agent_rollouts WHERE organization_id = $1`
	args := []any{orgID}
	if filter.Status != "" {
		args = append(args, filter.Status)
		q += fmt.Sprintf(` AND status = $%d`, len(args))
	}
	if filter.Cursor != "" {
		args = append(args, filter.Cursor)
		q += fmt.Sprintf(` AND (created_at, id) < (
			SELECT created_at, id FROM agent_rollouts WHERE organization_id = $1 AND id::text = $%d)`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []inventory.AgentRollout{}
	for rows.Next() {
		r, err := scanRollout(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) ListRolloutWaves(ctx context.Context, orgID, rolloutID string) ([]inventory.RolloutWave, error) {
	rows, err := s.pool.Query(ctx, `
SELECT `+rolloutWaveColumns+`
FROM agent_rollout_waves w
JOIN agent_rollouts r ON r.id = w.rollout_id
WHERE r.organization_id = $1 AND r.id::text = $2
ORDER BY w.seq ASC`, orgID, rolloutID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inventory.RolloutWave{}
	for rows.Next() {
		w, err := scanRolloutWave(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) ListRolloutTargets(ctx context.Context, orgID, rolloutID string, filter inventory.RolloutTargetFilter) ([]inventory.RolloutTarget, string, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	q := `SELECT ` + rolloutTargetColumns + `
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1 AND r.id::text = $2`
	args := []any{orgID, rolloutID}
	if filter.Status != "" {
		args = append(args, filter.Status)
		q += fmt.Sprintf(` AND t.status = $%d`, len(args))
	}
	if filter.OS != "" {
		args = append(args, filter.OS)
		q += fmt.Sprintf(` AND t.os = $%d`, len(args))
	}
	if filter.WaveID != "" {
		args = append(args, filter.WaveID)
		q += fmt.Sprintf(` AND t.wave_id::text = $%d`, len(args))
	}
	if filter.Cursor != "" {
		args = append(args, filter.Cursor)
		q += fmt.Sprintf(` AND t.id::text > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY t.id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out := []inventory.RolloutTarget{}
	for rows.Next() {
		target, err := scanRolloutTarget(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, target)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (inventory.RolloutTarget, error) {
	t, err := scanRolloutTarget(s.pool.QueryRow(ctx, `
SELECT `+rolloutTargetColumns+`
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1 AND r.id::text = $2 AND t.endpoint_id::text = $3`,
		orgID, rolloutID, endpointID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.RolloutTarget{}, inventory.ErrNotFound
	}
	return t, err
}
```

- [ ] **Step 6: 实现状态迁移与端点快照查询**

在 `backend/internal/storage/postgres/rollout.go` 追加：

```go
// ApplyRolloutTransition 在一个事务内对 rollout/wave/target 做条件状态迁移。
// 任一行 From 与当前状态不符时返回 inventory.ErrRolloutStateConflict，
// 事务整体回滚；不允许无条件 UPDATE。
func (s *Store) ApplyRolloutTransition(ctx context.Context, orgID string, tr inventory.RolloutTransition) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
UPDATE agent_rollouts
SET status = $2,
    pause_reason = $3,
    started_at = COALESCE($4, started_at),
    completed_at = COALESCE($5, completed_at)
WHERE organization_id = $1 AND id::text = $6 AND status = $7`,
		orgID, string(tr.To), tr.PauseReason, tr.StartedAt, tr.CompletedAt, tr.RolloutID, string(tr.From))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return inventory.ErrRolloutStateConflict
	}

	for _, w := range tr.Waves {
		tag, err := tx.Exec(ctx, `
UPDATE agent_rollout_waves w
SET status = $1,
    started_at = COALESCE($2, started_at),
    completed_at = COALESCE($3, completed_at)
FROM agent_rollouts r
WHERE w.rollout_id = r.id AND r.organization_id = $4 AND r.id::text = $5
  AND w.id::text = $6 AND w.status = $7`,
			string(w.To), w.StartedAt, w.CompletedAt, orgID, tr.RolloutID, w.WaveID, string(w.From))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return inventory.ErrRolloutStateConflict
		}
	}

	for _, t := range tr.Targets {
		tag, err := tx.Exec(ctx, `
UPDATE agent_rollout_targets t
SET status = $1, stage = $2, error_code = $3, error_detail = $4,
    restarted_at = COALESCE($5, restarted_at),
    verified_at = COALESCE($6, verified_at),
    updated_at = now()
FROM agent_rollouts r
WHERE t.rollout_id = r.id AND r.organization_id = $7 AND r.id::text = $8
  AND t.id::text = $9 AND t.status = $10`,
			string(t.To), t.Stage, t.ErrorCode, t.ErrorDetail, t.RestartedAt, t.VerifiedAt,
			orgID, tr.RolloutID, t.TargetID, string(t.From))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return inventory.ErrRolloutStateConflict
		}
	}
	return tx.Commit(ctx)
}

// ListGroupEndpoints 返回设备组内可升级端点的创建时快照，按 hostname 稳定
// 排序，排除 revoked/uninstalled。组成员关系只在创建计划时读取一次。
func (s *Store) ListGroupEndpoints(ctx context.Context, orgID string, groupIDs []string) ([]inventory.Endpoint, error) {
	if len(groupIDs) == 0 {
		return []inventory.Endpoint{}, nil
	}
	rows, err := s.pool.Query(ctx, endpointSelect+`
WHERE e.organization_id = $1
  AND e.group_id::text = ANY($2::text[])
  AND e.status NOT IN ('revoked', 'uninstalled')
ORDER BY e.hostname ASC, e.id ASC`, orgID, groupIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []inventory.Endpoint{}
	for rows.Next() {
		ep, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ep)
	}
	return out, rows.Err()
}

// ActiveRolloutEndpointIDs 返回本组织所有非终态 target 的 endpoint -> rollout
// 映射，用于创建前预检 conflicting_rollout。
func (s *Store) ActiveRolloutEndpointIDs(ctx context.Context, orgID string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `
SELECT t.endpoint_id::text, t.rollout_id::text
FROM agent_rollout_targets t
JOIN agent_rollouts r ON r.id = t.rollout_id
WHERE r.organization_id = $1
  AND t.status NOT IN ('verified', 'failed', 'rolled_back', 'skipped')`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var endpointID, rolloutID string
		if err := rows.Scan(&endpointID, &rolloutID); err != nil {
			return nil, err
		}
		out[endpointID] = rolloutID
	}
	return out, rows.Err()
}
```

- [ ] **Step 7: 运行确认通过**

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/inventory/ backend/internal/storage/postgres/
go vet ./backend/internal/inventory/ ./backend/internal/storage/postgres/
go test ./backend/internal/storage/postgres/ -run 'TestCreateRollout|TestApplyRolloutTransition|TestActiveRolloutEndpointIDs|TestListGroupEndpoints' -v
```

预期：`gofmt -l` 无输出；测试 PASS（测试库不可用时显示 SKIP，需如实记录为“未验证存储行为”）。

- [ ] **Step 8: 提交**

```bash
cd /Users/kye/Desktop/code/Axivow
git add backend/migrations/00089_agent_rollouts.sql backend/internal/inventory/rollout.go \
  backend/internal/inventory/endpoint.go backend/internal/storage/postgres/rollout.go \
  backend/internal/storage/postgres/rollout_test.go
git commit -m "feat(inventory): add agent rollout tables and postgres store"
```

---

### Task 3: 波次划分与预检纯函数

**Files**

- Create: `backend/internal/rollout/version.go`
- Create: `backend/internal/rollout/waves.go`
- Create: `backend/internal/rollout/preflight.go`
- Test: `backend/internal/rollout/waves_test.go`
- Test: `backend/internal/rollout/preflight_test.go`
- Test: `backend/internal/rollout/version_test.go`

**Interfaces**

- Consumes：`inventory.Endpoint`（`OS`、`Architecture`、`AgentVersion`）、`inventory.AgentRelease`、`inventory.MinSourceVersionFor`。
- Produces：

```go
func CompareVersions(a, b string) int

type WaveSpec struct { Percent float64 }
type PlannedWave struct { Seq int; Percent float64; Targets []inventory.Endpoint }
func ComputeWaves(endpoints []inventory.Endpoint, specs []WaveSpec) ([]PlannedWave, error)
func ValidateWaveSpecs(specs []WaveSpec) error

type IssueCode string // artifact_missing | below_min_source_version | already_on_version | conflicting_rollout | release_index_invalid | rollback_version_missing
type Issue struct { Code IssueCode; Message string; EndpointIDs []string }
type PreflightInput struct { TargetVersion, RollbackVersion string; Releases []inventory.AgentRelease; Endpoints []inventory.Endpoint; ActiveTargets map[string]string }
type PreflightPreview struct { TotalEndpoints int; ByOSArch map[string]int; ByFromVersion map[string]int }
type PreflightResult struct { Issues []Issue; Summary PreflightPreview; Waves []PlannedWave }
func EvaluatePreflight(in PreflightInput) PreflightResult
```

- [ ] **Step 1: 写波次与版本比较测试**

创建 `backend/internal/rollout/waves_test.go`：

```go
package rollout

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func testEndpoints(n int) []inventory.Endpoint {
	out := make([]inventory.Endpoint, n)
	for i := range out {
		out[i] = inventory.Endpoint{ID: string(rune('a' + i)), OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"}
	}
	return out
}

func TestComputeWavesSplitsByCumulativePercent(t *testing.T) {
	waves, err := ComputeWaves(testEndpoints(10), []WaveSpec{{Percent: 10}, {Percent: 40}, {Percent: 50}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	want := []int{1, 4, 5}
	for i, w := range waves {
		if w.Seq != i+1 || len(w.Targets) != want[i] {
			t.Fatalf("wave %d = seq %d, %d targets；期望 seq %d, %d targets",
				i, w.Seq, len(w.Targets), i+1, want[i])
		}
	}
}

func TestComputeWavesLastWaveTakesRemainder(t *testing.T) {
	waves, err := ComputeWaves(testEndpoints(7), []WaveSpec{{Percent: 10}, {Percent: 10}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	if len(waves[0].Targets) != 1 || len(waves[1].Targets) != 6 {
		t.Fatalf("最后一波应吸收剩余：%d, %d", len(waves[0].Targets), len(waves[1].Targets))
	}
}

func TestComputeWavesAllowsEmptyEarlyWaves(t *testing.T) {
	waves, err := ComputeWaves(testEndpoints(2), []WaveSpec{{Percent: 10}, {Percent: 40}, {Percent: 50}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	if len(waves[0].Targets) != 0 || len(waves[1].Targets) != 1 || len(waves[2].Targets) != 1 {
		t.Fatalf("空波次划分不符合预期：%d, %d, %d",
			len(waves[0].Targets), len(waves[1].Targets), len(waves[2].Targets))
	}
}

func TestComputeWavesRejectsInvalidSpecs(t *testing.T) {
	cases := []struct {
		name  string
		specs []WaveSpec
	}{
		{"空波次", nil},
		{"超过 20 波", make([]WaveSpec, 21)},
		{"零比例", []WaveSpec{{Percent: 0}}},
		{"比例超 100", []WaveSpec{{Percent: 101}}},
		{"总和超 100", []WaveSpec{{Percent: 60}, {Percent: 60}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ComputeWaves(testEndpoints(3), tc.specs); err == nil {
				t.Fatal("非法波次计划应返回错误")
			}
		})
	}
}

func TestComputeWavesDoesNotMutateInputOrder(t *testing.T) {
	endpoints := testEndpoints(4)
	waves, err := ComputeWaves(endpoints, []WaveSpec{{Percent: 50}, {Percent: 50}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	if waves[0].Targets[0].ID != "a" || waves[1].Targets[len(waves[1].Targets)-1].ID != "d" {
		t.Fatalf("端点顺序被改变: %+v / %+v", waves[0].Targets, waves[1].Targets)
	}
}
```

创建 `backend/internal/rollout/version_test.go`：

```go
package rollout

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.4.6", "0.5.0", -1},
		{"0.5.0", "0.5.0", 0},
		{"0.10.0", "0.9.0", 1},
		{"1", "1.0.0", 0},
		{"", "0.1.0", -1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q,%q) = %d，期望 %d", tc.a, tc.b, got, tc.want)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./backend/internal/rollout/ -run 'TestComputeWaves|TestCompareVersions' -v
```

预期：编译失败（`backend/internal/rollout` 包尚不存在）。

- [ ] **Step 3: 实现波次与版本比较**

创建 `backend/internal/rollout/version.go`：

```go
// Package rollout 实现 Agent 升级计划（rollout）的预检、波次划分与状态流转。
// 包内纯函数不访问存储或网络，便于表驱动测试。
package rollout

import "strings"

// CompareVersions compares two dotted numeric versions segment by segment.
// Non-numeric segments compare as 0, matching the installer's behavior so the
// control plane and installer never disagree about ordering. An empty version
// (unknown installed version) sorts before any numeric version.
func CompareVersions(a, b string) int {
	if strings.TrimSpace(a) == "" && strings.TrimSpace(b) == "" {
		return 0
	}
	as := strings.Split(strings.TrimSpace(a), ".")
	bs := strings.Split(strings.TrimSpace(b), ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		x := segmentValue(as, i)
		y := segmentValue(bs, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func segmentValue(parts []string, i int) int {
	if i >= len(parts) || parts[i] == "" {
		return 0
	}
	value := 0
	for _, r := range parts[i] {
		if r < '0' || r > '9' {
			return 0
		}
		value = value*10 + int(r-'0')
	}
	return value
}
```

创建 `backend/internal/rollout/waves.go`：

```go
package rollout

import (
	"errors"
	"fmt"
	"math"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// MaxRolloutWaves bounds the configured wave count per plan.
const MaxRolloutWaves = 20

// ErrInvalidWaves marks an invalid wave specification.
var ErrInvalidWaves = errors.New("rollout: invalid wave plan")

// WaveSpec is one configured wave; Percent is 0..100 of the snapshot size.
type WaveSpec struct {
	Percent float64 `json:"percent"`
}

// PlannedWave is a computed wave over the ordered endpoint snapshot.
type PlannedWave struct {
	Seq     int
	Percent float64
	Targets []inventory.Endpoint
}

// ValidateWaveSpecs checks count, per-wave percentage and the 100% budget.
func ValidateWaveSpecs(specs []WaveSpec) error {
	if len(specs) == 0 || len(specs) > MaxRolloutWaves {
		return fmt.Errorf("%w: 波次数量必须在 1..%d", ErrInvalidWaves, MaxRolloutWaves)
	}
	total := 0.0
	for _, spec := range specs {
		if spec.Percent <= 0 || spec.Percent > 100 {
			return fmt.Errorf("%w: 每波比例必须在 (0,100]，得到 %v", ErrInvalidWaves, spec.Percent)
		}
		total += spec.Percent
	}
	if total > 100+1e-9 {
		return fmt.Errorf("%w: 波次比例总和不能超过 100，得到 %v", ErrInvalidWaves, total)
	}
	return nil
}

// ComputeWaves partitions the ordered endpoint snapshot into waves. Boundaries
// use cumulative rounding; the last wave takes the remainder, so the plan is
// deterministic and every endpoint belongs to exactly one wave.
func ComputeWaves(endpoints []inventory.Endpoint, specs []WaveSpec) ([]PlannedWave, error) {
	if err := ValidateWaveSpecs(specs); err != nil {
		return nil, err
	}
	out := make([]PlannedWave, len(specs))
	prev := 0
	n := len(endpoints)
	cumulative := 0.0
	for i, spec := range specs {
		cumulative += spec.Percent
		cut := n
		if i < len(specs)-1 {
			cut = int(math.Round(float64(n) * cumulative / 100))
			if cut < prev {
				cut = prev
			}
			if cut > n {
				cut = n
			}
		}
		targets := make([]inventory.Endpoint, cut-prev)
		copy(targets, endpoints[prev:cut])
		out[i] = PlannedWave{Seq: i + 1, Percent: spec.Percent, Targets: targets}
		prev = cut
	}
	return out, nil
}
```

- [ ] **Step 4: 运行确认通过**

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/rollout/
go test ./backend/internal/rollout/ -run 'TestComputeWaves|TestCompareVersions' -v
```

预期：全部 PASS。

- [ ] **Step 5: 写预检测试**

创建 `backend/internal/rollout/preflight_test.go`：

```go
package rollout

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func release(version, osName, arch, minSource string) inventory.AgentRelease {
	return inventory.AgentRelease{Version: version, OS: osName, Arch: arch, MinSourceVersion: minSource}
}

func issueCodes(result PreflightResult) map[IssueCode]bool {
	out := map[IssueCode]bool{}
	for _, issue := range result.Issues {
		out[issue.Code] = true
	}
	return out
}

func TestEvaluatePreflightReportsMissingArtifactPerPlatform(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-darwin", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-win", OS: "windows", Architecture: "amd64", AgentVersion: "0.4.6"},
		},
	})
	if !issueCodes(result)[IssueArtifactMissing] {
		t.Fatalf("缺少 artifact_missing: %+v", result.Issues)
	}
	for _, issue := range result.Issues {
		if issue.Code == IssueArtifactMissing {
			if len(issue.EndpointIDs) != 1 || issue.EndpointIDs[0] != "ep-win" {
				t.Fatalf("artifact_missing 端点 = %v，期望 [ep-win]", issue.EndpointIDs)
			}
		}
	}
}

func TestEvaluatePreflightChecksMinSourceVersion(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "0.4.6")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-ok", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-old", OS: "darwin", Architecture: "arm64", AgentVersion: "0.3.0"},
			{ID: "ep-unknown", OS: "darwin", Architecture: "arm64", AgentVersion: ""},
		},
	})
	if !issueCodes(result)[IssueBelowMinSourceVersion] {
		t.Fatalf("缺少 below_min_source_version: %+v", result.Issues)
	}
	for _, issue := range result.Issues {
		if issue.Code == IssueBelowMinSourceVersion {
			got := map[string]bool{}
			for _, id := range issue.EndpointIDs {
				got[id] = true
			}
			if !got["ep-old"] || !got["ep-unknown"] || got["ep-ok"] {
				t.Fatalf("below_min_source_version 端点 = %v", issue.EndpointIDs)
			}
		}
	}
}

func TestEvaluatePreflightRejectsAlreadyOnOrNewerVersion(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-same", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0"},
			{ID: "ep-newer", OS: "darwin", Architecture: "arm64", AgentVersion: "0.6.0"},
			{ID: "ep-older", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		},
	})
	if !issueCodes(result)[IssueAlreadyOnVersion] {
		t.Fatalf("缺少 already_on_version: %+v", result.Issues)
	}
	for _, issue := range result.Issues {
		if issue.Code == IssueAlreadyOnVersion {
			got := map[string]bool{}
			for _, id := range issue.EndpointIDs {
				got[id] = true
			}
			if !got["ep-same"] || !got["ep-newer"] || got["ep-older"] {
				t.Fatalf("already_on_version 端点 = %v", issue.EndpointIDs)
			}
		}
	}
}

func TestEvaluatePreflightReportsConflictingRollout(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-busy", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		},
		ActiveTargets: map[string]string{"ep-busy": "rollout-1"},
	})
	if !issueCodes(result)[IssueConflictingRollout] {
		t.Fatalf("缺少 conflicting_rollout: %+v", result.Issues)
	}
}

func TestEvaluatePreflightRequiresRollbackArtifacts(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion:   "0.5.0",
		RollbackVersion: "0.4.6",
		Releases:        []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.5"},
		},
	})
	if !issueCodes(result)[IssueRollbackVersionMissing] {
		t.Fatalf("缺少 rollback_version_missing: %+v", result.Issues)
	}
}

func TestEvaluatePreflightReportsInvalidIndexWhenTargetVersionMissing(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.4.6", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		},
	})
	if !issueCodes(result)[IssueReleaseIndexInvalid] {
		t.Fatalf("缺少 release_index_invalid: %+v", result.Issues)
	}
}

func TestEvaluatePreflightPreviewCounts(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases: []inventory.AgentRelease{
			release("0.5.0", "darwin", "arm64", ""),
			release("0.5.0", "linux", "amd64", ""),
		},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-2", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-3", OS: "linux", Architecture: "amd64", AgentVersion: "0.4.5"},
		},
	})
	if len(result.Issues) != 0 {
		t.Fatalf("不应有 issue: %+v", result.Issues)
	}
	if result.Summary.TotalEndpoints != 3 {
		t.Fatalf("TotalEndpoints = %d，期望 3", result.Summary.TotalEndpoints)
	}
	if result.Summary.ByOSArch["darwin/arm64"] != 2 || result.Summary.ByOSArch["linux/amd64"] != 1 {
		t.Fatalf("ByOSArch = %+v", result.Summary.ByOSArch)
	}
	if result.Summary.ByFromVersion["0.4.6"] != 2 || result.Summary.ByFromVersion["0.4.5"] != 1 {
		t.Fatalf("ByFromVersion = %+v", result.Summary.ByFromVersion)
	}
}
```

- [ ] **Step 6: 运行确认失败**

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./backend/internal/rollout/ -run 'TestEvaluatePreflight' -v
```

预期：编译失败（`EvaluatePreflight` 等未定义）。

- [ ] **Step 7: 实现预检**

创建 `backend/internal/rollout/preflight.go`：

```go
package rollout

import (
	"fmt"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// IssueCode 是预检失败的稳定错误码；REST 层直接透出，不得改写。
type IssueCode string

const (
	IssueArtifactMissing        IssueCode = "artifact_missing"
	IssueBelowMinSourceVersion  IssueCode = "below_min_source_version"
	IssueAlreadyOnVersion       IssueCode = "already_on_version"
	IssueConflictingRollout     IssueCode = "conflicting_rollout"
	IssueReleaseIndexInvalid    IssueCode = "release_index_invalid"
	IssueRollbackVersionMissing IssueCode = "rollback_version_missing"
)

// Issue is one preflight failure. EndpointIDs is empty for plan-wide issues.
type Issue struct {
	Code        IssueCode `json:"code"`
	Message     string    `json:"message"`
	EndpointIDs []string  `json:"endpoint_ids,omitempty"`
}

type PreflightInput struct {
	TargetVersion   string
	RollbackVersion string
	Releases        []inventory.AgentRelease
	Endpoints       []inventory.Endpoint
	// ActiveTargets maps endpoint ID to the rollout that currently owns a
	// non-terminal target for it.
	ActiveTargets map[string]string
}

type PreflightPreview struct {
	TotalEndpoints int            `json:"total_endpoints"`
	ByOSArch       map[string]int `json:"by_os_arch"`
	ByFromVersion  map[string]int `json:"by_from_version"`
}

// PreflightResult 是预检输出。Waves 由 Service.Preflight 填充；纯函数
// EvaluatePreflight 只填充 Issues 与 Summary。
type PreflightResult struct {
	Issues  []Issue          `json:"issues"`
	Summary PreflightPreview `json:"summary"`
	Waves   []PlannedWave    `json:"waves,omitempty"`
}

// EvaluatePreflight 是无副作用的规则引擎：制品覆盖、最低来源版本、版本冲突、
// 计划冲突和回滚制品存在性。创建计划时预检即门禁；端点侧 min_source_version
// 校验是第二道防线，不替代本函数。
func EvaluatePreflight(in PreflightInput) PreflightResult {
	preview := PreflightPreview{ByOSArch: map[string]int{}, ByFromVersion: map[string]int{}}
	preview.TotalEndpoints = len(in.Endpoints)
	for _, ep := range in.Endpoints {
		preview.ByOSArch[ep.OS+"/"+ep.Architecture]++
		preview.ByFromVersion[ep.AgentVersion]++
	}
	result := PreflightResult{Summary: preview}

	if strings.TrimSpace(in.TargetVersion) == "" {
		result.Issues = append(result.Issues, Issue{
			Code: IssueReleaseIndexInvalid, Message: "target_version 为空",
		})
		return result
	}

	hasTarget := false
	for _, rel := range in.Releases {
		if rel.Version == in.TargetVersion {
			hasTarget = true
			break
		}
	}
	if !hasTarget {
		result.Issues = append(result.Issues, Issue{
			Code: IssueReleaseIndexInvalid,
			Message: fmt.Sprintf("发布索引中没有目标版本 %s", in.TargetVersion),
		})
		return result
	}

	missing := map[string][]string{}
	for _, ep := range in.Endpoints {
		if _, ok := inventory.FindRelease(in.Releases, in.TargetVersion, ep.OS, ep.Architecture); !ok {
			platform := ep.OS + "/" + ep.Architecture
			missing[platform] = append(missing[platform], ep.ID)
		}
	}
	if len(missing) > 0 {
		platforms := make([]string, 0, len(missing))
		var endpointIDs []string
		for platform, ids := range missing {
			platforms = append(platforms, platform)
			endpointIDs = append(endpointIDs, ids...)
		}
		sort.Strings(platforms)
		sort.Strings(endpointIDs)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueArtifactMissing,
			Message:     fmt.Sprintf("目标版本 %s 缺少以下平台制品: %s", in.TargetVersion, strings.Join(platforms, ", ")),
			EndpointIDs: endpointIDs,
		})
	}

	if in.RollbackVersion != "" {
		var rollbackMissing []string
		seenPlatform := map[string]bool{}
		for _, ep := range in.Endpoints {
			platform := ep.OS + "/" + ep.Architecture
			if seenPlatform[platform] {
				continue
			}
			seenPlatform[platform] = true
			if _, ok := inventory.FindRelease(in.Releases, in.RollbackVersion, ep.OS, ep.Architecture); !ok {
				rollbackMissing = append(rollbackMissing, platform)
			}
		}
		if len(rollbackMissing) > 0 {
			sort.Strings(rollbackMissing)
			result.Issues = append(result.Issues, Issue{
				Code: IssueRollbackVersionMissing,
				Message: fmt.Sprintf("回滚版本 %s 缺少以下平台制品: %s",
					in.RollbackVersion, strings.Join(rollbackMissing, ", ")),
			})
		}
	}

	minSource := inventory.MinSourceVersionFor(in.Releases, in.TargetVersion)
	var belowMin, alreadyOn, conflicting []string
	for _, ep := range in.Endpoints {
		if _, ok := inventory.FindRelease(in.Releases, in.TargetVersion, ep.OS, ep.Architecture); !ok {
			continue // 已计入 artifact_missing，不重复报
		}
		if CompareVersions(ep.AgentVersion, in.TargetVersion) >= 0 {
			alreadyOn = append(alreadyOn, ep.ID)
			continue
		}
		if minSource != "" && (ep.AgentVersion == "" || CompareVersions(ep.AgentVersion, minSource) < 0) {
			belowMin = append(belowMin, ep.ID)
		}
		if _, ok := in.ActiveTargets[ep.ID]; ok {
			conflicting = append(conflicting, ep.ID)
		}
	}
	if len(belowMin) > 0 {
		sort.Strings(belowMin)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueBelowMinSourceVersion,
			Message:     fmt.Sprintf("端点版本低于 %s 要求的最低来源版本 %s，需要中间版本", in.TargetVersion, minSource),
			EndpointIDs: belowMin,
		})
	}
	if len(alreadyOn) > 0 {
		sort.Strings(alreadyOn)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueAlreadyOnVersion,
			Message:     fmt.Sprintf("端点版本已不低于目标版本 %s，普通升级不允许降级", in.TargetVersion),
			EndpointIDs: alreadyOn,
		})
	}
	if len(conflicting) > 0 {
		sort.Strings(conflicting)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueConflictingRollout,
			Message:     "端点已属于另一个非终态升级计划",
			EndpointIDs: conflicting,
		})
	}
	return result
}
```

- [ ] **Step 8: 运行确认通过**

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/rollout/
go vet ./backend/internal/rollout/
go test ./backend/internal/rollout/ -run 'TestComputeWaves|TestCompareVersions|TestEvaluatePreflight' -v
```

预期：全部 PASS。

- [ ] **Step 9: 提交**

```bash
cd /Users/kye/Desktop/code/Axivow
git add backend/internal/rollout/version.go backend/internal/rollout/waves.go \
  backend/internal/rollout/preflight.go backend/internal/rollout/waves_test.go \
  backend/internal/rollout/preflight_test.go backend/internal/rollout/version_test.go
git commit -m "feat(rollout): add preflight rules and wave planning"
```

---

### Task 4: rollout.Service 的创建与状态流转

**Files**

- Create: `backend/internal/rollout/store.go`
- Create: `backend/internal/rollout/service.go`
- Create: `backend/internal/rollout/lifecycle.go`
- Test: `backend/internal/rollout/service_test.go`
- Test: `backend/internal/rollout/fake_store_test.go`

**Interfaces**

- Consumes：Task 1/2 的 `inventory` 类型与 Store 方法、Task 3 的 `ComputeWaves` / `EvaluatePreflight` / `CompareVersions`。
- Produces：

```go
type ReleaseLoader func() ([]inventory.AgentRelease, error)

type Store interface {
	ListGroupEndpoints(ctx context.Context, orgID string, groupIDs []string) ([]inventory.Endpoint, error)
	ActiveRolloutEndpointIDs(ctx context.Context, orgID string) (map[string]string, error)
	CreateRollout(ctx context.Context, orgID string, r inventory.AgentRollout, waves []inventory.RolloutWave, targets []inventory.RolloutTargetDraft) (inventory.AgentRollout, error)
	GetRollout(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	ListRolloutWaves(ctx context.Context, orgID, rolloutID string) ([]inventory.RolloutWave, error)
	ListRolloutTargets(ctx context.Context, orgID, rolloutID string, filter inventory.RolloutTargetFilter) ([]inventory.RolloutTarget, string, error)
	GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (inventory.RolloutTarget, error)
	ApplyRolloutTransition(ctx context.Context, orgID string, t inventory.RolloutTransition) error
	CreateAction(ctx context.Context, orgID string, a runtime.Action) (runtime.Action, error)
	ActionIDByIdempotencyKey(ctx context.Context, orgID, key string) (string, error)
	MarkTargetOffered(ctx context.Context, orgID, targetID, actionID string) (bool, error)
}

type Service struct{ /* 私有 */ }
func NewService(store Store, releases ReleaseLoader, opts ...Option) *Service
func WithClock(now func() time.Time) Option

type CreateInput struct {
	TargetVersion    string
	Scope            inventory.RolloutScope
	Waves            []WaveSpec
	FailureThreshold float64
	AutoAdvance      bool
	WindowStart      *time.Time
	WindowEnd        *time.Time
	RollbackVersion  string
	DryRun           bool
}
type CreateResult struct { Rollout inventory.AgentRollout; Preview PreflightResult }
type PreflightError struct{ Issues []Issue }

func (s *Service) Preflight(ctx context.Context, orgID string, in CreateInput) (PreflightResult, error)
func (s *Service) PlanWaves(endpoints []inventory.Endpoint, specs []WaveSpec) ([]PlannedWave, error)
func (s *Service) Create(ctx context.Context, orgID, createdBy string, in CreateInput) (CreateResult, error)
func (s *Service) Start(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
func (s *Service) Promote(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
func (s *Service) Pause(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error)
func (s *Service) Resume(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
func (s *Service) Abort(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error)
func (s *Service) ConfirmTargetVerified(ctx context.Context, orgID, rolloutID, endpointID, observedVersion string) error
type TargetOutcome string // succeeded | failed | rolled_back | expired
func (s *Service) RecordTargetResult(ctx context.Context, orgID, rolloutID, endpointID string, outcome TargetOutcome, stage, errorCode, errorDetail string) error

// 传输层外观方法（Part 2 的 rolloutTracker 直接使用这三个签名，必须在本任务实现）：
type TargetProgress struct {
	Status      string // acknowledged|downloading|applying|restarted|failed|rolled_back
	Stage       string // offered|downloading|verifying|applying
	ErrorCode   string
	ErrorDetail string
}
func (s *Service) MarkTargetOffered(ctx context.Context, orgID, actionID string) (bool, error)
func (s *Service) RecordTargetResultByAction(ctx context.Context, orgID, actionID string, p TargetProgress) (bool, error)
func (s *Service) ConfirmTargetVerifiedByEndpoint(ctx context.Context, orgID, endpointID, observedVersion string) (int, error)
```

- [ ] **Step 1: 写 fake store 与服务测试**

创建 `backend/internal/rollout/fake_store_test.go`（内存实现，语义与 postgres 实现一致：条件状态迁移、幂等键唯一）：

```go
package rollout

import (
	"context"
	"fmt"
	"sort"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type fakeStore struct {
	rollouts  map[string]*inventory.AgentRollout
	waves     map[string]*inventory.RolloutWave
	targets   map[string]*inventory.RolloutTarget
	order     []string
	actions   map[string]runtime.Action
	endpoints []inventory.Endpoint
	active    map[string]string
	nextID    int
	creates   int
}

func newFakeStore(endpoints ...inventory.Endpoint) *fakeStore {
	return &fakeStore{
		rollouts:  map[string]*inventory.AgentRollout{},
		waves:     map[string]*inventory.RolloutWave{},
		targets:   map[string]*inventory.RolloutTarget{},
		actions:   map[string]runtime.Action{},
		endpoints: endpoints,
		active:    map[string]string{},
	}
}

func (f *fakeStore) id(prefix string) string {
	f.nextID++
	return fmt.Sprintf("%s-%d", prefix, f.nextID)
}

func (f *fakeStore) ListGroupEndpoints(_ context.Context, _ string, _ []string) ([]inventory.Endpoint, error) {
	return append([]inventory.Endpoint(nil), f.endpoints...), nil
}

func (f *fakeStore) ActiveRolloutEndpointIDs(_ context.Context, _ string) (map[string]string, error) {
	out := map[string]string{}
	for endpointID, rolloutID := range f.active {
		out[endpointID] = rolloutID
	}
	return out, nil
}

func (f *fakeStore) CreateRollout(_ context.Context, _ string, r inventory.AgentRollout, waves []inventory.RolloutWave, targets []inventory.RolloutTargetDraft) (inventory.AgentRollout, error) {
	f.creates++
	for _, t := range targets {
		if _, ok := f.active[t.EndpointID]; ok {
			return inventory.AgentRollout{}, inventory.ErrRolloutConflict
		}
	}
	r.ID = f.id("rollout")
	f.rollouts[r.ID] = &r
	waveIDs := map[int]string{}
	for _, w := range waves {
		w.ID = f.id("wave")
		w.RolloutID = r.ID
		waveIDs[w.Seq] = w.ID
		f.waves[w.ID] = &w
	}
	for _, t := range targets {
		target := inventory.RolloutTarget{
			ID: f.id("target"), RolloutID: r.ID, WaveID: waveIDs[t.WaveSeq],
			EndpointID: t.EndpointID, OS: t.OS, Arch: t.Arch, FromVersion: t.FromVersion,
			Status: inventory.RolloutTargetPending,
		}
		f.targets[target.ID] = &target
		f.order = append(f.order, target.ID)
		f.active[target.EndpointID] = r.ID
	}
	return r, nil
}

func (f *fakeStore) GetRollout(_ context.Context, _ string, rolloutID string) (inventory.AgentRollout, error) {
	r, ok := f.rollouts[rolloutID]
	if !ok {
		return inventory.AgentRollout{}, inventory.ErrNotFound
	}
	return *r, nil
}

func (f *fakeStore) ListRolloutWaves(_ context.Context, _, rolloutID string) ([]inventory.RolloutWave, error) {
	var out []inventory.RolloutWave
	for _, w := range f.waves {
		if w.RolloutID == rolloutID {
			out = append(out, *w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

func (f *fakeStore) ListRolloutTargets(_ context.Context, _ string, rolloutID string, filter inventory.RolloutTargetFilter) ([]inventory.RolloutTarget, string, error) {
	var out []inventory.RolloutTarget
	for _, id := range f.order {
		t := f.targets[id]
		if t.RolloutID != rolloutID {
			continue
		}
		if filter.Status != "" && string(t.Status) != filter.Status {
			continue
		}
		if filter.WaveID != "" && t.WaveID != filter.WaveID {
			continue
		}
		out = append(out, *t)
	}
	return out, "", nil
}

func (f *fakeStore) GetRolloutTarget(_ context.Context, _ string, rolloutID, endpointID string) (inventory.RolloutTarget, error) {
	for _, t := range f.targets {
		if t.RolloutID == rolloutID && t.EndpointID == endpointID {
			return *t, nil
		}
	}
	return inventory.RolloutTarget{}, inventory.ErrNotFound
}

func (f *fakeStore) ApplyRolloutTransition(_ context.Context, _ string, tr inventory.RolloutTransition) error {
	r, ok := f.rollouts[tr.RolloutID]
	if !ok || r.Status != tr.From {
		return inventory.ErrRolloutStateConflict
	}
	r.Status = tr.To
	if tr.PauseReason != "" || tr.To == inventory.RolloutPaused {
		r.PauseReason = tr.PauseReason
	}
	if tr.To == inventory.RolloutActive && tr.PauseReason == "" {
		r.PauseReason = ""
	}
	if tr.StartedAt != nil {
		r.StartedAt = tr.StartedAt
	}
	if tr.CompletedAt != nil {
		r.CompletedAt = tr.CompletedAt
	}
	for _, w := range tr.Waves {
		wave, ok := f.waves[w.WaveID]
		if !ok || wave.Status != w.From {
			return inventory.ErrRolloutStateConflict
		}
		wave.Status = w.To
		if w.StartedAt != nil {
			wave.StartedAt = w.StartedAt
		}
		if w.CompletedAt != nil {
			wave.CompletedAt = w.CompletedAt
		}
	}
	for _, t := range tr.Targets {
		target, ok := f.targets[t.TargetID]
		if !ok || target.Status != t.From {
			return inventory.ErrRolloutStateConflict
		}
		target.Status = t.To
		target.Stage = t.Stage
		target.ErrorCode = t.ErrorCode
		target.ErrorDetail = t.ErrorDetail
		if t.RestartedAt != nil {
			target.RestartedAt = t.RestartedAt
		}
		if t.VerifiedAt != nil {
			target.VerifiedAt = t.VerifiedAt
		}
		if inventory.RolloutTargetTerminal(t.To) {
			delete(f.active, target.EndpointID)
		}
	}
	return nil
}

func (f *fakeStore) CreateAction(_ context.Context, _ string, a runtime.Action) (runtime.Action, error) {
	if _, ok := f.actions[a.IdempotencyKey]; ok {
		return runtime.Action{}, runtime.ErrDuplicateAction
	}
	a.ID = f.id("action")
	f.actions[a.IdempotencyKey] = a
	return a, nil
}

func (f *fakeStore) ActionIDByIdempotencyKey(_ context.Context, _, key string) (string, error) {
	a, ok := f.actions[key]
	if !ok {
		return "", inventory.ErrNotFound
	}
	return a.ID, nil
}

func (f *fakeStore) MarkTargetOffered(_ context.Context, _, targetID, actionID string) (bool, error) {
	t, ok := f.targets[targetID]
	if !ok || t.Status != inventory.RolloutTargetPending || t.ActionID != "" {
		return false, nil
	}
	t.ActionID = actionID
	t.Status = inventory.RolloutTargetOffered
	return true, nil
}
```

创建 `backend/internal/rollout/service_test.go`：

```go
package rollout

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func testLoader() ReleaseLoader {
	return func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{
			{Version: "0.5.0", OS: "darwin", Arch: "arm64", MinSourceVersion: "0.4.6"},
			{Version: "0.4.6", OS: "darwin", Arch: "arm64", MinSourceVersion: ""},
		}, nil
	}
}

func testCreateInput() CreateInput {
	return CreateInput{
		TargetVersion:    "0.5.0",
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{"group-1"}},
		Waves:            []WaveSpec{{Percent: 50}, {Percent: 50}},
		FailureThreshold: 0.1,
		RollbackVersion:  "0.4.6",
	}
}

func newTestService(endpoints ...inventory.Endpoint) (*Service, *fakeStore) {
	store := newFakeStore(endpoints...)
	return NewService(store, testLoader(), WithClock(func() time.Time {
		return time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	})), store
}

func twoEndpoints() []inventory.Endpoint {
	return []inventory.Endpoint{
		{ID: "ep-1", Hostname: "host-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		{ID: "ep-2", Hostname: "host-2", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
	}
}

func TestCreateRejectsPreflightIssuesWithoutPersisting(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	input := testCreateInput()
	input.TargetVersion = "9.9.9"

	_, err := svc.Create(context.Background(), "org-1", "admin", input)
	var preflightErr *PreflightError
	if !errors.As(err, &preflightErr) {
		t.Fatalf("err = %v，期望 PreflightError", err)
	}
	if preflightErr.Issues[0].Code != IssueReleaseIndexInvalid {
		t.Fatalf("issue = %+v", preflightErr.Issues)
	}
	if store.creates != 0 {
		t.Fatalf("预检失败不得写入计划，creates = %d", store.creates)
	}
}

func TestCreateDryRunReturnsPreviewWithoutPersisting(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	input := testCreateInput()
	input.DryRun = true

	result, err := svc.Create(context.Background(), "org-1", "admin", input)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if store.creates != 0 {
		t.Fatal("dry_run 不得写入计划")
	}
	if result.Preview.Summary.TotalEndpoints != 2 {
		t.Fatalf("预览总数 = %d", result.Preview.Summary.TotalEndpoints)
	}
	if len(result.Preview.Waves) != 2 || len(result.Preview.Waves[0].Targets) != 1 {
		t.Fatalf("预览波次不正确: %+v", result.Preview.Waves)
	}
}

func TestCreatePersistsRolloutWithWavesAndTargets(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	result, err := svc.Create(context.Background(), "org-1", "admin", testCreateInput())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if result.Rollout.ID == "" || result.Rollout.TargetVersion != "0.5.0" {
		t.Fatalf("创建结果 = %+v", result.Rollout)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", result.Rollout.ID)
	if len(waves) != 2 {
		t.Fatalf("波次数量 = %d", len(waves))
	}
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", result.Rollout.ID, inventory.RolloutTargetFilter{})
	if len(targets) != 2 {
		t.Fatalf("target 数量 = %d", len(targets))
	}
}

func createRollout(t *testing.T, svc *Service) inventory.AgentRollout {
	t.Helper()
	result, err := svc.Create(context.Background(), "org-1", "admin", testCreateInput())
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return result.Rollout
}

func TestStartActivatesFirstWaveOnlyOnce(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)

	started, err := svc.Start(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.StartedAt == nil {
		t.Fatal("started_at 未写入")
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if waves[0].Status != inventory.WaveActive || waves[1].Status != inventory.WavePending {
		t.Fatalf("波次状态 = %s, %s", waves[0].Status, waves[1].Status)
	}
	if _, err := svc.Start(context.Background(), "org-1", created.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("重复 Start 应返回 ErrInvalidTransition，得到 %v", err)
	}
}

func TestPromoteRequiresFinishedWaveThenCompletesLastWave(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if _, err := svc.Promote(context.Background(), "org-1", created.ID); !errors.Is(err, ErrWaveNotFinished) {
		t.Fatalf("未完成波次应拒绝推进，得到 %v", err)
	}

	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	mark := inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetSkipped}},
	}
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", mark); err != nil {
		t.Fatalf("标记首波完成: %v", err)
	}

	promoted, err := svc.Promote(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("Promote: %v", err)
	}
	waves, _ = store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if waves[0].Status != inventory.WaveCompleted || waves[1].Status != inventory.WaveActive {
		t.Fatalf("推进后波次 = %s, %s", waves[0].Status, waves[1].Status)
	}

	targets, _, _ = store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[1].ID})
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetSkipped}},
	}); err != nil {
		t.Fatalf("标记末波完成: %v", err)
	}
	final, err := svc.Promote(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("末波 Promote: %v", err)
	}
	if final.Status != inventory.RolloutCompleted || final.CompletedAt == nil {
		t.Fatalf("末波推进后应 completed，得到 %+v", final)
	}
	_ = promoted
}

func TestPauseAndResume(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	paused, err := svc.Pause(context.Background(), "org-1", created.ID, "变更窗口")
	if err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if paused.Status != inventory.RolloutPaused || paused.PauseReason != "变更窗口" {
		t.Fatalf("暂停结果 = %+v", paused)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	if waves[0].Status != inventory.WavePaused {
		t.Fatalf("波次状态 = %s，期望 paused", waves[0].Status)
	}
	resumed, err := svc.Resume(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if resumed.Status != inventory.RolloutActive || resumed.PauseReason != "" {
		t.Fatalf("恢复结果 = %+v", resumed)
	}
}

func TestPauseRequiresReason(t *testing.T) {
	svc, _ := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := svc.Pause(context.Background(), "org-1", created.ID, "  "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空 reason 应返回 ErrInvalidInput，得到 %v", err)
	}
}

func TestAbortSkipsPendingTargets(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	aborted, err := svc.Abort(context.Background(), "org-1", created.ID, "取消发布")
	if err != nil {
		t.Fatalf("Abort: %v", err)
	}
	if aborted.Status != inventory.RolloutAborted {
		t.Fatalf("中止后状态 = %s", aborted.Status)
	}
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{})
	for _, target := range targets {
		if target.Status != inventory.RolloutTargetSkipped {
			t.Fatalf("中止后 pending target 应为 skipped，得到 %+v", target)
		}
	}
}

func TestConfirmTargetVerifiedRequiresRestartedAndMatchingVersion(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	targetID := targets[0].ID
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targetID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetOffered}},
	}); err != nil {
		t.Fatalf("offered: %v", err)
	}

	// pending/offered 状态不得直接 verified。
	if err := svc.ConfirmTargetVerified(context.Background(), "org-1", created.ID, targets[0].EndpointID, "0.5.0"); !errors.Is(err, ErrTargetNotRestarted) {
		t.Fatalf("非 restarted 应拒绝，得到 %v", err)
	}

	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targetID, From: inventory.RolloutTargetOffered, To: inventory.RolloutTargetRestarted}},
	}); err != nil {
		t.Fatalf("restarted: %v", err)
	}
	// restarted 但心跳版本不符也不得 verified。
	if err := svc.ConfirmTargetVerified(context.Background(), "org-1", created.ID, targets[0].EndpointID, "0.4.6"); !errors.Is(err, ErrVersionMismatch) {
		t.Fatalf("版本不符应拒绝，得到 %v", err)
	}
	if err := svc.ConfirmTargetVerified(context.Background(), "org-1", created.ID, targets[0].EndpointID, "0.5.0"); err != nil {
		t.Fatalf("ConfirmTargetVerified: %v", err)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, targets[0].EndpointID)
	if got.Status != inventory.RolloutTargetVerified || got.VerifiedAt == nil {
		t.Fatalf("verified 结果 = %+v", got)
	}
}

func TestRecordTargetResultMapsOutcomes(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	if err := store.ApplyRolloutTransition(context.Background(), "org-1", inventory.RolloutTransition{
		RolloutID: created.ID, From: inventory.RolloutActive, To: inventory.RolloutActive,
		Targets: []inventory.TargetTransition{{TargetID: targets[0].ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetApplying}},
	}); err != nil {
		t.Fatalf("applying: %v", err)
	}

	if err := svc.RecordTargetResult(context.Background(), "org-1", created.ID, targets[0].EndpointID,
		OutcomeSucceeded, "restarting", "", ""); err != nil {
		t.Fatalf("RecordTargetResult: %v", err)
	}
	got, _ := store.GetRolloutTarget(context.Background(), "org-1", created.ID, targets[0].EndpointID)
	if got.Status != inventory.RolloutTargetRestarted {
		t.Fatalf("SUCCEEDED 后状态 = %s，期望 restarted", got.Status)
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./backend/internal/rollout/ -run 'TestCreate|TestStart|TestPromote|TestPause|TestAbort|TestConfirmTargetVerified|TestRecordTargetResult' -v
```

预期：编译失败（`Service`、`Store`、`NewService` 等未定义）。

- [ ] **Step 3: 实现 Store 端口与服务骨架**

创建 `backend/internal/rollout/store.go`：

```go
package rollout

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// ReleaseLoader 返回当前发布索引；生产使用 inventory.LoadReleaseIndex 包装，
// 测试注入固定目录或固定列表。禁止在 rollout 包内读取环境变量。
type ReleaseLoader func() ([]inventory.AgentRelease, error)

// Store 是 rollout 用例所需的最小持久化端口，由
// backend/internal/storage/postgres.Store 实现。
type Store interface {
	ListGroupEndpoints(ctx context.Context, orgID string, groupIDs []string) ([]inventory.Endpoint, error)
	ActiveRolloutEndpointIDs(ctx context.Context, orgID string) (map[string]string, error)
	CreateRollout(ctx context.Context, orgID string, r inventory.AgentRollout, waves []inventory.RolloutWave, targets []inventory.RolloutTargetDraft) (inventory.AgentRollout, error)
	GetRollout(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error)
	ListRolloutWaves(ctx context.Context, orgID, rolloutID string) ([]inventory.RolloutWave, error)
	ListRolloutTargets(ctx context.Context, orgID, rolloutID string, filter inventory.RolloutTargetFilter) ([]inventory.RolloutTarget, string, error)
	GetRolloutTarget(ctx context.Context, orgID, rolloutID, endpointID string) (inventory.RolloutTarget, error)
	ApplyRolloutTransition(ctx context.Context, orgID string, t inventory.RolloutTransition) error
	CreateAction(ctx context.Context, orgID string, a runtime.Action) (runtime.Action, error)
	ActionIDByIdempotencyKey(ctx context.Context, orgID, key string) (string, error)
	MarkTargetOffered(ctx context.Context, orgID, targetID, actionID string) (bool, error)
}

// Option 配置 Service。
type Option func(*Service)

// WithClock 注入时钟；测试使用固定时间，生产使用系统时钟。
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}
```

创建 `backend/internal/rollout/service.go`（types、Create、Preflight、PlanWaves）：

```go
package rollout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

var (
	ErrInvalidInput       = errors.New("rollout: invalid input")
	ErrInvalidTransition  = errors.New("rollout: invalid rollout transition")
	ErrWaveNotFinished    = errors.New("rollout: active wave has unfinished targets")
	ErrNoActiveWave       = errors.New("rollout: no active wave")
	ErrTargetNotRestarted = errors.New("rollout: target is not restarted")
	ErrVersionMismatch    = errors.New("rollout: observed version does not match target version")
)

// MaxPauseReasonLength bounds pause/abort reasons; REST 层也必须拒绝超长值。
const MaxPauseReasonLength = 2000

// PreflightError 是创建门禁失败；REST 层映射 400 rollout_preflight_failed，
// details.issues 直接使用 Issues。
type PreflightError struct {
	Issues []Issue
}

func (e *PreflightError) Error() string {
	return fmt.Sprintf("rollout: preflight failed with %d issue(s)", len(e.Issues))
}

type CreateInput struct {
	TargetVersion    string
	Scope            inventory.RolloutScope
	Waves            []WaveSpec
	FailureThreshold float64
	AutoAdvance      bool
	WindowStart      *time.Time
	WindowEnd        *time.Time
	RollbackVersion  string
	DryRun           bool
}

type CreateResult struct {
	Rollout inventory.AgentRollout
	Preview PreflightResult
}

// Service 编排升级计划的创建与状态流转。它不执行授权判定，也不写审计；
// 二者由传输层在调用前后完成。
type Service struct {
	store    Store
	releases ReleaseLoader
	now      func() time.Time
}

func NewService(store Store, releases ReleaseLoader, opts ...Option) *Service {
	s := &Service{store: store, releases: releases, now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func (in CreateInput) validate() error {
	if strings.TrimSpace(in.TargetVersion) == "" {
		return fmt.Errorf("%w: target_version 必填", ErrInvalidInput)
	}
	if in.Scope.Type != "group" || len(in.Scope.GroupIDs) == 0 {
		return fmt.Errorf("%w: P1 只支持 scope.type=group 且 group_ids 非空", ErrInvalidInput)
	}
	for _, groupID := range in.Scope.GroupIDs {
		if strings.TrimSpace(groupID) == "" {
			return fmt.Errorf("%w: group_ids 不允许空值", ErrInvalidInput)
		}
	}
	if in.FailureThreshold < 0 || in.FailureThreshold > 1 {
		return fmt.Errorf("%w: failure_threshold 必须在 [0,1]", ErrInvalidInput)
	}
	if in.RollbackVersion != "" && in.RollbackVersion == in.TargetVersion {
		return fmt.Errorf("%w: rollback_version 不能等于 target_version", ErrInvalidInput)
	}
	if in.WindowStart != nil && in.WindowEnd != nil && !in.WindowEnd.After(*in.WindowStart) {
		return fmt.Errorf("%w: window_end 必须晚于 window_start", ErrInvalidInput)
	}
	return ValidateWaveSpecs(in.Waves)
}

// PlanWaves 是纯波次划分入口，供 REST 预览与 Create 共用。
func (s *Service) PlanWaves(endpoints []inventory.Endpoint, specs []WaveSpec) ([]PlannedWave, error) {
	return ComputeWaves(endpoints, specs)
}

// Preflight 读取范围内端点快照并执行预检，同时返回按波划分的预览。
func (s *Service) Preflight(ctx context.Context, orgID string, in CreateInput) (PreflightResult, error) {
	_, result, err := s.preflight(ctx, orgID, in)
	return result, err
}

func (s *Service) preflight(ctx context.Context, orgID string, in CreateInput) ([]inventory.Endpoint, PreflightResult, error) {
	if err := in.validate(); err != nil {
		return nil, PreflightResult{}, err
	}
	endpoints, err := s.store.ListGroupEndpoints(ctx, orgID, in.Scope.GroupIDs)
	if err != nil {
		return nil, PreflightResult{}, err
	}
	releases, err := s.orderedReleases()
	if err != nil {
		return nil, PreflightResult{}, err
	}
	active, err := s.store.ActiveRolloutEndpointIDs(ctx, orgID)
	if err != nil {
		return nil, PreflightResult{}, err
	}
	result := EvaluatePreflight(PreflightInput{
		TargetVersion:   in.TargetVersion,
		RollbackVersion: in.RollbackVersion,
		Releases:        releases,
		Endpoints:       endpoints,
		ActiveTargets:   active,
	})
	waves, err := ComputeWaves(endpoints, in.Waves)
	if err != nil {
		return nil, PreflightResult{}, err
	}
	result.Waves = waves
	return endpoints, result, nil
}

func (s *Service) orderedReleases() ([]inventory.AgentRelease, error) {
	if s.releases == nil {
		return nil, nil
	}
	return s.releases()
}

// Create 预检通过后快照端点并创建计划。dry_run 只返回预检与预览。
func (s *Service) Create(ctx context.Context, orgID, createdBy string, in CreateInput) (CreateResult, error) {
	if orgID == "" {
		return CreateResult{}, fmt.Errorf("%w: orgID 必填", ErrInvalidInput)
	}
	_, preview, err := s.preflight(ctx, orgID, in)
	if err != nil {
		return CreateResult{}, err
	}
	if len(preview.Issues) > 0 && !in.DryRun {
		return CreateResult{Preview: preview}, &PreflightError{Issues: preview.Issues}
	}
	if in.DryRun {
		return CreateResult{Preview: preview}, nil
	}

	waveRows := make([]inventory.RolloutWave, 0, len(preview.Waves))
	var drafts []inventory.RolloutTargetDraft
	for _, wave := range preview.Waves {
		waveRows = append(waveRows, inventory.RolloutWave{
			Seq: wave.Seq, Percent: wave.Percent, Status: inventory.WavePending,
		})
		for _, ep := range wave.Targets {
			drafts = append(drafts, inventory.RolloutTargetDraft{
				WaveSeq: wave.Seq, EndpointID: ep.ID,
				OS: ep.OS, Arch: ep.Architecture, FromVersion: ep.AgentVersion,
			})
		}
	}
	created, err := s.store.CreateRollout(ctx, orgID, inventory.AgentRollout{
		TargetVersion:    in.TargetVersion,
		RollbackVersion:  in.RollbackVersion,
		Status:           inventory.RolloutActive,
		Scope:            in.Scope,
		FailureThreshold: in.FailureThreshold,
		AutoAdvance:      in.AutoAdvance,
		WindowStart:      in.WindowStart,
		WindowEnd:        in.WindowEnd,
		CreatedBy:        createdBy,
	}, waveRows, drafts)
	if err != nil {
		return CreateResult{}, err
	}
	return CreateResult{Rollout: created, Preview: preview}, nil
}
```

- [ ] **Step 4: 实现状态流转**

创建 `backend/internal/rollout/lifecycle.go`：

```go
package rollout

import (
	"context"
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// TargetOutcome 是 UpgradeResult 归一化后的目标结局。
type TargetOutcome string

const (
	OutcomeSucceeded  TargetOutcome = "succeeded"
	OutcomeFailed     TargetOutcome = "failed"
	OutcomeRolledBack TargetOutcome = "rolled_back"
	OutcomeExpired    TargetOutcome = "expired"
)

const targetPageLimit = 200

func (s *Service) load(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, []inventory.RolloutWave, error) {
	r, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, nil, err
	}
	waves, err := s.store.ListRolloutWaves(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, nil, err
	}
	return r, waves, nil
}

func activeWave(waves []inventory.RolloutWave) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WaveActive {
			return &waves[i]
		}
	}
	return nil
}

func pausedWave(waves []inventory.RolloutWave) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WavePaused {
			return &waves[i]
		}
	}
	return nil
}

func firstPendingWave(waves []inventory.RolloutWave) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WavePending {
			return &waves[i]
		}
	}
	return nil
}

func nextPendingWave(waves []inventory.RolloutWave, afterSeq int) *inventory.RolloutWave {
	for i := range waves {
		if waves[i].Status == inventory.WavePending && waves[i].Seq > afterSeq {
			return &waves[i]
		}
	}
	return nil
}

func (s *Service) allTargets(ctx context.Context, orgID, rolloutID string) ([]inventory.RolloutTarget, error) {
	var out []inventory.RolloutTarget
	cursor := ""
	for {
		page, next, err := s.store.ListRolloutTargets(ctx, orgID, rolloutID, inventory.RolloutTargetFilter{Cursor: cursor, Limit: targetPageLimit})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		cursor = next
	}
}

func waveTargets(ctx context.Context, store Store, orgID, rolloutID, waveID string) ([]inventory.RolloutTarget, error) {
	var out []inventory.RolloutTarget
	cursor := ""
	for {
		page, next, err := store.ListRolloutTargets(ctx, orgID, rolloutID, inventory.RolloutTargetFilter{WaveID: waveID, Cursor: cursor, Limit: targetPageLimit})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		cursor = next
	}
}

func validateReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return "", fmt.Errorf("%w: reason 必填", ErrInvalidInput)
	}
	if len(reason) > MaxPauseReasonLength {
		return "", fmt.Errorf("%w: reason 超过 %d 字符", ErrInvalidInput, MaxPauseReasonLength)
	}
	return reason, nil
}

// Start 把第一波从 pending 推进到 active；计划必须已创建且从未启动。
func (s *Service) Start(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive || r.StartedAt != nil {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 计划已启动或不在 active 状态", ErrInvalidTransition)
	}
	first := firstPendingWave(waves)
	if first == nil {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 没有待启动的波次", ErrInvalidTransition)
	}
	now := s.now().UTC()
	if err := s.store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutActive, StartedAt: &now,
		Waves: []inventory.WaveTransition{{WaveID: first.ID, From: first.Status, To: inventory.WaveActive, StartedAt: &now}},
	}); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// Promote 在当前波所有 target 终态后推进下一波；没有下一波时结束计划。
// 失败阈值自动暂停属于 P2，本方法只做手动推进。
func (s *Service) Promote(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 计划不在 active 状态", ErrInvalidTransition)
	}
	current := activeWave(waves)
	if current == nil {
		return inventory.AgentRollout{}, ErrNoActiveWave
	}
	targets, err := waveTargets(ctx, s.store, orgID, rolloutID, current.ID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	for _, target := range targets {
		if !inventory.RolloutTargetTerminal(target.Status) {
			return inventory.AgentRollout{}, fmt.Errorf("%w: %s 仍有非终态 target", ErrWaveNotFinished, current.ID)
		}
	}

	now := s.now().UTC()
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutActive,
		Waves: []inventory.WaveTransition{{WaveID: current.ID, From: inventory.WaveActive, To: inventory.WaveCompleted, CompletedAt: &now}},
	}
	if next := nextPendingWave(waves, current.Seq); next != nil {
		transition.Waves = append(transition.Waves,
			inventory.WaveTransition{WaveID: next.ID, From: next.Status, To: inventory.WaveActive, StartedAt: &now})
	} else {
		transition.To = inventory.RolloutCompleted
		transition.CompletedAt = &now
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// Pause 暂停计划与当前 active 波；reason 必填。
func (s *Service) Pause(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error) {
	reason, err := validateReason(reason)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 只有 active 计划可以暂停", ErrInvalidTransition)
	}
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutPaused, PauseReason: reason,
	}
	if current := activeWave(waves); current != nil {
		transition.Waves = []inventory.WaveTransition{{WaveID: current.ID, From: inventory.WaveActive, To: inventory.WavePaused}}
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// Resume 恢复被暂停的计划与波次。
func (s *Service) Resume(ctx context.Context, orgID, rolloutID string) (inventory.AgentRollout, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutPaused {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 只有 paused 计划可以恢复", ErrInvalidTransition)
	}
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutActive,
	}
	if current := pausedWave(waves); current != nil {
		transition.Waves = []inventory.WaveTransition{{WaveID: current.ID, From: inventory.WavePaused, To: inventory.WaveActive}}
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// Abort 中止计划：不再物化新 offer，所有 pending target 置 skipped；已收到
// offer 的 target 保持现状，允许其按期限自然结束。
func (s *Service) Abort(ctx context.Context, orgID, rolloutID, reason string) (inventory.AgentRollout, error) {
	reason, err := validateReason(reason)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	if r.Status != inventory.RolloutActive && r.Status != inventory.RolloutPaused {
		return inventory.AgentRollout{}, fmt.Errorf("%w: 只有 active/paused 计划可以中止", ErrInvalidTransition)
	}
	targets, err := s.allTargets(ctx, orgID, rolloutID)
	if err != nil {
		return inventory.AgentRollout{}, err
	}
	now := s.now().UTC()
	transition := inventory.RolloutTransition{
		RolloutID: r.ID, From: r.Status, To: inventory.RolloutAborted,
		PauseReason: reason, CompletedAt: &now,
	}
	for _, wave := range waves {
		if wave.Status == inventory.WaveCompleted {
			continue
		}
		transition.Waves = append(transition.Waves,
			inventory.WaveTransition{WaveID: wave.ID, From: wave.Status, To: inventory.WaveCompleted, CompletedAt: &now})
	}
	for _, target := range targets {
		if target.Status == inventory.RolloutTargetPending {
			transition.Targets = append(transition.Targets,
				inventory.TargetTransition{TargetID: target.ID, From: inventory.RolloutTargetPending, To: inventory.RolloutTargetSkipped})
		}
	}
	if err := s.store.ApplyRolloutTransition(ctx, orgID, transition); err != nil {
		return inventory.AgentRollout{}, err
	}
	return s.store.GetRollout(ctx, orgID, rolloutID)
}

// ConfirmTargetVerified 是 verified 的唯一入口：target 必须已处于
// restarted，且心跳上报版本等于计划目标版本。
func (s *Service) ConfirmTargetVerified(ctx context.Context, orgID, rolloutID, endpointID, observedVersion string) error {
	r, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(observedVersion) != r.TargetVersion {
		return fmt.Errorf("%w: 心跳版本 %q，目标版本 %q", ErrVersionMismatch, observedVersion, r.TargetVersion)
	}
	target, err := s.store.GetRolloutTarget(ctx, orgID, rolloutID, endpointID)
	if err != nil {
		return err
	}
	if target.Status != inventory.RolloutTargetRestarted {
		return fmt.Errorf("%w: 当前状态 %s", ErrTargetNotRestarted, target.Status)
	}
	now := s.now().UTC()
	return s.store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: rolloutID, From: r.Status, To: r.Status,
		Targets: []inventory.TargetTransition{{
			TargetID: target.ID, From: inventory.RolloutTargetRestarted,
			To: inventory.RolloutTargetVerified, VerifiedAt: &now,
		}},
	})
}

// RecordTargetResult 归一化 UpgradeResult：SUCCEEDED 只推进到 restarted，
// 不得直接 verified；FAILED/ROLLED_BACK/EXPIRED 进入对应终态。
func (s *Service) RecordTargetResult(ctx context.Context, orgID, rolloutID, endpointID string, outcome TargetOutcome, stage, errorCode, errorDetail string) error {
	r, err := s.store.GetRollout(ctx, orgID, rolloutID)
	if err != nil {
		return err
	}
	target, err := s.store.GetRolloutTarget(ctx, orgID, rolloutID, endpointID)
	if err != nil {
		return err
	}
	switch target.Status {
	case inventory.RolloutTargetOffered, inventory.RolloutTargetAcknowledged,
		inventory.RolloutTargetDownloading, inventory.RolloutTargetApplying:
	default:
		return fmt.Errorf("%w: target 状态 %s 不接受结果", ErrInvalidTransition, target.Status)
	}
	now := s.now().UTC()
	transition := inventory.TargetTransition{TargetID: target.ID, From: target.Status}
	switch outcome {
	case OutcomeSucceeded:
		transition.To = inventory.RolloutTargetRestarted
		transition.Stage = stage
		transition.RestartedAt = &now
	case OutcomeFailed:
		transition.To = inventory.RolloutTargetFailed
		transition.Stage = stage
		transition.ErrorCode = errorCode
		transition.ErrorDetail = truncateDetail(errorDetail)
	case OutcomeRolledBack:
		transition.To = inventory.RolloutTargetRolledBack
		transition.Stage = stage
		transition.ErrorDetail = truncateDetail(errorDetail)
	case OutcomeExpired:
		transition.To = inventory.RolloutTargetSkipped
	default:
		return fmt.Errorf("%w: 未知 outcome %q", ErrInvalidInput, outcome)
	}
	return s.store.ApplyRolloutTransition(ctx, orgID, inventory.RolloutTransition{
		RolloutID: rolloutID, From: r.Status, To: r.Status,
		Targets: []inventory.TargetTransition{transition},
	})
}

// maxErrorDetailLength 限制 error_detail，避免把文件系统路径或正文写入。
const maxErrorDetailLength = 512

func truncateDetail(detail string) string {
	detail = strings.TrimSpace(detail)
	if len(detail) <= maxErrorDetailLength {
		return detail
	}
	return detail[:maxErrorDetailLength]
}
```

- [ ] **Step 5: 运行确认通过**

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/rollout/
go vet ./backend/internal/rollout/
go test ./backend/internal/rollout/ -run 'TestCreate|TestStart|TestPromote|TestPause|TestAbort|TestConfirmTargetVerified|TestRecordTargetResult' -v
```

预期：全部 PASS。若 `TestPromoteRequiresFinishedWaveThenCompletesLastWave` 暴露 fake store 与真实语义差异，修 fake store 而非放宽测试。

- [ ] **Step 6: 提交**

```bash
cd /Users/kye/Desktop/code/Axivow
git add backend/internal/rollout/store.go backend/internal/rollout/service.go \
  backend/internal/rollout/lifecycle.go backend/internal/rollout/service_test.go \
  backend/internal/rollout/fake_store_test.go
git commit -m "feat(rollout): add rollout service lifecycle and invariants"
```

---

### Task 5: 波次物化为 runtime upgrade action

**Files**

- Create: `backend/internal/rollout/materialize.go`
- Test: `backend/internal/rollout/materialize_test.go`
- Modify: `backend/internal/storage/postgres/rollout.go`（新增 `ActionIDByIdempotencyKey`、`MarkTargetOffered`）
- Test: `backend/internal/storage/postgres/rollout_test.go`（新增两个存储测试）

**Interfaces**

- Consumes：Task 4 的 `Service`/`Store`、`runtime.Action`、`runtime.ActionRequested`。
- Produces：

```go
type MaterializeResult struct {
	WaveSeq  int
	Created  int
	Existing int
	Skipped  int
}
func (s *Service) MaterializeWave(ctx context.Context, orgID, rolloutID string) (MaterializeResult, error)
```

物化规则（其他部分必须遵守）：

- 只物化当前 `active` 波中 `pending` 的 target；一次调用只处理一个波次。
- 幂等键格式：`upgrade-rollout-<rollout_id>-<target_id>`（含 `rollout_id`；`control_actions.idempotency_key` 全局唯一）。
- `runtime.Action.Type="upgrade"`、`TargetType="endpoint"`、`TargetID=target.EndpointID`、`Status=ActionRequested`、`Reason=计划目标版本`（与现有 agentgrpc 投递读取 `a.Reason` 查 release 的行为兼容）、`RequiredCapability="agent:upgrade"`。
- `Parameters` 只放 `rollout_id`、`rollout_target_id`；v2 offer 的 `min_source_version`/`rollback` 由投递部分结合 release-index 与计划补齐。
- 重复调用是幂等的：已有 action 的 target 不再创建新 action。

- [ ] **Step 1: 写物化测试**

创建 `backend/internal/rollout/materialize_test.go`：

```go
package rollout

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestMaterializeWaveCreatesUpgradeActions(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}

	result, err := svc.MaterializeWave(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("MaterializeWave: %v", err)
	}
	if result.WaveSeq != 1 || result.Created != 1 {
		t.Fatalf("物化结果 = %+v", result)
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	if targets[0].Status != inventory.RolloutTargetOffered || targets[0].ActionID == "" {
		t.Fatalf("target 未被标记 offered: %+v", targets[0])
	}
	var action runtime.Action
	for _, a := range store.actions {
		action = a
	}
	if action.Type != "upgrade" || action.TargetType != "endpoint" || action.TargetID != targets[0].EndpointID {
		t.Fatalf("action = %+v", action)
	}
	if action.Reason != "0.5.0" {
		t.Fatalf("action.Reason = %q，期望 0.5.0", action.Reason)
	}
	if !strings.Contains(action.IdempotencyKey, created.ID) || !strings.Contains(action.IdempotencyKey, targets[0].ID) {
		t.Fatalf("幂等键必须包含 rollout/target id: %q", action.IdempotencyKey)
	}
	if action.Parameters["rollout_id"] != created.ID || action.Parameters["rollout_target_id"] != targets[0].ID {
		t.Fatalf("action.Parameters = %+v", action.Parameters)
	}
	if action.RequiredCapability != "agent:upgrade" {
		t.Fatalf("RequiredCapability = %q", action.RequiredCapability)
	}
}

func TestMaterializeWaveIsIdempotent(t *testing.T) {
	svc, store := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := svc.MaterializeWave(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("第一次物化: %v", err)
	}
	actionsAfterFirst := len(store.actions)

	second, err := svc.MaterializeWave(context.Background(), "org-1", created.ID)
	if err != nil {
		t.Fatalf("第二次物化: %v", err)
	}
	if second.Created != 0 {
		t.Fatalf("重复物化不应创建新 action: %+v", second)
	}
	if len(store.actions) != actionsAfterFirst {
		t.Fatalf("action 数量变化: %d -> %d", actionsAfterFirst, len(store.actions))
	}
	waves, _ := store.ListRolloutWaves(context.Background(), "org-1", created.ID)
	targets, _, _ := store.ListRolloutTargets(context.Background(), "org-1", created.ID, inventory.RolloutTargetFilter{WaveID: waves[0].ID})
	if targets[0].Status != inventory.RolloutTargetOffered {
		t.Fatalf("target 状态 = %s", targets[0].Status)
	}
}

func TestMaterializeWaveRequiresActiveWave(t *testing.T) {
	svc, _ := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.MaterializeWave(context.Background(), "org-1", created.ID); !errors.Is(err, ErrNoActiveWave) {
		t.Fatalf("未启动计划物化应返回 ErrNoActiveWave，得到 %v", err)
	}
}

func TestMaterializeWaveRejectsPausedRollout(t *testing.T) {
	svc, _ := newTestService(twoEndpoints()...)
	created := createRollout(t, svc)
	if _, err := svc.Start(context.Background(), "org-1", created.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := svc.Pause(context.Background(), "org-1", created.ID, "维护"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := svc.MaterializeWave(context.Background(), "org-1", created.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("paused 计划不应物化，得到 %v", err)
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./backend/internal/rollout/ -run 'TestMaterializeWave' -v
```

预期：编译失败（`MaterializeWave` 未定义）。

- [ ] **Step 3: 实现物化**

创建 `backend/internal/rollout/materialize.go`：

```go
package rollout

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// MaterializeResult 汇总一次物化：Created 新建 action 数，Existing 已存在
// action 的 target 数，Skipped 非 pending target 数。
type MaterializeResult struct {
	WaveSeq  int
	Created  int
	Existing int
	Skipped  int
}

// MaterializeWave 把当前 active 波中的 pending target 转成 runtime upgrade
// action 并回写 action_id。幂等键含 rollout_id；重复调用不产生新 action。
func (s *Service) MaterializeWave(ctx context.Context, orgID, rolloutID string) (MaterializeResult, error) {
	r, waves, err := s.load(ctx, orgID, rolloutID)
	if err != nil {
		return MaterializeResult{}, err
	}
	if r.Status != inventory.RolloutActive {
		return MaterializeResult{}, fmt.Errorf("%w: 计划状态 %s 不物化波次", ErrInvalidTransition, r.Status)
	}
	current := activeWave(waves)
	if current == nil {
		return MaterializeResult{}, ErrNoActiveWave
	}
	targets, err := waveTargets(ctx, s.store, orgID, rolloutID, current.ID)
	if err != nil {
		return MaterializeResult{}, err
	}
	result := MaterializeResult{WaveSeq: current.Seq}
	for _, target := range targets {
		if target.Status != inventory.RolloutTargetPending || target.ActionID != "" {
			result.Skipped++
			continue
		}
		key := fmt.Sprintf("upgrade-rollout-%s-%s", rolloutID, target.ID)
		createdNow := false
		action, err := s.store.CreateAction(ctx, orgID, runtime.Action{
			Type:               "upgrade",
			TargetType:         "endpoint",
			TargetID:           target.EndpointID,
			Status:             runtime.ActionRequested,
			Reason:             r.TargetVersion,
			IdempotencyKey:     key,
			RequiredCapability: "agent:upgrade",
			Parameters: map[string]string{
				"rollout_id":        rolloutID,
				"rollout_target_id": target.ID,
			},
			CreatedByActorType: "system",
			CreatedByActorID:   "rollout",
		})
		if err != nil {
			// 幂等键冲突（postgres 返回字符串错误，不是错误哨兵）时回查
			// 既有 action，覆盖“action 已建、action_id 未回写”的崩溃窗口。
			existingID, lookupErr := s.store.ActionIDByIdempotencyKey(ctx, orgID, key)
			if lookupErr != nil {
				return MaterializeResult{}, fmt.Errorf("创建升级动作失败: %w", err)
			}
			action.ID = existingID
		} else {
			createdNow = true
		}
		marked, err := s.store.MarkTargetOffered(ctx, orgID, target.ID, action.ID)
		if err != nil {
			return MaterializeResult{}, err
		}
		switch {
		case marked && createdNow:
			result.Created++
		case marked:
			result.Existing++
		default:
			// 并发物化已推进该 target，不重复计数、不重复创建 action。
			result.Skipped++
		}
	}
	return result, nil
}
```

- [ ] **Step 4: 运行确认通过**

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/rollout/
go test ./backend/internal/rollout/ -run 'TestMaterializeWave' -v
```

预期：4 个测试全部 PASS。

- [ ] **Step 5: 补 PostgreSQL 存储方法与测试**

在 `backend/internal/storage/postgres/rollout.go` 追加：

```go
// ActionIDByIdempotencyKey 回查幂等键对应的 control action id（组织内）。
// 用于崩溃窗口恢复：action 已创建但 target.action_id 尚未回写。
func (s *Store) ActionIDByIdempotencyKey(ctx context.Context, orgID, key string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
SELECT id FROM control_actions WHERE organization_id = $1 AND idempotency_key = $2`,
		orgID, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", inventory.ErrNotFound
	}
	return id, err
}

// MarkTargetOffered 把 pending target 条件推进为 offered 并回写 action_id；
// 返回 false 表示 target 已被并发物化或不再 pending（幂等，不报错）。
func (s *Store) MarkTargetOffered(ctx context.Context, orgID, targetID, actionID string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
UPDATE agent_rollout_targets t
SET action_id = $1, status = 'offered', offered_at = now(), updated_at = now()
FROM agent_rollouts r
WHERE t.rollout_id = r.id AND r.organization_id = $2
  AND t.id::text = $3 AND t.status = 'pending' AND t.action_id = ''`,
		actionID, orgID, targetID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}
```

在 `backend/internal/storage/postgres/rollout_test.go` 追加：

```go
func TestMarkTargetOfferedIsIdempotent(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	ep := seedRolloutEndpoint(t, store, ctx, orgID, "host-1", "darwin", "arm64", "0.4.6")
	created := seedRollout(t, store, ctx, orgID, []string{ep})
	targets, _, _ := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 10})

	ok, err := store.MarkTargetOffered(ctx, orgID, targets[0].ID, "action-1")
	if err != nil || !ok {
		t.Fatalf("MarkTargetOffered = %v, %v；期望 true", ok, err)
	}
	ok, err = store.MarkTargetOffered(ctx, orgID, targets[0].ID, "action-2")
	if err != nil || ok {
		t.Fatalf("第二次 MarkTargetOffered 应为 false，得到 %v, %v", ok, err)
	}
	got, err := store.GetRolloutTarget(ctx, orgID, created.ID, ep)
	if err != nil {
		t.Fatalf("GetRolloutTarget: %v", err)
	}
	if got.Status != inventory.RolloutTargetOffered || got.ActionID != "action-1" {
		t.Fatalf("target = %+v", got)
	}
}

func TestActionIDByIdempotencyKey(t *testing.T) {
	store, ctx, orgID := rolloutTestSetup(t)
	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type: "upgrade", TargetType: "endpoint", TargetID: "00000000-0000-4000-8000-0000000000bb",
		Status: runtime.ActionRequested, Reason: "0.5.0", IdempotencyKey: "upgrade-rollout-r-t",
	})
	if err != nil {
		t.Fatalf("CreateAction: %v", err)
	}
	got, err := store.ActionIDByIdempotencyKey(ctx, orgID, "upgrade-rollout-r-t")
	if err != nil || got != action.ID {
		t.Fatalf("ActionIDByIdempotencyKey = %q, %v；期望 %q", got, err, action.ID)
	}
	if _, err := store.ActionIDByIdempotencyKey(ctx, orgID, "missing"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("未知 key 应返回 ErrNotFound，得到 %v", err)
	}
}
```

测试文件需导入 `runtime`：在 `rollout_test.go` import 块加入
`"github.com/UzJu/Axivow/backend/internal/runtime"`。

- [ ] **Step 6: 运行确认通过**

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/rollout/ backend/internal/storage/postgres/
go vet ./backend/internal/rollout/ ./backend/internal/storage/postgres/
go test ./backend/internal/rollout/ -run 'TestMaterializeWave' -v
go test ./backend/internal/storage/postgres/ -run 'TestMarkTargetOffered|TestActionIDByIdempotencyKey' -v
```

预期：全部 PASS（测试库不可用时存储测试 SKIP，需在交付说明中注明“存储行为未在测试库验证”）。

- [ ] **Step 7: 提交**

```bash
cd /Users/kye/Desktop/code/Axivow
git add backend/internal/rollout/materialize.go backend/internal/rollout/materialize_test.go \
  backend/internal/storage/postgres/rollout.go backend/internal/storage/postgres/rollout_test.go
git commit -m "feat(rollout): materialize wave targets as upgrade actions"
```

---

### 本部分最终验证

全部任务完成后执行：

```bash
cd /Users/kye/Desktop/code/Axivow
gofmt -l backend/internal/inventory/ backend/internal/rollout/ backend/internal/storage/postgres/
go build ./backend/...
go vet ./backend/internal/inventory/ ./backend/internal/rollout/ ./backend/internal/storage/postgres/
go test ./backend/internal/inventory/ -v
go test ./backend/internal/rollout/ -v
go test ./backend/internal/storage/postgres/ -run 'TestCreateRollout|TestApplyRolloutTransition|TestActiveRolloutEndpointIDs|TestListGroupEndpoints|TestMarkTargetOffered|TestActionIDByIdempotencyKey' -v
bash -n scripts/package-agent.sh
```

验收标准：

1. `gofmt -l` 无输出，`go build ./backend/...` 成功。
2. `inventory` 测试覆盖 min_source_version 解析/校验与辅助函数。
3. `rollout` 单元测试覆盖波次划分、全部 6 个预检错误码、状态流转、verified 不变量与物化幂等。
4. 存储测试在测试库可用时覆盖三表 CRUD、端点占用唯一约束、CAS 迁移与物化回写；不可用时如实报告 SKIP。
5. `package-agent.sh` 使用 `AXIVOW_MIN_SOURCE_VERSION` 写入索引字段，空值不写该字段。
## Part 2：投递、结果回写与 HTTP API（Tasks 6-9）

> 本部分覆盖 Agent 灰度发布的控制面闭环：UpgradeOffer v2、Agent 结果回写与心跳版本确认、`/api/v1/agent-rollouts` 管理 API、gRPC 端到端集成测试。
> 前置：Part 1（Tasks 1-5）已交付三张表迁移、`inventory.AgentRollout/RolloutWave/RolloutTarget`、`backend/internal/rollout.Service`（预检、波次划分、物化）、`inventory.AgentRelease.MinSourceVersion` 与 release-index 解析。
> 文件所有权：`api/proto/`、`api/gen/`、`api/openapi/axivow.yaml` 是共享契约文件，按 `docs/architecture/development-workflow.md` 由契约负责人单写；本部分只提供确定性的 diff，不合并在其他任务进行中并发修改同一文件。
> 本部分不修改 `backend/internal/rollout/` 既有文件；只在 Task 7 依赖其已导出的类型与方法（见下方假设）。

### 共享契约速查（Part 1/2/3 必须一致）

| 项 | 约定 |
| --- | --- |
| 路由 | `POST/GET /api/v1/agent-rollouts`、`GET /{id}`、`GET /{id}/targets`、`POST /{id}/{start\|promote\|pause\|resume\|abort\|rollback}` |
| 权限 | 读 `endpoints:read`，写 `endpoints:update` |
| 创建体 | spec 第 6 节：`target_version/scope/waves/failure_threshold/auto_advance/window_start/window_end/rollback_version/dry_run` |
| 创建响应（与 Part 4 对齐） | `dry_run=true` → 200 `{ok, issues, preview}`；正式创建 → 201 `{ok:true, issues:[], preview:null, rollout}`；预检失败 → 400 `rollout_preflight_failed`（`details.issues`） |
| 端点列表字段（与 Part 4 对齐） | `GET /api/v1/endpoints` 每行含可选 `target_agent_version`：该端点当前非终态升级计划的目标版本；无进行中计划时为空串；`GET /api/v1/endpoints/{id}` 同 |
| 错误码 | 400 `rollout_preflight_failed`（`details.issues`）、409 `duplicate_rollout`/`rollout_conflict`、404 `not_found`、400 `invalid_request` |
| 服务 | `backend/internal/rollout.Service`：`Create/Start/Promote/Pause/Resume/Abort/Preflight/PlanWaves/MaterializeWave` |
| 领域类型 | `inventory.AgentRollout/RolloutWave/RolloutTarget`；target 状态 `pending\|offered\|acknowledged\|downloading\|applying\|restarted\|verified\|failed\|rolled_back\|skipped` |
| Proto | `UpgradeOffer` 新增 `8 min_source_version`、`9 rollout_id`、`10 rollback`；能力名 `agent:upgrade_offer_v2` |
| target 状态迁移 | 只有 Part 1 的 `ConfirmTargetVerifiedByEndpoint` 能把 `restarted` 置为 `verified`；Agent 报告只能推进到 `restarted/failed/rolled_back` |
| Offer 载荷 | v1 字节不变；v2 首行 `axivow-upgrade-v2`，字段依次 version/os/arch/sha/deadline/job_id/min_source_version/rollout_id/rollback |

#### 对 Part 1 的接口假设（本部分据此编写代码，若 Part 1 签名不同需先对齐）

```go
package rollout

type CreateInput struct {
	TargetVersion    string
	Scope            Scope          // {Type string; GroupIDs []string}
	Waves            []WaveSpec     // {Percent float64}
	FailureThreshold float64
	AutoAdvance      bool
	WindowStart      *time.Time
	WindowEnd        *time.Time
	RollbackVersion  string
	DryRun           bool
	RollbackOf       string         // 非空时生成反向计划：target = 原计划 rollback_version，rollback=true
	ActorID          string
}

type PreflightIssue struct {
	Code        string
	Message     string
	EndpointIDs []string
}
type PreflightReport struct {
	Total     int
	ByOS      map[string]int
	ByArch    map[string]int
	ByVersion map[string]int
	Waves     []WavePreview
	Issues    []PreflightIssue
}
type Detail struct {
	Rollout      inventory.AgentRollout
	Waves        []inventory.RolloutWave
	TargetCounts map[string]int
}
type TargetProgress struct {
	Status      string // acknowledged|downloading|applying|restarted|failed|rolled_back
	Stage       string // offered|downloading|verifying|applying
	ErrorCode   string
	ErrorDetail string
}

var ErrNotFound = errors.New("rollout: not found")
var ErrDuplicate = errors.New("rollout: duplicate")
var ErrConflict = errors.New("rollout: conflict")

type PreflightError struct{ Issues []PreflightIssue }
func (e *PreflightError) Error() string

func (s *Service) Create(ctx context.Context, orgID string, in CreateInput) (inventory.AgentRollout, PreflightReport, error)
func (s *Service) List(ctx context.Context, orgID, status, cursor string, limit int) ([]inventory.AgentRollout, string, error)
func (s *Service) Get(ctx context.Context, orgID, rolloutID string) (Detail, error)
func (s *Service) ListTargets(ctx context.Context, orgID, rolloutID, status, osName, cursor string, limit int) ([]inventory.RolloutTarget, string, error)
func (s *Service) Start(ctx context.Context, orgID, rolloutID, actorID string) (Detail, error)
func (s *Service) Promote(ctx context.Context, orgID, rolloutID, actorID string) (Detail, error)
func (s *Service) Pause(ctx context.Context, orgID, rolloutID, actorID, reason string) (Detail, error)
func (s *Service) Resume(ctx context.Context, orgID, rolloutID, actorID string) (Detail, error)
func (s *Service) Abort(ctx context.Context, orgID, rolloutID, actorID, reason string) (Detail, error)
func (s *Service) MarkTargetOffered(ctx context.Context, orgID, actionID string) (bool, error)
func (s *Service) RecordTargetResultByAction(ctx context.Context, orgID, actionID string, p TargetProgress) (bool, error)
func (s *Service) ConfirmTargetVerifiedByEndpoint(ctx context.Context, orgID, endpointID, agentVersion string) (int, error)
```

对 Part 1 物化行为的假设：`MaterializeWave` 创建的 upgrade action 满足

- `Reason` = rollout 的 `target_version`（沿用 `FindRelease(releases, a.Reason, os, arch)`）；
- `Parameters["rollout_id"]` = rollout ID；回滚计划时为 `Parameters["rollback"]="true"`（用 `targetProgress`/offer 组装，不下发给 Agent 命令）；
- 不设置 `RequiredCapability`（upgrade 是能力上报的引导路径，设门禁会把缺能力的老 Agent 饿死；该规则与 `delivery.go` 现有注释一致）。

对其他 Part 的边界：

- Part 3（Agent 端）负责 `agent:upgrade_offer_v2` 能力上报、v2 载荷验签、`min_source_version`/`rollback` 的执行语义；本部分只做控制面选择与签名，不假设 Agent 端实现时机早于本部分。
- Part 4（前端）依赖本部分两个已冻结形状：创建响应 `{ok, issues, preview, rollout}`（dry_run 返回 `{ok, issues, preview}`），以及端点列表每行的 `target_agent_version`（Task 8A）。
- Task 8A 的 SQL 依赖 Part 1 迁移中的 `agent_rollout_targets.updated_at` 与非终态唯一性不变量；如果 Part 1 未实现「一个端点最多一个非终态 target」，查询仍取最近更新的一条，但必须在联调时指出该数据异常，不能静默当作单计划。

---

### Task 6: Offer v2：签名载荷版本化与能力选择

**Files**

- `api/proto/axivow/agent/v1/agent.proto`（修改 `UpgradeOffer`，字段 8-10）
- `api/gen/agent/v1/agent.pb.go`（`buf generate` 重新生成，不手工编辑）
- `backend/internal/inventory/endpoint.go`（`AgentRelease` 增加 `MinSourceVersion`；与 Part 1 预检共用，若 Part 1 已添加则跳过）
- `backend/internal/transport/agentgrpc/upgrade_offer.go`（新建：v2 载荷、能力判断）
- `backend/internal/transport/agentgrpc/delivery.go`（修改 upgrade 分支）
- `backend/internal/transport/agentgrpc/upgrade_offer_v2_test.go`（新建）

**Interfaces**

```go
// upgrade_offer.go
const capabilityAgentUpgradeOfferV2 = "agent:upgrade_offer_v2"

// upgradeOfferSignPayloadV2 signs every field of a v2 offer. Field order is
// frozen: version/os/arch/sha/deadline/job_id/min_source_version/rollout_id/rollback.
func upgradeOfferSignPayloadV2(version, osName, arch, artifactSHA256 string, deadlineUnixNano int64, jobID, minSourceVersion, rolloutID string, rollback bool) []byte

// endpointSupportsCapability requires an explicit "supported" state; planning
// review, unsupported and unknown states never select v2.
func endpointSupportsCapability(caps []inventory.Capability, capability string) bool
```

`upgradeOfferSignPayload`（v1）保持字节不变，不再增加参数。

**TDD 步骤**

- [ ] 1. 写失败测试 `upgrade_offer_v2_test.go`（此时编译失败即红灯，说明新字段/函数尚不存在）。

```go
package agentgrpc

import (
	"context"
	"crypto/ed25519"
	"strings"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func rolloutUpgradeAction(rolloutID string, rollback bool) runtime.Action {
	a := upgradeAction()
	a.Reason = "0.5.0"
	a.Parameters = map[string]string{"rollout_id": rolloutID}
	if rollback {
		a.Parameters["rollback"] = "true"
	}
	return a
}

func upgradeOfferV2Capabilities() []inventory.Capability {
	return []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "supported"}}
}

func releaseWithMinSource() []inventory.AgentRelease {
	return []inventory.AgentRelease{{
		Version: "0.5.0", OS: "darwin", Arch: "arm64",
		Artifact: "axivow-agent-0.5.0-darwin-arm64.tar.gz", FileSHA256: "sha-0.5.0",
		MinSourceVersion: "0.4.0",
	}}
}

func deliverOneUpgradeOffer(t *testing.T, action runtime.Action, caps []inventory.Capability) (*Server, *deliveryRuntimeStore, []*agentv1.BackendMessage) {
	t.Helper()
	srv, store, stream := deliveryTestServer(t, []runtime.Action{action}, caps)
	srv.releaseLoader = func() ([]inventory.AgentRelease, error) { return releaseWithMinSource(), nil }
	if err := srv.deliverPending(context.Background(), &sendQueue{stream: stream}, endpointInst(), "darwin", "arm64"); err != nil {
		t.Fatalf("deliverPending: %v", err)
	}
	return srv, store, stream.sentFrames()
}

func publicKeyOf(t *testing.T, srv *Server) ed25519.PublicKey {
	t.Helper()
	signer, ok := srv.signer.(*testSigner)
	if !ok {
		t.Fatal("测试服务器必须使用 testSigner")
	}
	return signer.priv.Public().(ed25519.PublicKey)
}

func TestUpgradeOfferV1StaysByteIdentical(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", false), nil)
	if len(frames) != 1 || frames[0].GetUpgradeOffer() == nil {
		t.Fatalf("frames = %+v, want one UpgradeOffer", frames)
	}
	offer := frames[0].GetUpgradeOffer()
	if offer.MinSourceVersion != "" || offer.RolloutId != "" || offer.Rollback {
		t.Fatalf("v1 offer 不得携带 v2 字段: %+v", offer)
	}
	payload := upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId)
	if !strings.HasPrefix(string(payload), "axivow-upgrade\n0.5.0\ndarwin\narm64\nsha-0.5.0\n") {
		t.Fatalf("v1 payload 字节必须保持不变: %q", payload)
	}
	if !ed25519.Verify(publicKeyOf(t, srv), payload, offer.Signature) {
		t.Fatal("v1 offer 签名必须由 v1 payload 验证通过")
	}
}

func TestUpgradeOfferV2IncludesRolloutFields(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", false), upgradeOfferV2Capabilities())
	offer := frames[0].GetUpgradeOffer()
	if offer.MinSourceVersion != "0.4.0" || offer.RolloutId != "ro-1" || offer.Rollback {
		t.Fatalf("v2 offer 字段 = %+v, want min_source_version=0.4.0 rollout_id=ro-1 rollback=false", offer)
	}
	payload := upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
		offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, offer.RolloutId, offer.Rollback)
	if !strings.HasPrefix(string(payload), "axivow-upgrade-v2\n0.5.0\ndarwin\narm64\nsha-0.5.0\n") {
		t.Fatalf("v2 payload 首行/字段顺序错误: %q", payload)
	}
	pub := publicKeyOf(t, srv)
	if !ed25519.Verify(pub, payload, offer.Signature) {
		t.Fatal("v2 offer 签名必须由 v2 payload 验证通过")
	}
	if ed25519.Verify(pub, upgradeOfferSignPayload(offer.Version, offer.Os, offer.Architecture,
		offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId), offer.Signature) {
		t.Fatal("v2 offer 不得被 v1 payload 验证通过")
	}
}

func TestUpgradeOfferV2WithoutRolloutKeepsEmptyFields(t *testing.T) {
	action := upgradeAction()
	action.Reason = "0.5.0"
	_, _, frames := deliverOneUpgradeOffer(t, action, upgradeOfferV2Capabilities())
	offer := frames[0].GetUpgradeOffer()
	if offer.MinSourceVersion != "0.4.0" {
		t.Fatalf("v2 仍应携带 min_source_version，got %q", offer.MinSourceVersion)
	}
	if offer.RolloutId != "" || offer.Rollback {
		t.Fatalf("单端点动作无 rollout 字段，got %+v", offer)
	}
	if !strings.HasPrefix(string(upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture,
		offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion,
		offer.RolloutId, offer.Rollback)), "axivow-upgrade-v2\n") {
		t.Fatal("支持 v2 的端点应始终使用 v2 payload")
	}
}

func TestRollbackOfferRequiresV2Capability(t *testing.T) {
	_, store, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", true), nil)
	if len(frames) != 0 {
		t.Fatalf("无 v2 能力时回滚 offer 不得投递，frames = %+v", frames)
	}
	if delivered := store.deliveredIDs(); len(delivered) != 0 {
		t.Fatalf("未投递不得标记 delivered: %v", delivered)
	}
	if !store.stillPending("job-1") {
		t.Fatal("回滚动作应保持 pending")
	}
}

func TestUpgradeOfferV2PayloadBindsNewFields(t *testing.T) {
	srv, _, frames := deliverOneUpgradeOffer(t, rolloutUpgradeAction("ro-1", true), upgradeOfferV2Capabilities())
	offer := frames[0].GetUpgradeOffer()
	if !offer.Rollback {
		t.Fatal("回滚 offer 必须携带 rollback=true")
	}
	payload := upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
		offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, offer.RolloutId, offer.Rollback)
	pub := publicKeyOf(t, srv)
	if !ed25519.Verify(pub, payload, offer.Signature) {
		t.Fatal("基准 v2 签名应验证通过")
	}
	tampered := map[string][]byte{
		"min_source_version": upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, "0.3.0", offer.RolloutId, offer.Rollback),
		"rollout_id":         upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, "ro-2", offer.Rollback),
		"rollback":           upgradeOfferSignPayloadV2(offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion, offer.RolloutId, false),
	}
	for name, mutated := range tampered {
		if ed25519.Verify(pub, mutated, offer.Signature) {
			t.Fatalf("篡改 %s 后签名不应通过验证", name)
		}
	}
}

func TestEndpointSupportsCapabilityRequiresSupported(t *testing.T) {
	cases := []struct {
		name string
		caps []inventory.Capability
		want bool
	}{
		{"supported", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "supported"}}, true},
		{"pending_review", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "pending_review"}}, false},
		{"unsupported", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "unsupported"}}, false},
		{"unknown", []inventory.Capability{{Capability: capabilityAgentUpgradeOfferV2, State: "unknown"}}, false},
		{"missing", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := endpointSupportsCapability(tc.caps, capabilityAgentUpgradeOfferV2); got != tc.want {
				t.Fatalf("endpointSupportsCapability = %v, want %v", got, tc.want)
			}
		})
	}
}
```

- [ ] 2. 运行并确认红灯：`go test ./backend/internal/transport/agentgrpc/ -run 'TestUpgradeOffer|TestRollbackOffer|TestEndpointSupportsCapability' -v`（预期编译失败：`MinSourceVersion`、`upgradeOfferSignPayloadV2` 未定义）。

- [ ] 3. 契约改动：在 `api/proto/axivow/agent/v1/agent.proto` 的 `UpgradeOffer` 末尾追加：

```proto
  // v2 additions. They are only populated and signed for Agents that report
  // agent:upgrade_offer_v2; legacy Agents keep the byte-identical v1 payload
  // and these fields stay empty.
  string min_source_version = 8;
  string rollout_id = 9;
  bool rollback = 10;
```

- [ ] 4. 重新生成并校验契约：

```bash
cd /Users/kye/Desktop/code/Axivow
buf lint api/proto
buf generate api/proto
buf build api/proto -o /tmp/axivow-agent-v1-next.binpb
git status --short api/gen   # 只应出现 agent.pb.go 的字段增量
```

- [ ] 5. `inventory.AgentRelease` 增加字段（若 Part 1 已添加则跳过此步，避免重复编辑）：

```go
	// MinSourceVersion is the oldest Agent version that may upgrade straight to
	// this release. Preflight rejects older endpoints; the Agent re-checks it
	// when the offer is v2.
	MinSourceVersion string `yaml:"min_source_version" json:"min_source_version"`
```

- [ ] 6. 新建 `backend/internal/transport/agentgrpc/upgrade_offer.go`：

```go
package agentgrpc

import (
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// capabilityAgentUpgradeOfferV2 is reported by Agents that verify the v2
// offer payload and understand min_source_version/rollout_id/rollback.
const capabilityAgentUpgradeOfferV2 = "agent:upgrade_offer_v2"

// upgradeOfferSignPayloadV2 is the canonical byte sequence for a v2 offer.
// Field order is frozen; the Agent recomputes it verbatim before applying.
func upgradeOfferSignPayloadV2(version, osName, arch, artifactSHA256 string, deadlineUnixNano int64, jobID, minSourceVersion, rolloutID string, rollback bool) []byte {
	flag := "0"
	if rollback {
		flag = "1"
	}
	return []byte(fmt.Sprintf("axivow-upgrade-v2\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s",
		version, osName, arch, artifactSHA256, deadlineUnixNano, jobID, minSourceVersion, rolloutID, flag))
}

// endpointSupportsCapability reports whether the endpoint matrix declares the
// capability as supported. Planning review, unsupported and unknown states do
// not select a newer protocol.
func endpointSupportsCapability(caps []inventory.Capability, capability string) bool {
	for _, c := range caps {
		if !strings.EqualFold(strings.TrimSpace(c.Capability), capability) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(c.State), "supported") {
			return true
		}
	}
	return false
}
```

- [ ] 7. 修改 `delivery.go` upgrade 分支（替换现有 `offer := &agentv1.UpgradeOffer{...}` 到签名段落）：

```go
			deadline := time.Now().Add(s.upgradeOfferTTL).UnixNano()
			rolloutID := strings.TrimSpace(a.Parameters["rollout_id"])
			rollback := strings.EqualFold(strings.TrimSpace(a.Parameters["rollback"]), "true")
			v2 := endpointSupportsCapability(caps, capabilityAgentUpgradeOfferV2)
			// A downgrade can only be authorized by the v2 payload; sending a v1
			// offer would be rejected by the Agent's version-monotonicity check.
			if rollback && !v2 {
				logWithheldOnce(s.logger, a,
					"回滚 offer 需要端点能力 "+capabilityAgentUpgradeOfferV2+"，未投递",
					capabilityAgentUpgradeOfferV2)
				continue
			}
			offer := &agentv1.UpgradeOffer{
				JobId:            a.ID,
				Version:          release.Version,
				Os:               release.OS,
				Architecture:     release.Arch,
				ArtifactSha256:   release.FileSHA256,
				DeadlineUnixNano: deadline,
			}
			if v2 {
				offer.MinSourceVersion = release.MinSourceVersion
				offer.RolloutId = rolloutID
				offer.Rollback = rollback
				if s.signer != nil {
					offer.Signature = s.signer.Sign(upgradeOfferSignPayloadV2(
						offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
						offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion,
						offer.RolloutId, offer.Rollback))
				}
			} else if s.signer != nil {
				offer.Signature = s.signer.Sign(upgradeOfferSignPayload(
					offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
					offer.DeadlineUnixNano, offer.JobId))
			}
```

- [ ] 8. 运行：`go test ./backend/internal/transport/agentgrpc/ -run 'TestUpgradeOffer|TestRollbackOffer|TestEndpointSupportsCapability' -v`（全绿），再跑整包 `go test ./backend/internal/transport/agentgrpc/`（既有 v1 签名测试必须保持不变）。

- [ ] 9. `gofmt -l backend/internal/transport/agentgrpc backend/internal/inventory` 无输出；`go vet ./backend/internal/transport/agentgrpc/` 通过。

- [ ] 10. 提交：`git commit -m "feat(agentgrpc): versioned upgrade offer v2 with capability gate"`（提交信息覆盖 proto/gen、inventory、agentgrpc 三处文件）。

---

### Task 7: 结果回写：target/endpoint 状态与心跳版本验证

**Files**

- `backend/internal/inventory/endpoint.go`（新增 `EndpointUpgradeFailed`；若 Part 1 已定义则复用）
- `backend/internal/transport/agentgrpc/rollout_tracking.go`（新建：跟踪端口、结果映射、详情截断）
- `backend/internal/transport/agentgrpc/server.go`（`rollouts` 字段 + `WithRolloutTracking`）
- `backend/internal/transport/agentgrpc/upgrade.go`（结果回写入口）
- `backend/internal/transport/agentgrpc/heartbeat.go`（心跳版本验证）
- `backend/internal/transport/agentgrpc/connect.go`（Hello 版本验证）
- `backend/internal/transport/agentgrpc/delivery.go`（offer 发送后标记 `offered`）
- `backend/internal/transport/agentgrpc/rollout_tracking_test.go`（新建）

**Interfaces**

```go
// rolloutTracker is implemented by the rollout domain service (*rollout.Service).
// A nil tracker keeps the legacy single-endpoint upgrade path unchanged.
type rolloutTracker interface {
	// MarkTargetOffered records that the offer reached the wire. ok=false when
	// the action is not part of a rollout.
	MarkTargetOffered(ctx context.Context, orgID, actionID string) (bool, error)
	// RecordTargetResultByAction advances the target owned by actionID. Terminal
	// states and monotonic ordering are enforced by the rollout domain.
	RecordTargetResultByAction(ctx context.Context, orgID, actionID string, p rollout.TargetProgress) (bool, error)
	// ConfirmTargetVerifiedByEndpoint moves restarted targets whose target version equals
	// agentVersion to verified.
	ConfirmTargetVerifiedByEndpoint(ctx context.Context, orgID, endpointID, agentVersion string) (int, error)
}

func WithRolloutTracking(tracker rolloutTracker) Option
```

映射规则（上行为 Agent 报告，下行为 target 更新）：

| Agent 报告 | target.status | target.stage | 端点状态 |
| --- | --- | --- | --- |
| 发送 offer（服务端） | `offered` | `offered` | 不变 |
| `stage=OFFERED`（ACK） | `acknowledged` | `offered` | 不变 |
| `stage=DOWNLOADING` | `downloading` | `downloading` | 不变 |
| `stage=VERIFYING` | `applying` | `verifying` | 不变 |
| `stage=APPLYING` | `applying` | `applying` | 不变 |
| `outcome=SUCCEEDED` | `restarted` | 报告 stage | `upgrading` |
| `outcome=FAILED` | `failed`（`error_code=upgrade_failed`） | 报告 stage | `upgrade_failed` |
| `outcome=ROLLED_BACK` | `rolled_back`（`error_code=rolled_back`） | 报告 stage | `rollback` |
| `outcome=EXPIRED` | `failed`（`error_code=offer_expired`） | 报告 stage | `upgrade_failed` |
| 心跳/Hello `agent_version == target_version` 且 target=`restarted` | `verified` | 不变 | `online`（心跳已写） |

**TDD 步骤**

- [ ] 1. 写失败测试 `rollout_tracking_test.go`：

```go
package agentgrpc

import (
	"context"
	"strings"
	"sync"
	"testing"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type fakeRolloutTracker struct {
	mu       sync.Mutex
	tracked  map[string]bool // actionID -> belongs to a rollout
	offered  []string
	progress []rolloutProgressCall
	verified []verifyCall
}

type rolloutProgressCall struct {
	orgID    string
	actionID string
	p        rollout.TargetProgress
}

type verifyCall struct {
	orgID, endpointID, agentVersion string
}

func (f *fakeRolloutTracker) MarkTargetOffered(_ context.Context, orgID, actionID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.tracked[actionID] {
		return false, nil
	}
	f.offered = append(f.offered, actionID)
	return true, nil
}

func (f *fakeRolloutTracker) RecordTargetResultByAction(_ context.Context, orgID, actionID string, p rollout.TargetProgress) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.tracked[actionID] {
		return false, nil
	}
	f.progress = append(f.progress, rolloutProgressCall{orgID: orgID, actionID: actionID, p: p})
	return true, nil
}

func (f *fakeRolloutTracker) ConfirmTargetVerifiedByEndpoint(_ context.Context, orgID, endpointID, agentVersion string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verified = append(f.verified, verifyCall{orgID: orgID, endpointID: endpointID, agentVersion: agentVersion})
	return 1, nil
}

func (f *fakeRolloutTracker) snapshot() (offered []string, progress []rolloutProgressCall, verified []verifyCall) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.offered...),
		append([]rolloutProgressCall(nil), f.progress...),
		append([]verifyCall(nil), f.verified...)
}

func upgradeResultServer(t *testing.T, tracked bool) (*Server, *fakeActionStore, *fakeStatusStore, *fakeRolloutTracker) {
	t.Helper()
	store := &fakeActionStore{
		pending: []runtime.Action{upgradeAction()},
		actions: map[string]runtime.Action{"job-1": upgradeAction()},
	}
	statuses := &fakeStatusStore{}
	tracker := &fakeRolloutTracker{tracked: map[string]bool{"job-1": tracked}}
	srv := NewServer(nil, statuses, nil, nil, store, nil, WithRolloutTracking(tracker))
	return srv, store, statuses, tracker
}

func TestUpgradeResultMapsOutcomeToTargetAndEndpoint(t *testing.T) {
	cases := []struct {
		name       string
		outcome    agentv1.UpgradeOutcome
		stage      agentv1.UpgradeStage
		wantTarget string
		wantStage  string
		wantCode   string
		wantStatus inventory.EndpointStatus
	}{
		{"succeeded", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED, agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING, "restarted", "applying", "", inventory.EndpointUpgrading},
		{"failed", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING, "failed", "verifying", "upgrade_failed", inventory.EndpointUpgradeFailed},
		{"rolled_back", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING, "rolled_back", "applying", "rolled_back", inventory.EndpointRollback},
		{"expired", agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED, agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED, "failed", "offered", "offer_expired", inventory.EndpointUpgradeFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, _, statuses, tracker := upgradeResultServer(t, true)
			err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
				JobId: "job-1", Stage: tc.stage, Outcome: tc.outcome, Reason: "agent reason",
			})
			if err != nil {
				t.Fatalf("handleUpgradeResult: %v", err)
			}
			_, progress, _ := tracker.snapshot()
			if len(progress) != 1 {
				t.Fatalf("progress = %+v, want 1", progress)
			}
			got := progress[0].p
			if got.Status != tc.wantTarget || got.Stage != tc.wantStage || got.ErrorCode != tc.wantCode {
				t.Fatalf("target progress = %+v, want %s/%s/%s", got, tc.wantTarget, tc.wantStage, tc.wantCode)
			}
			if got := statuses.recordedStatuses(); len(got) != 1 || got[0] != tc.wantStatus {
				t.Fatalf("endpoint status = %v, want [%s]", got, tc.wantStatus)
			}
		})
	}
}

func TestUpgradeResultMapsIntermediateStages(t *testing.T) {
	cases := []struct {
		stage      agentv1.UpgradeStage
		wantStatus string
		wantStage  string
	}{
		{agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED, "acknowledged", "offered"},
		{agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING, "downloading", "downloading"},
		{agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING, "applying", "verifying"},
		{agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING, "applying", "applying"},
	}
	for _, tc := range cases {
		srv, _, statuses, tracker := upgradeResultServer(t, true)
		if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
			JobId: "job-1", Stage: tc.stage,
		}); err != nil {
			t.Fatalf("handleUpgradeResult: %v", err)
		}
		_, progress, _ := tracker.snapshot()
		if len(progress) != 1 || progress[0].p.Status != tc.wantStatus || progress[0].p.Stage != tc.wantStage {
			t.Fatalf("stage %v progress = %+v, want %s/%s", tc.stage, progress, tc.wantStatus, tc.wantStage)
		}
		if len(statuses.recordedStatuses()) != 0 {
			t.Fatalf("中间阶段不得修改端点状态: %v", statuses.recordedStatuses())
		}
	}
}

func TestUpgradeResultOutsideRolloutKeepsLegacyBehavior(t *testing.T) {
	srv, _, statuses, tracker := upgradeResultServer(t, false)
	if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
		JobId: "job-1", Stage: agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED,
	}); err != nil {
		t.Fatalf("handleUpgradeResult: %v", err)
	}
	if _, progress, _ := tracker.snapshot(); len(progress) != 0 {
		t.Fatalf("非 rollout 动作不应回写 target: %+v", progress)
	}
	if got := statuses.recordedStatuses(); len(got) != 0 {
		t.Fatalf("非 rollout 动作不得修改端点升级状态: %v", got)
	}
}

func TestUpgradeResultTruncatesErrorDetail(t *testing.T) {
	srv, _, _, tracker := upgradeResultServer(t, true)
	long := strings.Repeat("x", 260)
	if err := srv.handleUpgradeResult(context.Background(), endpointInst(), &agentv1.UpgradeResult{
		JobId: "job-1", Stage: agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, Reason: long + "\n/Users/secret",
	}); err != nil {
		t.Fatalf("handleUpgradeResult: %v", err)
	}
	_, progress, _ := tracker.snapshot()
	if len(progress) != 1 {
		t.Fatalf("progress = %+v", progress)
	}
	detail := progress[0].p.ErrorDetail
	if len(detail) > upgradeDetailLimit || strings.ContainsAny(detail, "\n") {
		t.Fatalf("error_detail 必须截断且单行，got %q (len=%d)", detail, len(detail))
	}
}

// rolloutHeartbeatStore lets a heartbeat update both the endpoint row and the
// upgrade status recorded by TrackEndpointStatus.
type rolloutHeartbeatStore struct {
	fakeHeartbeatStore
	mu       sync.Mutex
	statuses []inventory.EndpointStatus
}

func (s *rolloutHeartbeatStore) SetEndpointStatus(_ context.Context, _, _ string, status inventory.EndpointStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses = append(s.statuses, status)
	return nil
}

func TestHeartbeatVerifiesVersionForRestartedTargets(t *testing.T) {
	inv := &rolloutHeartbeatStore{}
	tracker := &fakeRolloutTracker{tracked: map[string]bool{}}
	srv := NewServer(nil, inv, nil, nil, nil, nil, WithRolloutTracking(tracker))
	hello := &agentv1.AgentHello{AgentVersion: "0.5.0"}
	if err := srv.handleHeartbeat(context.Background(), endpointInst(), hello, &agentv1.AgentHeartbeat{}); err != nil {
		t.Fatalf("handleHeartbeat: %v", err)
	}
	_, _, verified := tracker.snapshot()
	if len(verified) != 1 || verified[0].endpointID != "ep-1" || verified[0].agentVersion != "0.5.0" {
		t.Fatalf("verify 调用 = %+v, want ep-1/0.5.0", verified)
	}
}

func TestHeartbeatSkipsVerificationWithoutVersion(t *testing.T) {
	inv := &rolloutHeartbeatStore{}
	tracker := &fakeRolloutTracker{tracked: map[string]bool{}}
	srv := NewServer(nil, inv, nil, nil, nil, nil, WithRolloutTracking(tracker))
	if err := srv.handleHeartbeat(context.Background(), endpointInst(), &agentv1.AgentHello{}, &agentv1.AgentHeartbeat{}); err != nil {
		t.Fatalf("handleHeartbeat: %v", err)
	}
	if _, _, verified := tracker.snapshot(); len(verified) != 0 {
		t.Fatalf("无版本上报时不应验证: %+v", verified)
	}
}
```

- [ ] 2. 运行确认红灯：`go test ./backend/internal/transport/agentgrpc/ -run 'TestUpgradeResult|TestHeartbeatVerifies|TestHeartbeatSkips' -v`（编译失败：`WithRolloutTracking`、`EndpointUpgradeFailed`、`upgradeDetailLimit` 未定义）。

- [ ] 3. `inventory/endpoint.go` 新增端点状态（与 spec 阶段 4 对齐）：

```go
	// EndpointUpgradeFailed marks an Agent-reported upgrade failure. The
	// endpoint stays enrolled and is retryable; it is not a security verdict.
	EndpointUpgradeFailed EndpointStatus = "upgrade_failed"
```

- [ ] 4. 新建 `rollout_tracking.go`（保留 < 300 行，结果映射与端口同文件）：

```go
package agentgrpc

import (
	"context"
	"fmt"
	"strings"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// upgradeDetailLimit bounds error_detail copied from an untrusted Agent reason.
const upgradeDetailLimit = 200

// rolloutTracker records rollout progress reported by the Agent. The rollout
// domain owns ordering and the restarted→verified invariant.
type rolloutTracker interface {
	MarkTargetOffered(ctx context.Context, orgID, actionID string) (bool, error)
	RecordTargetResultByAction(ctx context.Context, orgID, actionID string, p rollout.TargetProgress) (bool, error)
	ConfirmTargetVerifiedByEndpoint(ctx context.Context, orgID, endpointID, agentVersion string) (int, error)
}

// WithRolloutTracking wires the rollout domain service. Without it, upgrade
// results only update the control action (legacy single-endpoint behavior).
func WithRolloutTracking(tracker rolloutTracker) Option {
	return func(s *Server) { s.rollouts = tracker }
}

// mapUpgradeReport translates an Agent report into a target progress update.
// Final outcomes win over stage-only reports.
func mapUpgradeReport(result *agentv1.UpgradeResult) (rollout.TargetProgress, bool) {
	if result == nil {
		return rollout.TargetProgress{}, false
	}
	stage := upgradeStageName(result.Stage)
	switch result.Outcome {
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED:
		return rollout.TargetProgress{Status: "restarted", Stage: stage}, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED:
		return rollout.TargetProgress{Status: "failed", Stage: stage, ErrorCode: "upgrade_failed", ErrorDetail: sanitizeUpgradeDetail(result.Reason)}, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK:
		return rollout.TargetProgress{Status: "rolled_back", Stage: stage, ErrorCode: "rolled_back", ErrorDetail: sanitizeUpgradeDetail(result.Reason)}, true
	case agentv1.UpgradeOutcome_UPGRADE_OUTCOME_EXPIRED:
		return rollout.TargetProgress{Status: "failed", Stage: stage, ErrorCode: "offer_expired", ErrorDetail: sanitizeUpgradeDetail(result.Reason)}, true
	}
	switch result.Stage {
	case agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED:
		return rollout.TargetProgress{Status: "acknowledged", Stage: "offered"}, true
	case agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING:
		return rollout.TargetProgress{Status: "downloading", Stage: "downloading"}, true
	case agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING:
		return rollout.TargetProgress{Status: "applying", Stage: "verifying"}, true
	case agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING:
		return rollout.TargetProgress{Status: "applying", Stage: "applying"}, true
	}
	return rollout.TargetProgress{}, false
}

func upgradeStageName(stage agentv1.UpgradeStage) string {
	switch stage {
	case agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED:
		return "offered"
	case agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING:
		return "downloading"
	case agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING:
		return "verifying"
	case agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING:
		return "applying"
	default:
		return ""
	}
}

// sanitizeUpgradeDetail collapses whitespace and truncates to a bounded,
// single-line string. The reason is Agent-controlled and never trusted as a
// path or credential-free field.
func sanitizeUpgradeDetail(reason string) string {
	clean := strings.Join(strings.Fields(reason), " ")
	runes := []rune(clean)
	if len(runes) > upgradeDetailLimit {
		return string(runes[:upgradeDetailLimit])
	}
	return clean
}

func endpointStatusForTarget(targetStatus string) (inventory.EndpointStatus, bool) {
	switch targetStatus {
	case "restarted":
		return inventory.EndpointUpgrading, true
	case "failed":
		return inventory.EndpointUpgradeFailed, true
	case "rolled_back":
		return inventory.EndpointRollback, true
	default:
		return "", false
	}
}

func (s *Server) markTargetOffered(ctx context.Context, inst inventory.AgentInstallation, actionID string) error {
	if s.rollouts == nil {
		return nil
	}
	if _, err := s.rollouts.MarkTargetOffered(ctx, inst.OrganizationID, actionID); err != nil {
		return fmt.Errorf("标记 rollout target 已投递: %w", err)
	}
	return nil
}

func (s *Server) recordRolloutProgress(ctx context.Context, inst inventory.AgentInstallation, result *agentv1.UpgradeResult) error {
	if s.rollouts == nil {
		return nil
	}
	progress, ok := mapUpgradeReport(result)
	if !ok {
		return nil
	}
	tracked, err := s.rollouts.RecordTargetResultByAction(ctx, inst.OrganizationID, result.JobId, progress)
	if err != nil {
		return fmt.Errorf("回写 rollout target %s: %w", result.JobId, err)
	}
	if !tracked {
		return nil
	}
	status, ok := endpointStatusForTarget(progress.Status)
	if !ok {
		return nil
	}
	// The result is already durable; a failed endpoint status write must not
	// drop the stream. The next report or operator view shows the real state.
	if err := s.inventory.SetEndpointStatus(ctx, inst.OrganizationID, inst.EndpointID, status); err != nil {
		s.logger.Warn("更新端点升级状态失败", "endpoint_id", inst.EndpointID, "status", status, "error", err)
	}
	return nil
}

func (s *Server) verifyEndpointVersion(ctx context.Context, inst inventory.AgentInstallation, agentVersion string) {
	if s.rollouts == nil || strings.TrimSpace(agentVersion) == "" {
		return
	}
	if _, err := s.rollouts.ConfirmTargetVerifiedByEndpoint(ctx, inst.OrganizationID, inst.EndpointID, agentVersion); err != nil {
		s.logger.Warn("校验端点新版本失败", "endpoint_id", inst.EndpointID, "agent_version", agentVersion, "error", err)
	}
}
```

- [ ] 5. `server.go` 增加字段：

```go
	// rollouts records Agent-reported upgrade progress on rollout targets. Nil
	// keeps the legacy single-endpoint upgrade path.
	rollouts rolloutTracker
```

- [ ] 6. 重构 `upgrade.go`（保留原有动作状态逻辑，中间阶段也要回写 target）：

```go
func (s *Server) handleUpgradeResult(ctx context.Context, inst inventory.AgentInstallation, result *agentv1.UpgradeResult) error {
	if result == nil || result.JobId == "" || s.runtime == nil {
		return nil
	}
	action, err := s.runtime.GetAction(ctx, inst.OrganizationID, result.JobId)
	if errors.Is(err, runtime.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if action.Type != "upgrade" || action.TargetType != "endpoint" || action.TargetID != inst.EndpointID {
		return nil
	}
	if status, ok := mapUpgradeOutcome(result.Outcome); ok {
		// A final SUCCEEDED/ROLLED_BACK report proves the offer reached the
		// Agent; record delivery first so the final transition is grounded in a
		// dispatched state rather than skipping lifecycle evidence.
		if (status == runtime.ActionSucceeded || status == runtime.ActionRolledBack) &&
			runtime.CanTransition(action.Status, runtime.ActionDispatched) &&
			!runtime.ActionStatusEquivalent(action.Status, runtime.ActionDispatched) {
			action, err = s.runtime.TransitionAction(ctx, inst.OrganizationID, action.ID,
				action.Status, runtime.ActionDispatched, "agent_grpc", inst.InstallationID,
				"upgrade_result_observed", nil)
			if err != nil {
				return err
			}
		}
		if _, err := s.runtime.UpdateActionStatus(ctx, inst.OrganizationID, action.ID, status, result.Reason); err != nil {
			return err
		}
	}
	return s.recordRolloutProgress(ctx, inst, result)
}
```

- [ ] 7. `delivery.go`：`MarkActionDelivered` 成功后、继续循环前调用 `s.markTargetOffered(ctx, inst, a.ID)`（仅 upgrade 分支）：

```go
			if err := s.runtime.MarkActionDelivered(ctx, inst.OrganizationID, a.ID); err != nil {
				return err
			}
			if err := s.markTargetOffered(ctx, inst, a.ID); err != nil {
				return err
			}
```

- [ ] 8. `heartbeat.go` 末尾追加：

```go
	if err := s.inventory.RecordHeartbeat(ctx, inst.OrganizationID, inst.EndpointID, inventory.EndpointHeartbeat{
		Status:        inventory.EndpointOnline,
		AgentVersion:  hello.AgentVersion,
		PolicyVersion: policyVersion,
		SpoolDepth:    spoolDepth,
	}); err != nil {
		return err
	}
	// The Agent process restarts into the new version, so a restarted target is
	// confirmed by the version this connection reports in AgentHello.
	s.verifyEndpointVersion(ctx, inst, hello.AgentVersion)
	return nil
```

- [ ] 9. `connect.go`：发送 Welcome 后立即验证一次（重启后的首个连接即可确认，不必等下一个心跳）：

```go
	if err := out.Send(&agentv1.BackendMessage{
		Body: &agentv1.BackendMessage_Welcome{
			Welcome: &agentv1.AgentWelcome{EndpointId: inst.EndpointID, ServerTimeUnixNano: time.Now().UnixNano()},
		},
	}); err != nil {
		return err
	}
	s.verifyEndpointVersion(stream.Context(), inst, hello.AgentVersion)
```

- [ ] 10. 运行：`go test ./backend/internal/transport/agentgrpc/ -run 'TestUpgradeResult|TestHeartbeat|TestConnect|TestRollout' -v`，再跑整包 `go test ./backend/internal/transport/agentgrpc/`（既有 `actions_test.go` 的 `handleUpgradeResult` 用例必须在 nil tracker 下保持原行为）。

- [ ] 11. `gofmt -l backend/internal/transport/agentgrpc backend/internal/inventory` 无输出；`go vet ./backend/internal/transport/agentgrpc/ ./backend/internal/inventory/` 通过。

- [ ] 12. 提交：`git commit -m "feat(agentgrpc): write upgrade results back to rollout targets and verify heartbeat versions"`。

---

### Task 8: HTTP API：`/api/v1/agent-rollouts` 全路由与 OpenAPI

**Files**

- `backend/internal/transport/http/agent_rollouts.go`（新建：列表/创建/详情/targets，约 300 行）
- `backend/internal/transport/http/agent_rollout_actions.go`（新建：start/promote/pause/resume/abort/rollback，约 200 行）
- `backend/internal/transport/http/router.go`（Options 字段 + 8 条路由）
- `backend/internal/transport/http/agent_rollouts_test.go`（新建，httptest）
- `api/openapi/axivow.yaml`（契约：tag、paths、schemas；共享单写文件）
- `backend/internal/app/api.go`（Options 装配 `Rollouts`，由集成负责人确认，本任务不并发改写）

**Interfaces**

```go
// rolloutAPI is implemented by *rollout.Service (Part 1).
type rolloutAPI interface {
	Create(ctx context.Context, orgID string, in rollout.CreateInput) (inventory.AgentRollout, rollout.PreflightReport, error)
	List(ctx context.Context, orgID, status, cursor string, limit int) ([]inventory.AgentRollout, string, error)
	Get(ctx context.Context, orgID, rolloutID string) (rollout.Detail, error)
	ListTargets(ctx context.Context, orgID, rolloutID, status, osName, cursor string, limit int) ([]inventory.RolloutTarget, string, error)
	Start(ctx context.Context, orgID, rolloutID, actorID string) (rollout.Detail, error)
	Promote(ctx context.Context, orgID, rolloutID, actorID string) (rollout.Detail, error)
	Pause(ctx context.Context, orgID, rolloutID, actorID, reason string) (rollout.Detail, error)
	Resume(ctx context.Context, orgID, rolloutID, actorID string) (rollout.Detail, error)
	Abort(ctx context.Context, orgID, rolloutID, actorID, reason string) (rollout.Detail, error)
}
```

请求/响应形状（创建响应与 Part 4 前端约定一致）：

```json
// POST /api/v1/agent-rollouts（dry_run=false）→ 201
{ "target_version": "0.5.0", "scope": {"type": "group", "group_ids": ["g-1"]},
  "waves": [{"percent": 10}, {"percent": 40}, {"percent": 50}],
  "failure_threshold": 0.1, "auto_advance": false,
  "window_start": "2026-11-23T01:00:00Z", "window_end": "2026-11-23T05:00:00Z",
  "rollback_version": "0.4.6", "dry_run": false }

// 201 正式创建（preview 恒为 null，issues 恒为数组）
{ "ok": true, "issues": [], "preview": null, "rollout": { ... } }

// 200 dry_run（ok = len(issues)==0；preview 只含统计与波次，不含 issues）
{ "ok": false,
  "issues": [{"code": "artifact_missing", "message": "...", "endpoint_ids": ["..."]}],
  "preview": { "total": 9, "by_os": {"darwin": 6}, "by_arch": {"arm64": 6},
               "by_version": {"0.4.1": 9}, "waves": [{"seq": 1, "endpoints": 1}] } }

// 200 状态动作 / GET 详情（同构）
{ "rollout": { ... }, "waves": [ ... ], "target_counts": {"pending": 8} }

// 400 正式创建预检失败
{ "code": "rollout_preflight_failed", "message": "升级计划预检失败", "request_id": "...",
  "details": {"issues": [{"code": "artifact_missing", "message": "...", "endpoint_ids": ["..."]}]} }
```

`/rollback` 复用 `Service.Create`：`CreateInput{RollbackOf: rolloutID, ActorID: userID}`，reason 只进审计与返回消息；由 Part 1 在被回滚计划上校验 `rollback_version` 存在且写 `rollback=true`。

**TDD 步骤**

- [ ] 1. 写失败测试 `agent_rollouts_test.go`（关键用例；完整表格用例同模式扩展）：

```go
package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

type fakeRolloutAPI struct {
	mu       sync.Mutex
	createIn []rollout.CreateInput
	actions  []string
	err      error
	detail   rollout.Detail
	rollouts []inventory.AgentRollout
	targets  []inventory.RolloutTarget
	report   rollout.PreflightReport
}

func (f *fakeRolloutAPI) Create(_ context.Context, orgID string, in rollout.CreateInput) (inventory.AgentRollout, rollout.PreflightReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createIn = append(f.createIn, in)
	if f.err != nil {
		return inventory.AgentRollout{}, f.report, f.err
	}
	return f.detail.Rollout, f.report, nil
}

func (f *fakeRolloutAPI) List(context.Context, string, string, string, int) ([]inventory.AgentRollout, string, error) {
	return f.rollouts, "", f.err
}

func (f *fakeRolloutAPI) Get(context.Context, string, string) (rollout.Detail, error) {
	return f.detail, f.err
}

func (f *fakeRolloutAPI) ListTargets(context.Context, string, string, string, string, string, int) ([]inventory.RolloutTarget, string, error) {
	return f.targets, "", f.err
}

func (f *fakeRolloutAPI) Start(context.Context, string, string, string) (rollout.Detail, error) {
	f.record("start")
	return f.detail, f.err
}

func (f *fakeRolloutAPI) Promote(context.Context, string, string, string) (rollout.Detail, error) {
	f.record("promote")
	return f.detail, f.err
}

func (f *fakeRolloutAPI) Pause(context.Context, string, string, string, string) (rollout.Detail, error) {
	f.record("pause")
	return f.detail, f.err
}

func (f *fakeRolloutAPI) Resume(context.Context, string, string, string) (rollout.Detail, error) {
	f.record("resume")
	return f.detail, f.err
}

func (f *fakeRolloutAPI) Abort(context.Context, string, string, string, string) (rollout.Detail, error) {
	f.record("abort")
	return f.detail, f.err
}

func (f *fakeRolloutAPI) record(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, name)
}

type fakeAuditStore struct {
	identity.Store
	mu      sync.Mutex
	records []audit.Record
}

func (f *fakeAuditStore) AppendAudit(_ context.Context, _ string, rec audit.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, rec)
	return nil
}

func (f *fakeAuditStore) auditActions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.records))
	for _, rec := range f.records {
		out = append(out, rec.Action)
	}
	return out
}

func rolloutHTTPRequest(method, target, body, role string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.SetPathValue("id", "ro-1")
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: role}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func TestCreateAgentRolloutPreflightFailureReturnsIssues(t *testing.T) {
	fake := &fakeRolloutAPI{err: &rollout.PreflightError{Issues: []rollout.PreflightIssue{
		{Code: "artifact_missing", Message: "缺少 windows/amd64 制品", EndpointIDs: []string{"ep-2"}},
	}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	body := `{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1}`
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Code    string `json:"code"`
		Details struct {
			Issues []struct {
				Code        string   `json:"code"`
				EndpointIDs []string `json:"endpoint_ids"`
			} `json:"issues"`
		} `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Code != "rollout_preflight_failed" || len(resp.Details.Issues) != 1 || resp.Details.Issues[0].Code != "artifact_missing" {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestCreateAgentRolloutDryRunDoesNotPersist(t *testing.T) {
	fake := &fakeRolloutAPI{report: rollout.PreflightReport{Total: 3}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	body := `{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1,"dry_run":true}`
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(fake.createIn) != 1 || !fake.createIn[0].DryRun {
		t.Fatalf("dry_run 应透传给服务: %+v", fake.createIn)
	}
	var resp struct {
		OK      bool              `json:"ok"`
		Issues  []json.RawMessage `json:"issues"`
		Preview struct {
			Total int `json:"total"`
		} `json:"preview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if !resp.OK || resp.Issues == nil || len(resp.Issues) != 0 || resp.Preview.Total != 3 {
		t.Fatalf("dry_run 响应必须为 {ok,issues,preview}: %s", rec.Body.String())
	}
	if actions := s.identity.(*fakeAuditStore).auditActions(); len(actions) != 0 {
		t.Fatalf("dry_run 不得写审计: %v", actions)
	}
}

func TestCreateAgentRolloutReturnsEnvelope(t *testing.T) {
	created := inventory.AgentRollout{ID: "ro-1", TargetVersion: "0.5.0", Status: "active"}
	fake := &fakeRolloutAPI{detail: rollout.Detail{Rollout: created}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	body := `{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1}`
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK      bool                   `json:"ok"`
		Issues  []json.RawMessage      `json:"issues"`
		Preview any                    `json:"preview"`
		Rollout inventory.AgentRollout `json:"rollout"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if !resp.OK || resp.Issues == nil || len(resp.Issues) != 0 || resp.Preview != nil || resp.Rollout.ID != "ro-1" {
		t.Fatalf("正式创建响应 = %s", rec.Body.String())
	}
	if got := s.identity.(*fakeAuditStore).auditActions(); len(got) != 1 || got[0] != "agent.rollout.create" {
		t.Fatalf("audit = %v", got)
	}
}

func TestCreateAgentRolloutRejectsUnknownFieldsAndBadWaves(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{}, identity: &fakeAuditStore{}}
	cases := []string{
		`{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1,"bogus":1}`,
		`{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[],"failure_threshold":0.1}`,
		`{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":1.5}`,
		`{"target_version":"","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1}`,
	}
	for _, body := range cases {
		rec := httptest.NewRecorder()
		s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d, want 400", body, rec.Code)
		}
	}
	if len(s.rollouts.(*fakeRolloutAPI).createIn) != 0 {
		t.Fatal("非法请求不得调用服务")
	}
}

func TestPauseAgentRolloutRequiresReasonAndWritesAudit(t *testing.T) {
	fake := &fakeRolloutAPI{detail: rollout.Detail{Rollout: inventory.AgentRollout{ID: "ro-1"}}}
	audits := &fakeAuditStore{}
	s := &server{rollouts: fake, identity: audits}
	rec := httptest.NewRecorder()
	s.handlePauseAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/pause", `{}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺少 reason status = %d, want 400", rec.Code)
	}
	rec = httptest.NewRecorder()
	s.handlePauseAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/pause", `{"reason":"失败率异常"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := audits.auditActions(); len(got) != 1 || got[0] != "agent.rollout.pause" {
		t.Fatalf("audit = %v, want [agent.rollout.pause]", got)
	}
}

func TestAgentRolloutNotFoundMapsTo404(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{err: rollout.ErrNotFound}, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleGetAgentRollout(rec, rolloutHTTPRequest(http.MethodGet, "/api/v1/agent-rollouts/ro-1", "", identity.RoleViewer))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestAgentRolloutConflictMapsTo409(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{err: rollout.ErrConflict}, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleStartAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/start", "", identity.RoleSecurityAdmin))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
}

func TestAgentRolloutWriteRequiresEndpointsUpdate(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{}, identity: &fakeAuditStore{}}
	handler := s.requirePermission(identity.PermEndpointsUpdate, http.HandlerFunc(s.handleCreateAgentRollout))
	body := `{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1}`
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleViewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestListAgentRolloutTargetsPassesFilters(t *testing.T) {
	fake := &fakeRolloutAPI{targets: []inventory.RolloutTarget{{ID: "t-1", Status: "failed"}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	req := rolloutHTTPRequest(http.MethodGet, "/api/v1/agent-rollouts/ro-1/targets?status=failed&os=darwin&limit=20", "", identity.RoleViewer)
	rec := httptest.NewRecorder()
	s.handleListAgentRolloutTargets(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []inventory.RolloutTarget `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Items) != 1 || resp.Items[0].ID != "t-1" {
		t.Fatalf("resp = %+v, err = %v", resp, err)
	}
}
```

- [ ] 2. 运行确认红灯：`go test ./backend/internal/transport/http/ -run TestAgentRollout -v`（编译失败：`s.rollouts`、handler 未定义）。

- [ ] 3. 新建 `agent_rollouts.go`（请求/响应 DTO、校验、列表/创建/详情/targets、错误映射）：

```go
package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// rolloutAPI is the HTTP-facing rollout surface. *rollout.Service implements it.
type rolloutAPI interface {
	Create(ctx context.Context, orgID string, in rollout.CreateInput) (inventory.AgentRollout, rollout.PreflightReport, error)
	List(ctx context.Context, orgID, status, cursor string, limit int) ([]inventory.AgentRollout, string, error)
	Get(ctx context.Context, orgID, rolloutID string) (rollout.Detail, error)
	ListTargets(ctx context.Context, orgID, rolloutID, status, osName, cursor string, limit int) ([]inventory.RolloutTarget, string, error)
	Start(ctx context.Context, orgID, rolloutID, actorID string) (rollout.Detail, error)
	Promote(ctx context.Context, orgID, rolloutID, actorID string) (rollout.Detail, error)
	Pause(ctx context.Context, orgID, rolloutID, actorID, reason string) (rollout.Detail, error)
	Resume(ctx context.Context, orgID, rolloutID, actorID string) (rollout.Detail, error)
	Abort(ctx context.Context, orgID, rolloutID, actorID, reason string) (rollout.Detail, error)
}

type rolloutScopeDTO struct {
	Type     string   `json:"type"`
	GroupIDs []string `json:"group_ids"`
}

type rolloutWaveSpecDTO struct {
	Percent float64 `json:"percent"`
}

type rolloutCreateRequest struct {
	TargetVersion    string               `json:"target_version"`
	Scope            rolloutScopeDTO      `json:"scope"`
	Waves            []rolloutWaveSpecDTO `json:"waves"`
	FailureThreshold float64              `json:"failure_threshold"`
	AutoAdvance      bool                 `json:"auto_advance"`
	WindowStart      string               `json:"window_start"`
	WindowEnd        string               `json:"window_end"`
	RollbackVersion  string               `json:"rollback_version"`
	DryRun           bool                 `json:"dry_run"`
}

type rolloutIssueDTO struct {
	Code        string   `json:"code"`
	Message     string   `json:"message"`
	EndpointIDs []string `json:"endpoint_ids,omitempty"`
}

type rolloutPreviewDTO struct {
	Total     int                   `json:"total"`
	ByOS      map[string]int        `json:"by_os"`
	ByArch    map[string]int        `json:"by_arch"`
	ByVersion map[string]int        `json:"by_version"`
	Waves     []rollout.WavePreview `json:"waves"`
}

type agentRolloutDetailDTO struct {
	Rollout      inventory.AgentRollout `json:"rollout"`
	Waves        []inventory.RolloutWave `json:"waves"`
	TargetCounts map[string]int          `json:"target_counts"`
}

// validate works on the DTO so a request cannot reach the domain with a
// partially defaulted shape. Waves must be non-empty and percentages positive.
func (req rolloutCreateRequest) validate() string {
	if strings.TrimSpace(req.TargetVersion) == "" {
		return "缺少 target_version"
	}
	if req.Scope.Type != "group" || len(req.Scope.GroupIDs) == 0 {
		return "scope 必须是 group 且至少包含一个 group_id"
	}
	if len(req.Waves) == 0 {
		return "waves 不能为空"
	}
	for _, w := range req.Waves {
		if w.Percent <= 0 || w.Percent > 100 {
			return "waves.percent 必须在 (0,100] 之间"
		}
	}
	if req.FailureThreshold < 0 || req.FailureThreshold > 1 {
		return "failure_threshold 必须在 [0,1] 之间"
	}
	if req.WindowStart != "" && req.WindowEnd != "" {
		start, err1 := time.Parse(time.RFC3339, req.WindowStart)
		end, err2 := time.Parse(time.RFC3339, req.WindowEnd)
		if err1 != nil || err2 != nil || !end.After(start) {
			return "window_end 必须晚于 window_start（RFC 3339）"
		}
	}
	return ""
}

func (req rolloutCreateRequest) toInput(actorID string) rollout.CreateInput {
	in := rollout.CreateInput{
		TargetVersion:    strings.TrimSpace(req.TargetVersion),
		Scope:            rollout.Scope{Type: req.Scope.Type, GroupIDs: append([]string(nil), req.Scope.GroupIDs...)},
		FailureThreshold: req.FailureThreshold,
		AutoAdvance:      req.AutoAdvance,
		RollbackVersion:  strings.TrimSpace(req.RollbackVersion),
		DryRun:           req.DryRun,
		ActorID:          actorID,
	}
	for _, w := range req.Waves {
		in.Waves = append(in.Waves, rollout.WaveSpec{Percent: w.Percent})
	}
	if req.WindowStart != "" {
		if start, err := time.Parse(time.RFC3339, req.WindowStart); err == nil {
			in.WindowStart = &start
		}
	}
	if req.WindowEnd != "" {
		if end, err := time.Parse(time.RFC3339, req.WindowEnd); err == nil {
			in.WindowEnd = &end
		}
	}
	return in
}

func previewDTO(report rollout.PreflightReport) rolloutPreviewDTO {
	return rolloutPreviewDTO{
		Total: report.Total, ByOS: report.ByOS, ByArch: report.ByArch,
		ByVersion: report.ByVersion, Waves: report.Waves,
	}
}

// issuesDTO always returns a non-nil slice so the console can render "[]"
// instead of branching on null.
func issuesDTO(issues []rollout.PreflightIssue) []rolloutIssueDTO {
	out := make([]rolloutIssueDTO, 0, len(issues))
	for _, issue := range issues {
		out = append(out, rolloutIssueDTO{Code: issue.Code, Message: issue.Message, EndpointIDs: issue.EndpointIDs})
	}
	return out
}

func detailDTO(detail rollout.Detail) agentRolloutDetailDTO {
	return agentRolloutDetailDTO{Rollout: detail.Rollout, Waves: detail.Waves, TargetCounts: detail.TargetCounts}
}

func writeErrorWithDetails(w http.ResponseWriter, r *http.Request, status int, code, message string, details map[string]any) {
	writeJSON(w, status, errorBody{Code: code, Message: message, RequestID: requestIDFrom(r.Context()), Details: details})
}

// writeRolloutError maps domain sentinels to the frozen API error codes.
func (s *server) writeRolloutError(w http.ResponseWriter, r *http.Request, err error) {
	var preflight *rollout.PreflightError
	switch {
	case errors.As(err, &preflight):
		writeErrorWithDetails(w, r, http.StatusBadRequest, "rollout_preflight_failed", "升级计划预检失败",
			map[string]any{"issues": issuesDTO(preflight.Issues)})
	case errors.Is(err, rollout.ErrDuplicate):
		writeError(w, r, http.StatusConflict, "duplicate_rollout", err.Error())
	case errors.Is(err, rollout.ErrConflict):
		writeError(w, r, http.StatusConflict, "rollout_conflict", err.Error())
	case errors.Is(err, rollout.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "升级计划不存在")
	default:
		s.logger.Error("升级计划操作失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "升级计划操作失败")
	}
}

func (s *server) handleCreateAgentRollout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req rolloutCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if msg := req.validate(); msg != "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	created, report, err := s.rollouts.Create(r.Context(), p.User.OrganizationID, req.toInput(p.User.ID))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	if req.DryRun {
		// Preview contract shared with the console: {ok, issues, preview}.
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      len(report.Issues) == 0,
			"issues":  issuesDTO(report.Issues),
			"preview": previewDTO(report),
		})
		return
	}
	s.recordAudit(r, "agent.rollout.create", "agent_rollout", created.ID, "success", map[string]any{
		"target_version": created.TargetVersion,
		"waves":          len(req.Waves),
		"auto_advance":   req.AutoAdvance,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":      true,
		"issues":  []rolloutIssueDTO{},
		"preview": nil,
		"rollout": created,
	})
}

func (s *server) handleListAgentRollouts(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	items, next, err := s.rollouts.List(r.Context(), p.User.OrganizationID,
		strings.TrimSpace(q.Get("status")), strings.TrimSpace(q.Get("cursor")), parseLimit(r))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	if items == nil {
		items = []inventory.AgentRollout{}
	}
	writeList(w, items, next)
}

func (s *server) handleGetAgentRollout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	detail, err := s.rollouts.Get(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detailDTO(detail))
}

func (s *server) handleListAgentRolloutTargets(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	items, next, err := s.rollouts.ListTargets(r.Context(), p.User.OrganizationID, r.PathValue("id"),
		strings.TrimSpace(q.Get("status")), strings.TrimSpace(q.Get("os")),
		strings.TrimSpace(q.Get("cursor")), parseLimit(r))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	if items == nil {
		items = []inventory.RolloutTarget{}
	}
	writeList(w, items, next)
}
```

- [ ] 4. 新建 `agent_rollout_actions.go`：

```go
package httptransport

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

type rolloutActionRequest struct {
	Reason string `json:"reason"`
}

// decodeRolloutAction accepts an empty body for start/promote/resume and a
// reason-only body for pause/abort/rollback.
func decodeRolloutAction(w http.ResponseWriter, r *http.Request) (rolloutActionRequest, bool) {
	var req rolloutActionRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return req, false
	}
	return req, true
}

func (s *server) handleStartAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "start", false)
}

func (s *server) handlePromoteAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "promote", false)
}

func (s *server) handlePauseAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "pause", true)
}

func (s *server) handleResumeAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "resume", false)
}

func (s *server) handleAbortAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "abort", true)
}

func (s *server) handleRollbackAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "rollback", true)
}

// runRolloutAction dispatches one explicit state action. Rollback is Create
// with RollbackOf, so it never mutates the original plan.
func (s *server) runRolloutAction(w http.ResponseWriter, r *http.Request, action string, reasonRequired bool) {
	p, _ := principalFrom(r.Context())
	req, ok := decodeRolloutAction(w, r)
	if !ok {
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reasonRequired && reason == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 reason")
		return
	}
	orgID, rolloutID := p.User.OrganizationID, r.PathValue("id")
	var (
		detail interface{}
		err    error
	)
	switch action {
	case "start":
		detail, err = s.rollouts.Start(r.Context(), orgID, rolloutID, p.User.ID)
	case "promote":
		detail, err = s.rollouts.Promote(r.Context(), orgID, rolloutID, p.User.ID)
	case "pause":
		detail, err = s.rollouts.Pause(r.Context(), orgID, rolloutID, p.User.ID, reason)
	case "resume":
		detail, err = s.rollouts.Resume(r.Context(), orgID, rolloutID, p.User.ID)
	case "abort":
		detail, err = s.rollouts.Abort(r.Context(), orgID, rolloutID, p.User.ID, reason)
	case "rollback":
		var created inventory.AgentRollout
		created, _, err = s.rollouts.Create(r.Context(), orgID, rollout.CreateInput{
			RollbackOf: rolloutID, ActorID: p.User.ID,
		})
		detail = map[string]any{"rollout": created}
	}
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	diff := map[string]any{"action": action}
	if reason != "" {
		diff["reason"] = reason
	}
	s.recordAudit(r, "agent.rollout."+action, "agent_rollout", rolloutID, "success", diff)
	writeJSON(w, http.StatusOK, detail)
}
```

（`runRolloutAction` 中 `detail interface{}` 可按实际分支拆成两个小函数以减少类型断言；若文件接近 500 行按此拆分。`parseLimit` 复用 HTTP 层既有实现。）

- [ ] 5. `router.go`：`Options` 增加 `Rollouts rolloutAPI`，`server` 增加 `rollouts rolloutAPI`，并注册路由：

```go
	// Agent upgrade rollouts: manual wave-based rollout of a signed release.
	if opts.Rollouts != nil {
		mux.Handle("GET /api/v1/agent-rollouts", s.wrap(s.handleListAgentRollouts, identity.PermEndpointsRead))
		mux.Handle("POST /api/v1/agent-rollouts", s.wrap(s.handleCreateAgentRollout, identity.PermEndpointsUpdate))
		mux.Handle("GET /api/v1/agent-rollouts/{id}", s.wrap(s.handleGetAgentRollout, identity.PermEndpointsRead))
		mux.Handle("GET /api/v1/agent-rollouts/{id}/targets", s.wrap(s.handleListAgentRolloutTargets, identity.PermEndpointsRead))
		mux.Handle("POST /api/v1/agent-rollouts/{id}/start", s.wrap(s.handleStartAgentRollout, identity.PermEndpointsUpdate))
		mux.Handle("POST /api/v1/agent-rollouts/{id}/promote", s.wrap(s.handlePromoteAgentRollout, identity.PermEndpointsUpdate))
		mux.Handle("POST /api/v1/agent-rollouts/{id}/pause", s.wrap(s.handlePauseAgentRollout, identity.PermEndpointsUpdate))
		mux.Handle("POST /api/v1/agent-rollouts/{id}/resume", s.wrap(s.handleResumeAgentRollout, identity.PermEndpointsUpdate))
		mux.Handle("POST /api/v1/agent-rollouts/{id}/abort", s.wrap(s.handleAbortAgentRollout, identity.PermEndpointsUpdate))
		mux.Handle("POST /api/v1/agent-rollouts/{id}/rollback", s.wrap(s.handleRollbackAgentRollout, identity.PermEndpointsUpdate))
	}
```

- [ ] 6. 更新 `api/openapi/axivow.yaml`（按现有结构：`tags` 增加 `agent-rollouts`，paths 放在 `/agent-releases` 之后，schemas 放在 `Endpoint` 附近）。示例 path：

```yaml
  /agent-rollouts:
    get:
      operationId: listAgentRollouts
      summary: List agent upgrade rollouts
      tags: [agent-rollouts]
      x-permission: endpoints:read
      parameters:
        - { name: status, in: query, schema: { type: string } }
        - { name: cursor, in: query, schema: { type: string } }
        - { name: limit, in: query, schema: { type: integer, minimum: 1, maximum: 100 } }
      responses:
        '200':
          description: Cursor-paged rollouts
          content:
            application/json:
              schema:
                type: object
                properties:
                  items: { type: array, items: { $ref: '#/components/schemas/AgentRollout' } }
                  next_cursor: { type: [string, 'null'] }
        '401': { $ref: '#/components/responses/Unauthorized' }
        '403': { $ref: '#/components/responses/Forbidden' }
    post:
      operationId: createAgentRollout
      summary: Create an upgrade rollout (dry_run returns the preflight preview only)
      tags: [agent-rollouts]
      x-permission: endpoints:update
      parameters:
        - $ref: '#/components/parameters/CsrfHeader'
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: '#/components/schemas/AgentRolloutCreateRequest' }
      responses:
        '201':
          description: Rollout created; targets are snapshotted and start is explicit
          content:
            application/json:
              schema:
                type: object
                required: [ok, issues, preview, rollout]
                properties:
                  ok: { type: boolean, const: true }
                  issues: { type: array, maxItems: 0, items: { $ref: '#/components/schemas/AgentRolloutPreflightIssue' } }
                  preview: { type: 'null' }
                  rollout: { $ref: '#/components/schemas/AgentRollout' }
        '200':
          description: dry_run preflight preview (ok = no issues)
          content:
            application/json:
              schema:
                type: object
                required: [ok, issues, preview]
                properties:
                  ok: { type: boolean }
                  issues:
                    type: array
                    items: { $ref: '#/components/schemas/AgentRolloutPreflightIssue' }
                  preview: { $ref: '#/components/schemas/AgentRolloutPreview' }
        '400':
          description: Invalid request or rollout_preflight_failed (details.issues)
          content:
            application/json:
              schema: { $ref: '#/components/schemas/Error' }
        '409':
          description: duplicate_rollout or rollout_conflict
          content:
            application/json:
              schema: { $ref: '#/components/schemas/Error' }
```

其余 8 条 path（`/{id}`、`/{id}/targets`、`/{id}/{start|promote|pause|resume|abort|rollback}`）按同一模板补齐，全部标注 `x-permission`；新增 schemas：`AgentRollout`、`AgentRolloutWave`、`AgentRolloutTarget`、`AgentRolloutDetail`、`AgentRolloutCreateRequest`、`AgentRolloutScope`、`AgentRolloutWaveSpec`、`AgentRolloutPreview`、`AgentRolloutPreflightIssue`、`AgentRolloutActionRequest`。字段与 `inventory.*` json tag 一致；状态枚举写成 `enum` 并在 description 标明「verified 只能由心跳版本匹配产生」；创建响应统一 `{ok, issues, preview, rollout}` 信封（dry_run 无 rollout）。

- [ ] 7. 运行：`go test ./backend/internal/transport/http/ -run TestAgentRollout -v`（全绿），再跑 `go test ./backend/internal/transport/http/`（既有路由测试不回归）。

- [ ] 8. OpenAPI 校验：`npx --yes @redocly/cli@latest lint api/openapi/axivow.yaml`（新增 path/schema 必须无 error）。

- [ ] 9. `gofmt -l backend/internal/transport/http` 无输出；`go vet ./backend/internal/transport/http/` 通过。

- [ ] 10. 提交：`git commit -m "feat(http): agent rollout management API with preflight errors and audit"`（契约文件由契约负责人确认后同 commit 或独立 commit）。

---

### Task 8A: 端点列表返回 `target_agent_version`（Task 8 子任务，Part 4 契约）

背景：Part 4 端点页「目标版本」列的唯一数据来源是 `GET /api/v1/endpoints` 每行的可选字段 `target_agent_version`。该字段表示端点当前非终态升级计划的目标版本；无进行中计划时为空串。不是新路由、不是新权限（沿用 `endpoints:read`），也不做运行时推断——只从 Part 1 的 `agent_rollouts`/`agent_rollout_targets` 读取。

**Files**

- `backend/internal/inventory/endpoint.go`（`Endpoint` 增加字段）
- `backend/internal/storage/postgres/endpoints.go`（`endpointSelect`、`scanEndpoint`）
- `backend/internal/storage/postgres/endpoints_target_version_test.go`（新建）
- `backend/internal/transport/http/endpoints_target_version_test.go`（新建；handler 直接序列化 `inventory.Endpoint`，无需新增 DTO 文件，但 JSON 契约必须有测试钉住）
- `api/openapi/axivow.yaml`（`Endpoint` schema 增加属性；共享单写文件）

**Interfaces**

```go
// inventory.Endpoint
	// TargetAgentVersion is the target version of this endpoint's current
	// non-terminal upgrade plan target. Empty when no plan is in progress; it
	// is never inferred from the running version.
	TargetAgentVersion string `json:"target_agent_version"`
```

SQL 语义（`endpointSelect` 追加 lateral join）：

```sql
LEFT JOIN LATERAL (
    SELECT r.target_version
    FROM agent_rollout_targets t
    JOIN agent_rollouts r ON r.id = t.rollout_id
    WHERE t.endpoint_id = e.id
      AND t.status IN ('pending','offered','acknowledged','downloading','applying','restarted')
      AND r.status IN ('active','paused')
    ORDER BY t.updated_at DESC, t.id DESC
    LIMIT 1
) tv ON true
```

- 非终态 target = 排除 `verified|failed|rolled_back|skipped`（与 spec 状态机一致：只有 `verified` 计入成功，失败/跳过已结束）。
- 计划状态限定 `active|paused`；`completed|aborted|rolled_back` 的计划不再展示目标版本。
- `UNIQUE (rollout_id, endpoint_id)` 与「一个端点同一时间最多属于一个非终态 target」不变量使 `LIMIT 1` 结果确定；`ORDER BY t.updated_at DESC, t.id DESC` 仅作并发异常时的稳定兜底。
- `CountEndpoints` 不参与该 join，不受影响。

**TDD 步骤**

- [ ] 1. 写失败测试 `backend/internal/storage/postgres/endpoints_target_version_test.go`：

```go
package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func enrollTargetVersionEndpoint(t *testing.T, store *Store, orgID, hostname, tokenHash string) string {
	t.Helper()
	ctx := context.Background()
	codeHash := "code-" + hostname
	if _, err := store.CreateEnrollmentToken(ctx, orgID, codeHash, "darwin", nil, time.Now().Add(time.Hour), ""); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	ep, err := store.EnrollAgent(ctx, orgID, codeHash, inventory.AgentEnrollment{
		Hostname: hostname, OS: "darwin", Architecture: "arm64",
		AgentVersion: "0.4.1", InstallationID: "inst-" + hostname, TokenHash: tokenHash,
	})
	if err != nil {
		t.Fatalf("EnrollAgent: %v", err)
	}
	return ep.ID
}

func seedRolloutTargetRow(t *testing.T, store *Store, orgID, endpointID, targetVersion, targetStatus, rolloutStatus string) {
	t.Helper()
	ctx := context.Background()
	var rolloutID, waveID string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO agent_rollouts (organization_id, target_version, status, scope, failure_threshold)
VALUES ($1, $2, $3, '{"type":"group","group_ids":[]}'::jsonb, 0.1)
RETURNING id`, orgID, targetVersion, rolloutStatus).Scan(&rolloutID); err != nil {
		t.Fatalf("插入 rollout: %v", err)
	}
	if err := store.pool.QueryRow(ctx, `
INSERT INTO agent_rollout_waves (rollout_id, seq, percent, status)
VALUES ($1, 1, 100, 'active') RETURNING id`, rolloutID).Scan(&waveID); err != nil {
		t.Fatalf("插入 wave: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO agent_rollout_targets (rollout_id, wave_id, endpoint_id, os, arch, from_version, status)
VALUES ($1, $2, $3, 'darwin', 'arm64', '0.4.1', $4)`,
		rolloutID, waveID, endpointID, targetStatus); err != nil {
		t.Fatalf("插入 target: %v", err)
	}
}

func TestEndpointsExposeTargetAgentVersion(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	inProgress := enrollTargetVersionEndpoint(t, store, orgID, "host-in-progress", "tok-1")
	enrollTargetVersionEndpoint(t, store, orgID, "host-idle", "tok-2")
	finished := enrollTargetVersionEndpoint(t, store, orgID, "host-finished", "tok-3")

	seedRolloutTargetRow(t, store, orgID, inProgress, "0.5.0", "restarted", "active")
	seedRolloutTargetRow(t, store, orgID, finished, "0.5.0", "verified", "completed")

	endpoints, _, err := store.ListEndpoints(ctx, orgID, "", 50, inventory.EndpointFilter{})
	if err != nil {
		t.Fatalf("ListEndpoints: %v", err)
	}
	got := map[string]string{}
	for _, ep := range endpoints {
		got[ep.Hostname] = ep.TargetAgentVersion
	}
	if got["host-in-progress"] != "0.5.0" {
		t.Fatalf("restarted target 应暴露目标版本，got %q", got["host-in-progress"])
	}
	if got["host-idle"] != "" || got["host-finished"] != "" {
		t.Fatalf("无进行中计划或计划终态时必须为空串: %v", got)
	}
	ep, err := store.GetEndpoint(ctx, orgID, inProgress)
	if err != nil || ep.TargetAgentVersion != "0.5.0" {
		t.Fatalf("GetEndpoint target_agent_version = %q, err = %v", ep.TargetAgentVersion, err)
	}
}
```

- [ ] 2. 运行确认红灯：`go test ./backend/internal/storage/postgres/ -run TestEndpointsExposeTargetAgentVersion -v`（编译失败：`TargetAgentVersion` 未定义；若 Part 1 迁移尚未合入，首次运行会因表不存在失败，这是预期的前置依赖）。此测试会 DROP 并重建 `axivow_test.public`，必须与并行存储测试串行执行。

- [ ] 3. 实现 `inventory.Endpoint` 字段（json tag 即 HTTP 契约）：

```go
	// TargetAgentVersion is the target version of this endpoint's current
	// non-terminal upgrade plan target. Empty when no plan is in progress.
	TargetAgentVersion string `json:"target_agent_version"`
```

- [ ] 4. 修改 `backend/internal/storage/postgres/endpoints.go`：`endpointSelect` 增加 `COALESCE(tv.target_version, '')` 列与上面的 lateral join，`scanEndpoint` 末尾追加 `&e.TargetAgentVersion`：

```go
const endpointSelect = `
SELECT e.id, e.organization_id, e.hostname, e.os, e.architecture, e.group_id, e.status,
       e.policy_version, e.spool_depth, e.last_heartbeat_at, e.last_seen_at, e.created_at, e.capabilities,
       COALESCE(i.installation_id, ''), COALESCE(i.agent_version, ''), COALESCE(tv.target_version, '')
FROM endpoints e
LEFT JOIN LATERAL (
    SELECT installation_id, agent_version
    FROM agent_installations
    WHERE endpoint_id = e.id
    ORDER BY created_at DESC
    LIMIT 1
) i ON true
LEFT JOIN LATERAL (
    SELECT r.target_version
    FROM agent_rollout_targets t
    JOIN agent_rollouts r ON r.id = t.rollout_id
    WHERE t.endpoint_id = e.id
      AND t.status IN ('pending','offered','acknowledged','downloading','applying','restarted')
      AND r.status IN ('active','paused')
    ORDER BY t.updated_at DESC, t.id DESC
    LIMIT 1
) tv ON true`
```

```go
	err := row.Scan(
		&e.ID, &e.OrganizationID, &e.Hostname, &e.OS, &e.Architecture, &e.GroupID,
		&e.Status, &e.PolicyVersion, &e.SpoolDepth, &e.LastHeartbeatAt, &e.LastSeenAt, &e.CreatedAt, &caps,
		&e.InstallationID, &e.AgentVersion, &e.TargetAgentVersion,
	)
```

- [ ] 5. 运行：`go test ./backend/internal/storage/postgres/ -run TestEndpointsExposeTargetAgentVersion -v` 全绿；再串行跑 `go test ./backend/internal/storage/postgres/ -run 'TestEnroll|TestEndpoints' -v` 确认既有端点/注册用例不回归。

- [ ] 6. 写并运行 HTTP JSON 契约测试 `backend/internal/transport/http/endpoints_target_version_test.go`：

```go
package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type targetVersionInventory struct {
	inventory.Store
	endpoints []inventory.Endpoint
}

func (f *targetVersionInventory) ListEndpoints(context.Context, string, string, int, inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	return f.endpoints, "", nil
}

func (f *targetVersionInventory) CountEndpoints(context.Context, string, inventory.EndpointFilter) (int, error) {
	return len(f.endpoints), nil
}

func TestListEndpointsExposesTargetAgentVersionJSON(t *testing.T) {
	s := &server{inventory: &targetVersionInventory{endpoints: []inventory.Endpoint{
		{ID: "ep-1", Hostname: "host-a", TargetAgentVersion: "0.5.0"},
		{ID: "ep-2", Hostname: "host-b"},
	}}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints", nil)
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: identity.RoleViewer}}
	rec := httptest.NewRecorder()
	s.handleListEndpoints(rec, req.WithContext(withPrincipal(req.Context(), p)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []struct {
			Hostname           string `json:"hostname"`
			TargetAgentVersion string `json:"target_agent_version"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if len(resp.Items) != 2 || resp.Items[0].TargetAgentVersion != "0.5.0" || resp.Items[1].TargetAgentVersion != "" {
		t.Fatalf("items = %+v", resp.Items)
	}
}
```

- [ ] 7. 运行：`go test ./backend/internal/transport/http/ -run TestListEndpointsExposesTargetAgentVersionJSON -v`。

- [ ] 8. `api/openapi/axivow.yaml` 的 `Endpoint` schema 增加（放在 `agent_version` 附近）：

```yaml
        target_agent_version:
          type: string
          description: 当前非终态升级计划的目标版本；无进行中计划或计划已结束时为空串。不是运行时推断值。
```

校验：`npx --yes @redocly/cli@latest lint api/openapi/axivow.yaml`。

- [ ] 9. `gofmt -l backend/internal/inventory backend/internal/storage/postgres backend/internal/transport/http` 无输出；`go vet ./backend/internal/inventory/ ./backend/internal/storage/postgres/ ./backend/internal/transport/http/` 通过。

- [ ] 10. 提交：`git commit -m "feat(endpoints): expose rollout target_agent_version on endpoint listings"`。

---

### Task 9: 集成测试：fake Agent 走 gRPC 完成闭环

**Files**

- `test/integration/agent_rollout_e2e_test.go`（新建；只在 `test/integration` 包内，不触碰 Agent 本机环境）

**环境与依赖**

- 本地 PostgreSQL，测试库 `axivow_test`（用户 `axivow`，密码 `axivow_local_dev`，与 `backend/internal/storage/postgres/testutil_test.go` 一致）；测试启动时 `DROP SCHEMA public CASCADE; CREATE SCHEMA public;` 后跑 goose 迁移。该库与存储层单测共享，必须串行执行（不要与 `go test ./backend/internal/storage/postgres/` 并行）。
- 测试不下载制品、不安装 Agent、不改系统服务；Fake Agent 只实现 gRPC 客户端协议。
- 前置：Part 1 的 `rollout.NewService(store, releaseDir)`（或等价构造，见 Part 1 接口假设）与 `inventory.AgentRelease.MinSourceVersion`。

**TDD 步骤**

- [ ] 1. 写完整测试文件（三个子测试：成功闭环、失败、回滚）。核心骨架：

```go
package integration

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"log/slog"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
	"github.com/UzJu/Axivow/backend/internal/transport/agentgrpc"
)

const rolloutE2EOrgID = "00000000-0000-4000-8000-0000000000e2"

func rolloutE2EConfig() postgres.Config {
	return postgres.Config{
		Host: "127.0.0.1", Port: 5432, Database: "axivow_test",
		User: "axivow", Password: "axivow_local_dev", SSLMode: "disable",
	}
}

func newRolloutE2EStore(t *testing.T) (*postgres.Store, *sql.DB) {
	t.Helper()
	cfg := rolloutE2EConfig()
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	if err := postgres.Migrate(cfg, "../../backend/migrations"); err != nil {
		t.Fatalf("迁移测试库: %v", err)
	}
	store, err := postgres.New(context.Background(), cfg)
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	t.Cleanup(store.Close)
	return store, db
}

func writeRolloutReleaseIndex(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	index := `releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "sha-0.5.0"
    signing_identity: "e2e"
    min_agent_version: "0.4.0"
    min_source_version: "0.4.0"
    mods_bundle_sha256: ""
    release_notes: ""
  - version: "0.4.6"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.4.6-darwin-arm64.tar.gz
    file_sha256: "sha-0.4.6"
    signing_identity: "e2e"
    min_agent_version: "0.4.0"
    min_source_version: "0.4.0"
    mods_bundle_sha256: ""
    release_notes: ""
`
	if err := os.WriteFile(filepath.Join(dir, "release-index.yaml"), []byte(index), 0o600); err != nil {
		t.Fatalf("写入 release-index: %v", err)
	}
	return dir
}

func seedRolloutEndpoint(t *testing.T, store *postgres.Store, db *sql.DB, hostname, agentVersion, bearerToken string) (endpointID, groupID string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT INTO organizations (id, name) VALUES ($1, 'e2e') ON CONFLICT DO NOTHING`, rolloutE2EOrgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	group, err := store.CreateEndpointGroup(ctx, rolloutE2EOrgID, inventory.EndpointGroupCreate{Name: "wave-1"})
	if err != nil {
		t.Fatalf("CreateEndpointGroup: %v", err)
	}
	codeHash := "enroll-" + group.ID + "-" + hostname
	if _, err := store.CreateEnrollmentToken(ctx, rolloutE2EOrgID, codeHash, "darwin", &group.ID, time.Now().Add(time.Hour), ""); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	endpoint, err := store.EnrollAgent(ctx, rolloutE2EOrgID, codeHash, inventory.AgentEnrollment{
		Hostname: hostname, OS: "darwin", Architecture: "arm64", AgentVersion: agentVersion,
		InstallationID: "inst-" + hostname, TokenHash: identity.HashToken(bearerToken),
	})
	if err != nil {
		t.Fatalf("EnrollAgent: %v", err)
	}
	if err := store.SetEndpointCapabilities(ctx, rolloutE2EOrgID, endpoint.ID, []inventory.Capability{
		{Capability: "agent:upgrade_offer_v2", State: "supported"},
	}); err != nil {
		t.Fatalf("SetEndpointCapabilities: %v", err)
	}
	return endpoint.ID, group.ID
}

// startRolloutControlPlane 启动带真实存储与 rollout 服务的 gRPC 服务端。
func startRolloutControlPlane(t *testing.T, store *postgres.Store, svc *rollout.Service, signer agentgrpc.PolicySigner, releaseDir string) (*grpc.ClientConn, func()) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	control := agentgrpc.NewServer(logger, store, store, store, store, signer,
		agentgrpc.WithAgentReleasesDir(releaseDir),
		agentgrpc.WithRolloutTracking(svc))
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(grpc.ChainStreamInterceptor(control.StreamInterceptor))
	agentv1.RegisterAgentControlServiceServer(srv, control)
	go func() { _ = srv.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	return conn, func() { conn.Close(); srv.Stop(); lis.Close() }
}

func connectRolloutAgent(t *testing.T, conn *grpc.ClientConn, token, installationID, agentVersion string) agentv1.AgentControlService_ConnectClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	stream, err := agentv1.NewAgentControlServiceClient(conn).Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{
		InstallationId: installationID, Os: "darwin", Architecture: "arm64", AgentVersion: agentVersion,
	}}}); err != nil {
		t.Fatalf("发送 Hello: %v", err)
	}
	if _, err := stream.Recv(); err != nil { // AgentWelcome
		t.Fatalf("接收 Welcome: %v", err)
	}
	return stream
}

func recvUpgradeOffer(t *testing.T, stream agentv1.AgentControlService_ConnectClient, jobID string) *agentv1.UpgradeOffer {
	t.Helper()
	for {
		msg, err := stream.Recv()
		if err != nil {
			t.Fatalf("等待 UpgradeOffer(%s) 失败: %v", jobID, err)
		}
		if offer := msg.GetUpgradeOffer(); offer != nil && offer.JobId == jobID {
			return offer
		}
	}
}

func sendUpgradeResult(t *testing.T, stream agentv1.AgentControlService_ConnectClient, result *agentv1.UpgradeResult) {
	t.Helper()
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: result}}); err != nil {
		t.Fatalf("发送 UpgradeResult: %v", err)
	}
}

func waitTargetStatus(t *testing.T, svc *rollout.Service, rolloutID, endpointID, want string) inventory.RolloutTarget {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		targets, _, err := svc.ListTargets(context.Background(), rolloutE2EOrgID, rolloutID, "", "", "", 100)
		if err != nil {
			t.Fatalf("ListTargets: %v", err)
		}
		for _, target := range targets {
			if target.EndpointID != endpointID {
				continue
			}
			if target.Status == want {
				return target
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("endpoint %s target 未达到 %s", endpointID, want)
	return inventory.RolloutTarget{}
}

func waitEndpointStatus(t *testing.T, store *postgres.Store, endpointID string, want inventory.EndpointStatus) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ep, err := store.GetEndpoint(context.Background(), rolloutE2EOrgID, endpointID)
		if err != nil {
			t.Fatalf("GetEndpoint: %v", err)
		}
		if ep.Status == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("endpoint %s 未达到状态 %s", endpointID, want)
}

func TestAgentRolloutE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过需要测试库的端到端用例")
	}
	store, db := newRolloutE2EStore(t)
	releaseDir := writeRolloutReleaseIndex(t)
	keyPath := filepath.Join(t.TempDir(), "policy.key")
	signer, _, err := identity.LoadOrCreatePolicySigner(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreatePolicySigner: %v", err)
	}
	pub := mustPolicyPublicKey(t, signer.PublicKeyPEM())
	svc := rollout.NewService(store, releaseDir) // Part 1 构造方式见接口假设
	conn, stop := startRolloutControlPlane(t, store, svc, signer, releaseDir)
	t.Cleanup(stop)

	const version041 = "0.4.1"
	const version050 = "0.5.0"
	endpointA, groupA := seedRolloutEndpoint(t, store, db, "host-a", version041, "e2e-token-a")
	endpointB, groupB := seedRolloutEndpoint(t, store, db, "host-b", version041, "e2e-token-b")

	// --- 成功闭环：offer(v2) → ACK → SUCCEEDED → Hello 版本匹配 → verified
	plan, report, err := svc.Create(context.Background(), rolloutE2EOrgID, rollout.CreateInput{
		TargetVersion: version050, Scope: rollout.Scope{Type: "group", GroupIDs: []string{groupA}},
		Waves: []rollout.WaveSpec{{Percent: 100}}, FailureThreshold: 0.5,
	})
	if err != nil || len(report.Issues) != 0 {
		t.Fatalf("Create: %v, issues = %+v", err, report.Issues)
	}
	detail, err := svc.Start(context.Background(), rolloutE2EOrgID, plan.ID, "user-e2e")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	jobID := targetActionID(t, svc, plan.ID, endpointA)
	streamA := connectRolloutAgent(t, conn, "e2e-token-a", "inst-host-a", version041)
	offer := recvUpgradeOffer(t, streamA, jobID)
	if offer.Version != version050 || offer.MinSourceVersion != version041 || offer.RolloutId != plan.ID || offer.Rollback {
		t.Fatalf("offer = %+v", offer)
	}
	payload := []byte(fmt.Sprintf("axivow-upgrade-v2\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s",
		offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256, offer.DeadlineUnixNano,
		offer.JobId, offer.MinSourceVersion, offer.RolloutId, "0"))
	if !ed25519.Verify(pub, payload, offer.Signature) {
		t.Fatal("fake Agent 必须能验证 v2 offer 签名")
	}
	sendUpgradeResult(t, streamA, &agentv1.UpgradeResult{
		JobId: jobID, Stage: agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED,
	})
	waitTargetStatus(t, svc, plan.ID, endpointA, "acknowledged")
	sendUpgradeResult(t, streamA, &agentv1.UpgradeResult{
		JobId: jobID, Stage: agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
		ToVersion: version050, Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED,
	})
	waitTargetStatus(t, svc, plan.ID, endpointA, "restarted")
	waitEndpointStatus(t, store, endpointA, inventory.EndpointUpgrading)
	if _, _, err := svc.Get(context.Background(), rolloutE2EOrgID, plan.ID); err != nil {
		t.Fatalf("Get: %v", err)
	}
	_ = detail

	// Agent 重启后携带新版本重新连接：Hello 版本匹配把 restarted 升级为 verified。
	_ = streamA.CloseSend()
	streamA2 := connectRolloutAgent(t, conn, "e2e-token-a", "inst-host-a", version050)
	waitTargetStatus(t, svc, plan.ID, endpointA, "verified")
	waitEndpointStatus(t, store, endpointA, inventory.EndpointOnline)
	_ = streamA2

	// --- 失败路径
	planB, _, err := svc.Create(context.Background(), rolloutE2EOrgID, rollout.CreateInput{
		TargetVersion: version050, Scope: rollout.Scope{Type: "group", GroupIDs: []string{groupB}},
		Waves: []rollout.WaveSpec{{Percent: 100}}, FailureThreshold: 0.5, RollbackVersion: "0.4.6",
	})
	if err != nil {
		t.Fatalf("Create(B): %v", err)
	}
	if _, err := svc.Start(context.Background(), rolloutE2EOrgID, planB.ID, "user-e2e"); err != nil {
		t.Fatalf("Start(B): %v", err)
	}
	jobB := targetActionID(t, svc, planB.ID, endpointB)
	streamB := connectRolloutAgent(t, conn, "e2e-token-b", "inst-host-b", version041)
	offerB := recvUpgradeOffer(t, streamB, jobB)
	sendUpgradeResult(t, streamB, &agentv1.UpgradeResult{
		JobId: offerB.JobId, FromVersion: version041, ToVersion: version050,
		Stage: agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, Reason: "artifact digest mismatch",
	})
	failed := waitTargetStatus(t, svc, planB.ID, endpointB, "failed")
	if failed.ErrorCode != "upgrade_failed" || failed.ErrorDetail == "" {
		t.Fatalf("failed target = %+v", failed)
	}
	waitEndpointStatus(t, store, endpointB, inventory.EndpointUpgradeFailed)

	// --- 回滚路径：反向计划 + rollback=true offer + ROLLED_BACK 结果
	reverse, _, err := svc.Create(context.Background(), rolloutE2EOrgID, rollout.CreateInput{
		RollbackOf: planB.ID, ActorID: "user-e2e",
	})
	if err != nil {
		t.Fatalf("Create(rollback): %v", err)
	}
	if _, err := svc.Start(context.Background(), rolloutE2EOrgID, reverse.ID, "user-e2e"); err != nil {
		t.Fatalf("Start(rollback): %v", err)
	}
	jobR := targetActionID(t, svc, reverse.ID, endpointB)
	streamR := connectRolloutAgent(t, conn, "e2e-token-b", "inst-host-b", version041)
	offerR := recvUpgradeOffer(t, streamR, jobR)
	if offerR.Version != "0.4.6" || !offerR.Rollback {
		t.Fatalf("回滚 offer 必须 target 0.4.6 且 rollback=true: %+v", offerR)
	}
	sendUpgradeResult(t, streamR, &agentv1.UpgradeResult{
		JobId: jobR, Stage: agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, Reason: "agent local rollback",
	})
	waitTargetStatus(t, svc, reverse.ID, endpointB, "rolled_back")
	waitEndpointStatus(t, store, endpointB, inventory.EndpointRollback)
}

func targetActionID(t *testing.T, svc *rollout.Service, rolloutID, endpointID string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		targets, _, err := svc.ListTargets(context.Background(), rolloutE2EOrgID, rolloutID, "", "", "", 100)
		if err != nil {
			t.Fatalf("ListTargets: %v", err)
		}
		for _, target := range targets {
			if target.EndpointID == endpointID && target.ActionID != "" {
				return target.ActionID
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("endpoint %s 未物化 upgrade action", endpointID)
	return ""
}

func mustPolicyPublicKey(t *testing.T, pemBytes []byte) ed25519.PublicKey {
	t.Helper()
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatal("policy 公钥 PEM 解析失败")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		t.Fatal("policy 公钥不是 ed25519")
	}
	return pub
}
```

（文件顶部补 `"fmt"` import。Fake Agent 只处理 offer/result/heartbeat；`Recv` 会收到 PolicySnapshot，`recvUpgradeOffer` 忽略非 offer 帧。`Connect` 内 `deliverPending` 在 Hello 后立即执行，因此 `Start` 必须在连接前完成；`delay 50ms` 轮询上限 10s。）

- [ ] 2. 准备测试库（一次性，若已存在跳过）：

```bash
createdb -h 127.0.0.1 -U axivow axivow_test 2>/dev/null || true
```

- [ ] 3. 运行确认红灯（在实现完成前测试应因 `rollout.NewService`/`WithRolloutTracking` 或断言失败）：

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./test/integration -run TestAgentRolloutE2E -v -count=1
```

- [ ] 4. 实现前置（Task 6/7 已完成、Part 1 服务已可选）后复跑，全绿：

```bash
go test ./test/integration -run TestAgentRolloutE2E -v -count=1
```

- [ ] 5. 回归：`go test ./backend/internal/transport/... ./backend/internal/inventory/...` 与 `go vet ./test/integration/`。测试库被重置期间不要并行运行 `./backend/internal/storage/postgres/` 包测试。

- [ ] 6. `gofmt -l test/integration` 无输出。

- [ ] 7. 提交：`git commit -m "test(integration): agent rollout offer-result-heartbeat e2e over gRPC"`。

**验收对照（Task 9）**

| spec 阶段 | 断言 |
| --- | --- |
| 投递 | Fake Agent 收到 v2 offer，字段与 release index / rollout 一致，签名可验证 |
| 已投递 ≠ 成功 | target 依次 `acknowledged` → `restarted`，`upgrading` 端点状态不被当作成功 |
| 确认 | 重连 Hello 新版本后 `verified`，端点回到 `online` |
| 失败可见 | `FAILED` → target `failed` + `error_code/error_detail`，端点 `upgrade_failed` |
| 回滚 | 反向计划 offer `rollback=true`、版本为 rollback_version；`ROLLED_BACK` → target `rolled_back`，端点 `rollback` |
## Part 3：Agent 协议与端点执行（Tasks 10-11）

本部分覆盖设计文档 `docs/superpowers/specs/2026-11-22-agent-update-rollout-design.md` 第 7 节（Agent 协议变更）与第 4 节阶段 3（端点执行）中属于端点侧的 P1 交付：

- Task 10：`UpgradeOffer` 增加 v2 字段，新增能力 `agent:upgrade_offer_v2` 并在 Agent 能力上报中声明，运行 buf 重新生成 `api/gen`。
- Task 11：Agent 执行侧支持 v1/v2 载荷验签、`min_source_version` 校验、降级拒绝与 `rollback=true` 放行，失败原因统一使用错误码字符串。

范围边界：只改 `api/proto/`（契约源）、`api/gen/`（生成物）与 `agent/`。控制面投递侧（`backend/internal/transport/agentgrpc/delivery.go` 选择 v1/v2 载荷并签名）由 Backend 交付部分负责，本计划只定义 Agent 侧必须对齐的共享契约（见文末「与控制面的接口假设」）。`UpgradeResult` 不新增枚举，`Stage` 沿用现有 `UPGRADE_STAGE_*`，失败原因放 `reason`。

### 共享契约（两端必须逐字节一致）

v1 签名载荷（逐字节保持现状，老 Agent 兼容）：

```text
axivow-upgrade
<version>
<os>
<arch>
<artifact_sha256>
<deadline_unix_nano>
<job_id>
```

最后一行之后没有换行符。

v2 签名载荷：

```text
axivow-upgrade-v2
<version>
<os>
<arch>
<artifact_sha256>
<deadline_unix_nano>
<job_id>
<min_source_version>
<rollout_id>
<rollback>
```

每字段一行，`min_source_version`/`rollout_id` 为空时保留空行，`rollback` 用 `strconv.FormatBool` 输出 `true`/`false`，最后一行之后没有换行符。

能力名：`agent:upgrade_offer_v2`（Agent 在 `CapabilityReport` 中按 `axivow-agent` / surface `agent` 上报；控制面只在端点上报 `CAPABILITY_STATE_SUPPORTED` 时选择 v2 载荷）。

错误码（写入 `UpgradeResult.reason` 的稳定字符串）：`below_min_source_version`、`downgrade_rejected`、`signature_invalid`、`offer_expired`、`artifact_digest_mismatch`。

---

### Task 10: Proto 扩展、v2 能力声明与 buf 生成

#### 目标

1. `UpgradeOffer` 追加以冻结字段号 `min_source_version=8`、`rollout_id=9`、`rollback=10`，v1 字段号 1–7 不变。
2. Agent 核心能力上报新增 `agent:upgrade_offer_v2`，状态与 `agent:upgrade` 保持一致（平台支持且配置了 `backend.endpoint` 才报 `supported`），不虚报。
3. 运行 buf 生成 `api/gen`，提交生成物；生成代码不得手改。
4. 用契约测试锁定字段号与类型，用能力测试锁定上报行为。

#### Files

| 文件 | 动作 | 说明 |
|---|---|---|
| `api/proto/axivow/agent/v1/agent.proto` | 修改 | `UpgradeOffer` 增加字段 8–10 与 v2 载荷注释 |
| `api/gen/agent/v1/agent.pb.go` | 重新生成并提交 | 新增 `MinSourceVersion`/`RolloutId`/`Rollback` 及 getter |
| `api/gen/agent/v1/agent_grpc.pb.go` | 必须保持不变 | service 未变更，生成后 `git diff` 应为空 |
| `api/gen/agent/v1/upgrade_offer_contract_test.go` | 新增 | 字段号/类型契约测试（buf 不会覆盖 `_test.go`） |
| `agent/internal/app/capabilities.go` | 修改 | 新增 `agent:upgrade_offer_v2` 能力条目 |
| `agent/internal/app/capabilities_test.go` | 修改 | 能力清单与状态断言 |

文件归属：`api/` 属契约负责人单写；Task 10 开始前需按 `docs/architecture/development-workflow.md` 声明对上述 6 个文件的所有权，避免与其他部分并发生成/编辑 `api/gen`。

#### Interfaces

proto 变更（在 `UpgradeOffer` 内追加，字段号冻结，禁止复用）：

```proto
// UpgradeOffer offers a specific signed release. The Agent downloads to a
// private staging area, verifies digest + signature + version monotonicity,
// then applies via the high-privilege updater.
//
// Signature payload is versioned:
//   v1: axivow-upgrade\n<version>\n<os>\n<arch>\n<sha>\n<deadline>\n<job_id>
//   v2: axivow-upgrade-v2\n<version>\n<os>\n<arch>\n<sha>\n<deadline>\n<job_id>
//       \n<min_source_version>\n<rollout_id>\n<rollback>
// The Control Plane signs v2 only for Agents that report the
// "agent:upgrade_offer_v2" capability as supported; it always sends v1 to
// older Agents, and newer Agents accept both forms.
message UpgradeOffer {
  string job_id = 1;
  string version = 2;
  string os = 3;
  string architecture = 4;
  // SHA-256 of the release artifact.
  string artifact_sha256 = 5;
  bytes signature = 6;
  int64 deadline_unix_nano = 7;
  // v2 additions (field numbers 8-10 are frozen once released).
  // Lowest Agent version allowed to upgrade directly to this target; empty
  // means no constraint. Enforced by the Agent before download.
  string min_source_version = 8;
  // Rollout that produced this offer; echoed for server-side correlation.
  string rollout_id = 9;
  // True when the offer belongs to an explicit rollback plan: a strictly
  // lower target version is allowed only in this case.
  bool rollback = 10;
}
```

能力常量与上报（`agent/internal/app/capabilities.go`）：

```go
// coreCapabilityUpgradeOfferV2 is the negotiated payload-version capability:
// the Control Plane signs v2 offer payloads only when the endpoint reports it.
const coreCapabilityUpgradeOfferV2 = "agent:upgrade_offer_v2"
```

在 `coreActionCapabilities` 的 `upgrade` 分支之后追加：

```go
	upgrade := base("agent:upgrade")
	switch {
	case !platformOK:
		upgrade.State = adapter.CapabilityUnknown
		upgrade.Reason = fmt.Sprintf("平台 %s 不支持原地替换可执行文件", goos)
	case !facts.EndpointConfigured:
		upgrade.State = adapter.CapabilityUnknown
		upgrade.Reason = "未配置 backend.endpoint，无法下载升级包"
	default:
		upgrade.State = adapter.CapabilitySupported
		upgrade.Reason = fmt.Sprintf("平台 %s：已实现升级 offer 验签、下载、暂存自检、替换与回滚；成功后重启并由新版本确认", goos)
	}
	caps = append(caps, upgrade)

	offerV2 := base(coreCapabilityUpgradeOfferV2)
	switch upgrade.State {
	case adapter.CapabilitySupported:
		offerV2.State = adapter.CapabilitySupported
		offerV2.Reason = fmt.Sprintf("平台 %s：可校验 axivow-upgrade-v2 签名载荷（min_source_version/rollout_id/rollback），同时兼容 v1 载荷", goos)
	default:
		// v2 能力只对可执行的升级通道有意义；升级本身不可用时不得单独上报 supported。
		offerV2.State = upgrade.State
		offerV2.Reason = "升级通道不可用：" + upgrade.Reason
	}
	caps = append(caps, offerV2)
```

生成命令（仓库根目录，需 buf ≥1.75；仓库没有 `buf.yaml`，必须显式用位置参数给出 proto 输入，否则 buf 无法确定 module 输入）：

```bash
cd /Users/kye/Desktop/code/Axivow
# 工具版本需与 go.mod / 现有生成物一致（protobuf v1.36.12）：
#   go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
#   go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
buf generate api/proto --template buf.gen.yaml
```

预期生成/更新文件（`buf.gen.yaml` 的 `out: .` + `module=github.com/UzJu/Axivow`，go_package 为 `api/gen/agent/v1`，输出路径去掉 module 前缀）：

- `api/gen/agent/v1/agent.pb.go`：更新，新增 `GetMinSourceVersion()`、`GetRolloutId()`、`GetRollback()`。
- `api/gen/agent/v1/agent_grpc.pb.go`：不应有任何变更；生成后必须 `git diff --exit-code api/gen/agent/v1/agent_grpc.pb.go` 通过。
- 不产生 `buf.lock`/`buf.yaml`（输入是目录，不引入 workspace 依赖）。

#### TDD 步骤

- [ ] 1. 先写契约测试 `api/gen/agent/v1/upgrade_offer_contract_test.go`（此时未改 proto，`min_source_version` 等字段不存在，测试编译失败——预期红灯）：

```go
package agentv1

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// TestUpgradeOfferFieldNumbersFrozen 锁定 UpgradeOffer 已发布的字段编号与类型。
// 字段编号一旦发布不得改号或复用，只能追加；v2 新增 8-10 号字段。
func TestUpgradeOfferFieldNumbersFrozen(t *testing.T) {
	fields := (&UpgradeOffer{}).ProtoReflect().Descriptor().Fields()
	want := []struct {
		name   string
		number protoreflect.FieldNumber
		kind   protoreflect.Kind
	}{
		{"job_id", 1, protoreflect.StringKind},
		{"version", 2, protoreflect.StringKind},
		{"os", 3, protoreflect.StringKind},
		{"architecture", 4, protoreflect.StringKind},
		{"artifact_sha256", 5, protoreflect.StringKind},
		{"signature", 6, protoreflect.BytesKind},
		{"deadline_unix_nano", 7, protoreflect.Int64Kind},
		{"min_source_version", 8, protoreflect.StringKind},
		{"rollout_id", 9, protoreflect.StringKind},
		{"rollback", 10, protoreflect.BoolKind},
	}
	if fields.Len() != len(want) {
		t.Fatalf("UpgradeOffer 字段数 = %d，期望 %d", fields.Len(), len(want))
	}
	for _, w := range want {
		fd := fields.ByName(protoreflect.Name(w.name))
		if fd == nil {
			t.Fatalf("UpgradeOffer 缺少字段 %s", w.name)
		}
		if fd.Number() != w.number {
			t.Fatalf("字段 %s 编号 = %d，期望 %d", w.name, fd.Number(), w.number)
		}
		if fd.Kind() != w.kind {
			t.Fatalf("字段 %s 类型 = %s，期望 %s", w.name, fd.Kind(), w.kind)
		}
	}
}
```

- [ ] 2. 修改 `agent.proto`（按上面 Interfaces 中的完整 message），运行 `buf build api/proto` 确认 proto 编译通过，再运行 `buf generate api/proto --template buf.gen.yaml`。
- [ ] 3. 运行契约测试转绿：`go test ./api/gen/agent/v1/ -run TestUpgradeOfferFieldNumbersFrozen -v`。
- [ ] 4. 先改能力测试（红灯）：`agent/internal/app/capabilities_test.go` 中 `coreCapabilityNames` 追加 `"agent:upgrade_offer_v2"`，并在 `TestCoreActionCapabilitiesDoNotOverclaim` 的期望表追加 `"agent:upgrade_offer_v2": adapter.CapabilityUnknown`；新增：

```go
// TestCoreCapabilitiesReportUpgradeOfferV2 锁定 v2 载荷能力与升级能力同源：
// 只有升级通道可用时才报 supported，且 reason 必须说明同时兼容 v1。
func TestCoreCapabilitiesReportUpgradeOfferV2(t *testing.T) {
	caps := coreActionCapabilities("darwin", coreCapabilityFacts{
		AgentVersion:       "1.2.3",
		ScanReady:          true,
		SkillRoots:         true,
		EndpointConfigured: true,
	})
	byName := capabilitiesByName(caps)
	v2, ok := byName[coreCapabilityUpgradeOfferV2]
	if !ok {
		t.Fatalf("核心能力缺少 %s：%+v", coreCapabilityUpgradeOfferV2, caps)
	}
	if v2.State != adapter.CapabilitySupported {
		t.Fatalf("%s 状态 = %s（%s），期望 supported", coreCapabilityUpgradeOfferV2, v2.State, v2.Reason)
	}
	if !strings.Contains(v2.Reason, "v1") {
		t.Fatalf("%s reason 未说明兼容 v1 载荷：%q", coreCapabilityUpgradeOfferV2, v2.Reason)
	}
	if v2.ProductVersion != "1.2.3" || v2.Surface != coreCapabilitySurface {
		t.Fatalf("%s 版本/surface 错误：%+v", coreCapabilityUpgradeOfferV2, v2)
	}
}
```

- [ ] 5. 实现 `capabilities.go` 变更，运行 `go test ./agent/internal/app/ -run TestCoreActionCapabilities -v` 与 `go test ./agent/internal/app/ -run TestCoreCapabilitiesReportUpgradeOfferV2 -v` 转绿。
- [ ] 6. 全量验证：

```bash
cd /Users/kye/Desktop/code/Axivow
buf build api/proto
buf generate api/proto --template buf.gen.yaml
git diff --exit-code api/gen/agent/v1/agent_grpc.pb.go   # 必须无变更
grep -c "GetMinSourceVersion" api/gen/agent/v1/agent.pb.go  # ≥1
go test ./api/gen/agent/v1/ -v
go test ./agent/internal/app/ -run 'TestCoreActionCapabilities|TestCoreCapabilitiesReportUpgradeOfferV2' -v
go vet ./agent/... ./api/...
```

产出提交物：`agent.proto`、`agent.pb.go`（生成）、`upgrade_offer_contract_test.go`、`capabilities.go`、`capabilities_test.go`。禁止手改 `agent.pb.go`；若有额外改动需求，回到 proto 重新生成。

---

### Task 11: Agent 执行侧 v1/v2 验签、最低来源版本、降级与回滚

#### 目标

1. `update.Offer` 增加 `MinSourceVersion`/`RolloutID`/`Rollback`；`VerifyOffer` 同时接受 v1 与 v2 签名载荷：
   - 任一 v2 字段非默认值（`MinSourceVersion != "" || RolloutID != "" || Rollback`）时，只接受 v2 载荷签名，防止 v2 字段被单独替换；
   - v2 字段全为默认值时，v2 与 v1 载荷都接受（新控制面对新 Agent 可发 v2，老控制面/老 offer 继续收 v1）。
2. `app/upgrade.go` 在签名通过后、下载之前校验：当前版本低于 `min_source_version` → `failed(stage=verifying)`、`reason=below_min_source_version`，不发起下载；普通 offer 的 `target <= current` → `reason=downgrade_rejected`；`rollback=true` 的 offer 允许严格降级（相等版本仍按重复安装拒绝）。
3. 安装器 `checkTargetVersion` 感知 `Offer.Rollback`，使 rollback offer 不会在下载后的版本单调性检查处被二次拒绝。
4. 失败原因统一为错误码字符串（`below_min_source_version`、`downgrade_rejected`、`signature_invalid`、`offer_expired`、`artifact_digest_mismatch`）；人类可读明细只进日志。
5. 单元测试覆盖：v1/v2 载荷、最低版本拒绝（且不发下载请求）、降级拒绝、回滚放行。

依赖：本任务使用 Task 10 生成的 `GetMinSourceVersion()`/`GetRolloutId()`/`GetRollback()`，必须在 Task 10 合并后开始。`UpgradeResult` 不新增枚举。

#### Files

| 文件 | 动作 | 说明 |
|---|---|---|
| `agent/internal/update/update.go` | 修改 | 增加 v2 载荷首行常量 |
| `agent/internal/update/offer.go` | 修改 | Offer 字段、`offerPayloadV2`、错误码常量、`OfferError`、`VerifyOffer` 双载荷验签、v2 字段换行校验 |
| `agent/internal/update/offer_test.go` | 修改 | v1 载荷锁定测试保持不变；新增 v2 格式/验签/错误码测试 |
| `agent/internal/update/apply.go` | 修改 | `checkTargetVersion` 支持 `Offer.Rollback` |
| `agent/internal/update/installer_unix_test.go` | 修改 | rollback 降级放行、相同版本仍拒绝 |
| `agent/internal/app/upgrade_policy.go` | 新增 | `checkOfferPolicy` 与 `reasonForUpgradeError`（纯函数，可单测） |
| `agent/internal/app/upgrade_policy_test.go` | 新增 | 策略校验与错误码映射单测 |
| `agent/internal/app/upgrade.go` | 修改 | 接线 v2 字段、策略校验、错误码 reason；其余下载/应用逻辑不动 |
| `agent/internal/app/upgrade_test.go` | 新增 | `handleUpgradeOffer` 拒绝路径：不发下载请求、stage=VERIFYING |

#### Interfaces

`agent/internal/update/update.go`（常量区追加）：

```go
	// offerPayloadHeader 是升级 offer v1 签名载荷的固定首行。
	offerPayloadHeader = "axivow-upgrade"
	// offerPayloadHeaderV2 是升级 offer v2 签名载荷的固定首行；v2 在 v1 行序后
	// 追加 min_source_version/rollout_id/rollback，v1 载荷逐字节不变。
	offerPayloadHeaderV2 = "axivow-upgrade-v2"
```

`agent/internal/update/offer.go`：

```go
// UpgradeResult.reason 使用的稳定错误码，与 Backend 共享契约一致；
// Agent 只把 Code 写入 reason，明细只进日志。
const (
	ReasonBelowMinSourceVersion  = "below_min_source_version"
	ReasonDowngradeRejected      = "downgrade_rejected"
	ReasonSignatureInvalid       = "signature_invalid"
	ReasonOfferExpired           = "offer_expired"
	ReasonArtifactDigestMismatch = "artifact_digest_mismatch"
)

// OfferError 携带稳定错误码。VerifyOffer 与 offer 策略校验用它表达
// 「可映射到 UpgradeResult.reason 的失败」；其余错误保留描述性原因。
type OfferError struct {
	Code   string
	Detail string
}

// Error 实现 error；Detail 只用于日志，不写入 UpgradeResult.reason。
func (e *OfferError) Error() string { return e.Code + ": " + e.Detail }

// Offer 增加 v2 字段（对应 proto 8-10）。
type Offer struct {
	// ... 现有 JobID/Version/OS/Arch/ArtifactSHA256/DeadlineUnixNano/Signature 不变 ...
	// MinSourceVersion 是允许直接升级到 Version 的最低来源版本；空表示不限制。
	MinSourceVersion string `json:"min_source_version,omitempty"`
	// RolloutID 是产生本次 offer 的发布计划；仅参与 v2 载荷签名。
	RolloutID string `json:"rollout_id,omitempty"`
	// Rollback=true 表示显式回滚计划下发的 offer，允许严格降级。
	Rollback bool `json:"rollback,omitempty"`
}

// offerPayloadV2 返回 v2 签名载荷，必须与 Backend 签发端逐字节一致：
//
//	axivow-upgrade-v2
//	<version>
//	<os>
//	<arch>
//	<sha256>
//	<deadlineUnixNano>
//	<jobID>
//	<minSourceVersion>
//	<rolloutID>
//	<rollback>            // strconv.FormatBool: "true" | "false"
//
// 空字段保留空行；最后一行之后没有换行符。字段按原样拼接，调用方不得
// 先做 Trim/归一化，否则签名无法复现。
func offerPayloadV2(o Offer) []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%t",
		offerPayloadHeaderV2, o.Version, o.OS, o.Arch, o.ArtifactSHA256,
		o.DeadlineUnixNano, o.JobID, o.MinSourceVersion, o.RolloutID, o.Rollback))
}

// hasV2Fields 报告 offer 是否携带任一非默认 v2 字段。为真时只接受 v2 载荷
// 签名，v2 字段不能借 v1 签名被单独替换。
func hasV2Fields(o Offer) bool {
	return o.MinSourceVersion != "" || o.RolloutID != "" || o.Rollback
}
```

`VerifyOffer` 重写（其余保持不变）：

```go
// VerifyOffer 校验升级 offer 的签名、OS/arch 与 deadline。
// 调用方必须先通过本函数，才能做 min_source_version/降级策略校验并下载 artifact。
func VerifyOffer(pub ed25519.PublicKey, o Offer) error {
	if len(pub) != ed25519.PublicKeySize {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级 offer 公钥长度非法: %d", len(pub))}
	}
	if err := validateOfferFields(o); err != nil {
		return err
	}
	// 载荷版本选择：携带 v2 字段时必须由 v2 载荷签名；v2 字段全为默认值时
	// 同时接受 v2（新控制面按能力下发的路径）与 v1（老控制面/老 offer）。
	if hasV2Fields(o) {
		if !ed25519.Verify(pub, offerPayloadV2(o), o.Signature) {
			return &OfferError{Code: ReasonSignatureInvalid, Detail: "升级 offer v2 载荷签名校验失败"}
		}
	} else if !ed25519.Verify(pub, offerPayloadV2(o), o.Signature) &&
		!ed25519.Verify(pub, offerPayload(o), o.Signature) {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: "升级 offer 签名校验失败（v1/v2 载荷均不匹配）"}
	}
	if o.OS != runtime.GOOS {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级包 OS %q 与当前 %q 不匹配", o.OS, runtime.GOOS)}
	}
	if o.Arch != runtime.GOARCH {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级包 arch %q 与当前 %q 不匹配", o.Arch, runtime.GOARCH)}
	}
	deadline := time.Unix(0, o.DeadlineUnixNano)
	if time.Now().After(deadline) {
		return &OfferError{Code: ReasonOfferExpired, Detail: fmt.Sprintf("升级 offer 已于 %s 过期", deadline.UTC().Format(time.RFC3339Nano))}
	}
	return nil
}
```

`validateOfferFields`：现有必填/摘要/签名长度校验全部改为返回 `&OfferError{Code: ReasonSignatureInvalid, Detail: ...}`；换行符校验的表追加 `{"min_source_version", o.MinSourceVersion}`、`{"rollout_id", o.RolloutID}`（仅当值非空时检查，空值允许）。OS/arch 不匹配统一映射 `signature_invalid`（offer 对本端点无效），不扩充错误码集合。

`agent/internal/update/apply.go`（替换 `checkTargetVersion`）：

```go
// checkTargetVersion 拒绝重复安装，并拒绝非回滚 offer 的降级。
// rollback=true 的 offer 允许严格降级（显式回滚计划），相等版本仍视为重复安装。
func (i *Installer) checkTargetVersion(o Offer, res Result) (Result, string, error) {
	res.Stage = StageVerifyVersion
	current, currentKnown := queryVersion(i.ExePath)
	if currentKnown {
		cmp := CompareVersion(o.Version, current)
		if cmp == 0 || (cmp < 0 && !o.Rollback) {
			err := &OfferError{
				Code:   ReasonDowngradeRejected,
				Detail: fmt.Sprintf("目标版本 %s 不高于当前 %s（rollback=%t），拒绝降级或重复安装", o.Version, current, o.Rollback),
			}
			return res, "", &StageError{Stage: StageVerifyVersion, Err: err}
		}
	}
	res.PreviousVersion = current
	return res, current, nil
}
```

`agent/internal/app/upgrade_policy.go`（新文件）：

```go
package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/update"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// checkOfferPolicy 执行依赖本机运行版本的 offer 策略校验，必须在签名校验
// 通过之后、任何下载之前调用：最低来源版本与降级拒绝。失败返回带稳定
// 错误码的 OfferError，明细只进日志。
//
// min_source_version 的语义按设计文档字面执行：只要 offer 携带了该字段就
// 校验（包括 rollback offer）；控制面在回滚计划中应下发空值或不高于端点
// 当前版本的约束。
func checkOfferPolicy(offer *agentv1.UpgradeOffer, currentVersion string) error {
	if min := strings.TrimSpace(offer.GetMinSourceVersion()); min != "" {
		if update.CompareVersion(currentVersion, min) < 0 {
			return &update.OfferError{
				Code:   update.ReasonBelowMinSourceVersion,
				Detail: fmt.Sprintf("当前版本 %s 低于 offer 要求的最低来源版本 %s", currentVersion, min),
			}
		}
	}
	if !offer.GetRollback() && update.CompareVersion(offer.GetVersion(), currentVersion) <= 0 {
		return &update.OfferError{
			Code:   update.ReasonDowngradeRejected,
			Detail: fmt.Sprintf("目标版本 %s 不高于当前 %s 且 offer 不是回滚计划，拒绝降级", offer.GetVersion(), currentVersion),
		}
	}
	return nil
}

// reasonForUpgradeError 把升级失败映射为共享错误码；未归类的错误（下载
// HTTP 失败、自检/替换异常等）保留描述性原因，不冒充五个稳定错误码。
func reasonForUpgradeError(err error) string {
	var oe *update.OfferError
	if errors.As(err, &oe) {
		return oe.Code
	}
	var se *update.StageError
	if errors.As(err, &se) {
		switch se.Stage {
		case update.StageVerifyOffer:
			return update.ReasonSignatureInvalid
		case update.StageVerifyVersion:
			return update.ReasonDowngradeRejected
		case update.StageVerifyDigest:
			return update.ReasonArtifactDigestMismatch
		}
	}
	return err.Error()
}
```

`agent/internal/app/upgrade.go` 的修改段（下载与应用代码不变）：

```go
func (a *App) handleUpgradeOffer(ctx context.Context, offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult {
	res := &agentv1.UpgradeResult{
		JobId:       offer.JobId,
		FromVersion: a.version,
		ToVersion:   offer.Version,
		// 所有验签/策略失败都发生在 verifying 阶段；只有通过后才进入 downloading。
		Stage:   agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
	}
	pub, err := a.platformPublicKey()
	if err != nil {
		// 公钥文件不可读是端点配置错误，不属于 offer 校验结论，保留描述性原因。
		res.Reason = "读取平台公钥失败：" + err.Error()
		return res
	}
	o := update.Offer{
		JobID:            offer.JobId,
		Version:          offer.Version,
		OS:               offer.Os,
		Arch:             offer.Architecture,
		ArtifactSHA256:   offer.ArtifactSha256,
		DeadlineUnixNano: offer.DeadlineUnixNano,
		Signature:        offer.Signature,
		MinSourceVersion: offer.GetMinSourceVersion(),
		RolloutID:        offer.GetRolloutId(),
		Rollback:         offer.GetRollback(),
	}
	if err := update.VerifyOffer(pub, o); err != nil {
		res.Reason = reasonForUpgradeError(err)
		a.logger.Warn("升级 offer 校验失败", "job_id", offer.JobId, "error", err)
		return res
	}
	// 服务端预检的第二道防线：最低来源版本不满足或非回滚降级时直接失败，
	// 不发起下载。
	if err := checkOfferPolicy(offer, a.version); err != nil {
		res.Reason = reasonForUpgradeError(err)
		a.logger.Warn("升级 offer 策略校验失败，未下载", "job_id", offer.JobId, "error", err)
		return res
	}
	res.Stage = agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING
	// ... 以下 URL 构造、下载、ApplyStream、reRegisterService 逻辑保持不变；
	// ApplyStream 失败分支改为：
	//   res.Stage = stageForUpdate(applied.Stage)
	//   res.Reason = reasonForUpgradeError(err)
	//   a.logger.Warn("升级应用失败", "job_id", offer.JobId, "stage", applied.Stage, "error", err)
	//   return res
```

注意：`restartUserHelpers`、`reRegisterService`、`reportPendingUpgrade`、`startUpgradeDeadline` 全部不改；`pending` 标记逻辑无需变化——回滚降级后新版本重启，`ConsumePending` 以 pending.Version（较低目标版本）与运行版本比较仍按原语义确认成功。

#### TDD 步骤

- [ ] 1. `agent/internal/update/offer_test.go` 先加 v2 测试（此时 `offerPayloadV2` 不存在，红灯）：

```go
func signOfferV2(t *testing.T, priv ed25519.PrivateKey, o *Offer) {
	t.Helper()
	o.Signature = ed25519.Sign(priv, offerPayloadV2(*o))
}

func wantOfferErrorCode(t *testing.T, err error, code string) {
	t.Helper()
	var oe *OfferError
	if !errors.As(err, &oe) || oe.Code != code {
		t.Fatalf("错误码 = %v，期望 %s", err, code)
	}
}

// TestOfferPayloadV2Canonical 锁定 v2 行格式：首行、字段顺序与 bool 表示。
func TestOfferPayloadV2Canonical(t *testing.T) {
	o := Offer{
		JobID:            "job-42",
		Version:          "1.2.3",
		OS:               "linux",
		Arch:             "amd64",
		ArtifactSHA256:   testDigest,
		DeadlineUnixNano: 1700000000000000000,
		MinSourceVersion: "1.0.0",
		RolloutID:        "rollout-7",
		Rollback:         true,
	}
	want := "axivow-upgrade-v2\n1.2.3\nlinux\namd64\n" + testDigest +
		"\n1700000000000000000\njob-42\n1.0.0\nrollout-7\ntrue"
	if got := string(offerPayloadV2(o)); got != want {
		t.Fatalf("v2 offer 载荷与约定不一致:\ngot  %q\nwant %q", got, want)
	}
}

// TestOfferPayloadV2EmptyFieldsKeepLines 空字段必须保留空行且 rollback 输出 false。
func TestOfferPayloadV2EmptyFieldsKeepLines(t *testing.T) {
	o := Offer{
		JobID:            "job-1",
		Version:          "0.2.0",
		OS:               "darwin",
		Arch:             "arm64",
		ArtifactSHA256:   testDigest,
		DeadlineUnixNano: 1,
	}
	want := "axivow-upgrade-v2\n0.2.0\ndarwin\narm64\n" + testDigest + "\n1\njob-1\n\n\nfalse"
	if got := string(offerPayloadV2(o)); got != want {
		t.Fatalf("空 v2 字段载荷不一致:\ngot  %q\nwant %q", got, want)
	}
}

func TestVerifyOfferV2Valid(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.MinSourceVersion = "0.1.0"
	o.RolloutID = "rollout-1"
	o.Rollback = false
	signOfferV2(t, priv, &o)
	if err := VerifyOffer(pub, o); err != nil {
		t.Fatalf("合法 v2 offer 应通过校验: %v", err)
	}
}

func TestVerifyOfferAcceptsV2PayloadWithDefaultV2Fields(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	signOfferV2(t, priv, &o) // 新控制面对新 Agent 发 v2 载荷但 v2 字段为空
	if err := VerifyOffer(pub, o); err != nil {
		t.Fatalf("v2 空字段载荷应通过校验: %v", err)
	}
}

func TestVerifyOfferV1PayloadStillValid(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	signOffer(t, priv, &o) // v1 载荷逐字节保持现状
	if err := VerifyOffer(pub, o); err != nil {
		t.Fatalf("v1 offer 必须继续通过: %v", err)
	}
}

func TestVerifyOfferRejectsV1SignatureWhenV2FieldsSet(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.MinSourceVersion = "9.0.0"
	signOffer(t, priv, &o) // 用 v1 载荷签一个带 v2 字段的 offer
	err := VerifyOffer(pub, o)
	wantOfferErrorCode(t, err, ReasonSignatureInvalid)
}

func TestVerifyOfferV2RejectsTamperedMinSourceVersion(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.MinSourceVersion = "0.1.0"
	o.Rollback = true
	signOfferV2(t, priv, &o)
	o.MinSourceVersion = "99.0.0" // 篡改签过名的 v2 字段
	err := VerifyOffer(pub, o)
	wantOfferErrorCode(t, err, ReasonSignatureInvalid)
}

func TestVerifyOfferRejectsNewlineInV2Fields(t *testing.T) {
	pub, priv := newKeyPair(t)
	for _, mutate := range []func(*Offer){
		func(o *Offer) { o.MinSourceVersion = "0.1.0\nevil" },
		func(o *Offer) { o.RolloutID = "r\nx" },
	} {
		o := validOffer()
		mutate(&o)
		signOfferV2(t, priv, &o)
		err := VerifyOffer(pub, o)
		wantOfferErrorCode(t, err, ReasonSignatureInvalid)
	}
}

func TestVerifyOfferExpiredCode(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.DeadlineUnixNano = time.Now().Add(-time.Minute).UnixNano()
	signOffer(t, priv, &o)
	wantOfferErrorCode(t, VerifyOffer(pub, o), ReasonOfferExpired)
}
```

- [ ] 2. 运行红灯：`go test ./agent/internal/update/ -run 'TestOfferPayloadV2|TestVerifyOffer' -v`（编译失败，预期）。
- [ ] 3. 实现 `update.go` 常量、`offer.go` 的 Offer 字段/`offerPayloadV2`/`hasV2Fields`/`OfferError`/错误码、`VerifyOffer` 与 `validateOfferFields` 改造；旧测试 `TestOfferPayloadCanonical`、`TestVerifyOfferValid` 等不得修改，作为 v1 逐字节不变的回归保护。
- [ ] 4. 测试转绿：`go test ./agent/internal/update/ -run 'TestOfferPayloadV2|TestVerifyOffer' -v`。
- [ ] 5. `apply.go` 的 `checkTargetVersion` 先加 rollback 用例（红灯），再实现：

```go
// TestApplyRollbackOfferAllowsDowngrade rollback=true 的显式回滚 offer 允许严格降级。
func TestApplyRollbackOfferAllowsDowngrade(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.2.0", 0)
	downgradeBinary := []byte("#!/bin/sh\necho 'Axivow Agent 0.1.0'\n")
	archive := buildTarGz(t, "axivow-agent-0.1.0-"+runtime.GOOS+"-"+runtime.GOARCH, downgradeBinary)
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.1.0", archive)
	o.Rollback = true

	inst := NewInstaller(exe)
	res, err := inst.Apply(o, archive)
	if err != nil {
		t.Fatalf("rollback=true 的降级 offer 应被放行，得到 %v", err)
	}
	if !res.Pending || res.Stage != StageApplied {
		t.Fatalf("回滚降级应写入待验证标记，得到 %+v", res)
	}
	if got := readFile(t, inst.pendingPath()); !strings.Contains(string(got), `"version": "0.1.0"`) {
		t.Fatalf("pending 标记目标版本错误: %s", got)
	}
}

// TestApplyRollbackOfferRejectsSameVersion rollback 只放行严格降级，相等版本仍是重复安装。
func TestApplyRollbackOfferRejectsSameVersion(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.2.0", 0)
	archive := buildTarGz(t, "axivow-agent-0.2.0-"+runtime.GOOS+"-"+runtime.GOARCH, []byte("#!/bin/sh\necho 'Axivow Agent 0.2.0'\n"))
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.2.0", archive)
	o.Rollback = true

	_, err := NewInstaller(exe).Apply(o, archive)
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageVerifyVersion {
		t.Fatalf("相等版本应被拒绝于 verify_version，得到 %v", err)
	}
	var oe *OfferError
	if !errors.As(err, &oe) || oe.Code != ReasonDowngradeRejected {
		t.Fatalf("错误码应为 %s，得到 %v", ReasonDowngradeRejected, err)
	}
}
```

运行：`go test ./agent/internal/update/ -run 'TestApplyRollbackOffer|TestApplyRejectsDowngrade' -v`；实现后旧用例 `TestApplyRejectsDowngrade` 必须继续通过（非回滚降级仍拒绝）。

- [ ] 6. 新增 `agent/internal/app/upgrade_policy.go` 与 `upgrade_policy_test.go`（先写测试后实现）：

```go
func TestCheckOfferPolicyBelowMinSourceVersion(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.5.0", MinSourceVersion: "0.5.0"}
	err := checkOfferPolicy(offer, "0.4.9")
	var oe *update.OfferError
	if !errors.As(err, &oe) || oe.Code != update.ReasonBelowMinSourceVersion {
		t.Fatalf("应返回 below_min_source_version，得到 %v", err)
	}
}

func TestCheckOfferPolicyMinSourceSatisfied(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.5.0", MinSourceVersion: "0.4.0"}
	if err := checkOfferPolicy(offer, "0.4.5"); err != nil {
		t.Fatalf("满足最低来源版本时不应失败: %v", err)
	}
}

func TestCheckOfferPolicyRejectsDowngrade(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.3.0"}
	err := checkOfferPolicy(offer, "0.4.0")
	var oe *update.OfferError
	if !errors.As(err, &oe) || oe.Code != update.ReasonDowngradeRejected {
		t.Fatalf("普通 offer 降级应返回 downgrade_rejected，得到 %v", err)
	}
	// 相同版本同样是重复安装，必须拒绝。
	if err := checkOfferPolicy(&agentv1.UpgradeOffer{Version: "0.4.0"}, "0.4.0"); err == nil {
		t.Fatal("相同版本应被拒绝")
	}
}

func TestCheckOfferPolicyAllowsRollbackDowngrade(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.3.0", Rollback: true}
	if err := checkOfferPolicy(offer, "0.4.0"); err != nil {
		t.Fatalf("rollback=true 应放行严格降级: %v", err)
	}
}

// TestCheckOfferPolicyMinSourceAppliesToRollback 最低来源版本与回滚标志独立：
// 携带 min_source_version 时即使 rollback=true 也必须满足。
func TestCheckOfferPolicyMinSourceAppliesToRollback(t *testing.T) {
	offer := &agentv1.UpgradeOffer{Version: "0.3.0", Rollback: true, MinSourceVersion: "0.5.0"}
	var oe *update.OfferError
	if err := checkOfferPolicy(offer, "0.4.0"); !errors.As(err, &oe) || oe.Code != update.ReasonBelowMinSourceVersion {
		t.Fatalf("rollback offer 也受最低来源版本约束，得到 %v", err)
	}
}

func TestReasonForUpgradeErrorMapsCodes(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{&update.OfferError{Code: update.ReasonOfferExpired}, update.ReasonOfferExpired},
		{&update.StageError{Stage: update.StageVerifyDigest, Err: errors.New("x")}, update.ReasonArtifactDigestMismatch},
		{&update.StageError{Stage: update.StageVerifyVersion, Err: errors.New("x")}, update.ReasonDowngradeRejected},
		{&update.StageError{Stage: update.StageSelfTest, Err: errors.New("自检失败")}, "升级阶段 self_test 失败: 自检失败"},
	}
	for _, c := range cases {
		if got := reasonForUpgradeError(c.err); got != c.want {
			t.Fatalf("reasonForUpgradeError(%v)=%q，期望 %q", c.err, got, c.want)
		}
	}
}
```

- [ ] 7. `agent/internal/app/upgrade_test.go` 覆盖 `handleUpgradeOffer` 拒绝路径，证明「不下载」：

```go
const upgradeTestDigest = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

// writePlatformPublicKey 把 Ed25519 公钥按 enrollment 下发的 PEM 格式写入身份目录。
func writePlatformPublicKey(t *testing.T, dir string, pub ed25519.PublicKey) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	block := &pem.Block{Type: "PUBLIC KEY", Bytes: der}
	if err := os.WriteFile(filepath.Join(dir, "policy_public_key.pem"), pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
}

// signUpgradeOfferV2 按共享契约构造 v2 载荷并签名；这里重复实现行格式，
// 用于从消费端锁定与 update.offerPayloadV2 的一致性。
func signUpgradeOfferV2(t *testing.T, priv ed25519.PrivateKey, o *agentv1.UpgradeOffer) {
	t.Helper()
	payload := fmt.Sprintf("axivow-upgrade-v2\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%t",
		o.Version, o.Os, o.Architecture, o.ArtifactSha256, o.DeadlineUnixNano,
		o.JobId, o.MinSourceVersion, o.RolloutId, o.Rollback)
	o.Signature = ed25519.Sign(priv, []byte(payload))
}

func newUpgradeTestApp(t *testing.T) (*App, ed25519.PrivateKey, *httptest.Server, *atomic.Int32) {
	t.Helper()
	dir := t.TempDir()
	pub, priv := newKeyPair(t) // 复用 update 包同名 helper 的等价实现：ed25519.GenerateKey
	writePlatformPublicKey(t, dir, pub)
	var downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		http.Error(w, "不应到达下载", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	cfg := config.Config{}
	cfg.State.IdentityDir = dir
	cfg.Backend.Endpoint = srv.URL
	return &App{logger: slog.Default(), version: "0.4.0", config: cfg}, priv, srv, &downloads
}

func TestHandleUpgradeOfferRejectsBelowMinSourceVersionWithoutDownload(t *testing.T) {
	app, priv, _, downloads := newUpgradeTestApp(t)
	offer := &agentv1.UpgradeOffer{
		JobId: "job-1", Version: "0.5.0",
		Os: runtime.GOOS, Architecture: runtime.GOARCH,
		ArtifactSha256:   upgradeTestDigest,
		DeadlineUnixNano: time.Now().Add(time.Hour).UnixNano(),
		MinSourceVersion: "0.5.0",
		RolloutId:        "rollout-1",
	}
	signUpgradeOfferV2(t, priv, offer)

	res := app.handleUpgradeOffer(context.Background(), offer)
	if res.Outcome != agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED {
		t.Fatalf("Outcome = %v，期望 FAILED", res.Outcome)
	}
	if res.Stage != agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING {
		t.Fatalf("Stage = %v，期望 VERIFYING", res.Stage)
	}
	if res.Reason != "below_min_source_version" {
		t.Fatalf("Reason = %q，期望 below_min_source_version", res.Reason)
	}
	if n := downloads.Load(); n != 0 {
		t.Fatalf("最低来源版本不满足时不得下载，实际请求 %d 次", n)
	}
}

func TestHandleUpgradeOfferRejectsDowngradeWithoutDownload(t *testing.T) {
	app, priv, _, downloads := newUpgradeTestApp(t)
	offer := &agentv1.UpgradeOffer{
		JobId: "job-2", Version: "0.3.0",
		Os: runtime.GOOS, Architecture: runtime.GOARCH,
		ArtifactSha256:   upgradeTestDigest,
		DeadlineUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signUpgradeOfferV2(t, priv, offer) // 无 v2 字段；v2 载荷签名同样被新 Agent 接受

	res := app.handleUpgradeOffer(context.Background(), offer)
	if res.Stage != agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING || res.Reason != "downgrade_rejected" {
		t.Fatalf("普通 offer 降级应 failed(verifying)/downgrade_rejected，得到 stage=%v reason=%q", res.Stage, res.Reason)
	}
	if n := downloads.Load(); n != 0 {
		t.Fatalf("降级拒绝时不得下载，实际请求 %d 次", n)
	}
}
```

（`newKeyPair` 在 app 包测试内无现成实现时，用 `ed25519.GenerateKey(rand.Reader)` 写本地 helper；`atomic.Int32` 用 `sync/atomic`。）

- [ ] 8. 运行红灯：`go test ./agent/internal/app/ -run 'TestCheckOfferPolicy|TestHandleUpgradeOffer|TestReasonForUpgradeError' -v`；实现 `upgrade_policy.go` 与 `upgrade.go` 修改后转绿。
- [ ] 9. 全量验证：

```bash
cd /Users/kye/Desktop/code/Axivow
go test ./agent/internal/update/ -run 'TestVerifyOffer|TestOfferPayload|TestApplyRollbackOffer|TestApplyRejectsDowngrade' -v
go test ./agent/internal/app/ -run 'TestCheckOfferPolicy|TestHandleUpgradeOffer|TestReasonForUpgradeError|TestCoreActionCapabilities|TestCoreCapabilitiesReportUpgradeOfferV2' -v
go test ./agent/... ./api/...
go vet ./agent/... ./api/...
gofmt -l agent/internal/update agent/internal/app
```

- [ ] 10. 端点实机验证（按根 `CLAUDE.md` 必须在专用 VM 执行，不在开发机安装 Agent）：用旧版本二进制接收 v2 offer 升级、`rollback=true` 降级 offer、人为构造 `min_source_version` 高于当前版本的 offer 应 `failed(verifying)` 且无下载请求。流程参照 `docs/operations/agent-manual-test.md`，本任务交付前应至少完成 macOS VM 一轮。

#### 风险与兼容

- v1 载荷字节不变：`offerPayload` 与 `TestOfferPayloadCanonical` 不改；老 Agent 收到 v1 行为不受影响。
- 新 Agent 会先尝试 v2 再回退 v1 验证（仅当 v2 字段全空），每次 offer 至多两次 Ed25519 校验，成本可忽略；带 v2 字段的 offer 不允许 v1 签名，避免降级字段被单独替换。
- `UpgradeResult.reason` 由中文描述改为错误码后，Backend 对该字段的解析（target.error_code/error_detail 拆分）由 Backend 交付部分实现；本计划只保证码值集合与共享契约一致。
- 公钥读取失败等端点配置错误仍保留描述性 reason，不属于五个稳定错误码；Backend 应把未知 reason 视为展示用明细而不是匹配失败原因。

### 与控制面的接口假设

1. 控制面仅在端点能力矩阵中 `agent:upgrade_offer_v2` 状态为 `supported` 时签发 v2 载荷（`backend/internal/transport/agentgrpc/delivery.go` 的 `upgradeOfferSignPayload` 需新增 v2 分支，字段顺序与本计划一致）；未上报该能力的端点始终收 v1。
2. 普通升级 offer 下发 `min_source_version` 取目标版本在 `release-index.yaml` 中的值（空表示不限制），`rollout_id` 为计划 UUID，`rollback=false`；回滚计划下发的 offer 设 `rollback=true`，应使用空 `min_source_version` 或不高于端点当前版本的值，因为 Agent 对 rollback offer 同样执行最低来源版本校验。
3. `UpgradeResult` 仍只有 `job_id/from_version/to_version/stage/outcome/reason`；Agent 把 `rollout_id` 关联到 target 由 Backend 通过 job_id 映射完成，Agent 不在 `UpgradeResult` 中回传 rollout_id。
4. Backend 对 Agent 上报的 `reason` 按错误码集合（`below_min_source_version`、`downgrade_rejected`、`signature_invalid`、`offer_expired`、`artifact_digest_mismatch`）写入 `agent_rollout_targets.error_code`，非码值 reason 截断后作为 `error_detail`。
## Part 4：控制台前端（Tasks 12-15）

- 依赖：本部分依赖后端实现 Part 中 `POST/GET /api/v1/agent-rollouts`、`GET /{id}`、`GET /{id}/targets` 与六个 action 端点（见 spec 第 6 节）。前端只按 REST 契约工作，不改 `frontend/src/services/ant-design-pro/`（自动生成目录）。
- 范围：服务层与类型（Task 12）、路由与列表页（Task 13）、创建向导（Task 14）、计划详情页与端点页目标版本展示（Task 15）。
- 非目标：不改现有单端点升级入口（spec 第 11 节：保留到 P2 结束）；不做实时推送/WebSocket，进度靠手动刷新。
- 测试基座：仓库已配置 Vitest 浏览器模式（`vitest.config.ts`，`vitest-browser-react` + `@vitest/browser-playwright`），`@umijs/max` 在测试中映射到 `frontend/tests/__mocks__/umi-max.tsx`。组件测试按现有网关页测试的写法：`render(<AntApp>…</AntApp>)` + `page.getByRole(...)`，`@umijs/max` 用 `importOriginal` 展开后覆盖 `useModel/useNavigate/useParams`。

### 共享契约（所有任务必须一致）

REST（全部按组织隔离）：

| 方法 | 路径 | 用途 |
|---|---|---|
| POST | `/api/v1/agent-rollouts` | 创建；`dry_run=true` 只返回预检与预览 |
| GET | `/api/v1/agent-rollouts` | 列表，`status/cursor/limit` |
| GET | `/api/v1/agent-rollouts/{id}` | 详情（含波次统计） |
| GET | `/api/v1/agent-rollouts/{id}/targets` | 目标分页，`status/os/cursor/limit` |
| POST | `/api/v1/agent-rollouts/{id}/start\|promote\|pause\|resume\|abort\|rollback` | 计划动作 |

创建体字段：`target_version`、`scope{type:"group",group_ids}`、`waves[{percent}]`、`failure_threshold`（0..1 小数）、`auto_advance`、`window_start`、`window_end`、`rollback_version`、`dry_run`。

target 状态：`pending|offered|acknowledged|downloading|applying|restarted|verified|failed|rolled_back|skipped`。
预检错误码：`artifact_missing`、`below_min_source_version`、`already_on_version`、`conflicting_rollout`、`release_index_invalid`、`rollback_version_missing`。

权限：查看要求 `endpoints:read`（路由 `access: 'canEndpoints'`），操作按钮要求 `endpoints:update`。页面内写法沿用 `frontend/src/pages/endpoints/index.tsx`：

```ts
const { initialState } = useModel('@@initialState');
const permissions = initialState?.currentUser?.permissions ?? [];
// 按钮可见性只是 UX；真正授权由 Backend 每个请求重新校验。
const canUpdate = permissions.includes('endpoints:update');
```

写操作统一走 `frontend/src/services/axivow/mutations.ts` 的 `mutationHeaders()` 带 CSRF；错误文案统一用 `frontend/src/services/axivow/actions.ts` 的 `apiErrorMessage`，并额外解析 `rollout_preflight_failed` 的 `details.issues`。

页面/文件结构（页面目录内聚）：

```text
frontend/src/services/axivow/rollouts.ts        # Task 12 服务与类型
frontend/src/services/axivow/rollouts.test.ts
frontend/src/pages/rollouts/
├── model.ts            # Task 13 状态文案、窗口格式化、可用动作（纯函数）
├── model.test.ts       # Task 13
├── status.tsx          # Task 13 状态标签
├── index.tsx           # Task 13 列表页；Task 14 挂载创建向导
├── index.test.tsx      # Task 13
├── service.ts          # Task 14 页面内聚服务：listEndpointGroups
├── create-wizard.tsx   # Task 14 创建向导 + PreflightPanel
├── create-wizard.test.tsx
├── detail.tsx          # Task 15 计划详情
└── detail.test.tsx
frontend/src/pages/endpoints/version-cell.tsx   # Task 15
frontend/src/pages/endpoints/version-cell.test.tsx
```

---

### Task 12: 服务层与类型

**Files**
- Create: `frontend/src/services/axivow/rollouts.ts`
- Create: `frontend/src/services/axivow/rollouts.test.ts`

**Interfaces**（本部分所有页面只通过这个模块访问 rollout API）

```ts
createRollout(input: CreateRolloutInput): Promise<RolloutPreflightResult>
listRollouts(params?: RolloutListParams): Promise<{ items: AgentRollout[]; next_cursor: string | null; total?: number }>
getRollout(id: string): Promise<AgentRollout>
listRolloutTargets(id: string, params?: RolloutTargetParams): Promise<{ items: RolloutTarget[]; next_cursor: string | null; total?: number }>
rolloutAction(id: string, action: RolloutAction, input?: { reason?: string }): Promise<AgentRollout>
rolloutProgress(rollout: AgentRollout): { total: number; verified: number; failed: number; settled: number; percent: number }
rolloutErrorBody(error: unknown): { code: string; message: string; issues: RolloutIssue[] }
rolloutIssueLabel(code: string): string
```

- [ ] 先写 `rollouts.test.ts`（见下），运行 `npx vitest run src/services/axivow/rollouts.test.ts`，确认因模块不存在而失败。
- [ ] 实现 `rollouts.ts`，再运行同一命令直到通过。
- [ ] 任务末尾运行 `npx tsc --noEmit` 与 `npx antd lint ./src`（本任务无组件，仍按前端规范全量检查）。

**`frontend/src/services/axivow/rollouts.ts`**

```ts
import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

/**
 * Agent 升级计划 API，对应 spec 2026-11-22-agent-update-rollout-design.md
 * 第 6 节：/api/v1/agent-rollouts 及六个动作端点。
 * 状态只按服务端返回渲染，不在前端推断“已完成/已升级”。
 */

export type RolloutStatus =
  | 'active'
  | 'paused'
  | 'completed'
  | 'aborted'
  | 'rolled_back';

export type WaveStatus =
  | 'pending'
  | 'active'
  | 'paused'
  | 'completed'
  | 'failed';

export type TargetStatus =
  | 'pending'
  | 'offered'
  | 'acknowledged'
  | 'downloading'
  | 'applying'
  | 'restarted'
  | 'verified'
  | 'failed'
  | 'rolled_back'
  | 'skipped';

export type RolloutScope = { type: 'group'; group_ids: string[] };

export type RolloutWave = {
  id: string;
  seq: number;
  percent: number;
  status: WaveStatus;
  started_at: string | null;
  completed_at: string | null;
  total: number;
  counts: Partial<Record<TargetStatus, number>>;
};

export type AgentRollout = {
  id: string;
  target_version: string;
  rollback_version: string;
  status: RolloutStatus;
  scope: RolloutScope;
  failure_threshold: number;
  auto_advance: boolean;
  window_start: string | null;
  window_end: string | null;
  pause_reason: string;
  created_at: string;
  started_at: string | null;
  completed_at: string | null;
  /** 列表与详情都应返回波次统计；缺失时页面显示“—”，不猜进度。 */
  waves?: RolloutWave[];
};

export type RolloutTarget = {
  id: string;
  rollout_id: string;
  wave_id: string;
  wave_seq: number;
  endpoint_id: string;
  /** 后端联表补充；缺失时页面退回显示 endpoint_id。 */
  hostname?: string;
  os: string;
  arch: string;
  from_version: string;
  status: TargetStatus;
  stage: string;
  error_code: string;
  error_detail: string;
  action_id: string;
  offered_at: string | null;
  restarted_at: string | null;
  verified_at: string | null;
  updated_at: string;
};

export type RolloutWaveInput = { percent: number };

export type CreateRolloutInput = {
  target_version: string;
  scope: RolloutScope;
  waves: RolloutWaveInput[];
  /** 0..1 小数，界面按百分比输入后除以 100。 */
  failure_threshold: number;
  auto_advance: boolean;
  window_start?: string;
  window_end?: string;
  rollback_version?: string;
  dry_run: boolean;
};

export type RolloutIssue = {
  code: string;
  message: string;
  endpoint_ids?: string[];
};

export type RolloutPreviewWave = {
  seq: number;
  percent: number;
  endpoint_ids: string[];
};

export type RolloutPreview = {
  total: number;
  by_os: Record<string, number>;
  by_arch: Record<string, number>;
  by_version: Record<string, number>;
  waves: RolloutPreviewWave[];
};

export type RolloutPreflightResult = {
  ok: boolean;
  issues: RolloutIssue[];
  /** 预检失败（400）时没有预览。 */
  preview: RolloutPreview | null;
  /** 仅 dry_run=false 且创建成功时返回。 */
  rollout?: AgentRollout;
};

export type RolloutAction =
  | 'start'
  | 'promote'
  | 'pause'
  | 'resume'
  | 'abort'
  | 'rollback';

export type RolloutListParams = {
  status?: string;
  cursor?: string | null;
  limit?: number;
};

export type RolloutTargetParams = {
  status?: string;
  os?: string;
  cursor?: string | null;
  limit?: number;
};

export const ROLLOUT_ISSUE_LABELS: Record<string, string> = {
  artifact_missing: '缺少目标版本制品',
  below_min_source_version: '当前版本低于最低升级来源版本',
  already_on_version: '端点已在目标版本',
  conflicting_rollout: '端点已参与其他进行中的升级计划',
  release_index_invalid: '发布索引无效',
  rollback_version_missing: '回滚版本缺少制品',
};

export function rolloutIssueLabel(code: string) {
  return ROLLOUT_ISSUE_LABELS[code] ?? code;
}

/** POST /api/v1/agent-rollouts：dry_run=true 只做预检与预览。 */
export async function createRollout(
  input: CreateRolloutInput,
): Promise<RolloutPreflightResult> {
  return request<RolloutPreflightResult>('/api/v1/agent-rollouts', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: input,
  });
}

/** GET /api/v1/agent-rollouts：cursor 分页，可按 status 过滤。 */
export async function listRollouts(params: RolloutListParams = {}) {
  return request<{
    items: AgentRollout[];
    next_cursor: string | null;
    total?: number;
  }>('/api/v1/agent-rollouts', {
    method: 'GET',
    params: {
      status: params.status,
      cursor: params.cursor ?? undefined,
      limit: params.limit,
    },
  });
}

/** GET /api/v1/agent-rollouts/{id}：含波次统计。 */
export async function getRollout(id: string) {
  return request<AgentRollout>(
    `/api/v1/agent-rollouts/${encodeURIComponent(id)}`,
    { method: 'GET' },
  );
}

/** GET /api/v1/agent-rollouts/{id}/targets：target 分页。 */
export async function listRolloutTargets(
  id: string,
  params: RolloutTargetParams = {},
) {
  return request<{
    items: RolloutTarget[];
    next_cursor: string | null;
    total?: number;
  }>(`/api/v1/agent-rollouts/${encodeURIComponent(id)}/targets`, {
    method: 'GET',
    params: {
      status: params.status,
      os: params.os,
      cursor: params.cursor ?? undefined,
      limit: params.limit,
    },
  });
}

/** POST /api/v1/agent-rollouts/{id}/{action}：pause/abort/rollback 必须带 reason。 */
export async function rolloutAction(
  id: string,
  action: RolloutAction,
  input?: { reason?: string },
) {
  return request<AgentRollout>(
    `/api/v1/agent-rollouts/${encodeURIComponent(id)}/${action}`,
    {
      method: 'POST',
      headers: await mutationHeaders(),
      data: input?.reason ? { reason: input.reason } : {},
    },
  );
}

const SETTLED_STATUSES: TargetStatus[] = [
  'verified',
  'failed',
  'rolled_back',
  'skipped',
];

/**
 * 计划级进度。只有 verified 计入成功；failed 单独计数，
 * rolled_back/skipped 计入已结束但不算成功。缺 waves 时 total=0，页面显示“—”。
 */
export function rolloutProgress(rollout: AgentRollout) {
  let total = 0;
  let verified = 0;
  let failed = 0;
  let settled = 0;
  for (const wave of rollout.waves ?? []) {
    total += wave.total;
    verified += wave.counts.verified ?? 0;
    failed += wave.counts.failed ?? 0;
    for (const status of SETTLED_STATUSES) {
      settled += wave.counts[status] ?? 0;
    }
  }
  return {
    total,
    verified,
    failed,
    settled,
    percent: total > 0 ? Math.round((verified / total) * 100) : 0,
  };
}

/**
 * 解析后端错误体。预检失败为 400 `rollout_preflight_failed`，
 * issues 在 `details.issues`；其他错误返回空 issues 交给 apiErrorMessage。
 */
export function rolloutErrorBody(error: unknown) {
  const data = (
    error as {
      response?: {
        data?: {
          code?: string;
          error?: string;
          message?: string;
          details?: { issues?: RolloutIssue[] };
        };
      };
    }
  )?.response?.data;
  const issues = Array.isArray(data?.details?.issues)
    ? data.details.issues
    : [];
  return {
    code: data?.code || data?.error || '',
    message: data?.message || '',
    issues,
  };
}
```

**`frontend/src/services/axivow/rollouts.test.ts`**

```ts
import { beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  request: vi.fn(),
  mutationHeaders: vi.fn(async () => ({ 'X-CSRF-Token': 'csrf-token' })),
}));

vi.mock('@umijs/max', () => ({ request: api.request }));
vi.mock('./mutations', () => ({
  mutationHeaders: api.mutationHeaders,
}));

import {
  type AgentRollout,
  createRollout,
  listRollouts,
  listRolloutTargets,
  rolloutAction,
  rolloutErrorBody,
  rolloutIssueLabel,
  rolloutProgress,
} from './rollouts';

function blankRollout(overrides: Partial<AgentRollout> = {}): AgentRollout {
  return {
    id: 'r1',
    target_version: '0.5.0',
    rollback_version: '',
    status: 'active',
    scope: { type: 'group', group_ids: ['g1'] },
    failure_threshold: 0.1,
    auto_advance: false,
    window_start: null,
    window_end: null,
    pause_reason: '',
    created_at: '2026-11-22T00:00:00Z',
    started_at: null,
    completed_at: null,
    waves: [],
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  api.request.mockResolvedValue({ ok: true, issues: [], preview: null });
});

describe('createRollout', () => {
  it('posts the create body with CSRF and honours dry_run', async () => {
    const input = {
      target_version: '0.5.0',
      scope: { type: 'group' as const, group_ids: ['g1', 'g2'] },
      waves: [{ percent: 10 }, { percent: 90 }],
      failure_threshold: 0.1,
      auto_advance: false,
      window_start: '2026-11-23T01:00:00.000Z',
      window_end: '2026-11-23T05:00:00.000Z',
      rollback_version: '0.4.6',
      dry_run: true,
    };
    await createRollout(input);
    expect(api.mutationHeaders).toHaveBeenCalledTimes(1);
    expect(api.request).toHaveBeenCalledWith('/api/v1/agent-rollouts', {
      method: 'POST',
      headers: { 'X-CSRF-Token': 'csrf-token' },
      data: input,
    });
  });
});

describe('listRollouts / listRolloutTargets', () => {
  it('passes list filters as query params', async () => {
    api.request.mockResolvedValue({ items: [], next_cursor: null });
    await listRollouts({ status: 'active', cursor: 'c1', limit: 20 });
    expect(api.request).toHaveBeenCalledWith('/api/v1/agent-rollouts', {
      method: 'GET',
      params: { status: 'active', cursor: 'c1', limit: 20 },
    });
  });

  it('omits the cursor on the first page and encodes the rollout id', async () => {
    api.request.mockResolvedValue({ items: [], next_cursor: null });
    await listRolloutTargets('r/1', { status: 'failed', os: 'darwin', limit: 20 });
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/agent-rollouts/r%2F1/targets',
      {
        method: 'GET',
        params: { status: 'failed', os: 'darwin', cursor: undefined, limit: 20 },
      },
    );
  });
});

describe('rolloutAction', () => {
  it('posts a required reason for pause/abort/rollback', async () => {
    api.request.mockResolvedValue(blankRollout({ status: 'paused' }));
    await rolloutAction('r1', 'pause', { reason: '窗口外暂停' });
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/agent-rollouts/r1/pause',
      {
        method: 'POST',
        headers: { 'X-CSRF-Token': 'csrf-token' },
        data: { reason: '窗口外暂停' },
      },
    );
  });

  it('posts an empty body when no reason applies', async () => {
    api.request.mockResolvedValue(blankRollout());
    await rolloutAction('r1', 'start');
    expect(api.request).toHaveBeenCalledWith('/api/v1/agent-rollouts/r1/start', {
      method: 'POST',
      headers: { 'X-CSRF-Token': 'csrf-token' },
      data: {},
    });
  });
});

describe('rolloutErrorBody', () => {
  it('extracts preflight issues from details.issues', () => {
    const body = rolloutErrorBody({
      response: {
        data: {
          code: 'rollout_preflight_failed',
          details: {
            issues: [
              {
                code: 'artifact_missing',
                message: 'windows/arm64 缺少 0.5.0 制品',
                endpoint_ids: ['ep-1', 'ep-2'],
              },
            ],
          },
        },
      },
    });
    expect(body.code).toBe('rollout_preflight_failed');
    expect(body.issues).toHaveLength(1);
    expect(body.issues[0].endpoint_ids).toEqual(['ep-1', 'ep-2']);
  });

  it('returns empty issues for unrelated errors', () => {
    expect(rolloutErrorBody(new Error('boom')).issues).toEqual([]);
  });
});

describe('rolloutIssueLabel', () => {
  it('localises known codes and falls back to the raw code', () => {
    expect(rolloutIssueLabel('artifact_missing')).toBe('缺少目标版本制品');
    expect(rolloutIssueLabel('new_backend_code')).toBe('new_backend_code');
  });
});

describe('rolloutProgress', () => {
  it('counts only verified as success and sums all terminal states as settled', () => {
    const rollout = blankRollout({
      waves: [
        {
          id: 'w1',
          seq: 1,
          percent: 50,
          status: 'completed',
          started_at: null,
          completed_at: null,
          total: 4,
          counts: { verified: 3, failed: 1 },
        },
        {
          id: 'w2',
          seq: 2,
          percent: 50,
          status: 'active',
          started_at: null,
          completed_at: null,
          total: 4,
          counts: { verified: 1, skipped: 1, applying: 2 },
        },
      ],
    });
    expect(rolloutProgress(rollout)).toEqual({
      total: 8,
      verified: 4,
      failed: 1,
      settled: 6,
      percent: 50,
    });
  });

  it('does not report progress when waves are missing', () => {
    expect(rolloutProgress(blankRollout({ waves: undefined })).percent).toBe(0);
    expect(rolloutProgress(blankRollout({ waves: undefined })).total).toBe(0);
  });
});
```

---

### Task 13: 路由与列表页

**Files**
- Create: `frontend/src/pages/rollouts/model.ts`
- Create: `frontend/src/pages/rollouts/model.test.ts`
- Create: `frontend/src/pages/rollouts/status.tsx`
- Create: `frontend/src/pages/rollouts/index.tsx`
- Create: `frontend/src/pages/rollouts/index.test.tsx`
- Modify: `frontend/config/routes.ts`（在 `/inventory/endpoints` 路由块之后新增菜单）

**Interfaces**
- 路由：`/inventory/rollouts`，菜单名「Agent 发布」，页面标题「升级计划」，`access: 'canEndpoints'`（即 `endpoints:read`）。
- `model.ts` 导出：`ROLLOUT_STATUS_ORDER`、`ROLLOUT_STATUS_LABELS`、`WAVE_STATUS_LABELS`、`TARGET_STATUS_LABELS`、`formatWindow`、`currentWave`、`availableRolloutActions`（后两者为 Task 15 复用的纯函数）。
- `status.tsx` 导出：`RolloutStatusTag`、`WaveStatusTag`、`TargetStatusTag`。

**路由改动**（`frontend/config/routes.ts`，插到 `/inventory/endpoints` 之后）

```ts
      {
        path: '/inventory/rollouts',
        name: 'Agent 发布',
        access: 'canEndpoints',
        component: './rollouts',
      },
```

- [ ] 先用 antd MCP 确认 `Progress`、`Table`、`Select` 在 antd v6 的 props（`Progress.percent/format/size`、`Table.columns`、`Select.options`）。
- [ ] 先写 `model.test.ts` 与 `index.test.tsx`，运行 `npx vitest run src/pages/rollouts/model.test.ts src/pages/rollouts/index.test.tsx`，确认失败。
- [ ] 实现 `model.ts`、`status.tsx`、`index.tsx` 与路由，重复运行直到通过。
- [ ] 任务末尾运行 `npx tsc --noEmit` 与 `npx antd lint ./src`。

**`frontend/src/pages/rollouts/model.ts`**

```ts
import type {
  AgentRollout,
  RolloutAction,
  RolloutStatus,
  RolloutWave,
  TargetStatus,
  WaveStatus,
} from '@/services/axivow/rollouts';

export const ROLLOUT_STATUS_ORDER: RolloutStatus[] = [
  'active',
  'paused',
  'completed',
  'aborted',
  'rolled_back',
];

export const ROLLOUT_STATUS_LABELS: Record<RolloutStatus, string> = {
  active: '进行中',
  paused: '已暂停',
  completed: '已完成',
  aborted: '已中止',
  rolled_back: '已回滚',
};

export const WAVE_STATUS_LABELS: Record<WaveStatus, string> = {
  pending: '待开始',
  active: '进行中',
  paused: '已暂停',
  completed: '已完成',
  failed: '失败',
};

export const TARGET_STATUS_LABELS: Record<TargetStatus, string> = {
  pending: '待投递',
  offered: '已投递',
  acknowledged: '已接收',
  downloading: '下载中',
  applying: '替换中',
  restarted: '已重启待确认',
  verified: '已验证',
  failed: '失败',
  rolled_back: '已回滚',
  skipped: '已跳过',
};

export function formatWindow(
  start?: string | null,
  end?: string | null,
): string {
  if (!start && !end) return '不限';
  const fmt = (value?: string | null) =>
    value ? new Date(value).toLocaleString() : '不限';
  return `${fmt(start)} ~ ${fmt(end)}`;
}

/** 当前波次：优先 active，否则最近一个 completed，用于列表“当前波次”列。 */
export function currentWave(
  rollout: AgentRollout,
): RolloutWave | undefined {
  const waves = rollout.waves ?? [];
  return (
    waves.find((wave) => wave.status === 'active') ??
    [...waves].reverse().find((wave) => wave.status === 'completed')
  );
}

/**
 * 计划详情可用动作，只表达“现在可以下发的请求”，不代表执行结果。
 * 与 Backend 状态机保持一致；前端隐藏按钮不是授权。
 */
export function availableRolloutActions(
  rollout?: AgentRollout | null,
): RolloutAction[] {
  if (!rollout) return [];
  const actions: RolloutAction[] = [];
  if (rollout.status === 'active' && !rollout.started_at) actions.push('start');
  if (rollout.status === 'active' && rollout.started_at) {
    actions.push('promote');
  }
  if (rollout.status === 'active') actions.push('pause');
  if (rollout.status === 'paused') actions.push('resume');
  if (rollout.status === 'active' || rollout.status === 'paused') {
    actions.push('abort');
  }
  if (
    rollout.rollback_version &&
    (rollout.status === 'completed' ||
      rollout.status === 'active' ||
      rollout.status === 'paused')
  ) {
    actions.push('rollback');
  }
  return actions;
}
```

**`frontend/src/pages/rollouts/model.test.ts`**

```ts
import { describe, expect, it } from 'vitest';
import type { AgentRollout } from '@/services/axivow/rollouts';
import {
  availableRolloutActions,
  currentWave,
  formatWindow,
  ROLLOUT_STATUS_LABELS,
  TARGET_STATUS_LABELS,
} from './model';

function rollout(overrides: Partial<AgentRollout> = {}): AgentRollout {
  return {
    id: 'r1',
    target_version: '0.5.0',
    rollback_version: '0.4.6',
    status: 'active',
    scope: { type: 'group', group_ids: ['g1'] },
    failure_threshold: 0.1,
    auto_advance: false,
    window_start: null,
    window_end: null,
    pause_reason: '',
    created_at: '2026-11-22T00:00:00Z',
    started_at: null,
    completed_at: null,
    waves: [],
    ...overrides,
  };
}

describe('formatWindow', () => {
  it('reports an unbounded window as 不限', () => {
    expect(formatWindow(null, null)).toBe('不限');
  });
});

describe('currentWave', () => {
  it('prefers the active wave, then the latest completed one', () => {
    const waves = [
      {
        id: 'w1',
        seq: 1,
        percent: 10,
        status: 'completed' as const,
        started_at: null,
        completed_at: null,
        total: 1,
        counts: {},
      },
      {
        id: 'w2',
        seq: 2,
        percent: 40,
        status: 'active' as const,
        started_at: null,
        completed_at: null,
        total: 4,
        counts: {},
      },
    ];
    expect(currentWave(rollout({ waves }))?.seq).toBe(2);
    expect(
      currentWave(rollout({ waves: [waves[0]] }))?.seq,
    ).toBe(1);
    expect(currentWave(rollout())).toBeUndefined();
  });
});

describe('availableRolloutActions', () => {
  it('offers start before the first wave and promote after it', () => {
    expect(availableRolloutActions(rollout())).toEqual(['start', 'pause', 'abort', 'rollback']);
    expect(
      availableRolloutActions(rollout({ started_at: '2026-11-23T01:00:00Z' })),
    ).toEqual(['promote', 'pause', 'abort', 'rollback']);
  });

  it('offers resume only when paused and hides actions on terminal plans', () => {
    expect(
      availableRolloutActions(rollout({ status: 'paused', started_at: '2026-11-23T01:00:00Z' })),
    ).toEqual(['resume', 'abort', 'rollback']);
    expect(
      availableRolloutActions(rollout({ status: 'completed', started_at: '2026-11-23T01:00:00Z' })),
    ).toEqual(['rollback']);
    expect(availableRolloutActions(rollout({ status: 'aborted' }))).toEqual([]);
    expect(availableRolloutActions(null)).toEqual([]);
  });

  it('does not offer plan rollback without a rollback version', () => {
    expect(
      availableRolloutActions(rollout({ status: 'completed', rollback_version: '' })),
    ).toEqual([]);
  });
});

describe('status labels', () => {
  it('covers every backend rollout and target state', () => {
    expect(Object.keys(ROLLOUT_STATUS_LABELS)).toHaveLength(5);
    expect(Object.keys(TARGET_STATUS_LABELS)).toHaveLength(10);
  });
});
```

**`frontend/src/pages/rollouts/status.tsx`**

```tsx
import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  PauseCircleOutlined,
  RollbackOutlined,
  SyncOutlined,
} from '@ant-design/icons';
import { Tag } from 'antd';
import type { ReactNode } from 'react';
import type {
  RolloutStatus,
  TargetStatus,
  WaveStatus,
} from '@/services/axivow/rollouts';
import {
  ROLLOUT_STATUS_LABELS,
  TARGET_STATUS_LABELS,
  WAVE_STATUS_LABELS,
} from './model';

const ROLLOUT_ICONS: Record<RolloutStatus, ReactNode> = {
  active: <SyncOutlined spin />,
  paused: <PauseCircleOutlined />,
  completed: <CheckCircleOutlined />,
  aborted: <CloseCircleOutlined />,
  rolled_back: <RollbackOutlined />,
};

const ROLLOUT_COLORS: Record<RolloutStatus, string> = {
  active: 'blue',
  paused: 'orange',
  completed: 'green',
  aborted: 'default',
  rolled_back: 'purple',
};

const WAVE_COLORS: Record<WaveStatus, string> = {
  pending: 'default',
  active: 'blue',
  paused: 'orange',
  completed: 'green',
  failed: 'red',
};

const TARGET_COLORS: Record<TargetStatus, string> = {
  pending: 'default',
  offered: 'blue',
  acknowledged: 'geekblue',
  downloading: 'cyan',
  applying: 'gold',
  restarted: 'purple',
  verified: 'green',
  failed: 'red',
  rolled_back: 'magenta',
  skipped: 'default',
};

export function RolloutStatusTag({ status }: { status: RolloutStatus }) {
  return (
    <Tag color={ROLLOUT_COLORS[status]} icon={ROLLOUT_ICONS[status]}>
      {ROLLOUT_STATUS_LABELS[status] ?? status}
    </Tag>
  );
}

export function WaveStatusTag({ status }: { status: WaveStatus }) {
  return (
    <Tag color={WAVE_COLORS[status]}>
      {WAVE_STATUS_LABELS[status] ?? status}
    </Tag>
  );
}

export function TargetStatusTag({ status }: { status: TargetStatus }) {
  return (
    <Tag color={TARGET_COLORS[status]}>
      {TARGET_STATUS_LABELS[status] ?? status}
    </Tag>
  );
}
```

**`frontend/src/pages/rollouts/index.tsx`**

```tsx
import { PlusOutlined, RocketOutlined } from '@ant-design/icons';
import { useModel, useNavigate } from '@umijs/max';
import {
  Alert,
  Button,
  Progress,
  Select,
  Space,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import {
  type AgentRollout,
  listRollouts,
  rolloutProgress,
} from '@/services/axivow/rollouts';
import {
  currentWave,
  formatWindow,
  ROLLOUT_STATUS_LABELS,
  ROLLOUT_STATUS_ORDER,
} from './model';
import { RolloutStatusTag, WaveStatusTag } from './status';

const PAGE_SIZE = 10;

function ProgressCell({ rollout }: { rollout: AgentRollout }) {
  const progress = rolloutProgress(rollout);
  if (progress.total === 0) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  return (
    <div style={{ minWidth: 140 }}>
      <Progress
        percent={progress.percent}
        size="small"
        format={() => `${progress.verified}/${progress.total} 已验证`}
      />
      {progress.failed > 0 ? (
        <Typography.Text type="danger" style={{ fontSize: 12 }}>
          {progress.failed} 个失败
        </Typography.Text>
      ) : null}
    </div>
  );
}

export default function RolloutsPage() {
  const navigate = useNavigate();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制按钮可见性；写操作授权由 Backend 重新校验。
  const canUpdate = permissions.includes('endpoints:update');
  const [status, setStatus] = useState<string>();

  const list = usePagedList<AgentRollout>({
    key: status ?? '',
    fetcher: (cursor) =>
      listRollouts({ cursor, limit: PAGE_SIZE, status }),
  });

  return (
    <>
      <PageHeading
        icon={<RocketOutlined />}
        title="升级计划"
        subtitle="按设备组分波次灰度下发 Agent 新版本；只有端点心跳确认目标版本才算成功"
        actions={
          canUpdate ? (
            <Button type="primary" icon={<PlusOutlined />}>
              创建升级计划
            </Button>
          ) : undefined
        }
      />
      <Space wrap>
        <Select
          aria-label="计划状态"
          placeholder="全部状态"
          allowClear
          value={status}
          onChange={setStatus}
          style={{ width: 160 }}
          options={ROLLOUT_STATUS_ORDER.map((value) => ({
            value,
            label: ROLLOUT_STATUS_LABELS[value],
          }))}
        />
      </Space>
      {list.error && (
        <Alert
          type="error"
          showIcon
          title="升级计划加载失败"
          description={`${pagedFailureNote(list.error, list.lastSuccessAt)}当前列表不完整，不代表没有更多计划。`}
          action={
            <Button size="small" onClick={list.reload}>
              重试
            </Button>
          }
        />
      )}
      <Table<AgentRollout>
        rowKey="id"
        loading={list.loading}
        dataSource={list.items}
        pagination={false}
        locale={{ emptyText: '还没有升级计划' }}
        columns={[
          {
            title: '目标版本',
            dataIndex: 'target_version',
            width: 130,
            render: (value: string) => `v${value}`,
          },
          {
            title: '状态',
            dataIndex: 'status',
            width: 120,
            render: (value: AgentRollout['status']) => (
              <RolloutStatusTag status={value} />
            ),
          },
          {
            title: '进度',
            width: 220,
            render: (_, record) => <ProgressCell rollout={record} />,
          },
          {
            title: '当前波次',
            width: 170,
            render: (_, record) => {
              const wave = currentWave(record);
              if (!wave) {
                return <Typography.Text type="secondary">未开始</Typography.Text>;
              }
              return (
                <Space size={6}>
                  <WaveStatusTag status={wave.status} />
                  <span>
                    第 {wave.seq} 波（{wave.percent}%）
                  </span>
                </Space>
              );
            },
          },
          {
            title: '计划窗口',
            width: 280,
            render: (_, record) =>
              formatWindow(record.window_start, record.window_end),
          },
          {
            title: '创建时间',
            dataIndex: 'created_at',
            width: 180,
            render: (value: string) => new Date(value).toLocaleString(),
          },
          {
            title: '操作',
            width: 90,
            render: (_, record) => (
              <Button
                type="link"
                size="small"
                onClick={() => navigate(`/inventory/rollouts/${record.id}`)}
              >
                查看
              </Button>
            ),
          },
        ]}
      />
      <Space style={{ marginTop: 12 }}>
        <Button size="small" disabled={!list.hasPrev} onClick={list.prev}>
          上一页
        </Button>
        <Button size="small" disabled={!list.hasNext} onClick={list.next}>
          下一页
        </Button>
        <Typography.Text type="secondary">
          第 {list.page} 页
          {list.total === undefined ? '' : ` · 共 ${list.total} 个计划`}
        </Typography.Text>
      </Space>
    </>
  );
}
```

> Task 14 会把 `创建升级计划` 按钮接到创建向导；Task 15 的详情路由在 Task 15 中加入。Task 13 结束时按钮仅作为入口占位（无 onClick），列表页测试只断言其可见性。

**`frontend/src/pages/rollouts/index.test.tsx`**

```tsx
import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  listRollouts: vi.fn(),
  navigate: vi.fn(),
  permissions: ['endpoints:read', 'endpoints:update'] as string[],
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: { currentUser: { permissions: api.permissions } },
  }),
  useNavigate: () => api.navigate,
}));

vi.mock('@/services/axivow/rollouts', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/rollouts')>();
  return { ...actual, listRollouts: api.listRollouts };
});

import RolloutsPage from './index';

const rollout = {
  id: 'r1',
  target_version: '0.5.0',
  rollback_version: '0.4.6',
  status: 'active',
  scope: { type: 'group', group_ids: ['g1'] },
  failure_threshold: 0.1,
  auto_advance: false,
  window_start: null,
  window_end: null,
  pause_reason: '',
  created_at: '2026-11-22T00:00:00Z',
  started_at: '2026-11-22T01:00:00Z',
  completed_at: null,
  waves: [
    {
      id: 'w1',
      seq: 1,
      percent: 10,
      status: 'completed',
      started_at: null,
      completed_at: null,
      total: 2,
      counts: { verified: 2 },
    },
    {
      id: 'w2',
      seq: 2,
      percent: 40,
      status: 'active',
      started_at: null,
      completed_at: null,
      total: 2,
      counts: { verified: 1, failed: 1 },
    },
  ],
};

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.permissions = ['endpoints:read', 'endpoints:update'];
  api.listRollouts.mockResolvedValue({
    items: [rollout],
    next_cursor: null,
    total: 1,
  });
});

describe('RolloutsPage', () => {
  it('renders version, status, progress and the current wave', async () => {
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect.element(page.getByText('进行中')).toBeVisible();
    await expect
      .element(page.getByText('3/4 已验证', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('第 2 波（40%）', { exact: false }))
      .toBeVisible();
    await expect.element(page.getByText('1 个失败')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '创建升级计划' }))
      .toBeVisible();
  });

  it('hides the create entry without endpoints:update', async () => {
    api.permissions = ['endpoints:read'];
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '创建升级计划' }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /查\s*看/ }))
      .toBeVisible();
  });

  it('reports a load failure instead of an empty plan list', async () => {
    api.listRollouts.mockRejectedValue(new Error('rollouts_unavailable'));
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );

    await expect
      .element(page.getByText('升级计划加载失败'))
      .toBeVisible();
    await expect
      .element(page.getByText('rollouts_unavailable', { exact: false }))
      .toBeVisible();
    await expect.element(page.getByText('还没有升级计划')).not.toBeInTheDocument();
  });

  it('navigates to the plan detail on 查看', async () => {
    await render(
      <AntApp>
        <RolloutsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: /查\s*看/ }).click();
    expect(api.navigate).toHaveBeenCalledWith('/inventory/rollouts/r1');
  });
});
```

---

### Task 14: 创建向导

**Files**
- Create: `frontend/src/pages/rollouts/service.ts`（页面内聚服务：设备组列表）
- Create: `frontend/src/pages/rollouts/create-wizard.tsx`
- Create: `frontend/src/pages/rollouts/create-wizard.test.tsx`
- Modify: `frontend/src/pages/rollouts/index.tsx`（挂载向导：按钮打开 Modal，创建成功跳详情）

**Interfaces**
- `service.ts`：`listEndpointGroups(): Promise<{ items: EndpointGroup[]; next_cursor: string | null }>`，对应已存在的 `GET /api/v1/endpoint-groups`（`api/openapi/axivow.yaml`，`endpoints:read`）。
- `create-wizard.tsx` 导出：
  - `CreateWizard({ open, onClose, onCreated })`，`onCreated(rollout: AgentRollout)`。
  - `buildCreateInput(values: WizardValues, dryRun: boolean): CreateRolloutInput`（纯函数，负责百分比→小数、Dayjs→ISO）。
  - `PreflightPanel({ result }: { result: RolloutPreflightResult | null })`（预检问题与预览渲染，便于独立测试）。
- 交互流程：填写目标版本、设备组、波次、失败阈值、窗口、自动推进、回滚版本 → 点「预检」以 `dry_run:true` 创建请求 → 展示 issues 与预览 → 预检通过才允许「创建升级计划」（`dry_run:false`）。

- [ ] 先用 antd MCP 确认 `Modal`、`Select`、`DatePicker.RangePicker`、`InputNumber`、`Form.List` 在 antd v6 的用法（`Form.List` 的 `rules` 与 `meta.errors` 已确认存在）。
- [ ] 先写 `create-wizard.test.tsx`，运行 `npx vitest run src/pages/rollouts/create-wizard.test.tsx`，确认失败。
- [ ] 实现 `service.ts`、`create-wizard.tsx`，并改 `index.tsx` 挂载；重复运行直到通过。
- [ ] 回归列表页：`npx vitest run src/pages/rollouts/index.test.tsx`。
- [ ] 任务末尾运行 `npx tsc --noEmit` 与 `npx antd lint ./src`。

**`frontend/src/pages/rollouts/service.ts`**

```ts
import { request } from '@umijs/max';

/** 设备组列表（GET /api/v1/endpoint-groups，endpoints:read）。 */
export type EndpointGroup = {
  id: string;
  name: string;
  labels?: Record<string, string>;
  created_at: string;
};

export async function listEndpointGroups(): Promise<{
  items: EndpointGroup[];
  next_cursor: string | null;
}> {
  return request('/api/v1/endpoint-groups', {
    method: 'GET',
    params: { limit: 200 },
  });
}
```

**`frontend/src/pages/rollouts/create-wizard.tsx`**

```tsx
import { MinusCircleOutlined, PlusOutlined } from '@ant-design/icons';
import { App, Alert, Button, DatePicker, Form, InputNumber, Modal, Select, Space, Switch, Table, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import type { Dayjs } from 'dayjs';
import { useEffect, useMemo, useState } from 'react';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type AgentRollout,
  type CreateRolloutInput,
  createRollout,
  type RolloutPreflightResult,
  rolloutErrorBody,
  rolloutIssueLabel,
} from '@/services/axivow/rollouts';
import { listAgentReleases } from '@/services/ant-design-pro/api';
import { type EndpointGroup, listEndpointGroups } from './service';

export type WizardValues = {
  target_version: string;
  group_ids: string[];
  waves: { percent: number }[];
  failure_threshold: number;
  auto_advance: boolean;
  window?: [Dayjs | null, Dayjs | null] | null;
  rollback_version?: string;
};

export type CreateWizardProps = {
  open: boolean;
  onClose: () => void;
  onCreated: (rollout: AgentRollout) => void;
};

/** 百分比输入转服务端 0..1 小数；窗口转 ISO；dry_run 由调用方决定。 */
export function buildCreateInput(
  values: WizardValues,
  dryRun: boolean,
): CreateRolloutInput {
  return {
    target_version: values.target_version,
    scope: { type: 'group', group_ids: values.group_ids ?? [] },
    waves: (values.waves ?? []).map((wave) => ({ percent: wave.percent })),
    failure_threshold: (values.failure_threshold ?? 0) / 100,
    auto_advance: Boolean(values.auto_advance),
    window_start: values.window?.[0]
      ? values.window[0].toISOString()
      : undefined,
    window_end: values.window?.[1] ? values.window[1].toISOString() : undefined,
    rollback_version: values.rollback_version || undefined,
    dry_run: dryRun,
  };
}

function CountTags({
  title,
  data,
}: {
  title: string;
  data: Record<string, number>;
}) {
  const entries = Object.entries(data ?? {});
  return (
    <div>
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {title}
      </Typography.Text>
      <div style={{ marginTop: 4 }}>
        {entries.length ? (
          <Space size={[4, 4]} wrap>
            {entries.map(([key, count]) => (
              <Tag key={key}>
                {key} × {count}
              </Tag>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        )}
      </div>
    </div>
  );
}

/** 预检问题与 dry-run 预览；预检失败时 preview 为空，不能展示伪造的数量。 */
export function PreflightPanel({
  result,
}: {
  result: RolloutPreflightResult | null;
}) {
  if (!result) return null;
  const passed = result.ok && result.issues.length === 0;
  return (
    <Space orientation="vertical" size="small" style={{ width: '100%' }}>
      <Alert
        showIcon
        type={passed ? 'success' : 'error'}
        title={passed ? '预检通过' : '预检未通过'}
        description={
          passed ? '以下为本次计划的范围预览，尚未下发任何 offer。' : undefined
        }
      />
      {result.issues.length > 0 ? (
        <ul style={{ margin: 0, paddingInlineStart: 20 }}>
          {result.issues.map((issue, index) => (
            <li key={`${issue.code}-${index}`}>
              <Typography.Text strong>
                {rolloutIssueLabel(issue.code)}
              </Typography.Text>
              ：{issue.message}
              {issue.endpoint_ids?.length
                ? `（影响 ${issue.endpoint_ids.length} 台端点）`
                : ''}
            </li>
          ))}
        </ul>
      ) : null}
      {result.preview ? (
        <>
          <Typography.Text>
            共 {result.preview.total} 台端点
          </Typography.Text>
          <CountTags title="按系统" data={result.preview.by_os} />
          <CountTags title="按架构" data={result.preview.by_arch} />
          <CountTags title="按当前版本" data={result.preview.by_version} />
          <Table
            size="small"
            rowKey="seq"
            pagination={false}
            dataSource={result.preview.waves}
            columns={[
              {
                title: '波次',
                dataIndex: 'seq',
                width: 90,
                render: (value: number) => `第 ${value} 波`,
              },
              {
                title: '比例',
                dataIndex: 'percent',
                width: 90,
                render: (value: number) => `${value}%`,
              },
              {
                title: '端点',
                dataIndex: 'endpoint_ids',
                render: (ids: string[]) => `${ids.length} 台`,
              },
            ]}
          />
        </>
      ) : null}
    </Space>
  );
}

function uniqueVersions(releases: { version: string }[]): string[] {
  return [...new Set(releases.map((release) => release.version))].sort((a, b) =>
    b.localeCompare(a, undefined, { numeric: true }),
  );
}

export default function CreateWizard({
  open,
  onClose,
  onCreated,
}: CreateWizardProps) {
  const { message } = App.useApp();
  const [form] = Form.useForm<WizardValues>();
  const [versions, setVersions] = useState<string[]>([]);
  const [groups, setGroups] = useState<EndpointGroup[]>([]);
  const [optionsError, setOptionsError] = useState('');
  const [checking, setChecking] = useState(false);
  const [creating, setCreating] = useState(false);
  const [preflight, setPreflight] = useState<RolloutPreflightResult | null>(
    null,
  );
  const [preflightInput, setPreflightInput] =
    useState<CreateRolloutInput | null>(null);

  useEffect(() => {
    if (!open) return;
    let alive = true;
    form.resetFields();
    setPreflight(null);
    setPreflightInput(null);
    setOptionsError('');
    Promise.all([listAgentReleases(), listEndpointGroups()])
      .then(([releaseResult, groupResult]) => {
        if (!alive) return;
        setVersions(uniqueVersions(releaseResult.items ?? []));
        setGroups(groupResult.items ?? []);
      })
      .catch((error) => {
        if (!alive) return;
        setVersions([]);
        setGroups([]);
        setOptionsError(
          apiErrorMessage(error, '加载发布版本或设备组失败'),
        );
      });
    return () => {
      alive = false;
    };
  }, [open, form]);

  const preflightOk = Boolean(
    preflight?.ok &&
      preflight.issues.length === 0 &&
      preflightInput !== null,
  );

  const versionOptions = useMemo(
    () => versions.map((version) => ({ value: version, label: `v${version}` })),
    [versions],
  );

  const runPreflight = async () => {
    let values: WizardValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    const input = buildCreateInput(values, true);
    setChecking(true);
    try {
      const result = await createRollout(input);
      setPreflight(result);
      setPreflightInput(
        result.ok && result.issues.length === 0 ? input : null,
      );
    } catch (error) {
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        setPreflight({ ok: false, issues: body.issues, preview: null });
        setPreflightInput(null);
      } else {
        setPreflight(null);
        setPreflightInput(null);
        message.error(apiErrorMessage(error, '预检失败'));
      }
    } finally {
      setChecking(false);
    }
  };

  const create = async () => {
    if (!preflightOk || !preflightInput) return;
    setCreating(true);
    try {
      const result = await createRollout({ ...preflightInput, dry_run: false });
      if (!result.rollout) {
        message.error('创建失败：服务端未返回计划');
        return;
      }
      message.success(
        `升级计划已创建，目标版本 v${result.rollout.target_version}`,
      );
      onCreated(result.rollout);
      onClose();
    } catch (error) {
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        setPreflight({ ok: false, issues: body.issues, preview: null });
      }
      message.error(apiErrorMessage(error, '创建升级计划失败'));
    } finally {
      setCreating(false);
    }
  };

  return (
    <Modal
      open={open}
      title="创建升级计划"
      width={760}
      onCancel={() => {
        if (!checking && !creating) onClose();
      }}
      destroyOnHidden
      footer={[
        <Button
          key="cancel"
          disabled={creating}
          onClick={onClose}
        >
          取消
        </Button>,
        <Button key="preflight" loading={checking} onClick={() => void runPreflight()}>
          预检
        </Button>,
        <Button
          key="create"
          type="primary"
          disabled={!preflightOk}
          loading={creating}
          onClick={() => void create()}
        >
          创建升级计划
        </Button>,
      ]}
    >
      {optionsError ? (
        <Alert
          type="warning"
          showIcon
          title="发布索引或设备组加载失败"
          description={`${optionsError}。修正后可关闭窗口重试。`}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={{
          waves: [{ percent: 10 }, { percent: 40 }, { percent: 50 }],
          failure_threshold: 10,
          auto_advance: false,
        }}
        onValuesChange={() => {
          // 任一字段变化后旧预检结果失效，避免用过期预览创建计划。
          setPreflight(null);
          setPreflightInput(null);
        }}
      >
        <Form.Item
          name="target_version"
          label="目标版本"
          rules={[{ required: true, message: '请选择发布索引中的目标版本' }]}
        >
          <Select
            aria-label="目标版本"
            showSearch
            placeholder="选择发布索引中的版本"
            options={versionOptions}
          />
        </Form.Item>
        <Form.Item
          name="group_ids"
          label="设备组"
          rules={[{ required: true, message: '至少选择一个设备组' }]}
        >
          <Select
            aria-label="设备组"
            mode="multiple"
            placeholder="选择设备组（创建时快照，后续组变化不影响本计划）"
            options={groups.map((group) => ({
              value: group.id,
              label: group.name,
            }))}
          />
        </Form.Item>
        <Form.Item label="波次比例（总和必须为 100%）" required>
          <Form.List
            name="waves"
            rules={[
              {
                validator: async (_, value?: { percent?: number }[]) => {
                  const waves = value ?? [];
                  if (waves.length === 0) {
                    throw new Error('至少需要一个波次');
                  }
                  const total = waves.reduce(
                    (sum, wave) => sum + (wave?.percent ?? 0),
                    0,
                  );
                  if (total !== 100) {
                    throw new Error(`当前合计 ${total}%，必须等于 100%`);
                  }
                },
              },
            ]}
          >
            {(fields, { add, remove }, { errors }) => (
              <>
                {fields.map((field, index) => (
                  <Space key={field.key} align="baseline">
                    <Form.Item
                      {...field}
                      rules={[{ required: true, message: '请填写比例' }]}
                    >
                      <InputNumber
                        min={1}
                        max={100}
                        precision={0}
                        aria-label={`第 ${index + 1} 波比例`}
                        placeholder="比例"
                      />
                    </Form.Item>
                    <Button
                      type="text"
                      aria-label={`删除第 ${index + 1} 波`}
                      icon={<MinusCircleOutlined />}
                      disabled={fields.length === 1}
                      onClick={() => remove(field.name)}
                    />
                  </Space>
                ))}
                <Button
                  type="dashed"
                  icon={<PlusOutlined />}
                  onClick={() => add({ percent: 10 })}
                >
                  添加波次
                </Button>
                <Form.ErrorList errors={errors} />
              </>
            )}
          </Form.List>
        </Form.Item>
        <Form.Item
          name="failure_threshold"
          label="失败阈值（已结束 target 中失败占比超过该值则自动暂停，P1 仅作为计划参数）"
          rules={[{ required: true, message: '请填写失败阈值' }]}
        >
          <InputNumber min={0} max={100} precision={0} style={{ width: 160 }} />
        </Form.Item>
        <Form.Item name="auto_advance" label="自动推进" valuePropName="checked">
          <Switch />
        </Form.Item>
        <Form.Item name="window" label="执行窗口（可选）">
          <DatePicker.RangePicker
            showTime
            style={{ width: '100%' }}
            disabledDate={(current) =>
              current.isBefore(dayjs().startOf('day'))
            }
          />
        </Form.Item>
        <Form.Item name="rollback_version" label="回滚版本（可选）">
          <Select
            aria-label="回滚版本"
            allowClear
            placeholder="选择回滚版本（必须存在于发布索引）"
            options={versionOptions}
          />
        </Form.Item>
      </Form>
      <PreflightPanel result={preflight} />
    </Modal>
  );
}
```

**列表页挂载改动**（`frontend/src/pages/rollouts/index.tsx`）

```tsx
import CreateWizard from './create-wizard';
// ...
  const [wizardOpen, setWizardOpen] = useState(false);
// PageHeading actions:
          canUpdate ? (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setWizardOpen(true)}
            >
              创建升级计划
            </Button>
          ) : undefined
// 页面末尾：
      <CreateWizard
        open={wizardOpen}
        onClose={() => setWizardOpen(false)}
        onCreated={(rollout) => navigate(`/inventory/rollouts/${rollout.id}`)}
      />
```

**`frontend/src/pages/rollouts/create-wizard.test.tsx`**

```tsx
import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  createRollout: vi.fn(),
  listAgentReleases: vi.fn(),
  listEndpointGroups: vi.fn(),
  onCreated: vi.fn(),
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: {
      currentUser: {
        permissions: ['endpoints:read', 'endpoints:update'],
      },
    },
  }),
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, listAgentReleases: api.listAgentReleases };
});

vi.mock('@/services/axivow/rollouts', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/rollouts')>();
  return { ...actual, createRollout: api.createRollout };
});

vi.mock('./service', () => ({
  listEndpointGroups: api.listEndpointGroups,
}));

import CreateWizard, { buildCreateInput, PreflightPanel } from './create-wizard';

const rollout = {
  id: 'r9',
  target_version: '0.5.0',
  rollback_version: '',
  status: 'active',
  scope: { type: 'group', group_ids: ['g1'] },
  failure_threshold: 0.1,
  auto_advance: false,
  window_start: null,
  window_end: null,
  pause_reason: '',
  created_at: '2026-11-22T00:00:00Z',
  started_at: null,
  completed_at: null,
  waves: [],
};

beforeEach(async () => {
  await page.viewport(1280, 1200);
  vi.clearAllMocks();
  api.listAgentReleases.mockResolvedValue({
    items: [
      { version: '0.5.0', os: 'darwin', arch: 'arm64' },
      { version: '0.4.6', os: 'darwin', arch: 'arm64' },
    ],
  });
  api.listEndpointGroups.mockResolvedValue({
    items: [{ id: 'g1', name: '办公区 Mac', created_at: '2026-11-01T00:00:00Z' }],
    next_cursor: null,
  });
  api.createRollout.mockResolvedValue({
    ok: false,
    issues: [
      {
        code: 'artifact_missing',
        message: 'windows/arm64 缺少 0.5.0 制品',
        endpoint_ids: ['ep-1', 'ep-2'],
      },
    ],
    preview: null,
  });
});

async function selectScope() {
  await page.getByRole('combobox', { name: '目标版本' }).click();
  await page.getByText('v0.5.0', { exact: true }).click();
  await page.getByRole('combobox', { name: '设备组' }).click();
  await page.getByText('办公区 Mac', { exact: true }).click();
  await userEvent.keyboard('{Escape}');
}

describe('buildCreateInput', () => {
  it('converts percent threshold to a fraction and keeps dry_run explicit', () => {
    const input = buildCreateInput(
      {
        target_version: '0.5.0',
        group_ids: ['g1'],
        waves: [{ percent: 10 }, { percent: 90 }],
        failure_threshold: 10,
        auto_advance: false,
      },
      true,
    );
    expect(input.failure_threshold).toBeCloseTo(0.1);
    expect(input.scope).toEqual({ type: 'group', group_ids: ['g1'] });
    expect(input.dry_run).toBe(true);
    expect(input.window_start).toBeUndefined();
  });
});

describe('PreflightPanel', () => {
  it('lists issue labels, affected endpoints and the preview', () => {
    render(
      <PreflightPanel
        result={{
          ok: false,
          issues: [
            {
              code: 'below_min_source_version',
              message: '0.3.0 低于最低来源版本 0.4.0',
              endpoint_ids: ['ep-3'],
            },
          ],
          preview: null,
        }}
      />,
    );
    expect(
      page.getByText('当前版本低于最低升级来源版本', { exact: false }),
    ).toBeTruthy();
    expect(page.getByText('影响 1 台端点', { exact: false })).toBeTruthy();
  });
});

describe('CreateWizard', () => {
  it('runs dry_run first and blocks creation when preflight fails', async () => {
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await expect.element(page.getByRole('combobox', { name: '目标版本' })).toBeVisible();
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();

    await expect
      .element(page.getByText('预检未通过', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('缺少目标版本制品', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('影响 2 台端点', { exact: false }))
      .toBeVisible();

    expect(api.createRollout.mock.calls[0][0]).toMatchObject({
      dry_run: true,
      target_version: '0.5.0',
      scope: { type: 'group', group_ids: ['g1'] },
    });
    const createButton = page.getByRole('button', { name: '创建升级计划' });
    await expect.element(createButton).toBeDisabled();
    expect(api.onCreated).not.toHaveBeenCalled();
  });

  it('creates with dry_run=false after a clean preflight', async () => {
    api.createRollout
      .mockResolvedValueOnce({
        ok: true,
        issues: [],
        preview: {
          total: 3,
          by_os: { darwin: 3 },
          by_arch: { arm64: 3 },
          by_version: { '0.4.6': 3 },
          waves: [
            { seq: 1, percent: 10, endpoint_ids: ['ep-1'] },
            { seq: 2, percent: 40, endpoint_ids: ['ep-2'] },
            { seq: 3, percent: 50, endpoint_ids: ['ep-3'] },
          ],
        },
      })
      .mockResolvedValueOnce({
        ok: true,
        issues: [],
        preview: null,
        rollout,
      });
    await render(
      <AntApp>
        <CreateWizard open onClose={() => {}} onCreated={api.onCreated} />
      </AntApp>,
    );
    await selectScope();
    await page.getByRole('button', { name: /预\s*检/ }).click();

    await expect.element(page.getByText('预检通过')).toBeVisible();
    await expect
      .element(page.getByText('darwin × 3', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByText('第 3 波', { exact: false }))
      .toBeVisible();

    await page.getByRole('button', { name: '创建升级计划' }).click();
    await expect
      .element(page.getByText('升级计划已创建', { exact: false }))
      .toBeVisible();
    expect(api.createRollout.mock.calls[1][0]).toMatchObject({
      dry_run: false,
      target_version: '0.5.0',
    });
    expect(api.onCreated).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'r9' }),
    );
  });
});
```

> 选择器说明：`Select` 的 `aria-label` 是必要的无障碍属性，也让测试用 `getByRole('combobox', { name })` 稳定定位；选项文本用 `exact: true` 避免与已选值重复匹配。

---

### Task 15: 计划详情页与端点页目标版本

**Files**
- Create: `frontend/src/pages/rollouts/detail.tsx`
- Create: `frontend/src/pages/rollouts/detail.test.tsx`
- Create: `frontend/src/pages/endpoints/version-cell.tsx`
- Create: `frontend/src/pages/endpoints/version-cell.test.tsx`
- Modify: `frontend/config/routes.ts`（新增详情路由）
- Modify: `frontend/src/services/axivow/inventory.ts`（`EndpointRow` 类型）
- Modify: `frontend/src/pages/endpoints/index.tsx`（导入版本单元格、新增「目标版本」列）

**Interfaces**
- 路由：`/inventory/rollouts/:id`，`hideInMenu: true`，`access: 'canEndpoints'`。
- 详情页动作：start/promote/resume 直接确认；pause/abort/rollback 必须填写原因（写入审计）。动作成功只提示「已提交」，不声称已执行。
- `version-cell.tsx` 导出：`AgentVersion({ version })`（从 endpoints 页原样迁移）与 `TargetVersion({ actual, target })`。
- `inventory.ts` 导出 `EndpointRow = Endpoint & { target_agent_version?: string | null }`，`listEndpointsPage` 返回 `EndpointRow`。

**路由改动**（`frontend/config/routes.ts`，紧接 Task 13 的 `/inventory/rollouts` 之后）

```ts
      {
        path: '/inventory/rollouts/:id',
        name: '升级计划详情',
        access: 'canEndpoints',
        component: './rollouts/detail',
        hideInMenu: true,
      },
```

- [ ] 先用 antd MCP 确认 `Descriptions`（`items`）、`Progress`、`Input.TextArea`、`Modal` 的 v6 props。
- [ ] 先写 `detail.test.tsx` 与 `version-cell.test.tsx`，运行 `npx vitest run src/pages/rollouts/detail.test.tsx src/pages/endpoints/version-cell.test.tsx`，确认失败。
- [ ] 实现 `detail.tsx`、`version-cell.tsx`，改 `inventory.ts` 与 `endpoints/index.tsx`；重复运行直到通过。
- [ ] 任务末尾运行 `npx tsc --noEmit` 与 `npx antd lint ./src`。

**`frontend/src/pages/rollouts/detail.tsx`**

```tsx
import { ReloadOutlined, RocketOutlined } from '@ant-design/icons';
import { useModel, useNavigate, useParams } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Input,
  Modal,
  Progress,
  Select,
  Space,
  Table,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { PageHeading } from '@/components/SecurityPage';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type AgentRollout,
  getRollout,
  listRolloutTargets,
  type RolloutAction,
  rolloutAction,
  rolloutProgress,
  type RolloutTarget,
  type RolloutWave,
} from '@/services/axivow/rollouts';
import { availableRolloutActions, formatWindow } from './model';
import {
  RolloutStatusTag,
  TargetStatusTag,
  WaveStatusTag,
} from './status';

const PAGE_SIZE = 20;

const ACTION_META: Record<
  RolloutAction,
  { label: string; hint: string; reasonRequired: boolean; danger?: boolean }
> = {
  start: {
    label: '启动',
    hint: '启动第一波，向当前波次端点投递升级 offer。',
    reasonRequired: false,
  },
  promote: {
    label: '推进下一波',
    hint: '未等当前波次全部结束就推进；后续波次仍按计划投递。',
    reasonRequired: false,
  },
  pause: {
    label: '暂停',
    hint: '暂停后不再投递新 offer；已收到的 offer 允许完成。',
    reasonRequired: true,
  },
  resume: {
    label: '恢复',
    hint: '恢复后继续投递当前波次。',
    reasonRequired: false,
  },
  abort: {
    label: '中止',
    hint: '中止后不再物化新 offer；未连接端点按 offer TTL 置为 skipped。',
    reasonRequired: true,
    danger: true,
  },
  rollback: {
    label: '计划级回滚',
    hint: '按回滚版本创建反向计划，只对已 verified 的端点生成降级 offer。',
    reasonRequired: true,
    danger: true,
  },
};

function WaveTable({ waves }: { waves: RolloutWave[] }) {
  return (
    <Table<RolloutWave>
      rowKey="id"
      size="small"
      pagination={false}
      dataSource={waves}
      locale={{ emptyText: '尚无波次' }}
      columns={[
        {
          title: '波次',
          dataIndex: 'seq',
          width: 90,
          render: (value: number) => `第 ${value} 波`,
        },
        {
          title: '比例',
          dataIndex: 'percent',
          width: 90,
          render: (value: number) => `${value}%`,
        },
        {
          title: '状态',
          dataIndex: 'status',
          width: 120,
          render: (value: RolloutWave['status']) => (
            <WaveStatusTag status={value} />
          ),
        },
        {
          title: '端点',
          width: 100,
          render: (_, wave) => `${wave.total} 台`,
        },
        {
          title: '已验证',
          width: 100,
          render: (_, wave) => wave.counts.verified ?? 0,
        },
        {
          title: '失败',
          width: 90,
          render: (_, wave) => wave.counts.failed ?? 0,
        },
        {
          title: '跳过',
          width: 90,
          render: (_, wave) => wave.counts.skipped ?? 0,
        },
      ]}
    />
  );
}

export default function RolloutDetailPage() {
  const { id = '' } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 只控制按钮可见性；写操作授权由 Backend 重新校验。
  const canUpdate = permissions.includes('endpoints:update');

  const [rollout, setRollout] = useState<AgentRollout | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [targetStatus, setTargetStatus] = useState<string>();
  const [targetOS, setTargetOS] = useState<string>();
  const [pending, setPending] = useState<RolloutAction | null>(null);
  const [reason, setReason] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const loadRollout = useCallback(async () => {
    if (!id) return;
    setLoading(true);
    try {
      setRollout(await getRollout(id));
      setError('');
    } catch (caught) {
      setError(apiErrorMessage(caught, '加载升级计划失败'));
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void loadRollout();
  }, [loadRollout]);

  const targets = usePagedList<RolloutTarget>({
    key: `${id}|${targetStatus ?? ''}|${targetOS ?? ''}`,
    fetcher: (cursor) =>
      listRolloutTargets(id, {
        cursor,
        limit: PAGE_SIZE,
        status: targetStatus,
        os: targetOS,
      }),
    enabled: Boolean(id),
  });

  const actions = canUpdate ? availableRolloutActions(rollout) : [];
  const progress = rollout ? rolloutProgress(rollout) : null;

  const refresh = () => {
    void loadRollout();
    targets.reload();
  };

  const submitAction = async () => {
    if (!pending) return;
    const meta = ACTION_META[pending];
    const trimmed = reason.trim();
    if (meta.reasonRequired && !trimmed) {
      message.error('请填写原因');
      return;
    }
    setSubmitting(true);
    try {
      await rolloutAction(id, pending, trimmed ? { reason: trimmed } : undefined);
      message.success(`${meta.label}请求已提交，端点回报后状态才会变化`);
      setPending(null);
      setReason('');
      refresh();
    } catch (caught) {
      message.error(apiErrorMessage(caught, `${meta.label}失败`));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <>
      <PageHeading
        icon={<RocketOutlined />}
        title="升级计划"
        subtitle={
          rollout
            ? `目标版本 v${rollout.target_version} · 创建于 ${new Date(rollout.created_at).toLocaleString()}`
            : '加载中'
        }
        actions={
          <Space>
            <Button onClick={() => navigate('/inventory/rollouts')}>
              返回列表
            </Button>
            <Button icon={<ReloadOutlined />} onClick={refresh} loading={loading}>
              刷新
            </Button>
          </Space>
        }
      />
      {error ? (
        <Alert
          type="error"
          showIcon
          title="加载升级计划失败"
          description={error}
          action={
            <Button size="small" onClick={() => void loadRollout()}>
              重试
            </Button>
          }
        />
      ) : null}
      {rollout ? (
        <>
          {rollout.pause_reason ? (
            <Alert
              type="warning"
              showIcon
              title="计划已暂停"
              description={rollout.pause_reason}
            />
          ) : null}
          <Descriptions
            bordered
            size="small"
            column={3}
            items={[
              {
                key: 'status',
                label: '状态',
                children: <RolloutStatusTag status={rollout.status} />,
              },
              {
                key: 'target',
                label: '目标版本',
                children: `v${rollout.target_version}`,
              },
              {
                key: 'rollback',
                label: '回滚版本',
                children: rollout.rollback_version
                  ? `v${rollout.rollback_version}`
                  : '未指定',
              },
              {
                key: 'threshold',
                label: '失败阈值',
                children: `${Math.round(rollout.failure_threshold * 100)}%`,
              },
              {
                key: 'auto',
                label: '自动推进',
                children: rollout.auto_advance ? '是' : '否',
              },
              {
                key: 'window',
                label: '执行窗口',
                children: formatWindow(
                  rollout.window_start,
                  rollout.window_end,
                ),
              },
            ]}
          />
          {progress && progress.total > 0 ? (
            <Progress
              percent={progress.percent}
              format={() =>
                `${progress.verified}/${progress.total} 已验证，${progress.failed} 失败`
              }
            />
          ) : null}
          {actions.length > 0 ? (
            <Space wrap>
              {actions.map((action) => (
                <Button
                  key={action}
                  danger={ACTION_META[action].danger}
                  onClick={() => {
                    setReason('');
                    setPending(action);
                  }}
                >
                  {ACTION_META[action].label}
                </Button>
              ))}
            </Space>
          ) : null}
          <div>
            <Typography.Title level={5}>波次</Typography.Title>
            <WaveTable waves={rollout.waves ?? []} />
          </div>
          <div>
            <Typography.Title level={5}>目标端点</Typography.Title>
            <Space wrap style={{ marginBottom: 8 }}>
              <Select
                aria-label="目标状态"
                placeholder="全部状态"
                allowClear
                value={targetStatus}
                onChange={setTargetStatus}
                style={{ width: 170 }}
                options={[
                  { value: 'pending', label: '待投递' },
                  { value: 'offered', label: '已投递' },
                  { value: 'acknowledged', label: '已接收' },
                  { value: 'downloading', label: '下载中' },
                  { value: 'applying', label: '替换中' },
                  { value: 'restarted', label: '已重启待确认' },
                  { value: 'verified', label: '已验证' },
                  { value: 'failed', label: '失败' },
                  { value: 'rolled_back', label: '已回滚' },
                  { value: 'skipped', label: '已跳过' },
                ]}
              />
              <Select
                aria-label="目标系统"
                placeholder="全部系统"
                allowClear
                value={targetOS}
                onChange={setTargetOS}
                style={{ width: 140 }}
                options={[
                  { value: 'darwin', label: 'macOS' },
                  { value: 'windows', label: 'Windows' },
                  { value: 'linux', label: 'Linux' },
                ]}
              />
            </Space>
            {targets.error ? (
              <Alert
                type="error"
                showIcon
                title="目标端点加载失败"
                description={pagedFailureNote(
                  targets.error,
                  targets.lastSuccessAt,
                )}
                style={{ marginBottom: 8 }}
                action={
                  <Button size="small" onClick={targets.reload}>
                    重试
                  </Button>
                }
              />
            ) : null}
            <Table<RolloutTarget>
              rowKey="id"
              loading={targets.loading}
              dataSource={targets.items}
              pagination={false}
              locale={{ emptyText: '没有匹配的目标端点' }}
              columns={[
                {
                  title: '端点',
                  width: 220,
                  render: (_, target) => (
                    <div>
                      <Typography.Text>
                        {target.hostname || target.endpoint_id}
                      </Typography.Text>
                      {target.hostname ? (
                        <div>
                          <Typography.Text
                            type="secondary"
                            style={{ fontSize: 12 }}
                          >
                            {target.endpoint_id}
                          </Typography.Text>
                        </div>
                      ) : null}
                    </div>
                  ),
                },
                {
                  title: '波次',
                  dataIndex: 'wave_seq',
                  width: 80,
                  render: (value: number) => `第 ${value} 波`,
                },
                {
                  title: '系统',
                  width: 150,
                  render: (_, target) => `${target.os}/${target.arch}`,
                },
                {
                  title: '来源版本',
                  dataIndex: 'from_version',
                  width: 110,
                  render: (value: string) => `v${value}`,
                },
                {
                  title: '状态',
                  dataIndex: 'status',
                  width: 130,
                  render: (value: RolloutTarget['status']) => (
                    <TargetStatusTag status={value} />
                  ),
                },
                {
                  title: '阶段',
                  dataIndex: 'stage',
                  width: 120,
                  render: (value: string) =>
                    value || (
                      <Typography.Text type="secondary">—</Typography.Text>
                    ),
                },
                {
                  title: '错误',
                  width: 200,
                  render: (_, target) =>
                    target.error_code ? (
                      <Tooltip title={target.error_detail || target.error_code}>
                        <Typography.Text type="danger">
                          {target.error_code}
                        </Typography.Text>
                      </Tooltip>
                    ) : (
                      <Typography.Text type="secondary">—</Typography.Text>
                    ),
                },
                {
                  title: '更新时间',
                  dataIndex: 'updated_at',
                  width: 180,
                  render: (value: string) => new Date(value).toLocaleString(),
                },
              ]}
            />
            <Space style={{ marginTop: 12 }}>
              <Button
                size="small"
                disabled={!targets.hasPrev}
                onClick={targets.prev}
              >
                上一页
              </Button>
              <Button
                size="small"
                disabled={!targets.hasNext}
                onClick={targets.next}
              >
                下一页
              </Button>
              <Typography.Text type="secondary">
                第 {targets.page} 页
              </Typography.Text>
            </Space>
          </div>
        </>
      ) : null}
      <Modal
        open={pending !== null}
        title={pending ? ACTION_META[pending].label : ''}
        okText="确认执行"
        cancelText="取消"
        okButtonProps={{ danger: pending ? ACTION_META[pending].danger : false }}
        confirmLoading={submitting}
        destroyOnHidden
        onCancel={() => {
          if (!submitting) {
            setPending(null);
            setReason('');
          }
        }}
        onOk={() => void submitAction()}
      >
        {pending ? (
          <>
            <Typography.Paragraph>{ACTION_META[pending].hint}</Typography.Paragraph>
            {ACTION_META[pending].reasonRequired ? (
              <>
                <label htmlFor="rollout-action-reason">
                  原因（必填，写入审计）
                </label>
                <Input.TextArea
                  id="rollout-action-reason"
                  value={reason}
                  onChange={(event) => setReason(event.target.value)}
                  rows={3}
                  maxLength={200}
                  placeholder="操作原因（写入审计）"
                  style={{ marginTop: 8 }}
                />
              </>
            ) : null}
          </>
        ) : null}
      </Modal>
    </>
  );
}
```

**`frontend/src/pages/rollouts/detail.test.tsx`**

```tsx
import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  getRollout: vi.fn(),
  listRolloutTargets: vi.fn(),
  rolloutAction: vi.fn(),
  permissions: ['endpoints:read', 'endpoints:update'] as string[],
}));

vi.mock('@umijs/max', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useModel: () => ({
    initialState: { currentUser: { permissions: api.permissions } },
  }),
  useParams: () => ({ id: 'r1' }),
  useNavigate: () => vi.fn(),
}));

vi.mock('@/services/axivow/rollouts', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/axivow/rollouts')>();
  return {
    ...actual,
    getRollout: api.getRollout,
    listRolloutTargets: api.listRolloutTargets,
    rolloutAction: api.rolloutAction,
  };
});

import RolloutDetailPage from './detail';

const rollout = {
  id: 'r1',
  target_version: '0.5.0',
  rollback_version: '0.4.6',
  status: 'active',
  scope: { type: 'group', group_ids: ['g1'] },
  failure_threshold: 0.1,
  auto_advance: false,
  window_start: null,
  window_end: null,
  pause_reason: '',
  created_at: '2026-11-22T00:00:00Z',
  started_at: '2026-11-22T01:00:00Z',
  completed_at: null,
  waves: [
    {
      id: 'w1',
      seq: 1,
      percent: 10,
      status: 'completed',
      started_at: null,
      completed_at: null,
      total: 2,
      counts: { verified: 2 },
    },
    {
      id: 'w2',
      seq: 2,
      percent: 40,
      status: 'active',
      started_at: null,
      completed_at: null,
      total: 3,
      counts: { verified: 1, failed: 1, applying: 1 },
    },
  ],
};

const target = {
  id: 't1',
  rollout_id: 'r1',
  wave_id: 'w2',
  wave_seq: 2,
  endpoint_id: 'ep-1',
  hostname: 'mac-studio-1',
  os: 'darwin',
  arch: 'arm64',
  from_version: '0.4.6',
  status: 'failed',
  stage: 'applying',
  error_code: 'artifact_missing',
  error_detail: '下载制品 404',
  action_id: 'a1',
  offered_at: null,
  restarted_at: null,
  verified_at: null,
  updated_at: '2026-11-22T02:00:00Z',
};

beforeEach(async () => {
  await page.viewport(1440, 1200);
  vi.clearAllMocks();
  api.permissions = ['endpoints:read', 'endpoints:update'];
  api.getRollout.mockResolvedValue(rollout);
  api.listRolloutTargets.mockResolvedValue({
    items: [target],
    next_cursor: null,
    total: 1,
  });
  api.rolloutAction.mockResolvedValue({ ...rollout, status: 'paused' });
});

describe('RolloutDetailPage', () => {
  it('renders wave progress, targets and their failure code', async () => {
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );

    await expect.element(page.getByText('v0.5.0')).toBeVisible();
    await expect
      .element(page.getByText('3/5 已验证，1 失败', { exact: false }))
      .toBeVisible();
    await expect.element(page.getByText('mac-studio-1')).toBeVisible();
    await expect.element(page.getByText('artifact_missing')).toBeVisible();
    await expect.element(page.getByText('已接收')).not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /推进下一波/ }))
      .toBeVisible();
  });

  it('hides action buttons without endpoints:update', async () => {
    api.permissions = ['endpoints:read'];
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );
    await expect.element(page.getByText('mac-studio-1')).toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /暂\s*停/ }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /推进下一波/ }))
      .not.toBeInTheDocument();
  });

  it('requires a reason before pausing and posts it', async () => {
    await render(
      <AntApp>
        <RolloutDetailPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: /暂\s*停/ }).click();
    await page.getByRole('button', { name: '确认执行' }).click();
    await expect.element(page.getByText('请填写原因')).toBeVisible();
    expect(api.rolloutAction).not.toHaveBeenCalled();

    await page.getByPlaceholder('操作原因（写入审计）').fill('窗口外暂停');
    await page.getByRole('button', { name: '确认执行' }).click();
    await expect
      .element(page.getByText('暂停请求已提交', { exact: false }))
      .toBeVisible();
    expect(api.rolloutAction).toHaveBeenCalledWith('r1', 'pause', {
      reason: '窗口外暂停',
    });
  });
});
```

**`frontend/src/pages/endpoints/version-cell.tsx`**

```tsx
import { Typography } from 'antd';

/** Version is evidence, not prose: monospace, with a v-prefix only when numeric. */
export function AgentVersion({ version }: { version?: string }) {
  if (!version) return <Typography.Text type="secondary">—</Typography.Text>;
  return (
    <span className="endpoint-version">
      {/^\d/.test(version) ? `v${version}` : version}
    </span>
  );
}

/**
 * 目标版本来自进行中的升级计划，不代表端点已经升级；
 * 只有实际版本与目标一致才标记“已确认”。
 */
export function TargetVersion({
  actual,
  target,
}: {
  actual?: string;
  target?: string | null;
}) {
  if (!target) return <Typography.Text type="secondary">—</Typography.Text>;
  const confirmed = actual === target;
  return (
    <span className="endpoint-version">
      {/^\d/.test(target) ? `v${target}` : target}
      <Typography.Text
        type={confirmed ? 'success' : 'secondary'}
        style={{ marginInlineStart: 6, fontSize: 12 }}
      >
        {confirmed ? '已确认' : '下发中'}
      </Typography.Text>
    </span>
  );
}
```

**`frontend/src/pages/endpoints/version-cell.test.tsx`**

```tsx
import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import { AgentVersion, TargetVersion } from './version-cell';

describe('AgentVersion', () => {
  it('prefixes numeric versions and shows a dash when missing', async () => {
    const view = render(<AgentVersion version="0.4.6" />);
    await expect.element(page.getByText('v0.4.6')).toBeVisible();
    view.unmount();
    render(<AgentVersion />);
    await expect.element(page.getByText('—')).toBeVisible();
  });
});

describe('TargetVersion', () => {
  it('marks a target as confirmed only when it matches the actual version', async () => {
    const view = render(
      <TargetVersion actual="0.5.0" target="0.5.0" />,
    );
    await expect.element(page.getByText('已确认')).toBeVisible();
    view.unmount();

    render(<TargetVersion actual="0.4.6" target="0.5.0" />);
    await expect.element(page.getByText('下发中')).toBeVisible();
    await expect.element(page.getByText('已确认')).not.toBeInTheDocument();
  });

  it('shows a dash when no rollout targets this endpoint', async () => {
    render(<TargetVersion actual="0.4.6" target={null} />);
    await expect.element(page.getByText('—')).toBeVisible();
  });
});
```

**`frontend/src/services/axivow/inventory.ts` 改动**

```ts
/** 列表行：端点基础字段 + 进行中升级计划的目标版本（无计划时为空）。 */
export type EndpointRow = Endpoint & {
  target_agent_version?: string | null;
};
```

并把 `listEndpointsPage` 的返回类型改为：

```ts
export async function listEndpointsPage(
  params: EndpointListParams,
): Promise<{
  items: EndpointRow[];
  next_cursor: string | null;
  total: number;
}> {
  return request('/api/v1/endpoints', {
    method: 'GET',
    params: { ...params, cursor: params.cursor ?? undefined },
  });
}
```

**`frontend/src/pages/endpoints/index.tsx` 改动**

1. 删除文件内本地 `AgentVersion`（原第 133-141 行），改为：

```tsx
import { AgentVersion, TargetVersion } from './version-cell';
```

2. 类型从 `Endpoint` 换成 `EndpointRow`：`usePagedList<EndpointRow>`、`ProColumns<EndpointRow>[]`、`ProTable<EndpointRow>`；`import type { Endpoint } from '@/services/ant-design-pro/api'` 中只保留 `AgentRelease`，`EndpointRow` 从 `@/services/axivow/inventory` 导入。

3. 在「Agent 版本」列之后新增：

```tsx
    {
      title: '目标版本',
      dataIndex: 'target_agent_version',
      width: 130,
      search: false,
      render: (_, r) => (
        <TargetVersion actual={r.agent_version} target={r.target_agent_version} />
      ),
    },
```

4. `scroll={{ x: 2090 }}` 调整为 `scroll={{ x: 2220 }}`。

---

### 验证清单（本部分完成时）

```bash
cd frontend
npx vitest run src/services/axivow/rollouts.test.ts src/pages/rollouts/model.test.ts src/pages/rollouts/index.test.tsx src/pages/rollouts/create-wizard.test.tsx src/pages/rollouts/detail.test.tsx src/pages/endpoints/version-cell.test.tsx
npx tsc --noEmit
npx antd lint ./src
```

### 对后端 API 的接口假设

1. `POST /api/v1/agent-rollouts`：`dry_run=true` 返回 200 且响应体为 `{ ok, issues, preview }`；`dry_run=false` 成功时返回 `{ ok: true, issues: [], preview: null, rollout }`。
2. 预检失败固定返回 400，`code`（或 `error`）为 `rollout_preflight_failed`，问题列表在 `details.issues`，每项 `{code, message, endpoint_ids?}`；前端不解析 `message` 以外的自由文本。
3. `GET /api/v1/agent-rollouts` 与 `GET /{id}` 返回同构的 `AgentRollout`，两者都包含 `waves` 波次统计：每波 `total` 与 `counts`（按 target 状态计数）。若列表不返回，前端只显示“—”，不伪造进度。
4. `GET /{id}/targets` 返回的 target 含 `wave_id/wave_seq/endpoint_id/os/arch/from_version/status/stage/error_code/error_detail/updated_at`；`hostname` 为可选联表字段，缺失时前端显示 `endpoint_id`。
5. 六个 action 端点返回更新后的 `AgentRollout`；`pause/abort/rollback` 必填 `{reason}`，其余动作接受空对象 `{}`。动作生效仍以 target 与心跳回报为准，接口返回只代表请求已受理。
6. `GET /api/v1/agent-releases` 沿用现有 `AgentRelease` 形状；`GET /api/v1/endpoint-groups` 返回 `{items: [{id,name,labels,created_at}], next_cursor}`（OpenAPI 已定义）。
7. `GET /api/v1/endpoints` 列表行新增可选字段 `target_agent_version`（当前进行中计划的目标版本，无则 `null`/缺失）；这是端点页展示目标版本的唯一数据来源，前端不自行关联 rollout 与 endpoint。
8. 所有写请求仍需 `X-CSRF-Token`（`mutationHeaders()`），错误体沿用 `{code|error, message, details}` 约定。
## Part 5：自动推进、回滚与运维（Tasks 16-20）

本部分只覆盖 P2/P3 与运维交付：自动推进 Worker、计划级回滚、指标与告警、标签/百分比范围、运维文档与演练。P1 的计划创建、预检、手动 start/promote/pause/resume/abort、target 状态回写与控制台页面由 Part 1–4 交付，本部分不重复实现。

### 与 Part 1–4 的接口假设（实现前先核对）

下列名字是 Parts 1–4 必须已经提供或在本部分明确扩展的共享契约；若前四部分实现时改名，以本节的语义为准同步改名，不允许出现两套并存类型。

1. **领域类型所在包**：三张表的领域类型在 `backend/internal/inventory`（Part 1 Task 2）：`AgentRollout`、`RolloutWave`、`RolloutTarget`、`RolloutTargetDraft`、`RolloutScope`、`RolloutStatus`、`WaveStatus`、`RolloutTargetStatus`、`RolloutTransition`、`RolloutTargetTerminal`。状态值与 spec §5/§8 一致。**不存在** `rollout.Rollout`/`rollout.Target` 这类重复类型。
2. **服务形态**：`backend/internal/rollout` 提供具体结构体 `*rollout.Service`，构造为 `NewService(store Store, releases ReleaseLoader, opts ...Option)`，`WithClock` 等 Option 已存在。HTTP 层依赖自己的窄接口 `rolloutAPI`（Part 2 Task 8）。本部分新增的 Service 方法/选项在各任务里给出精确签名，均追加到 `*rollout.Service`，不引入第二个服务类型。
3. **P1 服务方法**（本部分直接调用）：`Create(ctx, orgID, createdBy string, in CreateInput) (CreateResult, error)`、`Preflight`、`PlanWaves`、`Start/Promote/Pause/Resume/Abort`、`ConfirmTargetVerified`、`RecordTargetResult`、`MaterializeWave`；内部 helper `load`、`activeWave`、`nextPendingWave`、`waveTargets` 在 `rollout` 包内可复用。Part 2 的 `rolloutAPI` 声明与 Part 1 的签名存在差异（例如 `Create` 的返回值与是否带 `actorID`）；实现前由集成负责人统一为 Part 1 签名，Part 2 的 handler/适配层做转换，本部分按 Part 1 签名编写。
4. **存储层**：Part 1 的 `rollout.Store` 接口提供 `ListGroupEndpoints`、`ActiveRolloutEndpointIDs`、`CreateRollout`、`GetRollout`、`ListRolloutWaves`、`ListRolloutTargets`、`GetRolloutTarget`、`ApplyRolloutTransition`、`CreateAction`、`ActionIDByIdempotencyKey`、`MarkTargetOffered`；`postgres.Store` 实现它们。`control_actions` 幂等键格式是 **`upgrade-rollout-<rollout_id>-<target_id>`**（Part 1 Task 5），本部分只复用，不改格式。
5. **Worker 模式**：`backend/internal/jobs` 不是 River；`go.mod` 没有 `river` 依赖。现有 Worker（`action_expiry_worker.go`、`assessment_sweeper.go`）都是“`Run(ctx)` + ticker + 单轮 `sweep` + 单次失败只记日志”的轮询模式。Task 16 沿用该模式，不引入 River 或任何新依赖。
6. **审计**：Part 1 的约定是“Service 不依赖 audit，审计由传输层写”。HTTP 用户操作由 `s.recordAudit` 写（`agent.rollout.*`）；Worker 没有传输层，Task 16 在 Worker 内用 `audit.Record` + `AppendAudit` 写系统审计（`ActorType="system"`），审计失败只记日志。
7. **权限**：所有写接口使用 `identity.PermEndpointsUpdate`（`endpoints:update`），读接口使用 `identity.PermEndpointsRead`；Part 2 已注册全部路由。
8. **指标**：仓库目前只有 `backend/internal/gateway/metrics`（纯标准库 Prometheus 文本出口，仅 Gateway 进程在 `/metrics` 挂载）；Backend API/Worker 没有指标出口，也没有 Prometheus/OpenTelemetry 依赖。Task 18 按同一模式新增最小文本出口，不引入新依赖、不新增第三方库。
9. **HTTP 约定**：`NewRouter(Options) http.Handler`、`s.wrap(handler, perm)`、`writeJSON`、`writeError`、`decodeJSON` 保持现有签名；Part 2 已新增 `writeErrorWithDetails`/`writeRolloutError`，本部分复用。
10. **前端**：P2/P3 的控制台交互（回滚按钮、范围选择、指标展示）由 Part 4 负责；本部分只保证 API、错误码与文档可被前端直接消费。

---

### Task 16: 自动推进 Worker（窗口、间隔、失败率自动暂停、幂等）

**目标**：`auto_advance=true` 的计划在窗口内按部署配置的间隔自动推进下一波；已结束 target 的失败率超过阈值时自动暂停并写审计与告警日志；重复扫描、并发 Worker 都不重复推进、不重复写审计；不改变“端点不自主升级”的约束（仍然只由控制面物化 upgrade action 并经现有 gRPC 投递）。

**Files**

| 文件 | 操作 | 说明 |
| --- | --- | --- |
| `backend/internal/rollout/auto_advance.go` | 新增 | `AutoAdvanceCandidate/Result`、`AutoAdvanceStore`、`Service` 方法、暂停原因常量、失败率计算 |
| `backend/internal/rollout/auto_advance_test.go` | 新增 | 服务层单测（复用 Part 1 的 `fakeStore`，并为它补 AutoAdvanceStore 方法） |
| `backend/internal/rollout/service.go` | 修改 | `Service` 增加 `auto`/`advanceInterval` 字段与 `WithAutoAdvance*` Option |
| `backend/internal/storage/postgres/rollout_auto_advance.go` | 新增 | 候选查询与 target 计数（实现 `rollout.AutoAdvanceStore`） |
| `backend/internal/storage/postgres/rollout_auto_advance_test.go` | 新增 | 测试库并发/幂等测试 |
| `backend/internal/jobs/rollout_auto_advance_worker.go` | 新增 | 轮询 Worker + 审计 + 告警日志 |
| `backend/internal/jobs/rollout_auto_advance_worker_test.go` | 新增 | Worker 单测（fake service/fake audit） |
| `backend/internal/config/config.go`、`backend/internal/config/config_test.go` | 修改 | 新增 `agent_rollout` 配置段、默认值与范围校验 |
| `configs/backend.yaml` | 修改 | 增加 `agent_rollout` 示例与注释 |
| `backend/internal/app/api.go` | 修改 | `RunWorker` 装配自动推进 Worker；API 侧装配 `rollout.Service` 供 HTTP 使用 |
| `deployments/docker/compose.yaml` | 修改 | 新增 `worker` 服务：同一镜像，`entrypoint: ["/usr/local/bin/axivow-worker"]`（当前 compose.yaml 没有 worker） |
| `backend/CLAUDE.md` | 修改 | 记录新配置段与 Worker 行为 |

**Interfaces**（在 P1 的 `*rollout.Service` 上新增方法；领域类型全部使用 Part 1 的 `inventory.AgentRollout/RolloutWave/RolloutTarget/RolloutTargetStatus/WaveStatus`）

```go
// backend/internal/rollout/auto_advance.go
const (
    // PauseReasonFailureRate / PauseReasonWindowElapsed 写入 agent_rollouts.pause_reason；
    // 具体数值只进 Worker 审计 diff。
    PauseReasonFailureRate   = "failure_threshold_exceeded"
    PauseReasonWindowElapsed = "window_elapsed"
)

var ErrAutoAdvanceUnavailable = errors.New("rollout: auto advance store is not configured")

type AutoAdvanceCandidate struct {
    OrgID     string
    RolloutID string
}

type AutoAdvanceResult struct {
    OrgID        string
    RolloutID    string
    Advanced     bool
    PromotedWave int
    Paused       bool
    PauseReason  string
    Completed    bool
    Failed       int
    Finished     int
    FailureRate  float64
}

// AutoAdvanceStore 是 Service 追加的可选持久化能力，由 postgres.Store 实现。
// NewService 在 store 实现该接口时自动注入；测试可用 WithAutoAdvanceStore 显式注入。
type AutoAdvanceStore interface {
    ListAutoAdvanceRollouts(ctx context.Context, now time.Time, limit int) ([]AutoAdvanceCandidate, error)
    // RolloutTargetCounts 返回计划级 failed 与已结束 target 数；分母只含
    // failed/verified/rolled_back/skipped（restarted 不算结束），SQL 见下。
    RolloutTargetCounts(ctx context.Context, orgID, rolloutID string) (failed, finished int, err error)
}

// 追加到 *rollout.Service（Part 1 的方法签名保持不变）：
func (s *Service) ListAutoAdvance(ctx context.Context, now time.Time) ([]AutoAdvanceCandidate, error)
func (s *Service) AutoAdvance(ctx context.Context, orgID, rolloutID string) (AutoAdvanceResult, error)

// 追加 Option（Part 1 的 NewService(store, releases, opts...) 已支持）：
func WithAutoAdvanceInterval(d time.Duration) Option
func WithAutoAdvanceStore(store AutoAdvanceStore) Option

// FailureRate 导出给 Service、指标与测试共用。
func FailureRate(failed, finished int) float64
```

服务层实现。Part 1 的约定是“Service 不依赖 audit，审计由传输层写”；Worker 没有传输层，因此审计与告警日志放在 Worker（见下），Service 只返回结果并复用 P1 的状态机方法：

```go
func (s *Service) ListAutoAdvance(ctx context.Context, now time.Time) ([]AutoAdvanceCandidate, error) {
    if s.auto == nil {
        return nil, ErrAutoAdvanceUnavailable
    }
    return s.auto.ListAutoAdvanceRollouts(ctx, now.UTC(), 200)
}

// AutoAdvance 只做“是否该推进/暂停”的判断，真正迁移复用 P1 的 Promote/Pause，
// 因而继续受 ApplyRolloutTransition 的 CAS 保护；重复扫描或并发 Worker 中
// 失败的一方得到状态冲突/波次未完成，按 no-op 处理，不重复写审计。
func (s *Service) AutoAdvance(ctx context.Context, orgID, rolloutID string) (AutoAdvanceResult, error) {
    res := AutoAdvanceResult{OrgID: orgID, RolloutID: rolloutID}
    if s.auto == nil {
        return res, ErrAutoAdvanceUnavailable
    }
    r, waves, err := s.load(ctx, orgID, rolloutID)
    if err != nil {
        return res, err
    }
    if r.Status != inventory.RolloutActive || !r.AutoAdvance || r.StartedAt == nil {
        return res, nil
    }
    now := s.now().UTC()

    if r.WindowEnd != nil && !now.Before(*r.WindowEnd) {
        if _, err := s.Pause(ctx, orgID, rolloutID, PauseReasonWindowElapsed); err != nil {
            if autoAdvanceNoop(err) {
                return res, nil
            }
            return res, err
        }
        res.Paused, res.PauseReason = true, PauseReasonWindowElapsed
        return res, nil
    }
    if r.WindowStart != nil && now.Before(*r.WindowStart) {
        return res, nil
    }

    failed, finished, err := s.auto.RolloutTargetCounts(ctx, orgID, rolloutID)
    if err != nil {
        return res, err
    }
    res.Failed, res.Finished = failed, finished
    res.FailureRate = FailureRate(failed, finished)
    // 严格“超过”阈值；阈值 0 时第一次失败即暂停。
    if finished > 0 && res.FailureRate > r.FailureThreshold {
        if _, err := s.Pause(ctx, orgID, rolloutID, PauseReasonFailureRate); err != nil {
            if autoAdvanceNoop(err) {
                return res, nil
            }
            return res, err
        }
        res.Paused, res.PauseReason = true, PauseReasonFailureRate
        return res, nil
    }

    current := activeWave(waves)
    if current == nil {
        return res, nil
    }
    targets, err := waveTargets(ctx, s.store, orgID, rolloutID, current.ID)
    if err != nil {
        return res, err
    }
    var finishedAt time.Time
    for _, target := range targets {
        if !inventory.RolloutTargetTerminal(target.Status) {
            return res, nil // 当前波未结束
        }
        if target.UpdatedAt.After(finishedAt) {
            finishedAt = target.UpdatedAt
        }
    }
    // 停留间隔从当前波最后一个 target 进入终态算起；UpdatedAt 是终态回写的
    // 事务时间，重启/重扫不会把它提前或延后。
    if s.advanceInterval > 0 && now.Sub(finishedAt) < s.advanceInterval {
        return res, nil
    }

    next := nextPendingWave(waves, current.Seq)
    updated, err := s.Promote(ctx, orgID, rolloutID)
    if err != nil {
        if autoAdvanceNoop(err) {
            return res, nil
        }
        return res, err
    }
    res.Advanced = true
    if next != nil {
        res.PromotedWave = next.Seq
    } else {
        res.Completed = updated.Status == inventory.RolloutCompleted
    }
    return res, nil
}

// autoAdvanceNoop 把并发竞争与状态已变化的错误视为“别的 Worker 已处理”。
func autoAdvanceNoop(err error) bool {
    return errors.Is(err, ErrWaveNotFinished) ||
        errors.Is(err, ErrNoActiveWave) ||
        errors.Is(err, ErrInvalidTransition) ||
        errors.Is(err, inventory.ErrRolloutStateConflict)
}

// FailureRate 只统计已结束 target；分母为 0 时返回 0。
func FailureRate(failed, finished int) float64 {
    if finished == 0 {
        return 0
    }
    return float64(failed) / float64(finished)
}
```

`Service` 结构体新增两个私有字段（Task 16 在 `backend/internal/rollout/service.go` 添加）：`auto AutoAdvanceStore`、`advanceInterval time.Duration`；`NewService` 在 `store` 实现 `AutoAdvanceStore` 时自动注入，`WithAutoAdvanceStore` 可覆盖（测试用），`WithAutoAdvanceInterval` 设置停留间隔，非正值表示不等待。

**存储实现**（`backend/internal/storage/postgres/rollout_auto_advance.go`）

`postgres.Store` 实现 `rollout.AutoAdvanceStore`，只提供候选列表与计数；状态迁移继续走 P1 的 `ApplyRolloutTransition`（每行按 `From` 状态 CAS）：

```sql
-- ListAutoAdvanceRollouts：只返回已 start 的 active 自动计划。窗口未开始的不
-- 进入候选；窗口已过期的进入候选，由 AutoAdvance 调用 Pause(window_elapsed)。
SELECT id, organization_id
FROM agent_rollouts
WHERE status = 'active'
  AND auto_advance = true
  AND started_at IS NOT NULL
  AND (window_start IS NULL OR window_start <= $1)
ORDER BY created_at ASC
LIMIT $2;

-- RolloutTargetCounts：失败率分母只含已结束 target；restarted 不算结束。
SELECT count(*) FILTER (WHERE status = 'failed') AS failed,
       count(*) FILTER (WHERE status IN ('failed','verified','rolled_back','skipped')) AS finished
FROM agent_rollout_targets
WHERE organization_id = (SELECT organization_id FROM agent_rollouts WHERE id = $1)
  AND rollout_id = $1;
```

并发与幂等：

- `ListAutoAdvanceRollouts` 本身不加锁；两个 Worker 可以同时拿到同一计划。
- `AutoAdvance` 的判断基于 `load` 的快照，但 `Pause`/`Promote` 最终调用 `ApplyRolloutTransition`，其 `From` 状态 CAS 保证只有一个 Worker 生效；失败方返回 `inventory.ErrRolloutStateConflict`/`ErrInvalidTransition`/`ErrWaveNotFinished`，按 no-op 处理。
- 推进成功后 P1 的 `MaterializeWave` 使用幂等键 `upgrade-rollout-<rollout_id>-<target_id>`（Part 1 定义）；重复执行不会产生第二个 action，也不会产生第二个 offer。
- 波次停留时间取当前波所有 target `updated_at` 的最大值（最后一个 target 进入终态的事务时间），不新增列；重复扫描不会改变该值。
- 窗口结束与失败率暂停都通过 P1 的 `Pause`，同时把 active 波次置 `paused`；P1 的 `Resume` 负责恢复波次。

**Worker**（`backend/internal/jobs/rollout_auto_advance_worker.go`）

Worker 负责轮询、审计与告警日志；Service 保持无 audit 依赖（符合 Part 1 的分层约定）：

```go
type RolloutAutoAdvanceService interface {
    ListAutoAdvance(ctx context.Context, now time.Time) ([]rollout.AutoAdvanceCandidate, error)
    AutoAdvance(ctx context.Context, orgID, rolloutID string) (rollout.AutoAdvanceResult, error)
}

// AuditWriter 与 assessment.AuditWriter 同形；nil 时跳过审计（测试）。
type AuditWriter interface {
    AppendAudit(ctx context.Context, orgID string, rec audit.Record) error
}

type RolloutAutoAdvanceWorker struct {
    logger   *slog.Logger
    service  RolloutAutoAdvanceService
    audit    AuditWriter
    interval time.Duration
    now      func() time.Time
}

func NewRolloutAutoAdvanceWorker(logger *slog.Logger, service RolloutAutoAdvanceService, auditWriter AuditWriter, interval time.Duration) *RolloutAutoAdvanceWorker {
    if logger == nil {
        logger = slog.Default()
    }
    if interval <= 0 {
        interval = 15 * time.Second
    }
    return &RolloutAutoAdvanceWorker{
        logger: logger, service: service, audit: auditWriter, interval: interval,
        now: func() time.Time { return time.Now().UTC() },
    }
}

// WithClock 注入测试时钟；生产装配不调用。
func (w *RolloutAutoAdvanceWorker) WithClock(now func() time.Time) *RolloutAutoAdvanceWorker {
    if now != nil {
        w.now = now
    }
    return w
}

func (w *RolloutAutoAdvanceWorker) Run(ctx context.Context) error {
    if ctx.Err() != nil {
        return nil
    }
    w.sweep(ctx)
    ticker := time.NewTicker(w.interval)
    defer ticker.Stop()
    for {
        select {
        case <-ctx.Done():
            return nil
        case <-ticker.C:
            w.sweep(ctx)
        }
    }
}

func (w *RolloutAutoAdvanceWorker) sweep(ctx context.Context) {
    if ctx.Err() != nil {
        return
    }
    candidates, err := w.service.ListAutoAdvance(ctx, w.now())
    if err != nil {
        w.logger.Warn("Agent 灰度自动推进候选扫描失败", "error", err)
        return
    }
    for _, c := range candidates {
        if ctx.Err() != nil {
            return
        }
        res, err := w.service.AutoAdvance(ctx, c.OrgID, c.RolloutID)
        if err != nil {
            // 单个计划失败不阻塞其他计划；下一轮重试。
            w.logger.Warn("Agent 灰度自动推进失败", "rollout_id", c.RolloutID, "error", err)
            continue
        }
        w.recordResult(ctx, res)
    }
}

// recordResult 只在 Service 真正完成一次状态迁移时写审计；并发竞争返回的
// no-op 结果（Advanced/Paused/Completed 全为 false）不产生审计。
func (w *RolloutAutoAdvanceWorker) recordResult(ctx context.Context, res rollout.AutoAdvanceResult) {
    switch {
    case res.Paused:
        w.writeAudit(ctx, res.OrgID, audit.Record{
            ActorType: "system", ActorID: "system",
            Action: "agent.rollout.pause", TargetType: "agent_rollout", TargetID: res.RolloutID,
            Result: "success",
            Diff: map[string]any{
                "trigger": "auto", "reason": res.PauseReason,
                "failed": res.Failed, "finished": res.Finished, "failure_rate": res.FailureRate,
            },
        })
        // 失败率/窗口暂停的告警出口：结构化 WARN 日志 + Task 18 的 metrics。
        w.logger.Warn("Agent 灰度计划自动暂停",
            "rollout_id", res.RolloutID, "reason", res.PauseReason,
            "failed", res.Failed, "finished", res.Finished, "failure_rate", res.FailureRate)
    case res.Advanced:
        w.writeAudit(ctx, res.OrgID, audit.Record{
            ActorType: "system", ActorID: "system",
            Action: "agent.rollout.promote", TargetType: "agent_rollout", TargetID: res.RolloutID,
            Result: "success",
            Diff: map[string]any{"trigger": "auto", "wave_seq": res.PromotedWave},
        })
    case res.Completed:
        w.writeAudit(ctx, res.OrgID, audit.Record{
            ActorType: "system", ActorID: "system",
            Action: "agent.rollout.complete", TargetType: "agent_rollout", TargetID: res.RolloutID,
            Result: "success",
            Diff: map[string]any{"trigger": "auto"},
        })
    }
}

// writeAudit 与 assessment.writeAudit 同语义：失败只记日志，不影响状态推进。
func (w *RolloutAutoAdvanceWorker) writeAudit(ctx context.Context, orgID string, rec audit.Record) {
    if w.audit == nil {
        return
    }
    if err := w.audit.AppendAudit(ctx, orgID, rec); err != nil {
        w.logger.Warn("写入 Agent 灰度审计失败", "action", rec.Action, "target_id", rec.TargetID, "error", err)
    }
}
```

`agent.rollout.complete` 是对 spec §10 动作清单的补充（spec 未列完成事件），语义仍是计划状态变更；控制台与运维查询按 `agent.rollout.%` 前缀过滤即可。

**配置**（`backend/internal/config/config.go`）

```go
// AgentRolloutConfig 控制自动推进 Worker。两个值都是部署级容量参数，
// 不通过环境变量覆盖；Worker 间隔与“上一波完成后的最小停留”分开配置。
type AgentRolloutConfig struct {
    ScanIntervalSeconds    int `yaml:"scan_interval_seconds"`
    AdvanceIntervalSeconds int `yaml:"advance_interval_seconds"`
}

const (
    defaultAgentRolloutScanIntervalSeconds    = 15
    minAgentRolloutScanIntervalSeconds        = 5
    maxAgentRolloutScanIntervalSeconds        = 300
    defaultAgentRolloutAdvanceIntervalSeconds = 300
    minAgentRolloutAdvanceIntervalSeconds     = 30
    maxAgentRolloutAdvanceIntervalSeconds     = 86400
)
```

`Config` 增加 `AgentRollout AgentRolloutConfig `yaml:"agent_rollout"``；`applyDefaults` 补默认值，`validate` 对显式越界值返回启动错误。`configs/backend.yaml` 增加：

```yaml
agent_rollout:
  # 自动推进 Worker 的扫描周期（秒），范围 5-300，省略时默认 15。
  scan_interval_seconds: 15
  # 上一波全部 target 结束后，到激活下一波的最小停留（秒），范围 30-86400，
  # 省略时默认 300。自动推进只在 window_start/window_end 内生效。
  advance_interval_seconds: 300
```

**装配**（`backend/internal/app/api.go` 的 `RunWorker`，`cmd/axivow-worker/main.go` 不改）

```go
rolloutService := rollout.NewService(store, cfg.AgentReleases.DirPath,
    rollout.WithAutoAdvanceInterval(time.Duration(cfg.AgentRollout.AdvanceIntervalSeconds)*time.Second),
)
go func() {
    if err := jobs.NewRolloutAutoAdvanceWorker(
        logger,
        rolloutService,
        store, // postgres.Store 实现 AppendAudit，作为系统审计写入
        time.Duration(cfg.AgentRollout.ScanIntervalSeconds)*time.Second,
    ).Run(ctx); err != nil && ctx.Err() == nil {
        logger.Error("Agent 灰度自动推进 Worker 退出", "error", err)
    }
}()
```

`RunWorker` 目前没有构造 rollout Service；Task 16 需要补一个独立实例（`rollout.NewService(store, cfg.AgentReleases.DirPath, ...)`，Part 1/Part 2 的构造参数若不同，以实际签名为准），保证 Worker 与 API 读同一张表、同一套状态机。Worker 只使用 `agent_rollouts`/`agent_rollout_waves`/`agent_rollout_targets` 与 `control_actions`，不修改端点本地行为，也不新增 Agent 侧拉取逻辑。

**TDD 步骤**

- [ ] 1. 写 `auto_advance_test.go` 红灯用例（复用 Part 1 的 `fakeStore`，在测试文件中补 `ListAutoAdvanceRollouts`/`RolloutTargetCounts` 方法，并用 `WithClock` 固定时间）：
  - 当前波次未结束 → `Advanced=false`；
  - 已结束且停留足够 → `Advanced=true`、`PromotedWave` 正确；
  - 失败率 0.1001 > 0.1 → `Paused=true`、`PauseReason=failure_threshold_exceeded`；失败率正好 0.1 不暂停（严格大于）；
  - `finished=0` 时失败率为 0，不暂停；
  - `window_end` 到点 → `Paused=true`、`window_elapsed`；重复调用返回 no-op；
  - 停留不足 → 不推进；停留足够 → 推进；
  - 全部波次完成 → `Completed=true`；
  - 预置 `inventory.ErrRolloutStateConflict` 的假 store → 返回 no-op 而非错误。
- [ ] 2. 写 `rollout_auto_advance_worker_test.go` 红灯用例（fake service + fake audit + `slog` 捕获 handler）：立即扫描一次、按 interval 扫描、单计划错误后继续、ctx 取消退出、默认 interval；`Paused` 结果写一条 `agent.rollout.pause` 且日志级别 WARN、`Advanced` 写 `agent.rollout.promote`、`Completed` 写 `agent.rollout.complete`、全 false 的 no-op 不写审计。参考 `action_expiry_worker_test.go` 的 fake/`waitForSweeps` 结构。
- [ ] 3. 实现 `auto_advance.go` 与 Service Option，使服务层测试通过。
- [ ] 4. 写 `rollout_auto_advance_test.go`（测试库）红灯用例：
  - 候选查询只返回 active + auto_advance + 已 start 且窗口已开始的计划；
  - `RolloutTargetCounts` 只把 failed/verified/rolled_back/skipped 计入分母；
  - 两个 goroutine 同时对同一计划调用 `AutoAdvance`，只有一个 `Advanced=true`（另一个得到 no-op 或状态冲突后被吞掉）；
  - 同一计划重复调用不产生第二条 active 波次、不给同一端点插入第二个 action；
  - `window_end` 过期只暂停一次，且 active 波次同时变为 `paused`。
- [ ] 5. 实现 `rollout_auto_advance.go` 的查询，使存储测试通过。
- [ ] 6. 实现 Worker、配置校验，更新 YAML 示例、`backend/CLAUDE.md` 与 `RunWorker` 装配。
- [ ] 7. 回归：

```bash
go test -count=1 ./backend/internal/rollout/...
go test -count=1 ./backend/internal/jobs/
go test -count=1 ./backend/internal/config/
go test -count=1 ./backend/internal/storage/postgres/ -run 'RolloutAutoAdvance'
go vet ./backend/internal/rollout/... ./backend/internal/jobs/... ./backend/internal/storage/postgres/...
```

测试库约定见 `backend/CLAUDE.md`（`axivow_test`/`axivow_test_app`/`axivow_test_http`）。

---

### Task 17: 计划级回滚（反向计划）

**目标**：`POST /api/v1/agent-rollouts/{id}/rollback` 为源计划中已 `verified` 的 target 生成一个反向计划：`rollback=true`、`parent_rollout_id=源计划`、`target_version=源计划的 rollback_version`，单波 100%，复用同一波次/offer/结果回写流程；`reason` 必填并写审计。源计划状态不被隐式改写，回滚结果由新计划的 target 状态表达。

**Files**

| 文件 | 操作 | 说明 |
| --- | --- | --- |
| `backend/migrations/00090_agent_rollout_rollback.sql` | 新增 | 补 `rollback`、`parent_rollout_id` 列（Part 1 的 `00089` 已占用） |
| `backend/internal/inventory/rollout.go` | 修改 | `AgentRollout` 增加 `Rollback`、`ParentRolloutID`；`RolloutScope` 增加内部 `endpoint_ids` |
| `backend/internal/rollout/service.go` | 修改 | `CreateInput` 增加 `RollbackOf`/内部字段；`Create` 前置回滚分支；`Service` 增加 `rollback RollbackStore` |
| `backend/internal/rollout/rollback.go` | 新增 | `createRollback`、`RollbackStore`、`ErrNoVerifiedTargets` |
| `backend/internal/rollout/rollback_test.go` | 新增 | 服务层单测 |
| `backend/internal/storage/postgres/rollout_rollback.go` | 新增 | `ListVerifiedRollbackTargets`、`ListEndpointsByIDs` |
| `backend/internal/storage/postgres/rollout_rollback_test.go` | 新增 | 测试库查询测试 |
| `backend/internal/transport/http/agent_rollout_actions.go` | 修改 | Part 2 的 `handleRollbackAgentRollout`/`runRolloutAction` 接入 Part 1 的 `Create` 签名与错误映射 |
| `backend/internal/transport/http/agent_rollouts_test.go` | 修改 | handler 测试（权限、reason、错误码、审计） |
| `api/openapi/axivow.yaml` | 修改 | rollback 错误码与 `AgentRollout` 字段（路径已由 Part 2 建立） |

**Interfaces**（与 Part 1/Part 2 的既有契约对齐；不新增独立 Service 方法，回滚复用 `Create`）

```go
// backend/internal/inventory/rollout.go
const ScopeTypeEndpoints = "endpoints" // 内部类型，创建 API 拒绝

type RolloutScope struct {
    Type        string   `json:"type"`
    GroupIDs    []string `json:"group_ids,omitempty"`
    EndpointIDs []string `json:"endpoint_ids,omitempty"` // 仅回滚内部使用
}

type AgentRollout struct {
    // ... Part 1 既有字段
    Rollback        bool   `json:"rollback"`
    ParentRolloutID string `json:"parent_rollout_id,omitempty"`
}

// backend/internal/rollout/service.go
type CreateInput struct {
    // ... Part 1 既有字段
    RollbackOf string // 非空：生成反向计划；HTTP /rollback 传入源计划 ID
    // 内部字段，仅 createRollback 填充；创建 API 的请求解码不暴露它们。
    Rollback        bool
    ParentRolloutID string
}

// RollbackStore 由 postgres.Store 实现；NewService 在 store 实现时自动注入，
// 也可用 WithRollbackStore 显式注入（测试）。
type RollbackStore interface {
    // ListVerifiedRollbackTargets 返回可回滚的 verified target（已排除撤销/
    // 卸载/已在回滚版本），并返回被排除数量。
    ListVerifiedRollbackTargets(ctx context.Context, orgID, rolloutID, rollbackVersion string) (targets []inventory.RolloutTarget, excluded int, err error)
    // ListEndpointsByIDs 用于内部 endpoints scope 的预检与快照。
    ListEndpointsByIDs(ctx context.Context, orgID string, endpointIDs []string) ([]inventory.Endpoint, error)
}

func WithRollbackStore(store RollbackStore) Option

var ErrNoVerifiedTargets = errors.New("rollout: no verified targets to roll back")
var ErrRollbackUnavailable = errors.New("rollout: rollback store is not configured")
```

服务实现（`Create` 前置分支；源计划状态不变，新计划表达回滚结果）：

```go
func (s *Service) Create(ctx context.Context, orgID, createdBy string, in CreateInput) (CreateResult, error) {
    if in.RollbackOf != "" {
        return s.createRollback(ctx, orgID, createdBy, in)
    }
    // ... Part 1 既有创建逻辑
    created, err := s.store.CreateRollout(ctx, orgID, inventory.AgentRollout{
        // ... Part 1 既有字段
        Rollback:        in.Rollback,
        ParentRolloutID: in.ParentRolloutID,
    }, waveRows, drafts)
    // ...
}

func (s *Service) createRollback(ctx context.Context, orgID, createdBy string, in CreateInput) (CreateResult, error) {
    if s.rollback == nil {
        return CreateResult{}, ErrRollbackUnavailable
    }
    src, err := s.store.GetRollout(ctx, orgID, in.RollbackOf)
    if err != nil {
        return CreateResult{}, err
    }
    if strings.TrimSpace(src.RollbackVersion) == "" {
        return CreateResult{}, &PreflightError{Issues: []Issue{{
            Code: "rollback_version_missing", Message: "源计划未配置 rollback_version",
        }}}
    }
    targets, excluded, err := s.rollback.ListVerifiedRollbackTargets(ctx, orgID, src.ID, src.RollbackVersion)
    if err != nil {
        return CreateResult{}, err
    }
    if len(targets) == 0 {
        return CreateResult{}, ErrNoVerifiedTargets
    }
    ids := make([]string, 0, len(targets))
    for _, t := range targets {
        ids = append(ids, t.EndpointID)
    }
    rbIn := CreateInput{
        TargetVersion:    src.RollbackVersion,
        RollbackVersion:  src.TargetVersion, // 允许对该回滚计划再做一次“回正”
        Scope:            inventory.RolloutScope{Type: inventory.ScopeTypeEndpoints, EndpointIDs: ids},
        Waves:            []WaveSpec{{Percent: 100}},
        FailureThreshold: src.FailureThreshold,
        AutoAdvance:      false,
        WindowStart:      src.WindowStart,
        WindowEnd:        src.WindowEnd,
        Rollback:         true,
        ParentRolloutID:  src.ID,
    }
    // 复用 Part 1 的预检/快照/创建：scope.type=endpoints 由其内部解析，
    // 目标端点已撤销/卸载或已在回滚版本时由 ListVerifiedRollbackTargets 排除。
    res, err := s.Create(ctx, orgID, createdBy, rbIn)
    if err != nil {
        return CreateResult{}, err
    }
    res.ExcludedTargets = excluded // 供 handler 审计；Part 1 的 CreateResult 增加该字段
    return res, nil
}
```

`CreateResult` 增加 `ExcludedTargets int`；`Service` 结构体增加 `rollback RollbackStore` 字段，`NewService` 在 store 实现该接口时自动注入，`WithRollbackStore` 用于测试覆盖。

`preflight` 的 scope 解析增加内部分支：

```go
case inventory.ScopeTypeEndpoints:
    endpoints, err := s.rollback.ListEndpointsByIDs(ctx, orgID, in.Scope.EndpointIDs)
    if err != nil {
        return PreflightResult{}, err
    }
    // 断言返回数量与请求 ID 数一致；缺失端点返回 conflicting_rollout 之外的
    // artifact_missing 不适用，改为 already_on_version 语义不成立时直接报
    // ErrInvalidInput，避免把“端点已删除”静默当成可通过。
```

内部 endpoints scope 不接受 HTTP 创建：Part 2 的 `rolloutCreateRequest.validate()` 只允许 `group`（Task 19 再增加 labels/percent），并显式拒绝 `endpoints`。

迁移 `backend/migrations/00090_agent_rollout_rollback.sql`（Part 1 的 `00089_agent_rollouts.sql` 已占用 00089）：

```sql
-- +goose Up
-- +goose StatementBegin
ALTER TABLE agent_rollouts ADD COLUMN IF NOT EXISTS rollback boolean NOT NULL DEFAULT false;
ALTER TABLE agent_rollouts ADD COLUMN IF NOT EXISTS parent_rollout_id uuid
    REFERENCES agent_rollouts(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS agent_rollouts_parent_idx ON agent_rollouts (parent_rollout_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS agent_rollouts_parent_idx;
ALTER TABLE agent_rollouts DROP COLUMN IF EXISTS parent_rollout_id;
ALTER TABLE agent_rollouts DROP COLUMN IF EXISTS rollback;
-- +goose StatementEnd
```

已验证 target 查询（排除已撤销/卸载和已在回滚版本的端点；`agent_version` 用当前实际值而不是历史快照）。被排除行数用同一条件反向统计：

```sql
SELECT t.endpoint_id, t.os, t.arch, e.agent_version
FROM agent_rollout_targets t
JOIN endpoints e ON e.id = t.endpoint_id
WHERE t.rollout_id = $1
  AND t.status = 'verified'
  AND e.organization_id = $2
  AND e.status NOT IN ('revoked','uninstalled','uninstalling')
  AND e.agent_version <> $3
ORDER BY t.endpoint_id ASC;

-- 同一条件反向统计：verified 总数减去可回滚数即 excluded
SELECT count(*) FILTER (WHERE e.status NOT IN ('revoked','uninstalled','uninstalling')
                          AND e.agent_version <> $3) AS eligible,
       count(*) AS verified_total
FROM agent_rollout_targets t
JOIN endpoints e ON e.id = t.endpoint_id
WHERE t.rollout_id = $1
  AND t.status = 'verified'
  AND e.organization_id = $2;

-- ListEndpointsByIDs（内部 endpoints scope）：保持输入顺序不是必须，预检按
-- 返回结果重新计算；缺失 ID 由调用方与请求数比较后报 ErrInvalidInput。
SELECT id, os, architecture, agent_version, status
FROM endpoints
WHERE organization_id = $1 AND id = ANY($2::uuid[]);
```

反向计划复用 Part 1 的 `CreateRollout`：`AgentRollout{Status: active, Rollback: true, ParentRolloutID: src.ID, TargetVersion: src.RollbackVersion, RollbackVersion: src.TargetVersion, AutoAdvance: false, FailureThreshold/Window 继承, StartedAt: nil}` + 唯一波次 `seq=1, percent=100, status='pending'` + targets（`status='pending'`、`os/arch/from_version` 来自查询结果）。`UNIQUE (rollout_id, endpoint_id)` 防止重复 target；同一源计划重复调用回滚会生成第二个独立计划（每次都有 reason 与审计），但第二次预检会遇到 `conflicting_rollout`（第一个反向计划仍在 active），因此不会并行下发同一端点。

HTTP 层复用 Part 2 已注册的 `handleRollbackAgentRollout`（`runRolloutAction(..., "rollback", true)`）。Part 2 的 `rolloutAPI.Create` 三返回值签名与 Part 1 的 `Service.Create(ctx, orgID, createdBy, in) (CreateResult, error)` 不一致；实现时以 Part 1 为权威，二选一：让 `rolloutAPI` 适配 Part 1 签名，或在 Part 2 的适配层内转换。rollback 分支改为：

```go
case "rollback":
    // 按 Part 1 的 Service.Create 签名；若 Part 2 的 rolloutAPI 保留
    // (inventory.AgentRollout, PreflightReport, error) 形状，把下面的
    // created.Rollout 换成 created 即可。
    created, err := s.rollouts.Create(r.Context(), orgID, p.User.ID,
        rollout.CreateInput{RollbackOf: rolloutID})
    if err != nil {
        break
    }
    detail = map[string]any{"rollout": created.Rollout}
    diff := map[string]any{
        "action":              "rollback",
        "reason":              reason,
        "rollback_rollout_id": created.Rollout.ID,
        "target_version":      created.Rollout.TargetVersion,
        "excluded_targets":    created.ExcludedTargets,
    }
    s.recordAudit(r, "agent.rollout.rollback", "agent_rollout", rolloutID, "success", diff)
    writeJSON(w, http.StatusOK, detail)
    return
```

`writeRolloutError`（Part 2 已定义）增加：

```go
case errors.Is(err, rollout.ErrNoVerifiedTargets):
    writeError(w, r, http.StatusConflict, "no_verified_targets", "没有可回滚的已验证端点")
```

`rollback_version_missing` 由 `createRollback` 以 `PreflightError{Issue.Code=rollback_version_missing}` 返回，复用 Part 2 已有的 400 `rollout_preflight_failed` + `details.issues` 映射，不新增错误分支。

OpenAPI 增量（路径已由 Part 2 注册）：`AgentRollout` schema 增加 `rollback`（boolean）、`parent_rollout_id`（string）；`/agent-rollouts/{rolloutID}/rollback` 的 400 说明补充 `rollback_version_missing`，409 增加 `no_verified_targets`。

**TDD 步骤**

- [ ] 1. 写 `rollback_test.go` 红灯用例（复用 Part 1 的 `fakeStore`，补 `ListVerifiedRollbackTargets`/`ListEndpointsByIDs`）：源计划 `rollback_version` 为空 → `PreflightError` 的 issue code 为 `rollback_version_missing`；无 verified target → `ErrNoVerifiedTargets`；正常路径返回 `Rollback=true`、`TargetVersion=源 rollback_version`、`RollbackVersion=源 target_version`、`ParentRolloutID=源 id`、单波 percent=100、`AutoAdvance=false`；已撤销/卸载和已在回滚版本的 target 不进入新计划，`ExcludedTargets` 正确；预检 issues 原样返回。
- [ ] 2. 实现 `rollback.go`、`Create` 前置分支、`WithRollbackStore`、`CreateResult.ExcludedTargets` 与 `preflight` 的 endpoints 分支，使服务测试通过。
- [ ] 3. 写 `rollout_rollback_test.go`（测试库）红灯用例：verified target 查询的数量/版本正确；revoked/uninstalled 和已在回滚版本的端点被排除；`ListEndpointsByIDs` 与请求数不一致时返回错误；迁移后 `rollback/parent_rollout_id` 可写入并读回；反向计划三张表行数与波次 100% 正确；重复调用第二次因 `conflicting_rollout` 预检被拒绝。
- [ ] 4. 实现 `rollout_rollback.go` 与迁移，使存储测试通过。
- [ ] 5. 修改 `agent_rollout_actions.go` 的 rollback 分支并写 handler 测试：viewer 403；缺 reason 400；成功 200 + 审计 `agent.rollout.rollback` 且 diff 含 reason/rollback_rollout_id/target_version/excluded_targets；`rollback_version_missing` 以 400 `rollout_preflight_failed` 返回；`no_verified_targets` 409；404 映射正确。
- [ ] 6. 更新 OpenAPI schema 与错误说明。
- [ ] 7. 回归：

```bash
go test -count=1 ./backend/internal/rollout/ -run 'Rollback'
go test -count=1 ./backend/internal/transport/http/ -run 'Rollback'
go test -count=1 ./backend/internal/storage/postgres/ -run 'Rollback'
go vet ./backend/internal/rollout/... ./backend/internal/transport/http/... ./backend/internal/storage/postgres/...
```

---

### Task 18: 指标与告警（沿用现有出口，不引入 Prometheus SDK）

**目标**：暴露计划/target 状态计数、波次结果、升级耗时与暂停计数；失败率自动暂停同时有审计与 WARN 告警日志。仓库现状是只有 Gateway 有 `/metrics`（`backend/internal/gateway/metrics`，纯标准库）且没有 Prometheus/OpenTelemetry 依赖，因此本任务按同一文本格式在 Backend API 增加最小只读出口，不新增依赖、不引入 Prometheus 客户端。

**Files**

| 文件 | 操作 | 说明 |
| --- | --- | --- |
| `backend/internal/rollout/metrics.go` | 新增 | `MetricsSnapshot`、状态常量列表、`Service.MetricsSnapshot` |
| `backend/internal/rollout/metrics_test.go` | 新增 | 快照归一化（缺失状态补 0）与文本输出测试 |
| `backend/internal/storage/postgres/rollout_metrics.go` | 新增 | 聚合查询 |
| `backend/internal/storage/postgres/rollout_metrics_test.go` | 新增 | 测试库聚合断言 |
| `backend/internal/transport/http/rollout_metrics.go` | 新增 | `GET /metrics` 文本 handler |
| `backend/internal/transport/http/rollout_metrics_test.go` | 新增 | 文本格式、DB 失败 503、状态补 0 |
| `backend/internal/transport/http/router.go` | 修改 | 挂载 `GET /metrics` |
| `docs/operations/agent-rollout.md` | 修改 | Task 20 增加抓取与告警说明 |

**Interfaces**

```go
// backend/internal/rollout/metrics.go
type UpgradeDuration struct {
    Count      int64
    P50Seconds float64
    P95Seconds float64
    MaxSeconds float64
}

type MetricsSnapshot struct {
    Rollouts map[inventory.RolloutStatus]int64       // active/paused/completed/aborted/rolled_back
    Targets  map[inventory.RolloutTargetStatus]int64 // spec §5 的全部 10 个状态
    Waves    map[inventory.WaveStatus]int64          // pending/active/paused/completed/failed
    Pauses   map[string]int64                        // pause_reason -> paused 计划数
    Upgrade  UpgradeDuration                         // verified target 的 offered_at → verified_at
}

// 固定顺序，供文本输出补齐 0 值。
var (
    AllRolloutStatuses = []inventory.RolloutStatus{
        inventory.RolloutActive, inventory.RolloutPaused, inventory.RolloutCompleted,
        inventory.RolloutAborted, inventory.RolloutRolledBack,
    }
    AllTargetStatuses = []inventory.RolloutTargetStatus{
        inventory.RolloutTargetPending, inventory.RolloutTargetOffered,
        inventory.RolloutTargetAcknowledged, inventory.RolloutTargetDownloading,
        inventory.RolloutTargetApplying, inventory.RolloutTargetRestarted,
        inventory.RolloutTargetVerified, inventory.RolloutTargetFailed,
        inventory.RolloutTargetRolledBack, inventory.RolloutTargetSkipped,
    }
    AllWaveStatuses = []inventory.WaveStatus{
        inventory.WavePending, inventory.WaveActive, inventory.WavePaused,
        inventory.WaveCompleted, inventory.WaveFailed,
    }
)

// MetricsStore 由 postgres.Store 实现；NewService 自动注入或 WithMetricsStore。
type MetricsStore interface {
    RolloutMetrics(ctx context.Context) (MetricsSnapshot, error)
}

func WithMetricsStore(store MetricsStore) Option
func (s *Service) MetricsSnapshot(ctx context.Context) (MetricsSnapshot, error)
```

Part 2 的 `rolloutAPI` 接口需要增加 `MetricsSnapshot(ctx) (rollout.MetricsSnapshot, error)`，供 `server.rollouts` 使用；`*rollout.Service` 实现它。`Service` 结构体增加 `metrics MetricsStore` 字段，`NewService` 在 store 实现 `MetricsStore` 时自动注入，`WithMetricsStore` 用于测试覆盖。

快照必须把缺失状态补 0（稳定输出，避免面板把“没出现”误读为未知）；数据库查询失败返回错误，handler 返回 503，不能输出全 0 伪装成功。指标是部署级聚合，不带组织标签（单组织部署；避免高基数与跨组织信息泄露）。

聚合 SQL：

```sql
SELECT status, count(*) FROM agent_rollouts GROUP BY status;
SELECT status, count(*) FROM agent_rollout_targets GROUP BY status;
SELECT status, count(*) FROM agent_rollout_waves GROUP BY status;
SELECT pause_reason, count(*) FROM agent_rollouts
WHERE status = 'paused' AND pause_reason <> '' GROUP BY pause_reason;

SELECT count(*),
       coalesce(percentile_cont(0.5) WITHIN GROUP (
           ORDER BY EXTRACT(EPOCH FROM (verified_at - offered_at))), 0),
       coalesce(percentile_cont(0.95) WITHIN GROUP (
           ORDER BY EXTRACT(EPOCH FROM (verified_at - offered_at))), 0),
       coalesce(max(EXTRACT(EPOCH FROM (verified_at - offered_at))), 0)
FROM agent_rollout_targets
WHERE status = 'verified' AND offered_at IS NOT NULL AND verified_at IS NOT NULL;
```

Handler：

```go
func (s *server) handleRolloutMetrics(w http.ResponseWriter, r *http.Request) {
    snap, err := s.rollouts.MetricsSnapshot(r.Context())
    if err != nil {
        s.logger.Warn("Agent 灰度指标查询失败", "error", err)
        writeError(w, r, http.StatusServiceUnavailable, "metrics_unavailable", "指标暂不可用")
        return
    }
    w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
    var b strings.Builder
    b.WriteString("# TYPE agent_rollout_rollouts gauge\n")
    for _, st := range rollout.AllRolloutStatuses { // 固定顺序
        fmt.Fprintf(&b, "agent_rollout_rollouts{status=%q} %d\n", st, snap.Rollouts[st])
    }
    b.WriteString("# TYPE agent_rollout_targets gauge\n")
    for _, st := range rollout.AllTargetStatuses {
        fmt.Fprintf(&b, "agent_rollout_targets{status=%q} %d\n", st, snap.Targets[st])
    }
    b.WriteString("# TYPE agent_rollout_waves gauge\n")
    for _, st := range rollout.AllWaveStatuses {
        fmt.Fprintf(&b, "agent_rollout_waves{status=%q} %d\n", st, snap.Waves[st])
    }
    b.WriteString("# TYPE agent_rollout_paused gauge\n")
    reasons := make([]string, 0, len(snap.Pauses))
    for reason := range snap.Pauses {
        reasons = append(reasons, reason)
    }
    sort.Strings(reasons) // 输出稳定，避免面板频繁抖动
    for _, reason := range reasons {
        fmt.Fprintf(&b, "agent_rollout_paused{reason=%q} %d\n", reason, snap.Pauses[reason])
    }
    fmt.Fprintf(&b, "# TYPE agent_rollout_upgrade_seconds gauge\n")
    fmt.Fprintf(&b, "agent_rollout_upgrade_seconds{quantile=\"0.5\"} %g\n", snap.Upgrade.P50Seconds)
    fmt.Fprintf(&b, "agent_rollout_upgrade_seconds{quantile=\"0.95\"} %g\n", snap.Upgrade.P95Seconds)
    fmt.Fprintf(&b, "agent_rollout_upgrade_seconds_max %g\n", snap.Upgrade.MaxSeconds)
    fmt.Fprintf(&b, "agent_rollout_upgrade_verified_total %d\n", snap.Upgrade.Count)
    _, _ = w.Write([]byte(b.String()))
}
```

挂载在根路径、不做会话认证，与 Gateway `/metrics` 一致；文档注明“生产由 NGINX 限制为运维网段可访问”，不在应用层新增匿名权限模型：

```go
mux.Handle("GET /metrics", s.requestID(http.HandlerFunc(s.handleRolloutMetrics)))
```

`AllRolloutStatuses`/`AllTargetStatuses`/`AllWaveStatuses` 是 `rollout` 包导出的固定切片，顺序与 spec §5/§8 一致；测试断言输出包含所有状态行（值为 0 也出现）。

**告警语义**：失败率暂停的唯一“告警出口”是 Task 16 的 `logger.Warn("Agent 灰度计划自动暂停", ...)` + 审计 `agent.rollout.pause` + 本任务 `agent_rollout_paused{reason="failure_threshold_exceeded"}` 指标。仓库没有告警系统对接，文档只说明如何用日志采集器按该字段告警，不新增 Webhook/邮件发送实现。

**TDD 步骤**

- [ ] 1. 写 `metrics_test.go` 红灯用例：空 map 补 0；固定状态顺序；文本输出含预期行。
- [ ] 2. 实现 `metrics.go`。
- [ ] 3. 写 `rollout_metrics_test.go`（HTTP）红灯用例：成功 200 且 Content-Type 为文本；存储错误 503 `metrics_unavailable`；匿名请求可访问。
- [ ] 4. 写 `rollout_metrics_test.go`（存储，测试库）插入 synthetic rollouts/targets/waves，断言计数与分位数非负、verified 计数正确。
- [ ] 5. 实现存储聚合、handler 与路由。
- [ ] 6. 回归：

```bash
go test -count=1 ./backend/internal/rollout/ -run 'Metrics'
go test -count=1 ./backend/internal/transport/http/ -run 'RolloutMetrics'
go test -count=1 ./backend/internal/storage/postgres/ -run 'RolloutMetrics'
```

---

### Task 19: P3 范围（标签 / 百分比，稳定哈希选择）

**目标**：创建计划支持 `scope.type=labels` 与 `scope.type=percent`，在创建时快照目标端点；`dry_run` 与真实创建对相同输入选择完全一致；不改变 P1 的 `group` 语义。端点没有标签列，标签来自现有 `endpoint_groups.labels`（`jsonb`，见 `00001_identity_and_endpoint.sql`），本任务不新增端点标签表。

**Files**

| 文件 | 操作 | 说明 |
| --- | --- | --- |
| `backend/internal/inventory/rollout.go` | 修改 | `RolloutScope` 增加 `Match`/`Percent`；新增 scope 类型常量 |
| `backend/internal/rollout/scope_selection.go` | 新增 | `ValidateScope`、稳定哈希与选择函数、`ScopeStore` |
| `backend/internal/rollout/scope_selection_test.go` | 新增 | 校验、稳定性、比例误差、跨版本差异 |
| `backend/internal/rollout/service.go` | 修改 | `preflight` 的 scope 解析接入 labels/percent；`WithScopeStore` |
| `backend/internal/storage/postgres/rollout_scope.go` | 新增 | labels/percent 候选查询 |
| `backend/internal/storage/postgres/rollout_scope_test.go` | 新增 | 测试库标签匹配与快照 |
| `backend/internal/transport/http/agent_rollouts.go` | 修改 | Part 2 的 `rolloutCreateRequest.validate()` 调用 `rollout.ValidateScope` |
| `backend/internal/transport/http/agent_rollouts_test.go` | 修改 | 非法 scope 400、dry_run 不差异 |
| `api/openapi/axivow.yaml` | 修改 | `scope` 增加 labels/percent 变体与示例 |
| `docs/operations/agent-rollout.md` | 修改 | Task 20 增加范围说明 |

**契约**

```json
{"type": "labels", "match": {"env": "prod", "region": "us-east"}}
{"type": "percent", "percent": 10}
```

- `labels`：`match` 非空、最多 10 个键值，键值均 ≤64 字符；端点必须属于某个设备组，且该组 `labels` 包含全部 `match` 键值才入选。
- `percent`：整数 1–100；对组织内所有未撤销/未卸载端点做稳定哈希选择。
- 两种类型互斥，且在创建后不可修改（scope 是快照）。
- 已在目标版本的端点从快照中排除（升级无意义）；排除后候选为空则返回预检问题 `already_on_version`。dry-run 预览返回 `excluded_already_on_version` 数量。
- `scope.type=endpoints` 只供 Task 17 计划级回滚内部使用，创建 API 拒绝。

```go
// backend/internal/inventory/rollout.go
const (
    ScopeTypeGroup     = "group"
    ScopeTypeLabels    = "labels"
    ScopeTypePercent   = "percent"
    ScopeTypeEndpoints = "endpoints" // 内部类型，创建 API 拒绝
)

type RolloutScope struct {
    Type        string            `json:"type"`
    GroupIDs    []string          `json:"group_ids,omitempty"`
    Match       map[string]string `json:"match,omitempty"`
    Percent     int               `json:"percent,omitempty"`
    EndpointIDs []string          `json:"endpoint_ids,omitempty"` // 内部回滚用
}

// backend/internal/rollout/scope_selection.go
// ValidateScope 用于创建请求与内部回滚；allowInternal 为 true 时接受 endpoints。
func ValidateScope(scope inventory.RolloutScope, allowInternal bool) error {
    switch scope.Type {
    case inventory.ScopeTypeGroup:
        if len(scope.GroupIDs) == 0 {
            return errors.New("scope.group_ids 不能为空")
        }
    case inventory.ScopeTypeLabels:
        if len(scope.Match) == 0 || len(scope.Match) > 10 {
            return errors.New("scope.match 必须包含 1-10 个键值")
        }
        for k, v := range scope.Match {
            if k == "" || len(k) > 64 || v == "" || len(v) > 64 {
                return fmt.Errorf("scope.match 键或值非法: %q", k)
            }
        }
    case inventory.ScopeTypePercent:
        if scope.Percent < 1 || scope.Percent > 100 {
            return errors.New("scope.percent 必须在 1-100 之间")
        }
    case inventory.ScopeTypeEndpoints:
        if !allowInternal || len(scope.EndpointIDs) == 0 {
            return errors.New("scope.type=endpoints 仅供回滚内部使用")
        }
    default:
        return fmt.Errorf("不支持的 scope.type: %q", scope.Type)
    }
    return nil
}

// ScopeStore 由 postgres.Store 实现；NewService 自动注入或 WithScopeStore。
type ScopeStore interface {
    ListEndpointsForScope(ctx context.Context, orgID, targetVersion string, scope inventory.RolloutScope) ([]inventory.Endpoint, error)
}

func WithScopeStore(store ScopeStore) Option
```

稳定哈希（`scope_selection.go`）：

```go
// PercentSelected 用 target_version 作为种子：同一目标版本、同一端点永远落在
// 同一桶，dry_run 与创建、重试与重启结果一致；不同目标版本选择不同样本。
func PercentSelected(targetVersion, endpointID string, percent int) bool {
    if percent <= 0 {
        return false
    }
    if percent >= 100 {
        return true
    }
    sum := sha256.Sum256([]byte("axivow-rollout-percent:" + targetVersion + ":" + endpointID))
    bucket := binary.BigEndian.Uint64(sum[:8]) % 10000 // 0-9999，对应 0.01%
    return bucket < uint64(percent)*100
}
```

快照查询：

```sql
-- labels：组标签包含全部 match 键值；组与端点必须同组织
SELECT e.id, e.os, e.architecture, e.agent_version
FROM endpoints e
JOIN endpoint_groups g ON g.id = e.group_id AND g.organization_id = e.organization_id
WHERE e.organization_id = $1
  AND e.status NOT IN ('revoked','uninstalled','uninstalling')
  AND e.agent_version <> $2
  AND g.labels @> $3::jsonb
ORDER BY e.id ASC;

-- percent：取同一候选集后在 Go 里用 PercentSelected 过滤
SELECT e.id, e.os, e.architecture, e.agent_version
FROM endpoints e
WHERE e.organization_id = $1
  AND e.status NOT IN ('revoked','uninstalled','uninstalling')
  AND e.agent_version <> $2
ORDER BY e.id ASC;
```

`$2` 是目标版本。Part 1 的 `preflight` 在 scope 分支调用 `s.scope.ListEndpointsForScope`（group 仍走既有 `ListGroupEndpoints`，行为不变）；已撤销/卸载、已在目标版本的端点在这里排除。波次划分沿用 P1 的确定性顺序（按 endpoint_id 升序），保证同一快照在不同 Worker 上分波一致。Part 2 的 `rolloutCreateRequest.validate()` 改为调用 `rollout.ValidateScope(req.Scope, false)`，`endpoints` 类型被拒绝。

**TDD 步骤**

- [ ] 1. 写 `scope_selection_test.go` 红灯用例：
  - 非法 labels（空 match、11 个键、空键/值、超长）与非法 percent（0、101）返回错误；`endpoints` 被外部校验拒绝；
  - 1000 个合成 endpoint ID，同一 target_version 两次调用选择结果完全相同；
  - 10% 选择比例在 5000 个 ID 上落在 8%–12%；100% 全选、1% 非空；
  - `0.4.6` 与 `0.5.0` 两个 target_version 的选择集合不完全相同（防止种子写死）；
  - 按 endpoint_id 排序后输出稳定。
- [ ] 2. 实现 `scope_selection.go` 与校验，使测试通过。
- [ ] 3. 写 `rollout_scope_test.go`（测试库）红灯用例：两组的标签 `env=prod`，只有匹配组端点入选；无组端点排除；已撤销/卸载与已在目标版本的端点排除；percent 快照与 Go 哈希结果一致。
- [ ] 4. 实现 `rollout_scope.go`、`WithScopeStore` 与 `preflight` 的 labels/percent 分支，并接入 Part 2 的 `validate()`；使存储与 handler 测试通过。
- [ ] 5. 写 HTTP 测试：非法 scope 400 `invalid_request`；`dry_run=true` 返回的数量/端点与随后真实创建完全一致（用 fake store 固定 endpoint 集合）。
- [ ] 6. 更新 OpenAPI 的 `scope` schema（`oneOf` 三种类型）与示例。
- [ ] 7. 回归：

```bash
go test -count=1 ./backend/internal/rollout/ -run 'Scope|Percent'
go test -count=1 ./backend/internal/transport/http/ -run 'RolloutCreate'
go test -count=1 ./backend/internal/storage/postgres/ -run 'RolloutScope'
```

---

### Task 20: 运维文档与演练

**目标**：新增 `docs/operations/agent-rollout.md`（创建、推进、暂停、回滚、排障），更新 `docs/operations/agent-manual-test.md` 的升级章节与 VM 验收步骤，并给出可复制的演练清单。不新增脚本；复用 `scripts/vm-agent-verify.sh`、控制台与只读 SQL。

**Files**

| 文件 | 操作 | 说明 |
| --- | --- | --- |
| `docs/operations/agent-rollout.md` | 新增 | 运维手册 |
| `docs/operations/agent-manual-test.md` | 修改 | §6 升级与回滚增加计划级流程、VM 验收 |
| `docs/architecture/agent-distribution-and-hooks.md` | 可能修改 | 若第 2 节“远程升级”仍只写单端点，补一句计划级灰度入口 |
| `scripts/README.md` | 修改 | 若脚本清单提到 rollout，补充说明本手册不新增脚本 |

**`docs/operations/agent-rollout.md` 必须包含的章节与命令**

1. **前置条件**：Backend API/Worker 已部署（Worker 必须运行，否则自动推进不生效）；`agent_releases.dir` 中有目标版本与回滚版本制品；至少一台在线端点；操作者具备 `endpoints:update`。
2. **配置与生效**：

```yaml
agent_rollout:
  scan_interval_seconds: 15
  advance_interval_seconds: 300
```

说明：`scan_interval_seconds` 是 Worker 轮询周期；`advance_interval_seconds` 是上一波结束后到下一波的最小停留；自动推进只在 `window_start`/`window_end` 内，窗口结束后自动 `paused(reason=window_elapsed)`；失败率阈值暂停 `reason=failure_threshold_exceeded`。修改配置后重启 Worker（Axivow 配置不走环境变量）。

3. **创建计划（dry-run）**：

```bash
CP=http://127.0.0.1:8000
read -r -s AXIVOW_ADMIN_PASSWORD
LOGIN=$(jq -n --arg u admin --arg p "$AXIVOW_ADMIN_PASSWORD" \
  '{username:$u,password:$p}' |
  curl -fsS -c /tmp/axivow.cookies -H 'Content-Type: application/json' \
    --data-binary @- "$CP/api/v1/auth/login")
unset AXIVOW_ADMIN_PASSWORD
CSRF=$(jq -r '.csrf_token' <<<"$LOGIN")

GROUP_ID=$(curl -fsS -b /tmp/axivow.cookies "$CP/api/v1/endpoint-groups" | jq -r '.items[0].id')
jq -n --arg g "$GROUP_ID" '{
  target_version: "0.5.0",
  scope: {type: "group", group_ids: [$g]},
  waves: [{percent: 10}, {percent: 40}, {percent: 50}],
  failure_threshold: 0.1,
  auto_advance: false,
  window_start: "2026-11-23T01:00:00Z",
  window_end: "2026-11-23T05:00:00Z",
  rollback_version: "0.4.6",
  dry_run: true
}' >/tmp/agent-rollout.json

curl -fsS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' --data-binary @/tmp/agent-rollout.json \
  "$CP/api/v1/agent-rollouts"
```

`dry_run` 返回预检 issues 与总数/按 OS/架构/按版本/每波端点清单；确认后生成真实请求再提交：

```bash
jq '.dry_run = false' /tmp/agent-rollout.json >/tmp/agent-rollout.real.json
CREATED=$(curl -fsS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' --data-binary @/tmp/agent-rollout.real.json \
  "$CP/api/v1/agent-rollouts")
ROLLOUT_ID=$(jq -r '.id' <<<"$CREATED")
```

4. **推进/暂停/恢复/中止**：对应 `POST /api/v1/agent-rollouts/{id}/start|promote|pause|resume|abort`；pause/abort 必须带 `{"reason":"..."}`。自动计划由 Worker 推进，手动 `promote` 仍可用（可用于跳过停留等待，但不会绕过失败率/窗口检查）。
5. **计划级回滚**：

```bash
curl -fsS -b /tmp/axivow.cookies -H "X-CSRF-Token: $CSRF" \
  -H 'Content-Type: application/json' \
  -d '{"reason":"0.5.0 在 macOS 上启动失败率过高"}' \
  "$CP/api/v1/agent-rollouts/$ROLLOUT_ID/rollback"
```

预期 202，返回的新计划 `rollback=true`、`parent_rollout_id` 为源计划、`target_version` 为源计划 `rollback_version`；随后对该计划 `start`。

6. **只读核查 SQL**（在部署机上执行）：

```bash
docker compose -f deployments/docker/compose.yaml exec -T postgres \
  psql -U axivow -d axivow -c \
  "SELECT id, target_version, rollback_version, status, auto_advance, pause_reason,
          started_at, completed_at
   FROM agent_rollouts ORDER BY created_at DESC LIMIT 10;"

docker compose -f deployments/docker/compose.yaml exec -T postgres \
  psql -U axivow -d axivow -c \
  "SELECT w.rollout_id, w.seq, w.status, w.percent,
          count(*) FILTER (WHERE t.status='verified') AS verified,
          count(*) FILTER (WHERE t.status='failed')   AS failed,
          count(*) FILTER (WHERE t.status='skipped')  AS skipped
   FROM agent_rollout_waves w
   JOIN agent_rollout_targets t ON t.wave_id = w.id
   WHERE w.rollout_id = '$ROLLOUT_ID'
   GROUP BY w.rollout_id, w.seq, w.status, w.percent ORDER BY w.seq;"

docker compose -f deployments/docker/compose.yaml exec -T postgres \
  psql -U axivow -d axivow -c \
  "SELECT created_at, actor_type, action, target_id, result, diff
   FROM audit_records WHERE action LIKE 'agent.rollout.%'
   ORDER BY created_at DESC LIMIT 20;"
```

7. **指标**：

```bash
curl -fsS "$CP/metrics" | grep -E '^agent_rollout_'
```

生产由 NGINX 限制 `/metrics` 到运维网段。重点看 `agent_rollout_targets{status="failed"}`、`agent_rollout_paused{reason="failure_threshold_exceeded"}`、`agent_rollout_upgrade_seconds{quantile="0.95"}`；查询失败时端点返回 503，不能把 0 当健康。

8. **排障表**：

| 现象 | 检查 | 处理 |
| --- | --- | --- |
| 自动计划不推进 | Worker 进程是否运行；`auto_advance=true`；`started_at` 非空；当前时间在窗口内；当前波次是否仍有非终态 target；`advance_interval_seconds` 停留是否未到 | 启动 Worker；修正窗口/计划；等待 target 终态 |
| 计划停在 `paused` | `pause_reason` 与审计 `agent.rollout.pause` | `window_elapsed` 调整窗口后 `resume`；`failure_threshold_exceeded` 先处理失败端点，再决定 resume 或 rollback |
| 端点一直 `offered` | Agent 是否在线；offer TTL；gRPC 连接；能力 `agent:upgrade_offer_v2` | 恢复连接；等 TTL 后置 `skipped`；必要时中止计划 |
| target `failed` | `error_code`/`error_detail`；Agent 日志 `/var/log/axivow-agent.log`；release index 的 SHA/签名 | 修复制品或端点后重新创建计划 |
| 回滚 400 | `rollback_version_missing`、`rollout_preflight_failed`、`no_verified_targets` | 补齐回滚版本制品；等冲突计划结束；确认存在 verified target |
| `/metrics` 503 | 数据库连通性、Worker/API 日志 | 修复数据库后重试，不接受全 0 |

**`agent-manual-test.md` 更新**：在 §6 后增加“计划级灰度与回滚（P2）”小节，步骤与预期：

- [ ] 1. 控制台创建两波计划（10%/90%），`auto_advance=false`，`dry_run` 预览端点与平台制品齐全。
- [ ] 2. `start` 后第一波 target 从 `pending` → `offered`，Agent 重启后 `restarted`，心跳版本匹配后 `verified`；未把 `offered` 当成功。
- [ ] 3. 手动 `promote` 第二波；全部 verified 后计划 `completed`。
- [ ] 4. 把一台测试机的制品 SHA 改错（仅测试 release 目录），创建 `failure_threshold=0` 的计划；该端点 `failed`，计划自动 `paused(failure_threshold_exceeded)`，审计与 WARN 日志存在。
- [ ] 5. 对已 verified 端点执行计划级回滚，`reason` 必填；新计划 `rollback=true`，端点版本回到 `rollback_version` 并再次 `verified`。
- [ ] 6. VM 验收：

```bash
export AXIVOW_VM_HOST=10.211.55.9
export AXIVOW_VM_USER=kye
scripts/vm-agent-verify.sh --host "$AXIVOW_VM_HOST" --user "$AXIVOW_VM_USER" \
  --agent-config /etc/axivow/agent.yaml \
  --service-label com.axivow.agent
```

密码只从 `AXIVOW_VM_PASSWORD`（配合 `sshpass`）或 SSH 密钥读取，不写入文档或仓库；Linux/Windows 按各自 service 参数执行同一脚本。升级前后各跑一次，记录报告路径与版本。

**演练清单（可直接复制执行，测试环境专用）**

1. 备份 `agent-releases/release-index.yaml`，确认目标版本与回滚版本制品都存在。
2. 两台测试 VM 在线（控制台 `online`，心跳 90 秒内）。
3. 登录并保存 `CSRF`（上面第 3 节命令）。
4. 创建 `dry_run=true` 的两波计划，记录预检通过和端点清单。
5. 用 `jq '.dry_run = false' /tmp/agent-rollout.json >/tmp/agent-rollout.real.json` 生成真实 body，提交后执行 `ROLLOUT_ID=$(jq -r '.id' <<<"$CREATED")` 记录计划 ID。
6. `start`；用第 6 节 SQL 确认第一波 `active`、target 从 `offered` 到 `verified`。
7. 手动 `promote`；确认第二波 `active` 且第一波 `completed`。
8. 开启 `auto_advance=true` 的新计划（窗口 10 分钟、`advance_interval_seconds=60` 的测试配置），确认 Worker 在窗口内自动推进、窗口结束后 `paused(window_elapsed)`。
9. 失败演练：在测试 release 目录篡改一台端点对应制品的 `file_sha256`，创建 `failure_threshold=0` 的计划；确认该端点 `failed`、计划自动暂停、`audit_records` 有 `agent.rollout.pause`、日志有“Agent 灰度计划自动暂停”、`/metrics` 的 paused 计数增加。
10. 回滚演练：对已 `verified` 端点调用 `/rollback`（带 reason），`start` 反向计划，确认端点版本回落并 `verified`；SQL 确认 `rollback=true`、`parent_rollout_id` 正确。
11. 清理：`abort` 剩余计划（带 reason），恢复 release index，撤销测试端点或重装 Agent，删除 `/tmp/axivow.cookies`、`/tmp/agent-rollout*.json`。

演练期间不得在生产组织执行；所有失败状态按实际记录，未验证项写“未确认”，不能视为通过。

**TDD/验收步骤**

- [ ] 1. 写手册内容（按上面章节），在本地用 `markdownlint` 或仓库现有文档检查（若存在）验证代码块与表格。
- [ ] 2. 在测试部署执行演练清单 1–7，记录每步 SQL/接口输出。
- [ ] 3. 执行失败与回滚演练（8–10），把实际日志、审计 diff 与指标输出粘贴到手册“排障”附注（脱敏后的合成值）。
- [ ] 4. 更新 `agent-manual-test.md` 并复核编号与现有 Windows/卸载章节不冲突。
- [ ] 5. 验证命令：

```bash
go test -count=1 ./backend/internal/rollout/... ./backend/internal/jobs/... ./backend/internal/transport/http/...
go vet ./backend/...
make build-backend
make build-worker
curl -fsS http://127.0.0.1:8000/metrics | grep '^agent_rollout_'
```

最后一条命令需要本地 Backend 与数据库可用；不可用时在交付说明中注明“未执行”，不得写为已通过。
