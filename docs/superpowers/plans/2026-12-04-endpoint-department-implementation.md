# 终端部门归属与用户名 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把现有扁平 `endpoint_groups` 改造成多级部门树，并让终端支持部门归属、用户名（员工姓名）与可选账号/工号；控制台提供组织目录页、终端批量指派和详情维护。

**Architecture:** Backend 复用 `endpoint_groups` 表并新增 `parent_id`，终端新增 `owner_name` / `owner_account`；HTTP 层新增 `/api/v1/departments` 与终端归属写接口，旧的 `/api/v1/endpoint-groups` 保留兼容。Frontend 新增「系统管理 → 组织目录」页面，并在现有终端页增加用户名/部门列、筛选、批量指派和详情归属卡片。两端只通过 `api/openapi/axivow.yaml` 与本文契约协作。

**Tech Stack:** Go 1.26 + `net/http` + pgx + goose；React 19 + Umi Max + antd v6 + ProComponents + Vitest browser mode。

**Spec:** `docs/superpowers/specs/2026-12-04-endpoint-department-design.md`

## Global Constraints

- 根目录、`go.mod`、`api/` 契约由集成负责人单写；本计划指定 Backend 子任务为 `api/openapi/axivow.yaml` 的唯一写入者。
- 一个文件同一时间只允许一个写入者。Backend 只改 `backend/` 与 `api/openapi/axivow.yaml`；Frontend 只改 `frontend/`。
- 禁止使用 `git worktree`；所有修改在当前工作目录完成。
- 禁止使用 `sed` 修改文件；使用编辑器或脚本。
- Axivow 运行时配置不新增环境变量；本功能不新增配置。
- 不新增 Go/前端依赖。
- 面向用户的文案使用中文；协议字段、代码标识符保留英文。
- 后端测试优先使用 fake store；需要 PostgreSQL 的测试在报告中注明是否实际执行。
- 前端涉及 antd 组件前必须运行 `npx antd info <Component>` 或使用 `frontend:antd` skill 查询 API；`npm run lint` 与 `npx antd lint ./src` 必须通过。
- 两个 subagent 均不执行 `git commit`；由集成负责人在双方完成后统一检查并提交，避免 `.git/index.lock` 竞争。
- 所有任务完成后必须报告：变更文件、契约影响、实际执行的命令与结果、未执行项及原因。

---

## Contract（双方共同遵守）

### 部门对象

```json
{
  "id": "uuid",
  "parent_id": "uuid | null",
  "name": "平台组",
  "labels": {},
  "path": [{ "id": "uuid", "name": "研发部" }, { "id": "uuid", "name": "平台组" }],
  "direct_endpoint_count": 2,
  "total_endpoint_count": 5,
  "created_at": "2026-12-04T10:00:00Z",
  "updated_at": "2026-12-04T10:00:00Z"
}
```

### 终端新增字段

```json
{
  "group_id": "uuid | null",
  "department": { "id": "uuid", "name": "平台组", "path": [{ "id": "uuid", "name": "研发部" }] },
  "owner": { "name": "李晨", "account": "lichen" }
}
```

- `department` 与 `owner` 未设置时为 `null`。
- `group_id` 暂时保留，值与 `department.id` 相同。

### API

| Method | Path | Permission | 说明 |
| --- | --- | --- | --- |
| GET | `/api/v1/departments` | `endpoints:read` | 返回 `{items, unassigned_endpoint_count}`；无分页 |
| GET | `/api/v1/departments/{id}` | `endpoints:read` | 单个部门 |
| POST | `/api/v1/departments` | `endpoints:update` | `{name, parent_id, labels?}` |
| PATCH | `/api/v1/departments/{id}` | `endpoints:update` | `{name?, parent_id?, labels?}`；`parent_id: null` 移到一级 |
| DELETE | `/api/v1/departments/{id}` | `endpoints:update` | `{strategy: "reassign_parent"|"unassign"}` |
| PATCH | `/api/v1/endpoints/{id}` | `endpoints:update` | `{department_id?, owner_name?, owner_account?}` |
| POST | `/api/v1/endpoints/department-assignments` | `endpoints:update` | `{endpoint_ids, department_id}` |
| POST | `/api/v1/endpoints/owner-assignments` | `endpoints:update` | `{endpoint_ids, owner_name, owner_account}` |

- `GET /api/v1/endpoints` 新增 `department_id`、`include_descendants`、`unassigned` 查询参数；`department_id` 与 `unassigned=true` 互斥。
- 批量接口单次最多 200 台；响应 `{updated, failed:[{endpoint_id, code, message}]}`。
- 错误码：`department_name_conflict` 409、`department_cycle` 400、`department_depth_exceeded` 400、`department_has_children` 409、`department_no_parent` 400、`department_delete_strategy_required` 400、`department_not_found` 404、`invalid_filter` 400、`too_many_endpoints` 400。

---

## Backend Workstream

**Allowed:** `backend/**`, `api/openapi/axivow.yaml`
**Forbidden:** `frontend/**`, `agent/**`, `docs/**`, root files

### Task B1: Migration + department domain model

**Files:**
- Create: `backend/migrations/00091_endpoint_departments.sql`
- Create: `backend/internal/inventory/department.go`
- Create: `backend/internal/inventory/department_test.go`
- Modify: `backend/internal/inventory/endpoint.go`

**Interfaces:**
- Produces: `inventory.Department`, `inventory.DepartmentPathNode`, `inventory.DepartmentCreate`, `inventory.DepartmentUpdate`, `inventory.DepartmentDeleteStrategy`, `inventory.BuildDepartmentForest`.
- Produces: `inventory.DepartmentStore` interface (below).

- [ ] **Step 1: Write the failing domain test**

```go
func TestBuildDepartmentForestComputesPathAndTotals(t *testing.T) {
    rd := "d-rd"
    rows := []inventory.Department{
        {ID: "d-rd", Name: "研发部", DirectEndpointCount: 0},
        {ID: "d-platform", ParentID: &rd, Name: "平台组", DirectEndpointCount: 2},
        {ID: "d-app", ParentID: &rd, Name: "应用组", DirectEndpointCount: 1},
    }
    got, err := inventory.BuildDepartmentForest(rows)
    if err != nil { t.Fatal(err) }
    if got[0].TotalEndpointCount != 3 { t.Fatalf("研发部 total = %d", got[0].TotalEndpointCount) }
    if len(got[1].Path) != 2 || got[1].Path[1].Name != "平台组" { t.Fatalf("平台组 path = %+v", got[1].Path) }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./backend/internal/inventory/ -run Department -v`
Expected: FAIL，`BuildDepartmentForest` 未定义。

- [ ] **Step 3: Add migration**

```sql
-- +goose Up
ALTER TABLE endpoint_groups
    ADD COLUMN parent_id uuid REFERENCES endpoint_groups(id) ON DELETE RESTRICT,
    ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

ALTER TABLE endpoint_groups
    DROP CONSTRAINT endpoint_groups_organization_id_name_key;

CREATE UNIQUE INDEX endpoint_groups_sibling_name_uniq
    ON endpoint_groups (organization_id, parent_id, name) NULLS NOT DISTINCT;

CREATE INDEX endpoint_groups_parent_idx
    ON endpoint_groups (organization_id, parent_id);

ALTER TABLE endpoints
    DROP CONSTRAINT endpoints_group_id_fkey;

ALTER TABLE endpoints
    ADD CONSTRAINT endpoints_group_id_fkey
    FOREIGN KEY (group_id) REFERENCES endpoint_groups(id) ON DELETE RESTRICT;

ALTER TABLE endpoints
    ADD COLUMN owner_name text NOT NULL DEFAULT '',
    ADD COLUMN owner_account text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE endpoints DROP COLUMN owner_account, DROP COLUMN owner_name;
ALTER TABLE endpoints DROP CONSTRAINT endpoints_group_id_fkey;
ALTER TABLE endpoints ADD CONSTRAINT endpoints_group_id_fkey
    FOREIGN KEY (group_id) REFERENCES endpoint_groups(id) ON DELETE SET NULL;
DROP INDEX IF EXISTS endpoint_groups_parent_idx;
DROP INDEX IF EXISTS endpoint_groups_sibling_name_uniq;
ALTER TABLE endpoint_groups
    ADD CONSTRAINT endpoint_groups_organization_id_name_key UNIQUE (organization_id, name);
ALTER TABLE endpoint_groups DROP COLUMN updated_at, DROP COLUMN parent_id;
```

- [ ] **Step 4: Implement domain types and forest builder**

`backend/internal/inventory/department.go` 至少包含：

```go
type DepartmentPathNode struct {
    ID   string `json:"id"`
    Name string `json:"name"`
}

type Department struct {
    ID                  string               `json:"id"`
    OrganizationID      string               `json:"-"`
    ParentID            *string              `json:"parent_id"`
    Name                string               `json:"name"`
    Labels              map[string]string    `json:"labels"`
    Path                []DepartmentPathNode `json:"path"`
    DirectEndpointCount int                   `json:"direct_endpoint_count"`
    TotalEndpointCount  int                   `json:"total_endpoint_count"`
    CreatedAt           time.Time            `json:"created_at"`
    UpdatedAt           time.Time            `json:"updated_at"`
}

type DepartmentCreate struct {
    Name     string
    ParentID *string
    Labels   map[string]string
}

type DepartmentUpdate struct {
    Name       *string
    ParentID   *string
    ParentIDSet bool
    Labels     map[string]string
}

type DepartmentDeleteStrategy string
const (
    DepartmentReassignParent DepartmentDeleteStrategy = "reassign_parent"
    DepartmentUnassign       DepartmentDeleteStrategy = "unassign"
)

func BuildDepartmentForest(rows []Department) ([]Department, error)
```

`BuildDepartmentForest` 要求：
- 为每个节点写入 `Path`（从根到自身）。
- 递归累加 `TotalEndpointCount`。
- 检测孤儿 `parent_id` 与环，返回错误而不是静默丢节点。
- 输出顺序按路径稳定排序（根按名称，子按名称）。

`Endpoint` 增加：

```go
type EndpointOwner struct {
    Name    string `json:"name"`
    Account string `json:"account"`
}

type DepartmentRef struct {
    ID   string               `json:"id"`
    Name string               `json:"name"`
    Path []DepartmentPathNode `json:"path"`
}

// 追加到 Endpoint
Department *DepartmentRef `json:"department"`
Owner      *EndpointOwner `json:"owner"`
```

`EndpointFilter` 增加：

```go
DepartmentID       string
IncludeDescendants bool
Unassigned         bool
```

- [ ] **Step 5: Run tests**

Run: `go test ./backend/internal/inventory/ -run Department -v`
Expected: PASS。

- [ ] **Step 6: Commit (do not run in subagent;集成负责人执行)**

```bash
git add backend/migrations/00091_endpoint_departments.sql backend/internal/inventory/department.go backend/internal/inventory/department_test.go backend/internal/inventory/endpoint.go
git commit -m "feat(inventory): add department tree model"
```

### Task B2: Department storage + endpoint ownership storage

**Files:**
- Create: `backend/internal/storage/postgres/departments.go`
- Create: `backend/internal/storage/postgres/departments_test.go`
- Modify: `backend/internal/storage/postgres/endpoints.go`
- Modify: `backend/internal/inventory/endpoint.go`（仅 Store 端口接口）

**Interfaces:**
- Consumes: `inventory.Department*`, `inventory.EndpointOwner`, `inventory.EndpointFilter`.
- Produces: implementation of `inventory.DepartmentStore`.

以下 `AssignmentFailure`、`DepartmentDeleteResult`、`DepartmentStore` 均定义在 `inventory` 包（`department.go`），storage 只实现接口：

```go
type AssignmentFailure struct {
    EndpointID string `json:"endpoint_id"`
    Code       string `json:"code"`
    Message    string `json:"message"`
}

type DepartmentDeleteResult struct {
    Department      Department `json:"department"`
    AffectedCount   int        `json:"affected_count"`
    Strategy        DepartmentDeleteStrategy `json:"strategy"`
}

type DepartmentStore interface {
    ListDepartments(ctx context.Context, orgID, query string) (items []Department, unassignedEndpointCount int, err error)
    GetDepartment(ctx context.Context, orgID, departmentID string) (Department, error)
    CreateDepartment(ctx context.Context, orgID string, in DepartmentCreate) (Department, error)
    UpdateDepartment(ctx context.Context, orgID, departmentID string, in DepartmentUpdate) (Department, error)
    DeleteDepartment(ctx context.Context, orgID, departmentID string, strategy DepartmentDeleteStrategy) (DepartmentDeleteResult, error)
    AssignEndpointDepartment(ctx context.Context, orgID, endpointID string, departmentID *string) error
    BulkAssignEndpointDepartment(ctx context.Context, orgID string, endpointIDs []string, departmentID *string) (int, []AssignmentFailure, error)
    AssignEndpointOwner(ctx context.Context, orgID, endpointID string, owner EndpointOwner) error
    BulkAssignEndpointOwner(ctx context.Context, orgID string, endpointIDs []string, owner EndpointOwner) (int, []AssignmentFailure, error)
}
```

- [ ] **Step 1: Write failing storage/domain tests**

至少覆盖：
- `TestDepartmentListIncludesDirectCounts`：两个部门分别有 1/2 台终端，直接计数正确。
- `TestUpdateDepartmentRejectsCycle`：把父部门移到自己的子部门，返回错误。
- `TestDeleteDepartmentRequiresStrategyForAssignedEndpoints`：有终端且 strategy 为空/非法时失败。
- `TestDeleteDepartmentReassignParentMovesEndpoints`：终端 `group_id` 改为父部门。
- `TestBulkAssignOwnerPartialFailure`：不存在的 endpoint 进入 `failed`，其余成功。

- [ ] **Step 2: Run tests to verify failure**

Run: `go test ./backend/internal/storage/postgres/ -run Department -v`
Expected: FAIL（方法/测试未实现）。需要测试库 `axivow_test`；若不可用，先记录并在实现后说明未执行。

- [ ] **Step 3: Implement department queries**

`ListDepartments` 一条查询返回所有部门及直接终端数，并额外查询一次 `SELECT COUNT(*) FROM endpoints WHERE organization_id=$1 AND group_id IS NULL` 作为 `unassignedEndpointCount`。`q` 作为 `name ILIKE` 过滤；前端树搜索可以在本地对完整列表过滤，不依赖该参数：

```sql
SELECT g.id, g.organization_id, g.parent_id, g.name, g.labels, g.created_at, g.updated_at,
       COUNT(e.id)::int AS direct_endpoint_count
FROM endpoint_groups g
LEFT JOIN endpoints e ON e.organization_id = g.organization_id AND e.group_id = g.id
WHERE g.organization_id = $1
GROUP BY g.id
ORDER BY g.id
```

再由 `inventory.BuildDepartmentForest` 计算 path/total。

- [ ] **Step 4: Implement write operations**

- `CreateDepartment`：插入 `parent_id`，同级重名由唯一索引捕获并映射为 `department_name_conflict`。
- `UpdateDepartment`：在事务中读取当前节点和所有部门，校验目标不是自身/后代、层级 ≤ 8；更新 `name`、`parent_id`、`labels`、`updated_at`。
- `DeleteDepartment`：事务内检查子部门数量；有子部门返回 `department_has_children`；有终端时 strategy 必填；根部门使用 `reassign_parent` 返回 `department_no_parent`；按 strategy 更新 `endpoints.group_id`；删除部门。
- `AssignEndpointDepartment`：`UPDATE endpoints SET group_id=$3 WHERE organization_id=$1 AND id=$2`；0 行返回 `endpoint_not_found`。
- `BulkAssignEndpointDepartment` / `BulkAssignEndpointOwner`：逐台更新，收集失败，不整体回滚。
- `AssignEndpointOwner`：`UPDATE endpoints SET owner_name=$3, owner_account=$4 ...`。

- [ ] **Step 5: Update endpoint list query**

`endpointSelect` 增加 `e.owner_name, e.owner_account`，`scanEndpoint` 扫描并填充 `Owner`（空姓名时 `nil`）。
`endpointFilterConditions` 增加：

```go
if filter.DepartmentID != "" {
    // include_descendants=false: AND e.group_id = $n
    // include_descendants=true: AND e.group_id IN (
    //   WITH RECURSIVE sub AS (
    //     SELECT id FROM endpoint_groups WHERE organization_id=$org AND id=$n
    //     UNION ALL SELECT g.id FROM endpoint_groups g JOIN sub ON g.parent_id=sub.id
    //   ) SELECT id FROM sub)
}
if filter.Unassigned { q += " AND e.group_id IS NULL" }
```

`Query` 增加 `e.owner_name ILIKE $n OR e.owner_account ILIKE $n`。不要在本任务实现部门路径搜索。

- [ ] **Step 6: Run tests and vet**

Run:
```bash
gofmt -w backend/internal/inventory/department.go backend/internal/storage/postgres/departments.go backend/internal/storage/postgres/endpoints.go
go test ./backend/internal/inventory/ ./backend/internal/storage/postgres/ -run 'Department|Endpoint' -v
go vet ./backend/internal/inventory/ ./backend/internal/storage/postgres/
```
Expected: 可用测试通过；若测试库缺失，明确记录。

### Task B3: HTTP departments API + audit

**Files:**
- Create: `backend/internal/transport/http/departments.go`
- Create: `backend/internal/transport/http/departments_test.go`
- Modify: `backend/internal/transport/http/router.go`

**Interfaces:**
- Consumes: `inventory.DepartmentStore`; `s.recordAudit`.
- Produces: routes and handlers listed in Contract.

- [ ] **Step 1: Write failing handler test**

使用 fake store，至少覆盖：

```go
func TestCreateDepartmentRejectsSiblingNameConflict(t *testing.T) {
    // POST /api/v1/departments with fake store returning ErrDepartmentNameConflict
    // expect 409 and code department_name_conflict
}

func TestDeleteDepartmentWithChildrenReturnsConflict(t *testing.T) {
    // DELETE with fake returning ErrDepartmentHasChildren
    // expect 409 and code department_has_children
}

func TestListDepartmentsReturnsUnassignedCount(t *testing.T) {
    // GET /api/v1/departments
    // expect {items:[...], unassigned_endpoint_count:4}
}
```

- [ ] **Step 2: Run test to verify failure**

Run: `go test ./backend/internal/transport/http/ -run Department -v`
Expected: FAIL（路由/handler 未实现）。

- [ ] **Step 3: Implement handlers and routes**

- `handleListDepartments`：解析 `q`；调用 store 返回 `(items, unassignedCount, err)`；返回 `{items, unassigned_endpoint_count}`；nil items 返回 `[]`。
- `handleGetDepartment`：404 `department_not_found`。
- `handleCreateDepartment`：校验 name 非空、≤64；返回 201。
- `handleUpdateDepartment`：解析 `name` 与 `parent_id`（区分省略与 null）；返回 200。
- `handleDeleteDepartment`：解析 strategy；204；错误映射见 Contract。
- 所有写操作调用 `s.recordAudit`：
  - `department.create` / `department.update` / `department.move` / `department.delete`
  - targetType=`department`，diff 含从/到 path、affected_count、strategy。
- 若 `s.inventory` 未实现 `inventory.DepartmentStore`，返回 501 `not_implemented`（生产已实现）。
- 在 `router.go` 注册：

```go
mux.Handle("GET /api/v1/departments", s.wrap(s.handleListDepartments, identity.PermEndpointsRead))
mux.Handle("GET /api/v1/departments/{id}", s.wrap(s.handleGetDepartment, identity.PermEndpointsRead))
mux.Handle("POST /api/v1/departments", s.wrap(s.handleCreateDepartment, identity.PermEndpointsUpdate))
mux.Handle("PATCH /api/v1/departments/{id}", s.wrap(s.handleUpdateDepartment, identity.PermEndpointsUpdate))
mux.Handle("DELETE /api/v1/departments/{id}", s.wrap(s.handleDeleteDepartment, identity.PermEndpointsUpdate))
```

- [ ] **Step 4: Run tests**

Run: `go test ./backend/internal/transport/http/ -run Department -v`
Expected: PASS。

### Task B4: Endpoint update, bulk assignment, list decoration

**Files:**
- Modify: `backend/internal/transport/http/endpoints.go`
- Create: `backend/internal/transport/http/endpoint_ownership.go`
- Create: `backend/internal/transport/http/endpoint_ownership_test.go`
- Modify: `backend/internal/transport/http/router.go`

**Interfaces:**
- Consumes: `inventory.DepartmentStore`.
- Produces: `PATCH /api/v1/endpoints/{id}`、两个批量接口、列表/详情 `department`/`owner` 装饰。

- [ ] **Step 1: Write failing handler tests**

覆盖：
- `PATCH /api/v1/endpoints/ep-1` 同时设置 `department_id` 与 `owner_name`，响应 200 且字段正确。
- `PATCH` 中 `department_id: null` 清空部门；`owner_name: ""` 清空用户名。
- 批量 201 台返回 400 `too_many_endpoints`。
- 批量部分失败返回 `updated=1, failed=[{endpoint_id, code:"endpoint_not_found"}]`。
- 列表响应的 terminal 带 `department.path` 与 `owner`。

- [ ] **Step 2: Run test to verify failure**

Run: `go test ./backend/internal/transport/http/ -run 'EndpointOwnership|BulkAssign' -v`
Expected: FAIL。

- [ ] **Step 3: Implement request parsing**

```go
type endpointUpdateRequest struct {
    DepartmentID json.RawMessage `json:"department_id"`
    OwnerName    *string         `json:"owner_name"`
    OwnerAccount *string         `json:"owner_account"`
}
```

- `department_id` 解析：字段缺失 = 不变；`null` = 清空；字符串 = 设置。
- `owner_name` 为空串 = 清空用户名；`owner_account` 同步清空。
- 至少提供一个字段，否则 400 `invalid_request`。
- 用户名 1–64 字符；账号 ≤64 字符。

- [ ] **Step 4: Implement handlers and decoration**

- `handleUpdateEndpoint`：调用 `AssignEndpointDepartment` / `AssignEndpointOwner`；返回更新后的 `GetEndpoint`，并装饰 department/owner；写审计 `endpoint.department.assign/unassign`、`endpoint.owner.assign/unassign`。
- `handleBulkAssignDepartments` / `handleBulkAssignOwners`：单次 ≤200；逐台处理；每条终端写审计并带 `batch_id`（可用请求 ID）；返回 `{updated, failed}`。
- 列表/详情装饰：
  - 若 store 实现 `DepartmentStore`，调用 `ListDepartments` 一次构建 `id -> DepartmentRef` 映射；
  - 为每个 endpoint 设置 `Department`（`GroupID` 非空且存在）；owner 已在 storage 填充；
  - 缺失部门时 `Department=nil`，不猜测。
- 注册路由：

```go
mux.Handle("PATCH /api/v1/endpoints/{id}", s.wrap(s.handleUpdateEndpoint, identity.PermEndpointsUpdate))
mux.Handle("POST /api/v1/endpoints/department-assignments", s.wrap(s.handleBulkAssignDepartments, identity.PermEndpointsUpdate))
mux.Handle("POST /api/v1/endpoints/owner-assignments", s.wrap(s.handleBulkAssignOwners, identity.PermEndpointsUpdate))
```

- [ ] **Step 5: Implement list filters**

`handleListEndpoints` 读取：
- `department_id`
- `include_descendants=true`
- `unassigned=true`
- 互斥校验：`department_id` 与 `unassigned=true` 同时出现 → 400 `invalid_filter`。

- [ ] **Step 6: Run tests**

Run:
```bash
go test ./backend/internal/transport/http/ -run 'Endpoint|Department' -v
go vet ./backend/internal/transport/http/
```
Expected: PASS。

### Task B5: OpenAPI contract + full backend verification

**Files:**
- Modify: `api/openapi/axivow.yaml`

- [ ] **Step 1: Add paths and schemas**

新增：
- `/departments` GET/POST
- `/departments/{departmentID}` GET/PATCH/DELETE
- `/endpoints/{endpointID}` PATCH
- `/endpoints/department-assignments` POST
- `/endpoints/owner-assignments` POST

Schema：
- `DepartmentPathNode`, `Department`, `DepartmentList`, `DepartmentCreate`, `DepartmentUpdate`, `DepartmentDeleteRequest`
- `Endpoint` 增加 `department`, `owner`
- `EndpointUpdate`, `DepartmentAssignmentRequest`, `OwnerAssignmentRequest`, `AssignmentFailure`, `AssignmentResult`

- [ ] **Step 2: Verify OpenAPI parses**

Run: `python3 -c "import yaml,sys; yaml.safe_load(open('api/openapi/axivow.yaml')); print('ok')"`
Expected: `ok`。

- [ ] **Step 3: Full backend verification**

```bash
gofmt -l backend/internal/inventory backend/internal/storage/postgres backend/internal/transport/http
go vet ./backend/...
go test ./backend/internal/inventory/... ./backend/internal/transport/http/...
go build ./backend/cmd/axivow-backend ./backend/cmd/axivow-worker
```

- 若 PostgreSQL 测试库可用，追加 `go test ./backend/internal/storage/postgres/ -run Department`。
- 未执行的测试必须在最终报告中说明原因。

---

## Frontend Workstream

**Allowed:** `frontend/**`
**Forbidden:** `backend/**`, `api/**`, `agent/**`, root files, `src/services/ant-design-pro/**`（生成物）

### Task F1: Department API client + shared types

**Files:**
- Create: `frontend/src/services/axivow/departments.ts`
- Create: `frontend/src/services/axivow/departments.test.ts`
- Modify: `frontend/src/services/axivow/inventory.ts`

**Interfaces:**
- Produces: `Department`, `DepartmentPathNode`, `DepartmentCreateInput`, `DepartmentUpdateInput`, `EndpointOwner`, `AssignmentFailure`, `AssignmentResult`.
- Produces: `listDepartments`, `getDepartment`, `createDepartment`, `updateDepartment`, `deleteDepartment`, `updateEndpointOwnership`, `bulkAssignDepartments`, `bulkAssignOwners`.

- [ ] **Step 1: Add types and request functions**

```ts
export type DepartmentPathNode = { id: string; name: string };

export type Department = {
  id: string;
  parent_id: string | null;
  name: string;
  labels: Record<string, string>;
  path: DepartmentPathNode[];
  direct_endpoint_count: number;
  total_endpoint_count: number;
  created_at: string;
  updated_at: string;
};

export type EndpointOwner = { name: string; account: string };
export type AssignmentFailure = { endpoint_id: string; code: string; message: string };
export type AssignmentResult = { updated: number; failed: AssignmentFailure[] };

export async function listDepartments(q?: string): Promise<{ items: Department[]; unassigned_endpoint_count: number }> { ... }
export async function getDepartment(id: string): Promise<Department> { ... }
export async function createDepartment(input: { name: string; parent_id: string | null }): Promise<Department> { ... }
export async function updateDepartment(id: string, input: { name?: string; parent_id?: string | null }): Promise<Department> { ... }
export async function updateEndpointOwnership(
  endpointId: string,
  input: { department_id?: string | null; owner_name?: string; owner_account?: string },
): Promise<EndpointRow> { ... }
export async function deleteDepartment(id: string, strategy: 'reassign_parent' | 'unassign'): Promise<void> { ... }
export async function bulkAssignDepartments(ids: string[], departmentId: string | null): Promise<AssignmentResult> { ... }
export async function bulkAssignOwners(ids: string[], owner: EndpointOwner): Promise<AssignmentResult> { ... }
```

- 全部写请求使用 `mutationHeaders()`（与 `src/services/axivow/mutations.ts` 一致）。
- `DELETE` 使用 `data: { strategy }`。
- 不手工修改 `src/services/ant-design-pro/api.ts`。生成的 `Endpoint` 类型不会立即包含 `department`/`owner`；在 `inventory.ts` 用交叉类型扩展 `EndpointRow`，详情抽屉的卡片使用本地扩展类型，不要改生成物。

- [ ] **Step 2: Extend inventory types**

`EndpointRow` 增加：

```ts
department?: { id: string; name: string; path: DepartmentPathNode[] } | null;
owner?: EndpointOwner | null;
```

`EndpointListParams` 增加 `department_id?`, `include_descendants?`, `unassigned?`。

- [ ] **Step 3: Add unit tests**

用 `vi.mock('@umijs/max')` mock `request`，验证：
- `bulkAssignDepartments` 发送正确体。
- `deleteDepartment` 发送 strategy。
- `listDepartments` 返回 `unassigned_endpoint_count`。

- [ ] **Step 4: Run test**

Run: `npm test -- src/services/axivow/departments.test.ts`
Expected: PASS。

### Task F2: Organization directory page

**Files:**
- Create: `frontend/src/pages/directory/index.tsx`
- Create: `frontend/src/pages/directory/model.ts`
- Create: `frontend/src/pages/directory/model.test.ts`
- Create: `frontend/src/pages/directory/index.test.tsx`
- Create: `frontend/src/pages/directory/style.less`
- Modify: `frontend/config/routes.ts`

- [ ] **Step 1: Add route**

在 `config/routes.ts` 的 `path: '/system'` 子路由中、`/system/users` 之前加入：

```ts
{
  path: '/system/directory',
  name: '组织目录',
  access: 'canEndpoints',
  component: './directory',
},
```

- [ ] **Step 2: Implement model helpers with tests**

`model.ts`：
- `buildTree(items: Department[]): TreeNode[]`
- `flattenTree(nodes): Department[]`
- `pathLabel(dept): string`
- `canDelete(dept, childrenCount): boolean`
- `deleteStrategyOptions(dept): Array<{ value; label; disabled }>`

测试覆盖：多根、排序、路径拼接、根部门不能 reassign。

- [ ] **Step 3: Implement page**

页面使用 antd `Tree`、`TreeSelect`、`Modal`、`Table`、`Button`、`Input`、`Alert`、`Spin`、`Empty`，结构参照原型：
- 左侧树 + 搜索；底部「未归属终端」虚拟节点。
- 右侧选中部门：面包屑、统计、直接归属终端表、子部门表、最近变更。
- 弹窗：新建、重命名、移动、删除；删除有子部门时禁用确认并提示。
- 未归属视图：警告、终端表、批量指派入口。
- 权限：`currentUser.permissions.includes('endpoints:update')` 控制写操作；读取用 `endpoints:read`。
- 加载失败必须显示错误 + 重试，不能显示空部门。
- 使用 `PageHeading` 与 antd token，不引入新依赖。

- [ ] **Step 4: Add page tests**

至少覆盖：
- 无部门时显示「还没有部门」，不显示空表格。
- 加载失败显示错误和重试。
- 删除有子部门时确认按钮禁用。
- 新建部门成功后树中出现新节点（mock service）。

- [ ] **Step 5: Run tests**

Run: `npm test -- src/pages/directory`
Expected: PASS。

### Task F3: Terminal list ownership integration

**Files:**
- Modify: `frontend/src/pages/endpoints/index.tsx`
- Create: `frontend/src/pages/endpoints/department-filter.tsx`
- Create: `frontend/src/pages/endpoints/ownership-modals.tsx`
- Create: `frontend/src/pages/endpoints/ownership-modals.test.tsx`
- Modify: `frontend/src/pages/endpoints/service.ts`（如需要类型）

- [ ] **Step 1: Add columns**

在终端表格「终端电脑」后增加「用户名」「部门」列：
- 用户名：姓名主文本 + 账号次要文本；未登记显示「未登记」并可点击登记（有 `endpoints:update`）。
- 部门：完整路径，长路径 Tooltip；未归属显示橙色标签和「指派」。

- [ ] **Step 2: Add department filter**

新建 `DepartmentFilter`：
- `TreeSelect` 单选部门，`allowClear`。
- 「包含子部门」开关，默认开启；未选部门时隐藏。
- 「未归属终端」选项与部门互斥。
- 变更时更新列表查询参数。

- [ ] **Step 3: Add batch actions and modals**

- 选中行后显示 `已选 N 台`、`指派部门`、`指派用户名`、`取消选择`。
- `AssignDepartmentModal`：部门树单选、覆盖提示、部分失败结果。
- `AssignOwnerModal`：用户名（员工姓名）必填、账号/工号可选、清空选项、批量提示。
- 成功后刷新列表；部分失败保留成功项并展示失败终端。

- [ ] **Step 4: Add tests**

覆盖：
- 选择部门并开启包含子部门时请求参数正确。
- 批量指派提交 2 个 endpoint。
- 部分失败渲染失败清单。
- 未登记用户名可打开登记弹窗。

- [ ] **Step 5: Run tests**

Run: `npm test -- src/pages/endpoints/ownership-modals.test.tsx`
Expected: PASS。

### Task F4: Detail drawer ownership card

**Files:**
- Create: `frontend/src/pages/endpoints/ownership-card.tsx`
- Create: `frontend/src/pages/endpoints/ownership-card.test.tsx`
- Modify: `frontend/src/pages/endpoints/index.tsx`

- [ ] **Step 1: Implement card**

`EndpointOwnershipCard` 接收 `endpoint: EndpointRow` 与 `onChanged: () => void`：
- 用户名区块：姓名 + 账号；未登记显示警示标签；「登记/更改用户名」按钮。
- 部门区块：path；未归属显示警示标签；「更改部门」按钮。
- 文案说明「用户名即员工姓名，不是登录账号；归属只用于组织治理与筛选」。

- [ ] **Step 2: Render in drawer**

在终端详情 `Drawer` 中、`EndpointInventoryView` 之前渲染该卡片。数据来自 `inventory.endpoint`；操作成功后刷新抽屉与列表。

- [ ] **Step 3: Tests**

覆盖：
- 未登记用户名显示「未登记」。
- 部门路径正确渲染。
- 点击更改用户名打开弹窗并调用 `bulkAssignOwners`。

- [ ] **Step 4: Run tests**

Run: `npm test -- src/pages/endpoints/ownership-card.test.tsx`
Expected: PASS。

### Task F5: Frontend verification

- [ ] **Step 1: Install dependencies if missing**

Run: `npm install`（在 `frontend/`，使用现有 `package-lock.json`；不提交 `node_modules`）。

- [ ] **Step 2: antd API checks**

Run: `npx antd info Tree`, `npx antd info TreeSelect`, `npx antd info Modal`, `npx antd info Table`。
记录实际 API 与版本差异；不得凭记忆写 props。

- [ ] **Step 3: Lint and typecheck**

```bash
npm run lint
npx antd lint ./src
```

- [ ] **Step 4: Targeted tests**

```bash
npm test -- src/pages/directory src/pages/endpoints/ownership-modals.test.tsx src/pages/endpoints/ownership-card.test.tsx src/services/axivow/departments.test.ts
```

- [ ] **Step 5: Production build**

Run: `npm run build`
Expected: 成功；若因环境/网络失败，报告具体错误，不伪造通过。

---

## Integration Checklist（集成负责人）

- [ ] 后端 `GET /api/v1/departments` 返回的 `path`、`direct_endpoint_count`、`total_endpoint_count` 与前端树一致。
- [ ] 终端列表 `department`/`owner` 字段与前端类型一致；未设置时为 `null`。
- [ ] 批量接口的 `updated`/`failed` 结构与前端一致。
- [ ] 旧 `/api/v1/endpoint-groups` 仍可用；策略/发布 `group_id` 引用未破坏。
- [ ] 删除部门有子部门/有终端时返回约定错误码。
- [ ] 迁移在空库和已有数据上均可执行；旧扁平组成为一级部门。
- [ ] `go test`、`go vet`、`npm run lint`、`npx antd lint`、目标 Vitest、`npm run build` 的实际结果记录。
- [ ] 不提交 `node_modules`、构建产物、测试截图或 `.playwright-mcp`。
