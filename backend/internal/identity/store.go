package identity

import (
	"context"
	"errors"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// Sentinel errors returned by Store implementations.
var (
	ErrNotFound      = errors.New("identity: not found")
	ErrUsernameTaken = errors.New("identity: username already taken")
	ErrAlreadySeeded = errors.New("identity: organization already seeded")

	ErrRoleNameTaken     = errors.New("identity: role name already taken")
	ErrBuiltinRole       = errors.New("identity: built-in role is immutable")
	ErrRoleInUse         = errors.New("identity: role still has assigned users")
	ErrInvalidPermission = errors.New("identity: unknown permission code")
)

// Store is the persistence port consumed by the identity use cases and the
// HTTP transport. Every method receives an explicit organization ID; a query
// must never rely on client-supplied authorization to choose the scope.
// Implementations live in storage/postgres (production) and storage/memstore
// (tests and local development).
type Store interface {
	// Bootstrap seeds the single Organization, built-in roles and the initial
	// admin on an empty database. It must be idempotent and never re-create
	// the default credentials once seeded.
	IsBootstrapped(ctx context.Context) (bool, error)
	Bootstrap(ctx context.Context, org Organization, roles []Role, admin CreateUser) error

	// Users
	GetUserByUsername(ctx context.Context, orgID, username string) (User, error)
	GetUser(ctx context.Context, orgID, userID string) (User, error)
	ListUsers(ctx context.Context, orgID, cursor string, limit int) ([]User, string, error)
	// ListUsersPage returns one filtered, offset-paged slice of users plus the
	// filtered total and organization-wide summary counts.
	ListUsersPage(ctx context.Context, orgID string, filter UserListFilter, page, pageSize int) ([]User, int, UserListSummary, error)
	CreateUser(ctx context.Context, orgID string, input CreateUser) (User, error)
	UpdateUser(ctx context.Context, orgID, userID string, patch UserPatch) (User, error)
	SetPassword(ctx context.Context, orgID, userID, passwordHash string, mustChange bool) error
	// ResetPasswordByUsername sets a new hash for an account by username
	// (offline recovery) and returns the user id.
	ResetPasswordByUsername(ctx context.Context, orgID, username, passwordHash string, mustChange bool) (string, error)
	CountEnabledUsersWithRole(ctx context.Context, orgID, role string) (int, error)

	// Sessions
	CreateSession(ctx context.Context, s Session) error
	GetSession(ctx context.Context, tokenHash string) (Session, error)
	RevokeSession(ctx context.Context, tokenHash string) error
	RevokeUserSessions(ctx context.Context, orgID, userID string) error
	TouchSession(ctx context.Context, tokenHash string, lastSeen time.Time) error
	SetSessionCSRF(ctx context.Context, tokenHash, csrfHash string) error

	// OpenAPI 密钥。除 AuthenticateOpenAPIKey 外，所有查询都必须带
	// organization_id；key_id 全局唯一，因此鉴权查询不按组织限定。
	CreateOpenAPIKey(ctx context.Context, orgID string, input CreateOpenAPIKey) (OpenAPIKey, error)
	ListOpenAPIKeys(ctx context.Context, orgID, cursor string, limit int) ([]OpenAPIKey, string, error)
	GetOpenAPIKey(ctx context.Context, orgID, id string) (OpenAPIKey, error)
	UpdateOpenAPIKey(ctx context.Context, orgID, id string, patch OpenAPIKeyPatch) (OpenAPIKey, error)
	DeleteOpenAPIKey(ctx context.Context, orgID, id string) error
	// AuthenticateOpenAPIKey 解析 axo_ 密钥，按 key_id 查询并以常量时间比较
	// secret 摘要，然后拒绝禁用或过期密钥。任何失败都返回 ErrInvalidOpenAPIKey。
	AuthenticateOpenAPIKey(ctx context.Context, raw string) (OpenAPIKey, error)
	// TouchOpenAPIKey 尽力更新 last_used_at；失败不应影响请求。
	TouchOpenAPIKey(ctx context.Context, id string, at time.Time) error

	// Organization
	GetOrganization(ctx context.Context) (Organization, error)

	// Roles
	// ListRolesPage returns one offset-paged slice of roles plus the
	// organization-wide role count.
	ListRolesPage(ctx context.Context, orgID string, page, pageSize int) ([]Role, int, error)
	GetRole(ctx context.Context, orgID, roleID string) (Role, error)
	RoleExists(ctx context.Context, orgID, name string) (bool, error)
	PermissionsForRole(ctx context.Context, orgID, name string) ([]string, error)
	CreateRole(ctx context.Context, orgID string, input RoleInput) (Role, error)
	UpdateRole(ctx context.Context, orgID, roleID string, patch RolePatch) (Role, error)
	DeleteRole(ctx context.Context, orgID, roleID string) error
	// SyncBuiltinRoles makes every organization's built-in roles match the
	// code-defined seed. Custom roles are never touched.
	SyncBuiltinRoles(ctx context.Context, roles []Role) error

	// Audit. Listing is newest-first; Summary covers the time range only so
	// the console can present per-operator activity alongside filtered rows.
	AppendAudit(ctx context.Context, orgID string, rec audit.Record) error
	ListAuditRecords(ctx context.Context, orgID string, filter audit.Filter) ([]audit.Record, string, error)
	SummarizeAudit(ctx context.Context, orgID string, since, until *time.Time) (audit.Summary, error)
}
