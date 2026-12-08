# Axivow Sandbox Runtime Phase 2（Session / Persistent / Egress）Implementation Plan

> **执行修订（2026-12）：** 默认 `runtime=runc`；Kata 仅在请求显式指定且存在具备 KVM 的节点时使用。下文历史步骤中的“Kata 默认 / Task 禁止 runc”已被覆盖。

> **执行状态（2026-12-06）：** 代码完成、真实验收阻塞。状态与偏差见 [Phase 2 状态](../../architecture/sandbox-runtime-phase-2-status.md)。本文件 checkbox 是设计步骤记录，不作为完成标记。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 Phase 1 的 Manager/Worker 基础上，交付 Session 与 Persistent Sandbox、受控文件 API、每 Sandbox 网络命名空间、Egress Gateway 白名单出口，以及对应的控制台与前端能力。

**Architecture:** Manager 扩展生命周期与配额；Worker 增加受控工作区、文件 API、Session/Persistent 容器；netd 以 root 助手创建网络命名空间与 nftables；Egress Gateway 是唯一出口，执行域名/端口白名单、DNS 审计与防 SSRF/DNS Rebinding。所有网络与文件操作都写 `sandbox` schema 的审计表。

**Tech Stack:** Go 1.26.10、PostgreSQL/pgx/goose、Docker + Kata、nftables、Linux network namespace、HTTP CONNECT/DNS 代理、mTLS。

**Spec:** [Sandbox Runtime 架构设计](../../architecture/sandbox-runtime-architecture.md)
**Phase 1（前置）：** [Phase 1 实施计划](2026-12-05-sandbox-runtime-phase-1-foundation.md)

## 计划范围

本计划覆盖设计的 Phase 2：Session/Persistent、文件 API、Egress Gateway、netd、网络事件、配额、控制台 API 与前端文件/网络页签。Phase 3 单独覆盖 Skill 检测页扩展、Worker 视图、安全/性能验收与运维手册。

**边界说明**：本计划交付 Manager/Backend 内部的 Session 生命周期能力；把 Claude Code 等 Agent 会话自动映射为 Session Sandbox 的 adapter 接入不在本计划内，需在控制面 API 稳定后单独编排。控制台按设计只创建 Persistent，Task/Session 由系统内部创建。

**前置假设（Phase 1 已交付）**：
- `protocol.SandboxType/SandboxState/CreateSandboxRequest/Sandbox/ExecRequest/Execution/LifecycleEvent/SandboxFilter/TransitionFields` 已存在。
- Manager `Store`、`WorkerPool`、`NewService`、`NewHTTPWorkerPool` 与 Worker `Executor` 已存在。
- `sandbox.sandboxes`、`sandbox.sandbox_workers`、`sandbox.sandbox_executions`、`sandbox.sandbox_lifecycle_events` 已迁移。
- 评估执行固定经 Manager/Worker 的 Kata 路径，不存在执行后端开关；本计划不改变评估语义。

## Global Constraints

- 与 Phase 1 相同：禁止 worktree；执行前处理未提交改动；每个提交只 `git add` 本任务文件；禁止 `git add -A`。
- 默认 `runtime=kata`；Session/Persistent 可由调用方显式选择 `runc`（受 Backend `sandbox.runc_enabled` 控制），Task/评估禁止 runc；请求的 runtime 没有匹配节点时失败，禁止自动切换或回退。
- 网络默认拒绝；唯一出口是 Egress Gateway；不得仅依赖 Docker Network 实现管控。
- 文件 API 只允许 `/workspace` 下路径；拒绝 `..`、绝对路径、符号链接逃逸、设备文件与超限传输。
- 持久化数据与执行环境分离；容器销毁不得删除 Persistent 工作区，用户删除时才清理。
- 所有配置严格 YAML，禁止环境变量覆盖；证书与私钥只从受控 Secret 文件读取。
- 真实网络命名空间/nftables/Egress 测试需要 root 与 Linux；在开发机只跑规则生成与假实现测试，实机项标记未验证。
- 日志与事件不记录完整命令、URL 查询参数、凭证或文件内容；只保存有界摘要与哈希。

---

### Task 1: Protocol v2：Session/Persistent、文件、网络策略与事件

**Files:**
- Modify: `backend/internal/sandbox/protocol/types.go`
- Modify: `backend/internal/sandbox/protocol/validate.go`
- Test: `backend/internal/sandbox/protocol/phase2_test.go`

**Interfaces:**
- Produces（后续任务依赖）：
  - `protocol.StateStopped`（`"stopped"`）
  - `CreateSandboxRequest.Runtime` 沿用 Phase 1；本阶段只对 Session/Persistent 放开 `runc`，Task 仍固定 `kata`
  - `CreateSandboxRequest.IdleTimeoutSeconds`、`WorkspaceMB`、`NetworkPolicyDoc`
  - `Sandbox.IdleTimeoutSeconds`、`Sandbox.WorkspaceMB`、`Sandbox.WorkspaceRef`、`Sandbox.LastActivityAt`
  - `Sandbox.NetworkPolicy`、`Sandbox.PolicyRevision`（Phase 1 表已有列，Phase 1 Go struct 未暴露）
  - `protocol.FileInfo`、`protocol.PutFileRequest`、`protocol.GetFileRequest`
  - `protocol.NetworkPolicy`、`protocol.NetworkRule`、`protocol.NetworkBinding`
  - `protocol.WorkerStatus.Capabilities` 已在 Phase 1 定义；本阶段由 Worker 心跳填入 `task|session|persistent|egress` 与已验证的 `kata|runc`，用于按类型和 runtime 选节点
  - `protocol.EgressEvent`
  - `protocol.ValidateFilePath(path string) error`
  - `protocol.ValidateNetworkPolicy(p NetworkPolicy) error`
  - `protocol.MaxSandboxFileBytes = 50 << 20`（与现有 Skill 上传上限 `SkillUploadMaxBytes` 对齐，避免两套限制）

- [ ] **Step 1: 写失败测试**

```go
package protocol

import (
	"strings"
	"testing"
)

func TestValidateCreateSessionAndPersistent(t *testing.T) {
	session := validCreate()
	session.Type = SandboxSession
	session.Owner.SessionID = "ses-1"
	session.IdleTimeoutSeconds = 1800
	if err := ValidateCreate(session); err != nil {
		t.Fatalf("有效 Session 被拒绝: %v", err)
	}
	persistent := validCreate()
	persistent.Type = SandboxPersistent
	persistent.Owner.UserID = "usr-1"
	persistent.TTLSeconds = 0
	persistent.WorkspaceMB = 1024
	if err := ValidateCreate(persistent); err != nil {
		t.Fatalf("有效 Persistent 被拒绝: %v", err)
	}
	badSession := session
	badSession.Owner.SessionID = ""
	if err := ValidateCreate(badSession); err == nil {
		t.Fatal("Session 缺少 session_id 必须拒绝")
	}
	badPersistent := persistent
	badPersistent.WorkspaceMB = 0
	if err := ValidateCreate(badPersistent); err == nil {
		t.Fatal("Persistent 缺少 workspace_mb 必须拒绝")
	}

	sessionRunc := session
	sessionRunc.Runtime = "runc"
	if err := ValidateCreate(sessionRunc); err != nil {
		t.Fatalf("Session 应允许 runc: %v", err)
	}
	persistentRunc := persistent
	persistentRunc.Runtime = "runc"
	if err := ValidateCreate(persistentRunc); err != nil {
		t.Fatalf("Persistent 应允许 runc: %v", err)
	}
	taskRunc := validCreate()
	taskRunc.Type = SandboxTask
	taskRunc.Runtime = "runc"
	if err := ValidateCreate(taskRunc); err == nil {
		t.Fatal("Task 必须拒绝 runc")
	}
}

func TestValidateFilePath(t *testing.T) {
	ok := []string{"/workspace/a.txt", "/workspace/dir/b.py", "/workspace/.claude/skills/x/SKILL.md"}
	for _, p := range ok {
		if err := ValidateFilePath(p); err != nil {
			t.Fatalf("%q 应合法: %v", p, err)
		}
	}
	bad := []string{"", "/etc/passwd", "workspace/a", "/workspace/../etc/passwd", "/workspace/a\x00b", "/workspace//x"}
	for _, p := range bad {
		if err := ValidateFilePath(p); err == nil {
			t.Fatalf("%q 应被拒绝", p)
		}
	}
}

func TestValidateNetworkPolicyRejectsOpenWildcard(t *testing.T) {
	p := NetworkPolicy{ID: "p1", OrganizationID: "o1", Name: "p", Revision: "1", DefaultAction: "deny",
		Rules: []NetworkRule{{ID: "r1", Action: "allow", Hosts: []string{"*"}, Ports: []int{443}}}}
	if err := ValidateNetworkPolicy(p); err == nil || !strings.Contains(err.Error(), "host") {
		t.Fatalf("裸通配必须拒绝，实际 %v", err)
	}
	p.Rules[0].Hosts = []string{"*.npmjs.org", "registry.npmjs.org"}
	if err := ValidateNetworkPolicy(p); err != nil {
		t.Fatalf("受限通配应允许: %v", err)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/protocol -run 'TestValidateCreateSession|TestValidateFilePath|TestValidateNetworkPolicy' -v`
Expected: FAIL（类型/函数未定义）

- [ ] **Step 3: 实现协议扩展**

`types.go` 增加：

```go
const StateStopped SandboxState = "stopped"

// CreateSandboxRequest 追加字段（保持向后兼容）：
//   IdleTimeoutSeconds int    `json:"idle_timeout_seconds,omitempty"`
//   WorkspaceMB        int64  `json:"workspace_mb,omitempty"`
//   PolicyRevision     string `json:"policy_revision,omitempty"` // Manager 解析策略后写入
//   NetworkPolicyDoc   *NetworkPolicy `json:"network_policy_document,omitempty"` // Manager→Worker 下发规则，Worker 不自行查库

// Sandbox 追加字段（控制台展示与空闲回收依赖）：
//   IdleTimeoutSeconds int        `json:"idle_timeout_seconds,omitempty"`
//   WorkspaceMB        int64      `json:"workspace_mb,omitempty"`
//   WorkspaceRef       string     `json:"workspace_ref,omitempty"`
//   LastActivityAt     *time.Time `json:"last_activity_at,omitempty"`
//   NetworkPolicy      string     `json:"network_policy_id,omitempty"`
//   PolicyRevision     string     `json:"policy_revision,omitempty"`

type FileInfo struct {
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	Mode      uint32    `json:"mode"`
	UpdatedAt time.Time `json:"updated_at"`
}

type PutFileRequest struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
	Mode uint32 `json:"mode"`
}

type GetFileRequest struct {
	Path string `json:"path"`
}

type NetworkRule struct {
	ID       string   `json:"id"`
	Action   string   `json:"action"` // allow|block|observe
	Hosts    []string `json:"hosts"`
	Ports    []int    `json:"ports"`
	CIDRs    []string `json:"cidrs,omitempty"`
	Internal bool     `json:"internal,omitempty"` // 内部 CIDR 规则，只能由平台管理员审批写入
}

type NetworkPolicy struct {
	ID             string        `json:"id"`
	OrganizationID string        `json:"organization_id"`
	Name           string        `json:"name"`
	Revision       string        `json:"revision"`
	DefaultAction  string        `json:"default_action"`
	Rules          []NetworkRule `json:"rules"`
}

// NetworkBinding 由 netd 维护：veth 源 IP → Sandbox/组织/策略。
// Egress Gateway 只按连接源 IP 查绑定，不信任请求头或代理认证。
type NetworkBinding struct {
	SandboxID      string `json:"sandbox_id"`
	OrganizationID string `json:"organization_id"`
	PolicyID       string `json:"policy_id"`
	PolicyRevision string `json:"policy_revision"`
	SandboxIP      string `json:"sandbox_ip"`
	GatewayIP      string `json:"gateway_ip"`
}

type EgressEvent struct {
	OrganizationID string    `json:"organization_id"`
	SandboxID      string    `json:"sandbox_id"`
	Host           string    `json:"host"`
	ResolvedIPs    []string  `json:"resolved_ips"`
	Port           int       `json:"port"`
	Protocol       string    `json:"protocol"`
	Decision       string    `json:"decision"` // allow|deny
	Bytes          int64     `json:"bytes"`
	PolicyRevision string    `json:"policy_revision"`
	OccurredAt     time.Time `json:"occurred_at"`
}
```

`validate.go` 追加（imports 增加 `net`）：

```go
func ValidateFilePath(p string) error {
	if p == "" || len(p) > 4096 {
		return errors.New("path 必填且不得超过 4096")
	}
	if strings.ContainsRune(p, 0) || !strings.HasPrefix(p, "/workspace/") {
		return errors.New("path 必须位于 /workspace 下")
	}
	clean := path.Clean(p)
	if clean != p || strings.Contains(clean, "..") {
		return errors.New("path 不得包含 .. 或非规范路径")
	}
	return nil
}

func ValidateNetworkPolicy(p NetworkPolicy) error {
	if p.ID == "" || p.OrganizationID == "" || p.Revision == "" {
		return errors.New("policy id/organization_id/revision 必填")
	}
	if p.DefaultAction != "deny" {
		return errors.New("default_action 必须为 deny（Sandbox 出口默认拒绝）")
	}
	if len(p.Rules) > 128 {
		return errors.New("规则数量不得超过 128")
	}
	totalHosts := 0
	for _, r := range p.Rules {
		if r.Action != "allow" && r.Action != "block" && r.Action != "observe" {
			return errors.New("rule action 非法")
		}
		if len(r.Hosts) > 256 {
			return errors.New("单条规则 host 不得超过 256")
		}
		totalHosts += len(r.Hosts)
		for _, host := range r.Hosts {
			if host == "*" {
				return errors.New("host 不允许裸通配 *")
			}
			if strings.Contains(host, "*") && !strings.HasPrefix(host, "*.") {
				return errors.New("host 通配只允许 *. 前缀")
			}
		}
		for _, cidr := range r.CIDRs {
			_, network, err := net.ParseCIDR(cidr)
			if err != nil {
				return fmt.Errorf("CIDR %q 非法", cidr)
			}
			if ones, _ := network.Mask.Size(); ones == 0 {
				return errors.New("CIDR 不允许 /0")
			}
		}
		if len(r.CIDRs) > 0 && !r.Internal {
			return errors.New("cidr 规则必须标记 internal=true，内部地址只能由平台管理员审批")
		}
		if r.Internal && len(r.CIDRs) == 0 {
			return errors.New("internal 规则必须包含至少一个 CIDR")
		}
	}
	if totalHosts > 4096 {
		return errors.New("host 总量不得超过 4096")
	}
	return nil
}
```

`ValidateCreate` 追加规则：

```go
if req.Type == SandboxTask && (req.NetworkPolicy != "" || req.NetworkPolicyDoc != nil) {
	return errors.New("task 类型不支持 network_policy_id（评估沙箱保持无网）")
}
if req.Type == SandboxSession {
	if req.Owner.SessionID == "" {
		return errors.New("session 类型必须提供 owner.session_id")
	}
	if req.IdleTimeoutSeconds < 60 || req.IdleTimeoutSeconds > 86400 {
		return errors.New("idle_timeout_seconds 必须在 60 到 86400 之间")
	}
}
if req.Type == SandboxPersistent {
	if req.Owner.UserID == "" {
		return errors.New("persistent 类型必须提供 owner.user_id")
	}
	if req.WorkspaceMB < 128 || req.WorkspaceMB > 102400 {
		return errors.New("workspace_mb 必须在 128 到 102400 之间")
	}
}
if req.NetworkPolicyDoc != nil {
	if err := ValidateNetworkPolicy(*req.NetworkPolicyDoc); err != nil {
		return fmt.Errorf("network_policy_document: %w", err)
	}
	if req.PolicyRevision != "" && req.NetworkPolicyDoc.Revision != req.PolicyRevision {
		return errors.New("network_policy_document.revision 与 policy_revision 不一致")
	}
}
```

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/protocol -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/protocol
git commit -m "feat(sandbox): add session persistent file and egress protocol types"
```

---

### Task 2: 迁移 `00124`：工作区、文件、网络事件与策略

**Files:**
- Create: `backend/migrations/00124_sandbox_phase2.sql`
- Test: `backend/internal/storage/postgres/sandbox_phase2_migration_test.go`
- Modify: `backend/internal/identity/rbac.go`（新增权限码）

**Interfaces:**
- Produces 表：`sandbox.sandbox_files`、`sandbox.sandbox_network_events`、`sandbox.egress_policies`
- Produces 权限：`sandboxes:files`、`sandboxes:stop`、`sandbox_egress:read`、`sandbox_egress:write`

- [ ] **Step 1: 写迁移测试**

```go
func TestSandboxPhase2Schema(t *testing.T) {
	db, err := sql.Open("pgx", testDSN())
	if err != nil {
		t.Skipf("跳过：无测试数据库: %v", err)
	}
	defer db.Close()
	if err := Migrate(testConfig(), "../../../migrations"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{
		"sandbox.sandbox_files", "sandbox.sandbox_network_events",
		"sandbox.egress_policies",
	} {
		var ok bool
		if err := db.QueryRow("SELECT to_regclass($1) IS NOT NULL", table).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatalf("%s 未创建", table)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/storage/postgres -run TestSandboxPhase2Schema -v`
Expected: FAIL

- [ ] **Step 3: 写迁移**

```sql
-- +goose Up
-- +goose StatementBegin
ALTER TABLE sandbox.sandboxes
    ADD COLUMN idle_timeout_seconds integer NOT NULL DEFAULT 0,
    ADD COLUMN workspace_mb bigint NOT NULL DEFAULT 0,
    ADD COLUMN workspace_ref text NOT NULL DEFAULT '';

-- 兼容早期 Phase 1 数据库中 capabilities 的对象默认值；新安装已是数组。
UPDATE sandbox.sandbox_workers SET capabilities = '[]' WHERE capabilities = '{}';
ALTER TABLE sandbox.sandbox_workers ALTER COLUMN capabilities SET DEFAULT '[]';

ALTER TABLE sandbox.sandboxes DROP CONSTRAINT IF EXISTS sandboxes_state_check;
ALTER TABLE sandbox.sandboxes ADD CONSTRAINT sandboxes_state_check CHECK (state IN (
    'requested','scheduled','creating','running','completed','failed',
    'timed_out','cancelled','destroying','destroyed','degraded','stopped'));

CREATE TABLE sandbox.sandbox_files (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL,
    sandbox_id uuid NOT NULL REFERENCES sandbox.sandboxes(id) ON DELETE CASCADE,
    path text NOT NULL,
    size_bytes bigint NOT NULL,
    sha256 text NOT NULL,
    mode integer NOT NULL DEFAULT 420,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (sandbox_id, path)
);

CREATE TABLE sandbox.sandbox_network_events (
    id bigserial PRIMARY KEY,
    organization_id uuid NOT NULL,
    sandbox_id uuid NOT NULL REFERENCES sandbox.sandboxes(id) ON DELETE CASCADE,
    direction text NOT NULL DEFAULT 'egress',
    target_host text NOT NULL DEFAULT '',
    resolved_ips jsonb NOT NULL DEFAULT '[]',
    port integer NOT NULL DEFAULT 0,
    protocol text NOT NULL DEFAULT 'tcp',
    decision text NOT NULL CHECK (decision IN ('allow','deny')),
    bytes bigint NOT NULL DEFAULT 0,
    policy_revision text NOT NULL DEFAULT '',
    occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sandbox_network_events_sandbox_idx
    ON sandbox.sandbox_network_events (sandbox_id, occurred_at DESC);

CREATE TABLE sandbox.egress_policies (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name text NOT NULL,
    revision text NOT NULL,
    document jsonb NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, name, revision)
);

INSERT INTO permissions (code) VALUES
    ('sandboxes:files'), ('sandboxes:stop'),
    ('sandbox_egress:read'), ('sandbox_egress:write')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'platform_admin'
  AND p.code IN ('sandboxes:files','sandboxes:stop','sandbox_egress:read','sandbox_egress:write')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.name = 'security_admin'
  AND p.code IN ('sandboxes:files','sandboxes:stop','sandbox_egress:read')
ON CONFLICT DO NOTHING;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE sandbox.sandbox_workers ALTER COLUMN capabilities SET DEFAULT '[]';
DELETE FROM role_permissions WHERE permission_id IN
    (SELECT id FROM permissions WHERE code IN
        ('sandboxes:files','sandboxes:stop','sandbox_egress:read','sandbox_egress:write'));
DELETE FROM permissions WHERE code IN
    ('sandboxes:files','sandboxes:stop','sandbox_egress:read','sandbox_egress:write');
DROP TABLE IF EXISTS sandbox.egress_policies;
DROP TABLE IF EXISTS sandbox.sandbox_network_events;
DROP TABLE IF EXISTS sandbox.sandbox_files;
ALTER TABLE sandbox.sandboxes DROP CONSTRAINT IF EXISTS sandboxes_state_check;
-- 回滚前先迁移 stopped 行，否则旧 CHECK 会拒绝已有数据。
UPDATE sandbox.sandboxes SET state = 'destroyed' WHERE state = 'stopped';
ALTER TABLE sandbox.sandboxes ADD CONSTRAINT sandboxes_state_check CHECK (state IN (
    'requested','scheduled','creating','running','completed','failed',
    'timed_out','cancelled','destroying','destroyed','degraded'));
ALTER TABLE sandbox.sandboxes
    DROP COLUMN IF EXISTS workspace_ref,
    DROP COLUMN IF EXISTS workspace_mb,
    DROP COLUMN IF EXISTS idle_timeout_seconds;
-- +goose StatementEnd
```

- [ ] **Step 4: 注册权限常量**

`rbac.go` 增加 `PermSandboxesFiles/PermSandboxesStop/PermSandboxEgressRead/PermSandboxEgressWrite`，加入 `allPermissions`；用 `init()` 追加到 `security_admin`（files/stop/egress read）与 `security_analyst`（egress read）。

- [ ] **Step 5: 运行测试**

Run: `go test ./backend/internal/storage/postgres -run TestSandboxPhase2Schema -v`
Run: `go test ./backend/internal/identity -v`
Expected: PASS

- [ ] **Step 6: 提交**

```bash
git add backend/migrations/00124_sandbox_phase2.sql backend/internal/storage/postgres/sandbox_phase2_migration_test.go backend/internal/identity/rbac.go
git commit -m "feat(sandbox): add phase2 schema for files network and egress policies"
```

---

### Task 3: 存储层：文件、网络事件、策略与工作区

**Files:**
- Create: `backend/internal/storage/postgres/sandbox_phase2.go`
- Test: `backend/internal/storage/postgres/sandbox_phase2_test.go`

**Interfaces:**
- Produces 方法：
  - `CreateFile/GetFile/ListFiles/DeleteFile`
  - `AppendNetworkEvents/ListNetworkEvents`
  - `CreateEgressPolicy/GetEgressPolicy(orgID, id, revision string)/ListEgressPolicies`
  - `SetWorkspace/GetWorkspace`（读写 `workspace_ref/workspace_mb`）
  - `CountPersistent(orgID) (count int, workspaceMB int64, err error)`（组织 Persistent 配额）
  - `ListIdleSessions(now, limit)`

- [ ] **Step 1: 写失败测试**

```go
package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func TestSandboxFileRoundTrip(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-0000-0000-000000000001"
	var exists bool
	if err := store.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM organizations WHERE id=$1)", org).Scan(&exists); err != nil || !exists {
		t.Skip("测试组织不存在")
	}
	sb, err := store.CreateSandbox(ctx, protocol.CreateSandboxRequest{
		OrganizationID: org, Type: protocol.SandboxTask,
		ImageRef: "registry.example/runner", ImageDigest: "sha256:" + strings.Repeat("a", 64),
		Resources: protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		TTLSeconds: 900,
	}, "idem-file-1")
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.CreateFile(ctx, protocol.FileInfo{
		Path: "/workspace/a.txt", Size: 3, SHA256: strings.Repeat("a", 64), Mode: 0o644,
	}, org, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.GetFile(ctx, org, sb.ID, info.Path)
	if err != nil || got.SHA256 != info.SHA256 {
		t.Fatalf("读取不符: %+v %v", got, err)
	}
}
```

（测试直接调用 `store.CreateSandbox` 建行，不依赖额外 helper。）

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/storage/postgres -run TestSandboxFileRoundTrip -v`
Expected: FAIL

- [ ] **Step 3: 实现存储方法**

- `CreateFile`：`INSERT ... ON CONFLICT (sandbox_id,path) DO UPDATE SET size_bytes,sha256,mode,updated_at`，返回 `FileInfo`。
- `GetFile/ListFiles/DeleteFile`：按组织与 sandbox 校验；列表按 path 排序。
- `AppendNetworkEvents`：批量插入，单次 ≤500 条；`resolved_ips` 用 JSON。
- `ListNetworkEvents`：`ORDER BY occurred_at DESC LIMIT`，默认 100、上限 500。
- `CreateEgressPolicy`：校验 `protocol.ValidateNetworkPolicy`；`document` 存 JSON；同 org/name 新 revision 插入。
- `GetEgressPolicy(orgID, id, revision)`：revision 为空取最新；只返回 `enabled=true` 的行；返回 `document` 解析后的 `protocol.NetworkPolicy`，并校验其 revision 与行一致；跨组织返回 not found。
- `ListEgressPolicies(orgID)`。
- `ListIdleSessions`：`WHERE type='session' AND state IN ('running','degraded') AND last_activity_at + idle_timeout_seconds * interval '1 second' < $1`；degraded 行也必须可被回收，避免 Worker 丢失后工作区永久残留。
- `CreateSandbox` 的 INSERT/RETURNING 增加 `policy_revision`（来自 `req.PolicyRevision`）与 Phase 2 新列；`GetSandbox/ListSandboxes` 同步读取。
- `SetWorkspace/GetWorkspace`：`UPDATE sandboxes SET workspace_ref=$3,workspace_mb=$4`。
- `CountPersistent(ctx, organizationID string) (count int, workspaceMB int64, err error)`：`SELECT count(*), COALESCE(sum(workspace_mb),0) FROM sandbox.sandboxes WHERE organization_id=$1 AND type='persistent' AND state <> 'destroyed'`；已销毁行不占配额，Manager 组织配额以此为准。
- `UpsertWorker/ListWorkers`：把 `WorkerStatus.Capabilities` 与 `sandbox.sandbox_workers.capabilities`（jsonb 数组）、`WorkerStatus.Runtimes` 与 `runtimes`（jsonb 对象）互转；空值读为空切片/空映射，不返回伪造能力。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/storage/postgres -run 'TestSandboxFileRoundTrip|TestSandboxPhase2Schema' -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/storage/postgres/sandbox_phase2.go backend/internal/storage/postgres/sandbox_phase2_test.go
git commit -m "feat(sandbox): add phase2 storage for files network and egress policies"
```

---

### Task 4: Manager 状态机扩展：Session 空闲与 Persistent 停止/启动

**Files:**
- Modify: `backend/internal/sandbox/manager/state.go`
- Modify: `backend/internal/sandbox/manager/service.go`
- Test: `backend/internal/sandbox/manager/phase2_state_test.go`

**Interfaces:**
- Produces:
  - `manager.CanTransition` 支持 `running→stopped`、`stopped→running`、`running→degraded`
  - `manager.IdleExpired(sb protocol.Sandbox, now time.Time) bool`
  - `manager.PersistentStartAllowed(sb protocol.Sandbox) bool`

- [ ] **Step 1: 写失败测试**

```go
func TestPhase2Transitions(t *testing.T) {
	if !CanTransition(protocol.StateRunning, protocol.StateStopped) {
		t.Fatal("running→stopped 应允许")
	}
	if !CanTransition(protocol.StateStopped, protocol.StateRunning) {
		t.Fatal("stopped→running 应允许")
	}
	sb := protocol.Sandbox{Type: protocol.SandboxSession, State: protocol.StateRunning,
		LastActivityAt: ptrTime(time.Now().Add(-2 * time.Hour)), IdleTimeoutSeconds: 1800}
	if !IdleExpired(sb, time.Now()) {
		t.Fatal("超过空闲时间应过期")
	}
	if IdleExpired(protocol.Sandbox{Type: protocol.SandboxPersistent, LastActivityAt: ptrTime(time.Now().Add(-48 * time.Hour))}, time.Now()) {
		t.Fatal("Persistent 不按空闲过期")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
```

（Phase 1 的 `protocol.Sandbox` 需增加 `LastActivityAt *time.Time` 与 `IdleTimeoutSeconds int` 字段；在 Task 1 一并加入。）

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/manager -run TestPhase2Transitions -v`
Expected: FAIL

- [ ] **Step 3: 实现状态扩展**

```go
func IdleExpired(sb protocol.Sandbox, now time.Time) bool {
	if sb.Type != protocol.SandboxSession || sb.State != protocol.StateRunning {
		return false
	}
	if sb.LastActivityAt == nil || sb.IdleTimeoutSeconds <= 0 {
		return false
	}
	return sb.LastActivityAt.Add(time.Duration(sb.IdleTimeoutSeconds) * time.Second).Before(now)
}

func PersistentStartAllowed(sb protocol.Sandbox) bool {
	return sb.Type == protocol.SandboxPersistent &&
		(sb.State == protocol.StateStopped || sb.State == protocol.StateDegraded)
}
```

`transitions` 修改为：

```go
protocol.StateRunning: {
	protocol.StateCompleted, protocol.StateFailed, protocol.StateTimedOut,
	protocol.StateCancelled, protocol.StateDestroying, protocol.StateStopped, protocol.StateDegraded,
},
protocol.StateStopped: {protocol.StateRunning, protocol.StateDestroying, protocol.StateDestroyed},
protocol.StateDegraded: {protocol.StateRunning, protocol.StateDestroying, protocol.StateDestroyed},
```

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/manager -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/manager/state.go backend/internal/sandbox/manager/service.go backend/internal/sandbox/manager/phase2_state_test.go backend/internal/sandbox/protocol/types.go
git commit -m "feat(sandbox): add session idle and persistent stop start states"
```

---

### Task 5: Manager 服务：Session/Persistent、Exec、文件与网络事件

**Files:**
- Create: `backend/internal/sandbox/manager/service_phase2.go`
- Create: `backend/internal/sandbox/manager/service_phase2_test.go`
- Modify: `backend/internal/sandbox/manager/service.go`（`Create` 接入策略解析与按类型选节点）
- Modify: `backend/cmd/axivow-sandbox-manager/main.go`
- Modify: `configs/sandbox-manager.yaml`
- Modify: `backend/internal/sandbox/manager/service_test.go`（扩展 Phase 1 的 `fakeStore`/`fakePool`）

**Interfaces:**
- Consumes：Phase 1 `manager.Store`/`manager.WorkerPool` 与 `fakeStore`/`fakePool`；本任务先给假实现补齐新方法，否则接口扩展后编译失败：
  - `fakeStore`：`UpdateSessionActivity/ListIdleSessions/CreateFile/GetFile/ListFiles/DeleteFile/AppendNetworkEvents/ListNetworkEvents/CreateEgressPolicy/GetEgressPolicy/ListEgressPolicies/SetWorkspace/GetWorkspace/CountPersistent`；`ListWorkers` 返回 `Capabilities: []string{"task","session","persistent","egress","kata","runc"}`；`CreateSandbox` 把 `Runtime`（用 `req.EffectiveRuntime()` 归一，空值为 `kata`）/`PolicyRevision`/`WorkspaceMB`/`IdleTimeoutSeconds` 复制进 `f.created`；`CreateExecution` 递增 `f.executions`，`SetWorkspace` 写入 `f.created.WorkspaceRef`，`GetEgressPolicy` 仅当 `id == f.policy.ID` 时返回 `f.policy`、否则 not found；`CountPersistent` 返回 `f.persistentCount/f.persistentMB`；同时让 `TransitionSandbox` 更新 `f.created.State = to` 与 `LastActivityAt`，否则 `Exec` 读到的仍是 `requested`。
  - `fakePool`：`Start/Stop/PutFile/GetFile/ListFiles/DeleteFile`，补齐 Phase 1 新增的 `Remove`，并记录最后一次 `CreateSandboxRequest` 到 `f.lastCreate`。
- Produces：
  - `manager.SelectWorkerForType(workers []protocol.WorkerStatus, typ protocol.SandboxType, runtime string, needEgress bool, r protocol.ResourceSpec) (protocol.WorkerStatus, error)`：`runtime` 为空按 `kata`；先按类型能力与 `runtime` 能力过滤，再复用 Phase 1 `SelectWorker`。
  - `(*Service).ListEgressPolicies/SaveEgressPolicy/GetEgressPolicy`
  - `(*Service).CreateSession(ctx, req, idem) (protocol.Sandbox, error)`
  - `(*Service).CreatePersistent(ctx, req, idem) (protocol.Sandbox, error)`
  - `(*Service).Exec(ctx, orgID, id, req) (protocol.Execution, error)`
  - `(*Service).Stop(ctx, orgID, id, reason) error`
  - `(*Service).Start(ctx, orgID, id) (protocol.Sandbox, error)`
  - `(*Service).PutFile/GetFile/ListFiles/DeleteFile`
  - `(*Service).NetworkEvents(ctx, orgID, id, limit)`
  - `(*Service).IngestEgressEvents(ctx, events []protocol.EgressEvent) error`
  - `(*Service).ReapIdleSessions(ctx) error`
  - `manager.ErrQuotaExceeded = errors.New("组织 Sandbox 配额不足")`：当前组织未销毁的 Persistent 数量或工作区总量超限；HTTP 层映射 409。

- [ ] **Step 1: 写失败测试（节选）**

```go
func sessionRequest() protocol.CreateSandboxRequest {
	return protocol.CreateSandboxRequest{
		OrganizationID: "org-1",
		Type:           protocol.SandboxSession,
		ImageRef:       "registry.example/runner",
		ImageDigest:    "sha256:" + strings.Repeat("a", 64),
		Resources:      protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		IdleTimeoutSeconds: 1800,
		Owner:          protocol.Owner{SessionID: "session-1"},
	}
}

func TestServiceExecRecordsExecution(t *testing.T) {
	store := &fakeStore{}
	pool := &fakePool{}
	svc := NewService(nil, store, pool, Options{})
	sb, _ := svc.CreateSession(context.Background(), sessionRequest(), "idem-1")
	exec, err := svc.Exec(context.Background(), sb.OrganizationID, sb.ID, protocol.ExecRequest{
		Argv: []string{"sh", "-lc", "echo ok"}, TimeoutSeconds: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	if exec.SandboxID != sb.ID || store.executions != 1 {
		t.Fatalf("执行记录未写入: %+v count=%d", exec, store.executions)
	}
}

func TestServicePersistentStopKeepsWorkspace(t *testing.T) {
	store := &fakeStore{}
	pool := &fakePool{}
	svc := NewService(nil, store, pool, Options{})
	sb, err := svc.CreatePersistent(context.Background(), protocol.CreateSandboxRequest{
		OrganizationID: "org-1",
		Type:           protocol.SandboxPersistent,
		ImageRef:       "registry.example/runner",
		ImageDigest:    "sha256:" + strings.Repeat("a", 64),
		Resources:      protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		WorkspaceMB:    256,
		Owner:          protocol.Owner{UserID: "user-1"},
	}, "idem-persistent-1")
	if err != nil {
		t.Fatal(err)
	}
	if sb.WorkspaceRef == "" {
		t.Fatal("Persistent 创建后必须分配 workspace")
	}
	ref := sb.WorkspaceRef
	if err := svc.Stop(context.Background(), sb.OrganizationID, sb.ID, "acceptance"); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetSandbox(context.Background(), sb.OrganizationID, sb.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != protocol.StateStopped || got.WorkspaceRef != ref {
		t.Fatalf("Stop 后应保留工作区并置 stopped: state=%s ref=%q want=%q", got.State, got.WorkspaceRef, ref)
	}
}

func TestServiceCreateEmbedsNetworkPolicy(t *testing.T) {
	store := &fakeStore{policy: protocol.NetworkPolicy{
		ID: "pol-1", OrganizationID: "org-1", Revision: "7", DefaultAction: "deny",
	}}
	pool := &fakePool{}
	svc := NewService(nil, store, pool, Options{})
	req := sessionRequest()
	req.NetworkPolicy = "pol-1"
	sb, err := svc.CreateSession(context.Background(), req, "idem-policy")
	if err != nil {
		t.Fatal(err)
	}
	if sb.PolicyRevision != "7" {
		t.Fatalf("Sandbox 未记录策略 revision: %q", sb.PolicyRevision)
	}
	if pool.lastCreate.NetworkPolicyDoc == nil || pool.lastCreate.NetworkPolicyDoc.Revision != "7" {
		t.Fatalf("Worker 未收到解析后的策略: %+v", pool.lastCreate.NetworkPolicyDoc)
	}
	if _, err := svc.CreateSession(context.Background(), func() protocol.CreateSandboxRequest {
		r := sessionRequest()
		r.NetworkPolicy = "missing"
		return r
	}(), "idem-missing"); err == nil {
		t.Fatal("不存在的 network_policy_id 必须拒绝")
	}
}

func TestSelectWorkerForTypeRejectsMissingCapability(t *testing.T) {
	workers := []protocol.WorkerStatus{{
		ID: "w1", State: "ready", MaxSandboxes: 1, Capabilities: []string{"task", "kata"},
	}}
	if _, err := SelectWorkerForType(workers, protocol.SandboxSession, "kata", false, protocol.ResourceSpec{}); err == nil {
		t.Fatal("缺少 session 能力的节点不得承接 Session")
	}
	workers[0].Capabilities = []string{"session", "kata"}
	if _, err := SelectWorkerForType(workers, protocol.SandboxSession, "runc", false, protocol.ResourceSpec{}); err == nil {
		t.Fatal("缺少 runc 能力的节点不得承接 runc Session")
	}
	workers[0].Capabilities = []string{"session", "kata", "runc"}
	if _, err := SelectWorkerForType(workers, protocol.SandboxSession, "runc", true, protocol.ResourceSpec{}); err == nil {
		t.Fatal("需要 egress 时必须检查 egress 能力")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/manager -run TestServiceExec -v`
Expected: FAIL

- [ ] **Step 3: 实现服务**

关键规则：

- `Options` 扩展：`MaxPersistentPerOrg int`、`MaxPersistentWorkspaceMBPerOrg int64`（单位 MiB）；`NewService` 对零值应用默认 10 与 102400，负值报错；`main.go` 从严格 YAML `max_persistent_per_org`（1–1000）/`max_persistent_workspace_mb_per_org`（128–1048576，MiB）读取并校验，`configs/sandbox-manager.yaml` 同步增加这两项与 `session_reap_interval_seconds: 30`。
- `CreateSession`：强制 `Type=session`；`Runtime` 默认 `kata`，调用方可显式传 `runc`；`IdleTimeoutSeconds` 默认 1800；`WorkspaceMB` 未指定时默认 512，并必须在 `store.CreateSandbox` 前写入请求；创建后写 `workspace_ref=sandbox/<id>` 并把 `last_activity_at` 初始化为当前时间，否则空闲回收查询永远不会命中。
- `CreatePersistent`：强制 `Type=persistent`；`Runtime` 默认 `kata`，调用方可显式传 `runc`（合法性由 `ValidateCreate` 与节点能力保证）；`workspace_mb` 必填；在创建任何记录或容器前调用 `store.CountPersistent(orgID)`，若 `count >= MaxPersistentPerOrg` 或 `workspaceMB + req.WorkspaceMB > MaxPersistentWorkspaceMBPerOrg` 返回 `ErrQuotaExceeded`（HTTP 409），配额参数 `Options.MaxPersistentPerOrg` 默认 10、`MaxPersistentWorkspaceMBPerOrg` 默认 102400（MiB），由 Manager 严格 YAML `max_persistent_per_org`/`max_persistent_workspace_mb_per_org` 注入；不设 TTL；创建后写 `workspace_ref=sandbox/<id>`。
- `Exec`：校验 `protocol.ValidateExec`；确认 state=`running`；创建 `sandbox_executions`；调 `workers.Exec`；写回结果；更新 `last_activity_at`。
- `Stop`：仅 Session/Persistent。Session 调用内部 `destroy`（CAS `running→destroying`、`workers.Destroy` 删除容器与 workspace、CAS→`destroyed`）；Persistent 调用 `workers.Stop` 只停容器并 CAS `running→stopped`，保留 workspace。Task 不允许 Stop（返回 409）。
- `Start`：仅 Persistent 且 state=`stopped`/`degraded`；CAS→`running`；必须复用原 `sb.WorkerID` 节点（workspace 在本地磁盘），不得重新调度到其他节点；原节点离线返回 `ErrWorkerUnavailable`（503）并保持 `degraded`，只有用户删除后才清理。复用同一 `sandboxID` 调 `workers.Start`（Worker `Executor.Start` 内部复用 `Create` 路径并 `Ensure` 已有 workspace；`workspace_ref` 只是控制台元数据，不传给 Worker）；组装请求时从 Sandbox 行读取 `image_ref/image_digest/resources/runtime`，带上 `WorkspaceMB` 并解析当前 `NetworkPolicyDoc`，失败回 `stopped`；runtime 必须与创建时一致，不得在重启时切换。
- `PutFile`：校验路径；确认 running；调 `workers.PutFile`；成功后写 `sandbox_files`。
- `GetFile`：先查 metadata，再调 Worker 下载；哈希不匹配返回 `file_hash_mismatch`。
- `DeleteFile`：先删 Worker 文件，再删 metadata；不存在返回 404。
- `CreateSession/CreatePersistent`：设置类型、空闲/工作区、runtime 与网络策略；`Service.Create` 在调用 `workers.Create` 前，用 `GetEgressPolicy` 解析规则放入 `CreateSandboxRequest.NetworkPolicyDoc`，并把当前 revision 写入 Sandbox；Worker 不得自行查库或接受调用方任意规则。请求指定 `network_policy_id` 时策略不存在返回 400，禁止无策略联网；未指定策略时容器保持 `--network=none`，不创建 netns。选节点必须调用 `SelectWorkerForType`：Session 需 `session`，Persistent 需 `persistent`，带网络策略还需 `egress`，并按 `req.EffectiveRuntime()` 要求对应 `kata`/`runc` 能力；没有匹配节点返回 `ErrNoCapacity`，不得降级。
- `ListEgressPolicies/SaveEgressPolicy`：按组织读写；保存时校验 `protocol.ValidateNetworkPolicy` 并生成新 revision；`GetEgressPolicy` 供 Gateway 按 id/revision 拉取。新策略的 `id` 由 Manager 生成 UUID（请求未带 id 时），已存在 id 只允许同组织更新；`revision` 始终由 Manager 递增，忽略调用方传入值。
- `IngestEgressEvents`：批量校验组织归属后写入；重复事件按 `(sandbox_id, occurred_at, host, port)` 去重（表加唯一索引或应用层窗口去重）。
- `ReapIdleSessions`：`ListIdleSessions` → 对每个过期 Session 执行内部 `destroy`（销毁容器、删除 workspace、置 `destroyed`），并写 `session.idle_destroy` 事件；不得只置 `stopped`，避免 Session 工作区泄漏。`degraded` Session 在节点不可用时保留 `degraded` 并记录失败，下一轮重试，不得在未确认销毁时标记 `destroyed`。Manager 主程序在启动 Reconcile 循环的同时启动该循环，间隔由严格 YAML `session_reap_interval_seconds`（默认 30，范围 5–300）控制；循环失败只记录日志并继续下一轮，不退出进程。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/manager -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/manager/service_phase2.go backend/internal/sandbox/manager/service_phase2_test.go backend/internal/sandbox/manager/service.go backend/internal/sandbox/manager/service_test.go backend/cmd/axivow-sandbox-manager/main.go configs/sandbox-manager.yaml
git commit -m "feat(sandbox): add session persistent exec files and egress service"
```

---

### Task 6: Manager API v2：Exec、File、Stop/Start、Network Events、Egress Ingest

**Files:**
- Modify: `backend/internal/sandbox/manager/http.go`
- Modify: `backend/internal/sandbox/manager/workerclient.go`
- Test: `backend/internal/sandbox/manager/http_phase2_test.go`

**Interfaces:**
- Consumes：Phase 1 `manager.API` 与测试 `stubAPI`；本任务扩展接口后，必须先给 `stubAPI` 补 `CreateSession/CreatePersistent/Exec/Stop/Start/PutFile/GetFile/ListFiles/DeleteFile/NetworkEvents/IngestEgressEvents/ListEgressPolicies/SaveEgressPolicy/GetEgressPolicy`，否则 Phase 1 的 HTTP 测试无法编译。
- 新路由：
  - `POST /internal/v1/sandboxes/{id}/exec`
  - `POST /internal/v1/sandboxes/{id}/stop`
  - `POST /internal/v1/sandboxes/{id}/start`
  - `PUT /internal/v1/sandboxes/{id}/files`
  - `GET /internal/v1/sandboxes/{id}/files`
  - `DELETE /internal/v1/sandboxes/{id}/files?path=`
  - `GET /internal/v1/sandboxes/{id}/network-events`
  - `POST /internal/v1/egress/events`
  - `GET /internal/v1/egress/policies?organization_id=`
  - `POST /internal/v1/egress/policies`（新建，Manager 生成 id）
  - `PUT /internal/v1/egress/policies/{id}`（更新已有策略）
  - `GET /internal/v1/egress/policies/{id}?organization_id=&revision=`
- `WorkerPool` 增加 `Start/Stop/PutFile/GetFile/ListFiles/DeleteFile`：
  ```go
  Start(ctx context.Context, workerID, sandboxID string, req protocol.CreateSandboxRequest) (protocol.Sandbox, error)
  Stop(ctx context.Context, workerID, sandboxID string) error
  PutFile(ctx context.Context, workerID, sandboxID string, req protocol.PutFileRequest) (protocol.FileInfo, error)
  GetFile(ctx context.Context, workerID, sandboxID string, req protocol.GetFileRequest) (protocol.FileInfo, []byte, error)
  ListFiles(ctx context.Context, workerID, sandboxID string) ([]protocol.FileInfo, error)
  DeleteFile(ctx context.Context, workerID, sandboxID, path string) error
  ```
- `POST /exec` 成功返回 `protocol.Execution`；`POST /start` 成功返回 `protocol.Sandbox`。
- `POST /internal/v1/sandboxes` 按 `type` 分派：`task` 调 Phase 1 `Create`，`session` 调 `CreateSession`，`persistent` 调 `CreatePersistent`；未知类型返回 400。

- [ ] **Step 1: 写失败测试**

```go
func TestExecRouteRejectsUnknownFields(t *testing.T) {
	api := &stubAPI{}
	srv := httptest.NewServer(NewHandler(api, nil))
	defer srv.Close()
	body := `{"argv":["sh"],"timeout_seconds":30,"privileged":true}`
	res, _ := http.Post(srv.URL+"/internal/v1/sandboxes/sb-1/exec", "application/json", strings.NewReader(body))
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("未知字段应 400，实际 %d", res.StatusCode)
	}
}

func TestEgressEventsRequireOrganization(t *testing.T) {
	api := &stubAPI{}
	srv := httptest.NewServer(NewHandler(api, nil))
	defer srv.Close()
	body := `[{"organization_id":"","sandbox_id":"sb-1","host":"example.com","port":443}]`
	res, err := http.Post(srv.URL+"/internal/v1/egress/events", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("空 organization_id 应返回 400，实际 %d", res.StatusCode)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/manager -run TestExecRoute -v`
Expected: FAIL

- [ ] **Step 3: 实现 Handler**

- 请求体上限：exec 1 MiB；文件走流式 `protocol.MaxSandboxFileBytes`（50 MiB）；events 5 MiB。
- `PUT files`：`path` 查询参数 + `application/octet-stream` body；`Content-Length` 必填且 ≤`protocol.MaxSandboxFileBytes`；写审计。
- `GET files`：无 `path` 返回文件列表；有 `path` 返回单文件流，响应头带 `X-Content-SHA256`。
- `DELETE files`：`path` 查询参数必填；成功 204，不存在 404；Handler 调用 `API.DeleteFile`。
- `GET network-events`：返回 `{"items": []protocol.EgressEvent}`，`limit` 默认 100、上限 500；不得返回裸数组，保持与列表 API 一致。
- `POST egress/events`：批量 ≤500，逐条校验 `organization_id` 与 sandbox 归属。
- `GET/POST/PUT egress/policies`：Gateway 用 `GET .../{id}?organization_id=&revision=` 拉取；Backend 用列表/新建/更新接口；新建时 Handler 忽略调用方 id 并返回 Manager 生成的策略；响应不得包含其他组织的策略。
- 创建 Sandbox 的请求若携带 `network_policy_document`，Handler 必须清空并由 Manager 按 `network_policy_id` 重新解析；不得信任调用方提供的规则。
- 错误映射沿用 Phase 1：校验 400、无 Worker/容量 503、冲突 409；本阶段新增 `ErrQuotaExceeded` → 409 `quota_exceeded`，`ErrWorkerUnavailable` → 503 `worker_unavailable`。
- `WorkerPool` 新增文件方法，HTTP 实现调用 Worker `PUT/GET /v1/sandboxes/{id}/files`；`PutFile` 发原始 `application/octet-stream`（`path` 查询参数），不得 JSON/base64 包装。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/manager -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/manager/http.go backend/internal/sandbox/manager/workerclient.go backend/internal/sandbox/manager/http_phase2_test.go
git commit -m "feat(sandbox): add manager exec file stop start and egress APIs"
```

---

### Task 7: Worker 受控工作区与配额

**Files:**
- Create: `backend/internal/sandbox/worker/workspace.go`
- Test: `backend/internal/sandbox/worker/workspace_test.go`

**Interfaces:**
- Produces：
  - `worker.NewWorkspaceManager(root string) (*WorkspaceManager, error)`
  - `(*WorkspaceManager).Create(sandboxID string, sizeMB int64) (Workspace, error)`
  - `(*WorkspaceManager).Ensure(sandboxID string, sizeMB int64) (Workspace, error)`（不存在则创建，存在则打开并校验配额一致；供 Worker 创建/重启容器复用）
  - `(*WorkspaceManager).Open(sandboxID string) (Workspace, error)`
  - `(*WorkspaceManager).Remove(sandboxID string) error`
  - `Workspace.Path() string`、`Workspace.SizeMB() int64`
  - `validSandboxID(id string) bool`（包内共用；`[A-Za-z0-9-]{1,64}`，供工作区与 Phase 3 指标采样器复用）

- [ ] **Step 1: 写失败测试**

```go
func TestWorkspaceCreateAndQuota(t *testing.T) {
	root := t.TempDir()
	m, err := NewWorkspaceManager(root)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Create("sb-1", 256)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(ws.Path(), "/sb-1/workspace") {
		t.Fatalf("路径不符: %s", ws.Path())
	}
	if _, err := m.Create("../escape", 256); err == nil {
		t.Fatal("非法 sandbox id 必须拒绝")
	}
	if err := m.Remove("sb-1"); err != nil {
		t.Fatal(err)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/worker -run TestWorkspace -v`
Expected: FAIL

- [ ] **Step 3: 实现工作区**

```go
var sandboxIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

func validSandboxID(id string) bool { return sandboxIDPattern.MatchString(id) }
```

- 根目录默认 `/var/lib/axivow/sandboxes`；创建 `root/<sandboxID>/workspace`，权限 0700。
- workspace 必须 `chown 1000:1000`（与 Kata 容器内 `--user=1000:1000` 一致）；chown 失败返回 `workspace_ownership_failed`，不得改以 root 运行容器或放宽到 0777。单元测试通过 `SetOwner(uid, gid)` 注入当前进程 uid/gid，生产默认 `1000:1000`。
- sandboxID 只允许 `[a-zA-Z0-9-]{1,64}`；拒绝路径分隔符。
- 配额：节点文件系统必须是 XFS 且启用 project quota；启动时检测，不支持则节点不声明 `session/persistent` 能力，Manager 拒绝在该节点创建 Session/Persistent（Task 仍用 tmpfs）。Phase 1 preflight 增加 `findmnt -no FSTYPE /var/lib/axivow` 与 `xfs_quota -V` 检查，缺项写入 Phase 2 状态文档。
- `Create` 用 `xfs_quota` 设置 project ID 与硬上限；project ID 持久化在 `<root>/<id>/project_id`，分配时对 `<root>/.lock` 加 `flock` 后取现有最大值 +1（1–2^31-1），`Remove` 删除目录与 project 条目；已有 workspace 缺少 `project_id` 返回 `workspace_quota_missing`，不得静默以无配额运行。
- `Ensure` 先 `Open`；目录不存在时调用 `Create`。已存在时校验 `Workspace.SizeMB()` 与请求一致，不一致返回 `workspace_size_mismatch`，不得静默扩容。
- Worker 启动时检测 XFS project quota 与 netd socket：成功才在心跳 `Capabilities` 声明 `session/persistent`；netd socket 与 `egress.proxy_url` 均可用再声明 `egress`。检测失败只降级能力，不关闭 Task。
- 写入后定期 `du` 校验；超限返回 `workspace_quota_exceeded`。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/worker -run TestWorkspace -v`
Expected: PASS（XFS 相关测试按能力跳过）

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/worker/workspace.go backend/internal/sandbox/worker/workspace_test.go
git commit -m "feat(sandbox): add controlled workspace and quota manager"
```

---

### Task 8: Worker 文件 API（路径校验、原子写、哈希）

**Files:**
- Create: `backend/internal/sandbox/worker/files.go`
- Test: `backend/internal/sandbox/worker/files_test.go`
- Modify: `backend/internal/sandbox/worker/server.go`（路由）

**Interfaces:**
- Produces：
  - `(*Executor).PutFile(ctx, sandboxID string, req protocol.PutFileRequest) (protocol.FileInfo, error)`
  - `(*Executor).GetFile(ctx, sandboxID string, req protocol.GetFileRequest) (protocol.FileInfo, []byte, error)`
  - `(*Executor).ListFiles(ctx, sandboxID string) ([]protocol.FileInfo, error)`
  - `(*Executor).DeleteFile(ctx, sandboxID, path string) error`
- Worker HTTP 文件路由使用 `path` 查询参数 + `application/octet-stream` 原始字节，**不通过 JSON base64**；Manager→Worker 客户端也发原始字节，`Content-Length` 必填且 ≤`protocol.MaxSandboxFileBytes`。
- Worker 路由：`PUT /v1/sandboxes/{id}/files?path=`、`GET /v1/sandboxes/{id}/files?path=`（单文件）、`GET /v1/sandboxes/{id}/files`（列表）、`DELETE /v1/sandboxes/{id}/files?path=`；Manager 的 `PutFile/GetFile/ListFiles/DeleteFile` 一一对应调用这四个形状。

- [ ] **Step 1: 写失败测试**

```go
func TestPutFileRejectsEscapeAndWritesAtomically(t *testing.T) {
	dir := t.TempDir()
	ex := newTestExecutor(t, dir)
	if _, err := ex.PutFile(context.Background(), "sb-1", protocol.PutFileRequest{
		Path: "/workspace/../etc/passwd", Data: []byte("x")}); err == nil {
		t.Fatal("路径逃逸必须拒绝")
	}
	info, err := ex.PutFile(context.Background(), "sb-1", protocol.PutFileRequest{
		Path: "/workspace/a.txt", Data: []byte("hello"), Mode: 0o644})
	if err != nil {
		t.Fatal(err)
	}
	if info.Size != 5 || info.SHA256 == "" {
		t.Fatalf("文件信息不符: %+v", info)
	}
	target := filepath.Join(dir, "sb-1", "workspace", "a.txt")
	if b, _ := os.ReadFile(target); string(b) != "hello" {
		t.Fatalf("内容不符: %q", b)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/worker -run TestPutFile -v`
Expected: FAIL

- [ ] **Step 3: 实现文件操作**

- 路径：`protocol.ValidateFilePath` + `filepath.EvalSymlinks` 检查目标父目录仍在 workspace 内；拒绝 symlink 目标。
- HTTP 层：`MaxBytesReader` 上限 `protocol.MaxSandboxFileBytes + 1`，`Content-Length` 必填；超过返回 413 `file_too_large`；不得把请求体当 JSON 解码。
- 单文件 ≤`protocol.MaxSandboxFileBytes`；单 Sandbox 文件总量 ≤`workspace_mb`。
- 原子写：同目录临时文件（0600）→ fsync → chmod → rename；失败清理临时文件。
- 读取：`os.Open` + `Lstat` 拒绝非常规文件；返回大小上限与 SHA-256。
- 列表：`filepath.WalkDir` 只返回普通文件，跳过 symlink/设备，深度 ≤32，条目 ≤10000。
- 审计：不记录文件内容，只记录路径、大小、哈希与操作。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/worker -run TestPutFile -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/worker/files.go backend/internal/sandbox/worker/files_test.go backend/internal/sandbox/worker/server.go
git commit -m "feat(sandbox): add controlled worker file API"
```

---

### Task 9: Worker Session/Persistent 执行器

**Files:**
- Modify: `backend/internal/sandbox/worker/executor.go`
- Modify: `backend/internal/sandbox/worker/server.go`（Worker 路由：stop/start/files）
- Modify: `backend/cmd/axivow-sandbox-worker/main.go`（`workspace_root`、`netd_socket`、`egress.proxy_url`、`egress.no_proxy` 配置）
- Modify: `configs/sandbox-worker.yaml`
- Test: `backend/internal/sandbox/worker/executor_phase2_test.go`

**Interfaces:**
- `(*Executor).Create` 支持 `Session/Persistent`：
  - Session/Persistent 将 workspace 目录 bind mount 到 `/workspace`（替换 tmpfs）。
  - Task 继续使用 tmpfs。
- `(*Executor).SetWorkspaceManager(*WorkspaceManager)`：Worker 启动时注入；未注入时 Session/Persistent 创建返回 `workspace_unavailable`。
- Worker 配置追加 `workspace_root`、`netd_socket`、`egress.{proxy_url,no_proxy}`；未配置 `workspace_root`/`netd_socket` 时只声明已验证 runtime 能力（`kata` 验证通过才附带 `task`）。`image_allowlist` 必须同时列评估镜像与 `sandbox.persistent.image_ref@image_digest`（含 digest）；缺项时 Worker 拒绝创建，不得自动放行。
- `(*Executor).Stop(ctx, sandboxID)`（`docker stop` + `rm -f`）
- `(*Executor).Start(ctx, sandboxID string, req protocol.CreateSandboxRequest) (protocol.Sandbox, error)`（复用 workspace 重新创建容器，返回 `state=running`、runtime 与 guest kernel）
- Worker HTTP 路由：
  - `POST /v1/sandboxes/{id}/stop`
  - `POST /v1/sandboxes/{id}/start`
  - `PUT/GET/DELETE /v1/sandboxes/{id}/files`（Task 8 已实现文件方法）
- Worker 主程序在启动检测后计算 `Capabilities`：仅当 `kata` 验证通过时声明 `task`（Skill 评估固定 Kata，纯 runc 节点不承接评估）；Phase 1 已验证的 `kata`/`runc` 按节点配置保留；XFS project quota 与 workspace root 可用时追加 `session/persistent`；netd socket 可用且 `egress.proxy_url` 非空时再追加 `egress`。每次心跳重算并随 `protocol.WorkerStatus.Capabilities` 发送；能力缺失只影响调度，不阻止其他能力。runc 节点没有 KVM 时不得声明 `kata` 或 `task`，Kata 节点也不得因自检失败自动以 `runc` 冒充。

- [ ] **Step 1: 写失败测试**

```go
func TestExecutorMountsWorkspaceForSession(t *testing.T) {
	root := t.TempDir()
	argsFile := filepath.Join(root, "args.txt")
	docker := writeRecordingDocker(t, root, argsFile, map[string]string{
		"inspect --format {{.HostConfig.Runtime}}": "kata\n",
	})
	ex, err := NewExecutor(docker, []string{"kata"}, []string{
		"registry.example/runner@sha256:" + strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	wm, err := NewWorkspaceManager(filepath.Join(root, "sandboxes"))
	if err != nil {
		t.Fatal(err)
	}
	ex.SetWorkspaceManager(wm)
	_, err = ex.Create(context.Background(), "sb-1", protocol.CreateSandboxRequest{
		Type:           protocol.SandboxSession,
		ImageRef:       "registry.example/runner",
		ImageDigest:    "sha256:" + strings.Repeat("a", 64),
		Resources:      protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		WorkspaceMB:    256,
	})
	if err != nil {
		t.Fatal(err)
	}
	args := readFile(t, argsFile)
	want := "-v " + filepath.Join(root, "sandboxes", "sb-1", "workspace") + ":/workspace:rw"
	if !strings.Contains(args, want) {
		t.Fatalf("Session 挂载缺少 %q：%s", want, args)
	}
	if strings.Contains(args, "--tmpfs=/workspace") {
		t.Fatalf("Session 不应使用 workspace tmpfs：%s", args)
	}
}

func TestExecutorRejectsHostMountForTask(t *testing.T) {
	root := t.TempDir()
	argsFile := filepath.Join(root, "args.txt")
	docker := writeRecordingDocker(t, root, argsFile, map[string]string{
		"inspect --format {{.HostConfig.Runtime}}": "kata\n",
	})
	ex, err := NewExecutor(docker, []string{"kata"}, []string{
		"registry.example/runner@sha256:" + strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	wm, err := NewWorkspaceManager(filepath.Join(root, "sandboxes"))
	if err != nil {
		t.Fatal(err)
	}
	ex.SetWorkspaceManager(wm)
	if _, err := ex.Create(context.Background(), "sb-1", protocol.CreateSandboxRequest{
		Type:        protocol.SandboxTask,
		ImageRef:    "registry.example/runner",
		ImageDigest: "sha256:" + strings.Repeat("a", 64),
		Resources:   protocol.ResourceSpec{CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
	}); err != nil {
		t.Fatal(err)
	}
	args := readFile(t, argsFile)
	if strings.Contains(args, root) {
		t.Fatalf("Task 不得挂载宿主 workspace：%s", args)
	}
	if !strings.Contains(args, "--tmpfs=/workspace:rw") {
		t.Fatalf("Task 应使用 workspace tmpfs：%s", args)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/worker -run TestExecutorMounts -v`
Expected: FAIL

- [ ] **Step 3: 实现**

- `Create`：`req.Type == task` 使用 tmpfs `/workspace`；Session/Persistent 调 `workspace.Ensure(sandboxID, req.WorkspaceMB)` 后使用 `-v <ws.Path()>:/workspace:rw`，仍保留 `/tmp`、`/home/agent` tmpfs 与只读根。`req.WorkspaceMB <= 0` 或 `workspace` 未注入时返回 `workspace_unavailable`。
- Session/Persistent 的容器命令使用 `sleep infinity`（Persistent 无绝对 TTL，Session 由空闲回收销毁）；Task 继续用 `sleep 3600` 作为 TTL 兜底，不得让 Persistent 容器在一小时后自行退出。
- 挂载前校验路径前缀等于 `WorkspaceManager` 根；Task 请求携带 `WorkspaceMB > 0` 时拒绝，不得由调用方指定宿主路径或工作区引用。
- `Stop`：`docker stop -t 5` + `rm -f`；不删除 workspace。
- `Destroy`（Phase 1 已有）：删除容器后调用 `workspace.Remove(sandboxID)`；workspace 不存在视为成功。Session 销毁、Persistent 删除与 Task 清理都走该路径，确保不残留宿主目录。
- `Start`：复用同一 `sandboxID` 调 `Create` 路径，`Ensure` 打开已有 workspace；`Stop` 已 `rm -f` 旧容器，容器名仍固定 `axivow-sbx-<sandboxID>`，不得附加随机后缀，否则 Exec/Stop/文件路由无法按名称定位容器。
- 所有创建仍校验 `InspectRuntime` 与请求的 runtime 一致（本节测试为 `kata`；runc 走同一断言）。
- 启用网络策略时注入代理环境变量：`HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY=http://<egress_proxy_host>:<port>`，`NO_PROXY=127.0.0.1,localhost,::1`；不带任何认证令牌，Gateway 按连接源 IP（veth）识别 Sandbox。代理地址来自 Worker 配置 `egress.proxy_url`，不得由请求方传入。
- 网络策略启用时，容器 DNS 必须指向 netd 分配的 Gateway DNS 地址（`--dns <gateway_veth_ip>`），并在创建后校验 `/etc/resolv.conf` 不含宿主 DNS；否则 DNS 审计会被绕过。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/worker -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/worker/executor.go backend/internal/sandbox/worker/executor_phase2_test.go
git commit -m "feat(sandbox): support session and persistent workspaces in worker"
```

---

### Task 10: netd：网络命名空间与 nftables 强制

**Files:**
- Create: `backend/internal/sandbox/netd/rule.go`
- Create: `backend/internal/sandbox/netd/netd.go`
- Create: `backend/cmd/axivow-sandbox-netd/main.go`
- Create: `configs/sandbox-netd.yaml`
- Create: `deployments/sandbox-node/axivow-sandbox-netd.service`
- Create: `deployments/sandbox-node/axivow-sandbox-netd.tmpfiles.conf`
- Modify: `deployments/sandbox-node/axivow-sandbox-worker.service`（`Requires/After=axivow-sandbox-netd.service`）
- Modify: `scripts/sandbox-node-preflight.sh`（XFS project quota 与 `xfs_quota` 检查）
- Modify: `Makefile`（`build-sandbox-netd`，并加入 `build` 依赖）
- Modify: `docs/operations/sandbox-runtime.md`
- Test: `backend/internal/sandbox/netd/rule_test.go`
- Test: `backend/cmd/axivow-sandbox-netd/config_test.go`

**Interfaces:**
- 规则生成（纯函数，可单测）：
  - `netd.DefaultRules(sandboxID, gatewayIP string, proxyPort, dnsPort int, allowIPv6 bool) []string`
  - `netd.AllowRules(policy protocol.NetworkPolicy) []string`
- 服务：`netd.NewServer(socketPath, executor)`、Unix Socket 0660；API：
  - `CreateNetwork(sandboxID, policy) (protocol.NetworkBinding, error)`：返回 sandbox veth IP、gateway IP、policy id/revision，并把绑定写入 `state_dir/<sandboxID>.json`（0600）。
  - `AttachContainer(sandboxID string, containerPID int) error`：把该 Sandbox 的 veth 对端移入 `containerPID` 的 netns；PID 必须为正，绑定必须存在；重复调用幂等。
  - `LookupByIP(ip string) (protocol.NetworkBinding, bool)`：Gateway 用连接源 IP 查绑定；netd 重启时从 `state_dir` 恢复。
  - `DeleteNetwork(sandboxID)`
  - `Health()`
- netd 不做 SNAT，保留 Sandbox 源 IP；否则 Gateway 无法按源 IP 识别 Sandbox，本方案失效。

- [ ] **Step 1: 写失败测试**

```go
func TestDefaultRulesDenyMetadataAndPrivateRanges(t *testing.T) {
	rules := strings.Join(DefaultRules("sb-1", "10.88.0.1", 3128, 53, false), "\n")
	for _, want := range []string{
		"table inet axivow_sandbox", "policy drop",
		"169.254.0.0/16", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		"ip6 saddr ::1", "ip6 saddr fe80::/10",
		"10.88.0.1 tcp dport 3128 accept", "10.88.0.1 udp dport 53 accept",
	} {
		if !strings.Contains(rules, want) {
			t.Fatalf("规则缺少 %q:\n%s", want, rules)
		}
	}
	if strings.Contains(rules, "accept") && !strings.Contains(rules, "policy drop") {
		t.Fatal("默认必须 drop")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/netd -run TestDefaultRules -v`
Expected: FAIL

- [ ] **Step 3: 实现规则与服务**

- 每个 Sandbox 一条独立 veth 对：宿主侧接入本节点 Egress Bridge，Sandbox 侧在 `AttachContainer` 时移入 Docker 创建的容器 netns；netd 不额外创建持久 netns，避免与 Docker 双重管理。
- 容器 netns 内默认 drop；允许 loopback、到 gateway veth IP 的 proxy/dns 端口、已建立连接；其他全部 drop。规则由 netd 在 attach 后通过 `nsenter -t <pid> -n` 安装。
- 显式 drop 元数据与内网段；IPv6 在 `allowIPv6=false` 时整体 disable（`sysctl net.ipv6.conf.all.disable_ipv6=1`）。
- `DeleteNetwork` 幂等；删除宿主侧 veth、netns 内规则与 `state_dir` 绑定文件，Gateway 下一次 Lookup 立即失败（等价于即时吊销）。启动时对账孤儿 veth（命名前缀 `axivow-sbx-`）并重建绑定表。
- `AttachContainer` 只接受 Worker 通过 `docker inspect` 得到的容器 PID，netd 不访问 Docker Socket；执行 `ip link set <veth-peer> netns <pid>` 后，在目标 netns 内配置 Sandbox IP、默认路由与 nftables 规则并校验；任一步失败回滚并返回明确错误。
- netd 只接受 `axivow` 组的 Worker/Gateway 用户（Unix Socket 0660），请求体 ≤64 KiB，sandboxID 正则校验。
- 网络创建/删除写结构化日志；失败返回明确 error code。
- 入口配置 `socket_path`、`state_dir`、`bridge_name`、`gateway_veth_ip`、`proxy_port`、`dns_port`，严格 YAML；root 运行但仅通过 Unix Socket 暴露。
- systemd 单元先于 Worker 启动；`tmpfiles.d` 创建 `/run/axivow`（0750，组 `axivow`）；Worker 单元声明 `Requires/After`，netd 不可用时 Worker 启动失败而不是降级。
- 部署文档写明 `ip_forward`、bridge、nftables 内核模块与 `CAP_NET_ADMIN` 要求；`scripts/sandbox-node-preflight.sh` 同时检查 `ip`、`nft`、`nsenter` 命令存在，缺失时 preflight 失败而不是运行时才发现。
- `Makefile` 增加 `build-sandbox-netd`（`GOTOOLCHAIN=go1.26.10 go build -o $(BIN_DIR)/axivow-sandbox-netd ./backend/cmd/axivow-sandbox-netd`）并加入 `build` 依赖。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/netd -v`
Run: `make build-sandbox-netd`
Expected: PASS（真实 netns 用例需 root，按能力跳过）

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/netd backend/cmd/axivow-sandbox-netd configs/sandbox-netd.yaml deployments/sandbox-node scripts/sandbox-node-preflight.sh docs/operations/sandbox-runtime.md Makefile
git commit -m "feat(sandbox): add netd with default-deny nftables rules"
```

---

### Task 11: Worker 网络集成与事件采集

**Files:**
- Create: `backend/internal/sandbox/worker/network.go`
- Test: `backend/internal/sandbox/worker/network_test.go`
- Modify: `backend/internal/sandbox/worker/executor.go`

**Interfaces:**
- `(*Executor).AttachNetwork(ctx, sandboxID string, policy protocol.NetworkPolicy) error`
- `(*Executor).DetachNetwork(ctx, sandboxID string) error`
- `(*Executor).SetNetworkManager(NetworkManager)`：Worker 启动时注入 netd 客户端；未注入且请求带网络策略时创建失败。
  ```go
  type NetworkManager interface {
      CreateNetwork(ctx context.Context, sandboxID string, policy protocol.NetworkPolicy) (protocol.NetworkBinding, error)
      AttachContainer(ctx context.Context, sandboxID string, containerPID int) error
      DeleteNetwork(ctx context.Context, sandboxID string) error
  }
  ```
- `worker.ErrNetworkPolicyRequired`：策略为空（`DefaultAction==""` 且无规则）时 `AttachNetwork` 返回该错误，且不调用 netd。
- 网络事件由 Egress Gateway 直接批量上报 Manager；Worker 不维护第二份事件队列，只提供容器侧网络计数供指标使用。

- [ ] **Step 1: 写失败测试**

```go
func TestAttachNetworkRequiresPolicy(t *testing.T) {
	ex := &Executor{}
	err := ex.AttachNetwork(context.Background(), "sb-1", protocol.NetworkPolicy{})
	if !errors.Is(err, ErrNetworkPolicyRequired) {
		t.Fatalf("空策略应返回 ErrNetworkPolicyRequired，实际 %v", err)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/worker -run TestAttachNetwork -v`
Expected: FAIL

- [ ] **Step 3: 实现**

- 启用网络策略时：`Executor.Create` 先调用 `NetworkManager.CreateNetwork` 拿到 `binding`，用 `--dns <binding.GatewayIP>` 启动容器，再 `docker inspect -f '{{.State.Pid}}'` 取容器 PID 并调用 `AttachContainer` 把 veth 移入容器 netns；任一步失败都销毁容器并 `DeleteNetwork`。容器启动后校验 `/etc/resolv.conf` 只指向 gateway IP，否则 DNS 审计会被绕过。
- 未启用网络策略：不调用 NetworkManager，容器保持 `--network=none`。
- 事件：Gateway 批量上报到 Manager；Worker 只补充容器侧统计（`/proc/net/dev`），不重复记事件。
- 销毁时先 `DeleteNetwork` 再删容器，确保 netns/veth 与绑定清理；`Stop`（Persistent 保留 workspace）同样清理网络，`Start` 重新创建网络与绑定。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/worker -v`
Expected: PASS（真实 netns 测试需 root）

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/worker/network.go backend/internal/sandbox/worker/network_test.go backend/internal/sandbox/worker/executor.go
git commit -m "feat(sandbox): integrate worker network policy and cleanup"
```

---

### Task 12: Egress Gateway 核心（DNS、CONNECT、源 IP 绑定、防 SSRF）

**Files:**
- Create: `backend/internal/sandbox/egress/config.go`
- Create: `backend/internal/sandbox/egress/policy.go`
- Create: `backend/internal/sandbox/egress/dns.go`
- Create: `backend/internal/sandbox/egress/proxy.go`
- Create: `backend/internal/sandbox/egress/netdclient.go`（Unix Socket 绑定查询）
- Test: `backend/internal/sandbox/egress/*_test.go`

**Interfaces:**
- `egress.NewGateway(cfg Config, resolver Resolver, bindings BindingLookup) (*Gateway, error)`
- `(*Gateway).ServeDNS(ctx)`、`(*Gateway).ServeProxy(ctx)`
- `(*Gateway).AuthorizeSource(ctx, sourceIP string) (protocol.NetworkBinding, error)`：查 netd 绑定并校验组织；未知源 IP、跨组织一律拒绝。策略由调用方按绑定 id/revision 拉取，拉取失败同样拒绝。
- `(*Gateway).Policy(policyID, revision string) (protocol.NetworkPolicy, bool)`
- `egress.ValidateResolvedIPs(host string, ips []string, policy protocol.NetworkPolicy) error`
- 事件队列：`(*Gateway).DrainEvents(limit int) []protocol.EgressEvent`

```go
type Gateway struct {
    orgID    string
    resolver Resolver
    bindings BindingLookup
    policy   protocol.NetworkPolicy
}
```

```go
type BindingLookup interface {
    LookupByIP(ctx context.Context, ip string) (protocol.NetworkBinding, bool)
}
```

- [ ] **Step 1: 写失败测试**

```go
package egress

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type staticResolver map[string][]string

func (r staticResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	return r[host], nil
}

type staticBindings map[string]protocol.NetworkBinding

func (b staticBindings) LookupByIP(_ context.Context, ip string) (protocol.NetworkBinding, bool) {
	v, ok := b[ip]
	return v, ok
}

func newTestGateway(t *testing.T, answers map[string][]string) *Gateway {
	t.Helper()
	return &Gateway{resolver: staticResolver(answers), orgID: "org-1", bindings: staticBindings{}}
}

func TestUnknownSourceIPDenied(t *testing.T) {
	g := newTestGateway(t, nil)
	if _, err := g.AuthorizeSource(context.Background(), "10.88.0.9"); err == nil {
		t.Fatal("未知源 IP 必须拒绝")
	}
}

func TestDeletedBindingDeniedImmediately(t *testing.T) {
	bindings := staticBindings{
		"10.88.0.9": {SandboxID: "sb-1", OrganizationID: "org-1", PolicyID: "pol-1", PolicyRevision: "1"},
	}
	g := newTestGateway(t, nil)
	g.bindings = bindings
	if _, err := g.AuthorizeSource(context.Background(), "10.88.0.9"); err != nil {
		t.Fatalf("有效绑定被拒绝: %v", err)
	}
	delete(bindings, "10.88.0.9")
	if _, err := g.AuthorizeSource(context.Background(), "10.88.0.9"); err == nil {
		t.Fatal("绑定删除后必须立即拒绝，不依赖令牌过期")
	}
}

func TestOrgMismatchDenied(t *testing.T) {
	g := newTestGateway(t, nil)
	g.bindings = staticBindings{
		"10.88.0.9": {SandboxID: "sb-1", OrganizationID: "org-2", PolicyID: "pol-1", PolicyRevision: "1"},
	}
	if _, err := g.AuthorizeSource(context.Background(), "10.88.0.9"); err == nil {
		t.Fatal("跨组织绑定必须拒绝")
	}
}

func TestProxyRejectsMetadataAndPrivateTargets(t *testing.T) {
	g := newTestGateway(t, map[string][]string{
		"metadata.example": {"169.254.169.254"},
		"internal.example": {"10.0.0.5"},
		"good.example":     {"93.184.216.34"},
	})
	g.policy = protocol.NetworkPolicy{DefaultAction: "deny", Rules: []protocol.NetworkRule{{
		ID: "r1", Action: "allow",
		Hosts: []string{"metadata.example", "internal.example", "good.example"}, Ports: []int{443},
	}}}
	for _, host := range []string{"metadata.example", "internal.example"} {
		if err := g.AuthorizeConnect(context.Background(), host, 443); err == nil {
			t.Fatalf("%s 必须拒绝", host)
		}
	}
	if err := g.AuthorizeConnect(context.Background(), "good.example", 443); err != nil {
		t.Fatalf("白名单目标应允许: %v", err)
	}
}

func TestDNSRejectsRebindingToPrivateIP(t *testing.T) {
	policy := protocol.NetworkPolicy{DefaultAction: "deny", Rules: []protocol.NetworkRule{{
		ID: "r1", Action: "allow", Hosts: []string{"good.example"}, Ports: []int{443},
	}}}
	if err := ValidateResolvedIPs("good.example", []string{"93.184.216.34"}, policy); err != nil {
		t.Fatalf("公网解析应允许: %v", err)
	}
	if err := ValidateResolvedIPs("good.example", []string{"10.0.0.5"}, policy); err == nil {
		t.Fatal("同一白名单域名解析到私网地址必须拒绝（防 rebinding）")
	}
	if err := ValidateResolvedIPs("good.example", []string{"169.254.169.254"}, policy); err == nil {
		t.Fatal("元数据地址必须拒绝")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/sandbox/egress -v`
Expected: FAIL

- [ ] **Step 3: 实现**

- 策略：默认 deny；按 host/port 匹配；不支持裸通配；内部 CIDR 需策略显式允许（并标记 `internal=true`）。`Gateway` 持有当前 `policy` 与 `resolver`，同包测试可直接注入。
- 来源识别：DNS 查询与 CONNECT 都从 `RemoteAddr` 取源 IP，调 `AuthorizeSource`；源 IP 必须能查到 netd 绑定，绑定组织必须等于配置的 `organization_id`；查不到、跨组织或策略缺失一律拒绝。不读取 `Proxy-Authorization`，不信任任何客户端自报身份。
- 绑定即授权：netd 删除绑定后，Gateway 下一次查询立即拒绝；Sandbox 销毁时 netns 一并删除，已有连接随之中断。无需令牌、续期或吊销表。
- DNS：只监听配置地址；qname 记录；拒绝非白名单域名；响应过滤私网/回环/链路本地/元数据 IP；CNAME 链最终目标同样校验。
- CONNECT：先 `AuthorizeSource`，再按绑定与策略校验目标；解析目标一次并固定 IP；连接前再次校验 IP 类别；SNI 与目标一致；禁止非 CONNECT 的任意转发。
- 防 SSRF：拒绝 `file://`、`gopher://`、裸 IP 目标（除非策略显式含 CIDR）、重定向不跟随、请求行/头大小上限。
- 防 DNS Rebinding：同一请求内只解析一次；连接使用已校验 IP；不重用跨请求解析缓存。
- 事件：记录 host、resolved_ips、port、decision、bytes、policy_revision；URL 查询参数不记录。
- 依赖安装：不实现包管理器专用代理；npm/pip 的 HTTPS 流量经 CONNECT 白名单，`git+ssh` 不在支持范围，需预构建依赖镜像。白名单由组织策略审批，不允许 Skill 自行放通。
- 限流：每 Sandbox 并发连接 ≤32、每秒新建连接 ≤10、字节配额可配置。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/sandbox/egress -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/sandbox/egress
git commit -m "feat(sandbox): add egress gateway dns proxy source binding and ssrf guards"
```

---

### Task 13: Egress Gateway 部署、策略同步与事件上报

**Files:**
- Create: `backend/cmd/axivow-egress-gateway/main.go`
- Create: `configs/egress-gateway.yaml`
- Create: `deployments/sandbox-node/axivow-egress-gateway.service`
- Modify: `deployments/sandbox-node/README.md`（增加 netd/egress-gateway 安装与 0660 socket 组）
- Modify: `docs/operations/sandbox-runtime.md`（Gateway 部署、策略同步与排障）
- Modify: `backend/README.md`（新增 `axivow-sandbox-netd`、`axivow-egress-gateway` 入口）
- Modify: `configs/README.md`（增加 `sandbox-netd.yaml`、`egress-gateway.yaml` 样例）
- Modify: `Makefile`
- Test: `backend/cmd/axivow-egress-gateway/config_test.go`

**Interfaces:**
- 配置：`listen/dns_listen`、`manager.url/ca/cert/key`、`organization_id`、`netd_socket`、`upstream_dns`、`event_batch_size/interval`、`limits`
- 组织隔离：一个 Gateway 实例只服务一个 `organization_id`；多组织必须按组织部署独立实例与独立监听/网络，禁止共用代理。
- 启动：严格 YAML；连接 netd Unix Socket 作为绑定查询源；按 `GET /internal/v1/egress/policies/{id}?organization_id=&revision=` 拉取策略（mTLS，TTL 30s）；启动 DNS 与 proxy；事件批量 POST `/internal/v1/egress/events`。

- [ ] **Step 1: 写失败测试**

```go
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEgressConfigStrict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "egress.yaml")
	if err := os.WriteFile(path, []byte("listen: \"127.0.0.1:3128\"\nunknown_field: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfiguration(path); err == nil {
		t.Fatal("未知字段必须导致启动配置失败")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/cmd/axivow-egress-gateway -v`
Expected: FAIL

- [ ] **Step 3: 实现入口与部署**

- 事件上报失败：有界内存队列（≤10000），指数退避；满时丢弃并计数，不阻塞代理。
- 策略拉取失败：使用最后一次成功策略直到过期；过期后 fail-closed（拒绝新连接）并健康检查 503。
- `/healthz` 返回策略 revision、上次同步时间、队列深度、拒绝计数；`/metrics` 输出请求/拒绝/字节。
- systemd 单元以专用用户运行；需要绑定 <1024 端口时授予 `CAP_NET_BIND_SERVICE`；网络位置在 Egress Bridge 与外网之间。单元声明 `Requires/After=axivow-sandbox-netd.service`，netd 不可用时 Gateway 不启动而不是无绑定裸跑。
- Gateway 与 netd 同机部署，通过 0660 Unix Socket 查询源 IP 绑定；Gateway 用户加入 `axivow` 组。不得把绑定查询暴露到 TCP。
- `Makefile` 增加 `build-egress-gateway` 并加入 `build`。

- [ ] **Step 4: 验证**

Run: `go test ./backend/cmd/axivow-egress-gateway -v`
Run: `make build-egress-gateway`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/cmd/axivow-egress-gateway configs/egress-gateway.yaml deployments/sandbox-node docs/operations/sandbox-runtime.md backend/README.md configs/README.md Makefile
git commit -m "feat(sandbox): add egress gateway binary config and deployment"
```

---

### Task 14: 控制台 API v2 与 OpenAPI

**Files:**
- Create: `backend/internal/transport/http/sandboxes_phase2.go`
- Test: `backend/internal/transport/http/sandboxes_phase2_test.go`
- Modify: `backend/internal/transport/http/router.go`
- Modify: `backend/internal/config/config.go`（`sandbox.persistent` 镜像与资源默认值）
- Modify: `backend/internal/config/config_test.go`（严格 YAML 与镜像必填/缺省行为）
- Modify: `configs/backend.yaml`（样例字段，不含真实 digest 占位）
- Modify: `api/openapi/axivow.yaml`
- Modify: `backend/internal/sandbox/managerclient.go`

**Interfaces:**
- Consumes：Phase 1 `httptransport.SandboxAPI` 与测试 `fakeSandboxAPI`；扩展接口后必须先补齐 `CreatePersistent/Exec/Stop/Start/PutFile/GetFile/ListFiles/DeleteFile/NetworkEvents/ListEgressPolicies/SaveEgressPolicy`，否则 Phase 1 的 sandbox 路由测试无法编译；`fakeSandboxAPI` 增加 `putFileCalled bool`，`PutFile` 被调用时置位。
- `httptransport.Options` 新增 `ConsoleExecEnabled bool`、`PersistentImageRef string`、`PersistentImageDigest string`、`PersistentResources protocol.ResourceSpec`、`RuncEnabled bool`，由 Backend 严格 YAML `sandbox.console_exec_enabled`、`sandbox.persistent` 与 `sandbox.runc_enabled` 注入；默认 `false`/空，空镜像时创建返回 503。
- Persistent 创建只允许使用部署配置的镜像：`sandbox.persistent.image_ref`、`image_digest`、`cpu_milli`、`memory_mb`、`pids_limit`、`timeout_seconds`；控制台请求只接受 `workspace_mb`（128–102400）与可选 `runtime`（`kata` 默认、`runc` 可选），不得接受调用方传入镜像、资源或 owner。未配置镜像时 `POST /api/v1/sandboxes` 返回 503 `persistent_image_unconfigured`，不创建半成品记录；`runtime=runc` 且 `sandbox.runc_enabled=false` 时返回 403 `runc_disabled`。
- `SandboxAPI` 扩展：`CreatePersistent(ctx, protocol.CreateSandboxRequest, idempotencyKey string) (protocol.Sandbox, error)` 与 `Exec/Stop/Start/PutFile/GetFile/ListFiles/DeleteFile/NetworkEvents/ListEgressPolicies/SaveEgressPolicy`。
- `ManagerClient` 同任务补齐上述方法并映射到 Manager 路由：`CreatePersistent` → `POST /internal/v1/sandboxes`（`type=persistent`），`Exec` → `POST .../{id}/exec`，`Stop/Start` → `POST .../{id}/stop|start`，`PutFile/GetFile/ListFiles/DeleteFile` → `PUT/GET/DELETE .../{id}/files`，`NetworkEvents` → `GET .../{id}/network-events`，`ListEgressPolicies/SaveEgressPolicy` → `GET /internal/v1/egress/policies` 与 `POST /internal/v1/egress/policies`（无 id）/`PUT /internal/v1/egress/policies/{id}`（有 id）；控制台创建固定生成 `Idempotency-Key` 并透传。
- 路由：
  - `POST /api/v1/sandboxes`（仅 Persistent）
  - `POST /api/v1/sandboxes/{id}/exec`
  - `POST /api/v1/sandboxes/{id}/stop`、`/start`
  - `PUT/GET/DELETE /api/v1/sandboxes/{id}/files`
  - `GET /api/v1/sandboxes/{id}/network-events`
  - `GET/PUT /api/v1/sandbox-egress-policies`
  - `GET /api/v1/sandbox-runtime-options`（`sandboxes:read`）：返回 `{"runtimes":["kata"]}` 或 `["kata","runc"]`，供控制台渲染隔离选项；不暴露其他部署配置。
- OpenAPI：`Sandbox` schema 增加必填 `runtime`（enum `kata|runc`）；Persistent 创建请求增加可选 `runtime`（默认 `kata`）；`GET /api/v1/sandbox-runtime-options` 返回 `runtimes` 数组。

- [ ] **Step 1: 写失败测试**

```go
func newSandboxRouterWithExec(store *postgres.Store, api SandboxAPI, execEnabled bool) http.Handler {
	return NewRouter(Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity:            store,
		Inventory:           store,
		Assets:              store,
		Policies:            store,
		Runtime:             store,
		Assessments:         store,
		Sandboxes:           api,
		SessionIdle:         30 * time.Minute,
		SessionAbsolute:     12 * time.Hour,
		EnrollmentTTL:       15 * time.Minute,
		SkillUploadMaxBytes: 50 << 20,
		LoginMaxFailures:    5,
		LoginFailureWindow:  10 * time.Minute,
		LoginLockDuration:   15 * time.Minute,
		ConsoleExecEnabled:  execEnabled,
	})
}

func TestConsoleExecRequiresPermissionAndFlag(t *testing.T) {
	_, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "sbx-viewer", identity.RoleViewer)

	handler := newSandboxRouterWithExec(store, &fakeSandboxAPI{}, false)
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "sbx-viewer")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sb-1/exec",
		strings.NewReader(`{"argv":["sh"],"timeout_seconds":10}`))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "console_exec_disabled") {
		t.Fatalf("开关关闭应 403 console_exec_disabled，实际 %d %s", rec.Code, rec.Body.String())
	}

	handler = newSandboxRouterWithExec(store, &fakeSandboxAPI{}, true)
	cookie, csrf = loginAssessmentSettingsUser(t, handler, "sbx-viewer")
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sb-1/exec",
		strings.NewReader(`{"argv":["sh"],"timeout_seconds":10}`))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("无 sandboxes:exec 应 403，实际 %d %s", rec.Code, rec.Body.String())
	}
}

func TestPersistentCreateRejectsRuncWhenDisabled(t *testing.T) {
	_, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "sbx-admin", identity.RolePlatformAdmin)

	handler := NewRouter(Options{
		Logger:                slog.New(slog.NewTextHandler(io.Discard, nil)),
		Identity:              store,
		Inventory:             store,
		Assets:                store,
		Policies:              store,
		Runtime:               store,
		Assessments:           store,
		Sandboxes:             &fakeSandboxAPI{},
		SessionIdle:           30 * time.Minute,
		SessionAbsolute:       12 * time.Hour,
		EnrollmentTTL:         15 * time.Minute,
		SkillUploadMaxBytes:   50 << 20,
		LoginMaxFailures:      5,
		LoginFailureWindow:    10 * time.Minute,
		LoginLockDuration:     15 * time.Minute,
		PersistentImageRef:    "registry.local/sandbox:1",
		PersistentImageDigest: "sha256:" + strings.Repeat("a", 64),
		PersistentResources:   protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 1024, PIDs: 256, TimeoutSeconds: 3600},
		RuncEnabled:           false,
	})
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "sbx-admin")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes",
		strings.NewReader(`{"runtime":"runc","workspace_mb":512}`))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "runc_disabled") {
		t.Fatalf("runc 关闭时应 403 runc_disabled，实际 %d %s", rec.Code, rec.Body.String())
	}
}

func TestFileUploadRejectsEscapePath(t *testing.T) {
	_, store, _ := newTestServer(t)
	newAssessmentSettingsUser(t, store, "sbx-analyst", identity.RoleSecurityAnalyst)
	api := &fakeSandboxAPI{}
	handler := newSandboxRouter(store, api)
	cookie, csrf := loginAssessmentSettingsUser(t, handler, "sbx-analyst")
	req := httptest.NewRequest(http.MethodPut,
		"/api/v1/sandboxes/sb-1/files?path="+url.QueryEscape("/etc/passwd"), strings.NewReader("x"))
	req.AddCookie(cookie)
	req.Header.Set("X-CSRF-Token", csrf)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = 1
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("逃逸路径应 400，实际 %d %s", rec.Code, rec.Body.String())
	}
	if api.putFileCalled {
		t.Fatal("非法路径不得调用 Manager")
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./backend/internal/transport/http -run 'TestConsoleExec|TestPersistentCreateRejectsRuncWhenDisabled|TestFileUploadRejects' -v`
Expected: FAIL

- [ ] **Step 3: 实现**

- 权限：exec 需要 `sandboxes:exec` 且部署开关开启；stop/start 需要 `sandboxes:stop`；文件需要 `sandboxes:files`；策略读写需要 `sandbox_egress:read/write`。控制台目前只在 Persistent 创建暴露 `runtime`；Session 的 runtime 由内部调用方选择。`sandbox.runc_enabled=false` 时 `runtime=runc` 直接 403 `runc_disabled`，且不得把请求降级成 kata。此开关必须在 Backend 所有 Session/Persistent 创建入口统一检查（当前为控制台 Persistent handler，后续 Agent Session 接入复用同一检查），不能只在某个 handler 生效。
- 策略的 `organization_id`、owner 与资源规格由后端会话和部署配置强制覆盖，不信任请求体；`sandbox.persistent.image_digest` 必须是 `sha256:<64 hex>`，启动时校验。
- 请求包含 `internal=true` 的 CIDR 规则时，只有 `platform_admin` 可保存，其他角色返回 403 `internal_cidr_forbidden`；控制台编辑页不提供 CIDR 输入框。
- 创建 Persistent 需要 `sandboxes:manage`；用户只能操作自己的 Persistent（平台管理员除外）。
- 文件上传：`path` 查询参数 + `application/octet-stream`；`Content-Length` 必填；服务端再校验路径与大小，不信任前端。
- 所有写操作写审计：`sandbox.exec/stop/start/file.put/file.delete/egress.policy.publish`；不记录文件内容或命令完整参数。
- OpenAPI 增加路径与 schema；错误码明确（`sandbox_not_running`、`file_too_large`、`path_invalid`、`egress_disabled`、`quota_exceeded`(409)、`worker_unavailable`(503)）。Manager 的 `quota_exceeded`/`worker_unavailable` 必须原样映射到控制台错误，不得折叠成 500。

- [ ] **Step 4: 运行测试**

Run: `go test ./backend/internal/transport/http -run TestSandbox -v`
Run: `go test ./backend/...`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add backend/internal/transport/http/sandboxes_phase2.go backend/internal/transport/http/sandboxes_phase2_test.go backend/internal/transport/http/router.go backend/internal/config/config.go backend/internal/config/config_test.go configs/backend.yaml api/openapi/axivow.yaml backend/internal/sandbox/managerclient.go
git commit -m "feat(sandbox): expose phase2 console exec files and egress APIs"
```

---

### Task 15: 前端文件浏览、网络访问与 Session/Persistent 操作

**Files:**
- Create: `frontend/src/pages/sandboxes/detail/files.tsx`
- Create: `frontend/src/pages/sandboxes/detail/network.tsx`
- Create: `frontend/src/pages/sandboxes/detail/actions.tsx`
- Create: `frontend/src/pages/sandboxes/detail/presentation.ts`
- Create: `frontend/src/pages/sandboxes/create.tsx`
- Test: `frontend/src/pages/sandboxes/detail/presentation.test.ts`
- Modify: `frontend/src/pages/sandboxes/detail/index.tsx`
- Modify: `frontend/src/pages/sandboxes/index.tsx`（新建 Persistent 入口）
- Modify: `frontend/src/pages/sandboxes/presentation.ts`（新增 `stopped` 状态展示）
- Modify: `frontend/src/services/axivow/sandboxes.ts`

**Interfaces:**
- 服务新增：`createSandbox/execSandbox/stopSandbox/startSandbox/putSandboxFile/getSandboxFile/listSandboxFiles/deleteSandboxFile/listNetworkEvents/listEgressPolicies/saveEgressPolicy/getSandboxRuntimeOptions`
- `createSandbox(req: { runtime?: 'kata' | 'runc'; workspace_mb: number; network_policy_id?: string })` → `POST /api/v1/sandboxes`，缺省 `runtime=kata`，带 CSRF 与 `Idempotency-Key`；成功返回 `Sandbox`。
- `getSandboxRuntimeOptions()` → `{ runtimes: Array<'kata' | 'runc'> }`，用于渲染创建表单；请求失败时只显示 Kata，不猜测 runc 可用。
- 同文件增加与后端 JSON 对齐的类型：`SandboxNetworkEvent`（`host/port/resolved_ips/decision/bytes/occurred_at/policy_revision`）、`NetworkRule`（`id/action/hosts/ports/cidrs?/internal?`）、`NetworkPolicy`（`id/organization_id/name/revision/default_action/rules`）；字段名使用后端 snake_case，Phase 3 egress 页直接复用。
- `Sandbox` 类型追加可选字段：`idle_timeout_seconds?`、`workspace_mb?`、`workspace_ref?`、`last_activity_at?`、`network_policy_id?`、`policy_revision?`；后端未返回时保持 `undefined`，前端不得填默认值伪装成真实数据。
- 组件：文件表格 + 上传 Drawer、网络事件表格、生命周期操作按钮

- [ ] **Step 1: 写失败测试**

```ts
import { describe, expect, it } from 'vitest';
import { fileSizeLabel, networkDecisionLabel } from './presentation';

describe('sandbox files helpers', () => {
  it('labels sizes and decisions in Chinese', () => {
    expect(fileSizeLabel(2048)).toBe('2.0 KiB');
    expect(networkDecisionLabel('deny')).toBe('拒绝');
  });
});
```

- [ ] **Step 2: 运行确认失败**

Run: `cd frontend && npm test -- src/pages/sandboxes/detail/presentation.test.ts`
Expected: FAIL

- [ ] **Step 3: 实现**

`presentation.ts`：

```ts
export function fileSizeLabel(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
}

export function networkDecisionLabel(decision: string) {
  if (decision === 'allow') return '允许';
  if (decision === 'deny') return '拒绝';
  if (decision === 'observe') return '观察';
  return decision || '未知';
}
```

- 文件页：`Table` 列路径/大小/哈希前缀/更新时间/操作；上传 `Drawer`（`Upload` 或文件选择 + 路径输入），前端先校验 `/workspace/` 前缀与 50 MiB（与后端 `protocol.MaxSandboxFileBytes` 保持一致）；下载用 Blob；删除二次确认。
- 网络页：`Table` 列目标、解析 IP、端口、决策 Tag、字节、时间；拒绝项红色；空态明确"无网络事件"。
- 操作：Persistent 显示停止/启动/删除；Session 显示销毁；exec 入口按 `sandboxes:exec` 权限显示，是否真正允许由后端 `sandbox.console_exec_enabled` 决定；后端返回 403 `console_exec_disabled` 时前端显示真实错误，不伪造开关状态。
- 列表页“新建 Persistent”按钮（`sandboxes:manage`）：Drawer 字段 `runtime`（选项来自 `getSandboxRuntimeOptions`，默认 Kata；选择 runc 时显示“共享宿主内核、隔离弱”警告）、`workspace_mb`（128–102400）、可选网络策略；镜像与资源由后端部署配置强制，前端不展示也不提交。创建成功跳转详情；`runc_disabled`、`persistent_image_unconfigured` 等错误原样展示。
- 详情页显示 runtime Tag：`kata` 为 success（微虚拟机），`runc` 为 warning 并标注“共享内核”；不得把 runc 显示成 Kata 或省略 runtime。
- `frontend/src/pages/sandboxes/presentation.ts` 增加 `stopped: { label: '已停止', color: 'default', step: 3 }`；`start` 仅在 `persistent && (stopped || degraded)` 显示，`stop` 仅在 `running` 显示。
- 所有操作成功后 `queryClient.invalidateQueries` 刷新详情与列表。
- 文案中文；不在页面解释框中使用大面积色块。

- [ ] **Step 4: 验证**

Run: `cd frontend && npm test -- src/pages/sandboxes/detail/presentation.test.ts`
Run: `cd frontend && npx antd lint ./src`
Run: `cd frontend && npm run build`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add frontend/src/pages/sandboxes/detail frontend/src/pages/sandboxes/create.tsx frontend/src/pages/sandboxes/index.tsx frontend/src/pages/sandboxes/presentation.ts frontend/src/services/axivow/sandboxes.ts
git commit -m "feat(console): add sandbox files network and lifecycle actions"
```

---

### Task 16: Phase 2 验证门禁

**Files:**
- Create: `docs/architecture/sandbox-runtime-phase-2-status.md`

> 真实验收代码统一放在 Phase 3 Task 6 的 `test/sandbox/` 套件中，避免 Phase 2/3 各写一套 harness。Phase 2 退出前必须先用该套件执行 Session/Persistent/文件/Egress 用例；如果 Phase 3 套件尚未落地，Phase 2 只能报告“代码完成、真实验收阻塞”，不得标记 Phase 2 完成。
> 执行顺序例外：在 Phase 2 门禁阶段先执行 Phase 3 Task 6 的 Step 1–3（harness + Session/Persistent/文件/网络用例），不要求 Phase 3 其余任务完成；随后再继续 Phase 3。

- [ ] **Step 1: 跑单元与集成测试**

Run: `go test ./backend/internal/sandbox/... ./backend/internal/transport/http/... ./backend/internal/storage/postgres/...`
Run: `cd frontend && npm test`
Expected: PASS；需要测试库的用例按仓库既有方式跳过或连接测试库。

- [ ] **Step 2: 真实节点验收**

在专用 Linux 节点上（Kata 用例需 KVM；runc 用例需节点声明 `runc`），使用 Phase 3 Task 6 的 harness 执行：

Run: `go test -tags sandboxacceptance ./test/sandbox -run 'TestSessionIdleDestroysSandbox|TestPersistentWorkspaceSurvivesStop|TestMetadataAndPrivateNetworkDenied|TestEgressDenyEventRecorded|TestFileAPIRejectsEscape' -args -sandbox-acceptance-config /etc/axivow/acceptance.yaml -v`

Expected: PASS；无对应节点时该命令不可执行，状态文档必须写“未执行”，不能写“通过”。

- [ ] **Step 3: 写状态文档**

逐项记录：

| 项 | 证据 | 结论 |
| --- | --- | --- |
| Session 多次 exec 与空闲销毁 | 用例输出/Manager API | 通过/失败/未执行 |
| Persistent 停止/启动与工作区保留 | 用例输出/文件哈希 | 通过/失败/未执行 |
| Kata/runc 创建与调度 | 控制台/Manager API/Worker 能力 | 通过/失败/未执行；runc 必须标注共享内核 |
| 文件 API 路径逃逸/符号链接/超限 | 用例输出/HTTP 状态 | 通过/失败/未执行 |
| 元数据、RFC1918、回环访问 | Gateway 拒绝事件 | 通过/失败/未执行 |
| DNS Rebinding/SSRF | 单元测试 + 节点用例 | 通过/失败/未执行 |
| IPv6 默认拒绝 | nftables/连接用例 | 通过/失败/未执行 |
| 配额（磁盘/并发） | XFS quota/用例 | 通过/失败/未执行 |
| 网络与文件事件审计 | `sandbox_network_events`/`sandbox_files` | 通过/失败/未执行 |
| Agent 会话自动映射 | 不在本阶段；仅验证 Manager 内部 Session API | 未接入（范围外） |

- [ ] **Step 4: 提交**

```bash
git add docs/architecture/sandbox-runtime-phase-2-status.md
git commit -m "docs(sandbox): record phase2 verification status"
```

---

## Phase 2 完成定义

1. Session 支持多次 exec、空闲自动销毁；Persistent 支持停止/启动且工作区保留；两者默认 Kata，可在部署允许时选择 runc 且界面标注共享内核。
2. 文件 API 只能访问 `/workspace`，拒绝逃逸、符号链接、超限，写入原子且带哈希。
3. 每个联网 Sandbox 有独立网络命名空间；默认 drop；只有 Egress Gateway 可达。
4. Gateway 执行白名单、DNS 审计、防 SSRF/Rebinding；拒绝事件可查。
5. 控制台与前端可查看文件、网络事件并执行 stop/start/exec（受权限与开关约束）。
6. 真实节点验收项必须执行并留证（Kata 用例需 KVM 节点，runc 用例需声明 `runc` 的普通 Linux 节点）；没有对应节点时 Phase 2 不得标记完成，只能报告阻塞项与未执行清单。

## Phase 3 入口条件

- Phase 2 的 `protocol` 与表结构冻结。
- Egress Gateway 至少一次真实节点联调。
- Phase 3 计划已就绪：[控制台扩展与全面验收](2026-12-05-sandbox-runtime-phase-3-console-acceptance.md)。
