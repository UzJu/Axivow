# Task 2 详细设计：Backend 身份、RBAC 与管理控制面

> 2026-12-05 注记：本文为 2026-10-31 首阶段历史设计。文中独立 `Migrator` 服务未落地，当前迁移由 API/Worker 启动时通过 goose 应用，Compose 为 web/api/worker/postgres（见 `deployments/docker/compose.yaml`）。

- 总体计划：[Axivow 首阶段产品闭环实施计划](../2026-10-31-axivow-phase-1-implementation-plan.md)
- 共享设计索引：[首阶段功能实现细节](../../../architecture/phase-1-implementation-details.md)
- 范围依据：[首阶段开发设计](../../../product/phase-1-development-design.md)
- 前置关系：依赖 Task 1 的 API/数据库契约；实现本地账号登录、管理 API 和授权边界。
- 本文是 Task 2 的功能实现细化；通用配置、组织、Agent 无关性、Docker/安全约束以全局文档为准。

## Task 2: Backend 登录、RBAC、用户和探针控制面

**Files:**
- Create: `backend/internal/identity/{user,session,password,rbac}.go`
- Create: `backend/internal/identity/*_test.go`
- Create: `backend/internal/inventory/endpoint.go`
- Create: `backend/internal/audit/record.go`
- Create: `backend/internal/storage/postgres/{db,queries}.go`
- Create: `backend/migrations/00001_identity_and_endpoint.sql`
- Modify: `backend/internal/app/api.go`
- Modify: `backend/internal/transport/http/router.go`
- Modify: `backend/internal/config/config.go`
- Modify: `go.mod`, `go.sum`, `configs/backend.yaml`

**Interfaces:**
- `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/auth/me`, first-login `POST /api/v1/auth/change-password`。
- `GET/POST /api/v1/users`, `GET/PATCH /api/v1/users/{userID}`, `GET /api/v1/roles`。停用账号通过 `PATCH disabled=true` 软停用，不物理删除用户或审计历史。
- RBAC built-in roles: `platform_admin`, `security_admin`, `security_analyst`, `endpoint_admin`, `viewer`; permissions are server-enforced and scoped to the deployment organization. User mutations and security actions are audited.
- Initial bootstrap user: `admin` / `123456`, seeded only when no user exists, forced password change gate on first login. Store bcrypt hash at cost ≥12. Use secure HttpOnly SameSite cookie sessions, CSRF protection for mutations, rate limiting and generic login errors; define session expiry/revocation in YAML.
- `GET /api/v1/endpoints` and `/api/v1/endpoints/{id}` provide endpoint inventory, online/last-seen/version/OS/capability/policy/upgrade status; group management uses `/api/v1/endpoint-groups`.

- [ ] Write tests `TestPasswordHashNeverEqualsPlaintext`, `TestDefaultAdminMustChangePassword`, `TestRBACAndOrganizationScope`, and `TestSessionLogoutRevokesCookie`.
- [ ] Run focused identity tests and confirm each role has explicit allow/deny outcomes for users, assets, Skill content, policies, upgrades, kill-switch actions and audit.
- [ ] Implement migrations, repository methods, login/session handlers, middleware and authorization checks in Backend-owned packages.
- [ ] Seed `admin` only on empty database; require password change before any other Console route; never log password, cookie or recovery token.
- [ ] Run `go test ./backend/internal/identity/... ./backend/internal/transport/http/...` and `go vet ./backend/...`.

## 功能实现设计

#### 2.1 初始化与默认管理员

所有有序 migration 完成后，Migrator 执行幂等 Bootstrap transaction：仅对全新数据库（没有 Organization 且没有 bootstrap marker）创建单个 Organization、五个内置角色、`bootstrap_state.initial_seed_done=true` 和管理员 `admin` / `123456`。这些写入在同一个事务内。若 Organization 已存在但没有启用用户，启动失败并提示使用离线恢复流程，绝不重新创建默认凭证。密码列只存 bcrypt cost 12 或更高代价哈希。初始用户绑定 `platform_admin` 并置 `must_change_password=true`；成功登录后 API 只允许访问改密、登出和当前用户信息，修改成功才清除此标记。后续每次迁移不得重置密码或重新启用用户。

Console 登录页提示使用首次部署文档中的初始账号；认证成功后立即进入强制改密页，不在网页、API 或审计日志回显初始密码。改密要求新密码至少 12 个字符，拒绝与当前密码相同；成功后撤销同一用户的其他 session。绝不将密码写入部署日志、容器日志、审计记录、浏览器 storage 或 API 错误。若管理员遗失密码，使用受控离线 CLI 生成一次性重置码并强制改密，不设公开密码重置接口。

#### 2.2 HTTP 会话

| API | 输入/行为 | 成功/错误语义 |
| --- | --- | --- |
| `POST /api/v1/auth/login` | JSON `{username,password}`；校验账号未禁用、失败次数和 bcrypt 哈希 | 成功生成 32 字节随机 session token；只存 SHA-256(token)，以 `HttpOnly; Secure; SameSite=Strict; Path=/` Cookie 返回；响应用户角色和 `must_change_password`。账号不存在/密码错误统一返回 401 |
| `GET /api/v1/auth/me` | Cookie 验证数据库 session 未撤销、未过期 | 返回当前 user、organization、roles、permissions、`must_change_password` |
| `POST /api/v1/auth/change-password` | 登录 Cookie + CSRF token + 新密码 | 事务更新哈希、清除改密标记、撤销旧 sessions，签发新 session |
| `POST /api/v1/auth/logout` | 撤销当前 session | 清 Cookie，幂等返回 204 |
| `GET/POST /api/v1/users` | 管理员分页查看/创建用户，创建时指定角色 | 创建后用户设置一次性随机密码；强制首次改密。列表不返回哈希 |
| `PATCH /api/v1/users/{id}` | 修改显示名、角色、启用状态 | 每项角色变更/禁用记 AuditRecord；不能禁用或删除最后一个启用的 `platform_admin` |
| `GET /api/v1/roles` | 返回内置角色和 permissions | 只读；首阶段不支持自定义角色编辑 |

Cookie session 默认空闲 30 分钟、绝对 12 小时；CSRF 使用独立随机 token，由 `/auth/me` 返回并由前端放入 `X-CSRF-Token`，所有状态变更 API 校验。登录按 username+来源地址限速：10 分钟 5 次失败后锁定该组合 15 分钟。参数由 Backend YAML 配置，可在管理部署中调整；处理密码时统一比较和返回错误以避免用户名枚举。登录失败次数、锁定时间和 session 期限是 YAML 可配置的有界默认值。

API 和 Agent 入口部署在同源 TLS 站点。Nginx 不传递可信用户角色；Backend middleware 从 session 重新加载用户和权限。所有写 API 从 context 取 `organization_id`，repository 函数必须显式接收它，不接受客户端传入 organization 作为授权依据。

#### 2.3 首阶段内置 RBAC 矩阵

五种内置角色及其精确 permission seed 见下表；不得另行实现一套只按角色名判断的 HTTP 授权逻辑。所有路由和 use-case 都校验 permission code。

服务端 permission 名称固定为 `users:read/write`、`endpoints:read/enroll/update/revoke`、`assets:read/content_read/approve`、`assessments:run`、`findings:read/triage`、`runtime:read/read_sensitive`、`policies:read/draft/publish_observe/publish_block/rollback`、`actions:issue/recover`、`audit:read`。此处斜线表示同一资源下分别注册的完整权限名，例如 `users:read`、`users:write`。路由 middleware 做粗粒度检查，use-case 再检查当前 Organization、资源归属和目标状态。导出/原文访问、Block 发布、Kill Switch 和凭证撤销都要写独立审计事件。

| 角色 | 允许权限（概览） | 明确禁止 |
| --- | --- | --- |
| `platform_admin` | 全部已注册权限：`users:read/write`、`endpoints:read/enroll/update/revoke`、`assets:read/content_read/approve`、`assessments:run`、`findings:read/triage`、`runtime:read/read_sensitive`、`policies:read/draft/publish_observe/publish_block/rollback`、`actions:issue/recover`、`audit:read` | 不能读取密码或已清除的 Secret；不能绕过审计 |
| `security_admin` | `endpoints:read`、`assets:read/content_read/approve`、`assessments:run`、`findings:read/triage`、`runtime:read/read_sensitive`、`policies:read/draft/publish_observe/publish_block/rollback`、`actions:issue/recover`、`audit:read` | 用户/角色管理、端点注册/升级/撤销 |
| `security_analyst` | `endpoints:read`、`assets:read/content_read`、`findings:read/triage`、`runtime:read/read_sensitive`、`policies:read`、`audit:read` | Assessments 发起、Block/Observe 发布、Kill Switch、用户/端点身份管理 |
| `endpoint_admin` | `endpoints:read/enroll/update/revoke`、`assets:read`、`findings:read`、`audit:read` | Skill 原文、敏感事件正文、Assessment 发起、策略发布、用户管理 |
| `viewer` | `endpoints:read`、`assets:read`、`findings:read`、`runtime:read`、`policies:read` | 原文、敏感字段、写操作、下载注册凭证、导出原文 |

首阶段每个用户只能绑定一个内置角色，角色权限由 migration 中固定 seed，不提供自定义角色或角色并集编辑，避免组合产生未经设计的权限。无显式权限即拒绝。敏感字段权限独立校验，列表可见不隐含原文权限。`platform_admin` 包含全部已注册权限，初始管理员可执行全平台管理；所有原文访问仍写入 AuditRecord。表中 `resource:a/b` 是 `resource:a` 与 `resource:b` 两个独立权限名的简写。

#### 2.4 最小数据库表

| 表 | 关键列与约束 |
| --- | --- |
| `organizations` | `id`、`name`、`created_at`；首阶段部署仅一条活动组织 |
| `bootstrap_state` | 单行 seed marker 和完成时间；禁止账号被删除后重新生成默认管理员 |
| `users` | `id`、`organization_id`、`username_normalized`（组织内唯一）、`password_hash`、`must_change_password`、`disabled_at` |
| `roles` / `permissions` / `user_roles` / `role_permissions` | seed 固定系统角色；首阶段每个用户仅绑定一个角色，`user_roles.user_id` 唯一；FK 和唯一约束防重复绑定 |
| `web_sessions` | `token_hash` 唯一、user/org FK、created/last_seen/expires/revoked、CSRF hash；过期 session 后台清理 |
| `audit_records` | actor、org、action、target type/id、时间、request id、脱敏后的 diff/结果；不记录密码、Cookie、原始 Skill 正文 |
| `enrollment_tokens` | token hash、组织、OS/设备组约束、过期时间、最大使用数（1）、消费时间、创建者、撤销时间 |

Session token、Enrollment token 和 Agent 设备令牌只保存不可逆摘要/身份标识；原始秘密只在签发/显示时出现一次。
