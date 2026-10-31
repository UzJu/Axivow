package identity

import "time"

// User is the account domain object. PasswordHash is never serialized to API
// responses; the transport layer maps to the OpenAPI User schema.
type User struct {
	ID                 string
	OrganizationID     string
	Username           string
	DisplayName        string
	PasswordHash       string
	Role               string
	MustChangePassword bool
	Disabled           bool
	LastLoginAt        *time.Time
	CreatedAt          time.Time
}

// CreateUser is the input for creating a user. The one-time initial password
// is hashed before it reaches the store.
type CreateUser struct {
	Username           string
	DisplayName        string
	Role               string
	PasswordHash       string
	MustChangePassword bool
}

// UserPatch carries optional user mutations. Nil pointers mean "unchanged".
type UserPatch struct {
	DisplayName *string
	Role        *string
	Disabled    *bool
}

// Organization is the tenant boundary. Phase 1 initializes a single
// organization per deployment, but every query is still scoped by it.
type Organization struct {
	ID   string
	Name string
}

// Role is a built-in role and its permission set.
type Role struct {
	Name        string
	DisplayName string
	Permissions []string
}

// Session is a web session. TokenHash is the SHA-256 of the raw cookie token;
// the raw token is never persisted.
type Session struct {
	TokenHash   string
	UserID      string
	OrgID       string
	CSRFHash    string
	CreatedAt   time.Time
	LastSeenAt  time.Time
	ExpiresAt   time.Time
	IdleTimeout time.Duration
	Revoked     bool
}

// IsExpired reports whether the session exceeded its absolute lifetime.
func (s Session) IsExpired(now time.Time) bool {
	return now.After(s.ExpiresAt)
}

// IsIdle reports whether the session exceeded its idle timeout.
func (s Session) IsIdle(now time.Time) bool {
	if s.IdleTimeout <= 0 {
		return false
	}
	return now.Sub(s.LastSeenAt) > s.IdleTimeout
}

// IsActive reports whether the session is usable at now.
func (s Session) IsActive(now time.Time) bool {
	return !s.Revoked && !s.IsExpired(now) && !s.IsIdle(now)
}
