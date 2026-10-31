package httptransport

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// Options carries the dependencies and bounded session/auth parameters the
// HTTP layer needs. The app package maps config.Config into it.
type Options struct {
	Logger              *slog.Logger
	Identity            identity.Store
	Inventory           inventory.Store
	Assets              inventory.AssetStore
	CA                  *identity.CA
	SessionIdle         time.Duration
	SessionAbsolute     time.Duration
	EnrollmentTTL       time.Duration
	SkillUploadMaxBytes int64
	LoginMaxFailures    int
	LoginFailureWindow  time.Duration
	LoginLockDuration   time.Duration
}

type server struct {
	logger          *slog.Logger
	identity        identity.Store
	inventory       inventory.Store
	assets          inventory.AssetStore
	ca              *identity.CA
	sessionIdle     time.Duration
	sessionAbsolute time.Duration
	enrollmentTTL   time.Duration
	skillUploadMax  int64
	limiter         *loginRateLimiter
}

// NewRouter assembles the HTTP routes and middleware.
func NewRouter(opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &server{
		logger:          logger,
		identity:        opts.Identity,
		inventory:       opts.Inventory,
		assets:          opts.Assets,
		ca:              opts.CA,
		sessionIdle:     opts.SessionIdle,
		sessionAbsolute: opts.SessionAbsolute,
		enrollmentTTL:   opts.EnrollmentTTL,
		skillUploadMax:  opts.SkillUploadMaxBytes,
		limiter:         newLoginRateLimiter(opts.LoginMaxFailures, opts.LoginFailureWindow, opts.LoginLockDuration),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health)
	mux.HandleFunc("GET /api/v1/health", health)

	// Public.
	mux.Handle("POST /api/v1/auth/login", s.requestID(http.HandlerFunc(s.handleLogin)))

	// Authenticated, no specific permission (gated by forced password change).
	mux.Handle("POST /api/v1/auth/logout", s.wrap(s.handleLogout, ""))
	mux.Handle("GET /api/v1/auth/me", s.wrap(s.handleMe, ""))
	mux.Handle("POST /api/v1/auth/change-password", s.wrap(s.handleChangePassword, ""))

	// Users and roles.
	mux.Handle("GET /api/v1/users", s.wrap(s.handleListUsers, identity.PermUsersRead))
	mux.Handle("POST /api/v1/users", s.wrap(s.handleCreateUser, identity.PermUsersWrite))
	mux.Handle("GET /api/v1/users/{id}", s.wrap(s.handleGetUser, identity.PermUsersRead))
	mux.Handle("PATCH /api/v1/users/{id}", s.wrap(s.handleUpdateUser, identity.PermUsersWrite))
	mux.Handle("GET /api/v1/roles", s.wrap(s.handleListRoles, identity.PermUsersRead))

	// Endpoints and groups.
	mux.Handle("GET /api/v1/endpoints", s.wrap(s.handleListEndpoints, identity.PermEndpointsRead))
	mux.Handle("GET /api/v1/endpoints/{id}", s.wrap(s.handleGetEndpoint, identity.PermEndpointsRead))
	mux.Handle("GET /api/v1/endpoint-groups", s.wrap(s.handleListEndpointGroups, identity.PermEndpointsRead))
	mux.Handle("POST /api/v1/endpoint-groups", s.wrap(s.handleCreateEndpointGroup, identity.PermEndpointsUpdate))
	mux.Handle("PATCH /api/v1/endpoint-groups/{id}", s.wrap(s.handleUpdateEndpointGroup, identity.PermEndpointsUpdate))

	// Enrollment and agent releases.
	mux.Handle("POST /api/v1/enrollment-tokens", s.wrap(s.handleCreateEnrollmentToken, identity.PermEndpointsEnroll))
	mux.Handle("GET /api/v1/agent-releases", s.wrap(s.handleListAgentReleases, identity.PermEndpointsRead))
	mux.Handle("GET /api/v1/agent-releases/{version}/{os}/{arch}", s.wrap(s.handleGetAgentRelease, identity.PermEndpointsRead))
	// Agent-facing enrollment is authenticated by the one-time code header, not
	// a web session.
	mux.Handle("POST /api/v1/agent/enroll", s.requestID(http.HandlerFunc(s.handleEnrollAgent)))
	mux.Handle("PUT /api/v1/agent/skill-contents/{sha256}", s.requestID(http.HandlerFunc(s.handleUploadSkillContent)))

	// Assets.
	mux.Handle("GET /api/v1/assets", s.wrap(s.handleListAssets, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/assets/{id}", s.wrap(s.handleGetAsset, identity.PermAssetsRead))
	mux.Handle("PATCH /api/v1/assets/{id}/approval", s.wrap(s.handleApproveAsset, identity.PermAssetsApprove))
	mux.Handle("GET /api/v1/assets/{id}/content", s.wrap(s.handleGetAssetContent, identity.PermAssetsContentRead))

	return mux
}

// wrap applies, from the inside out: permission check, CSRF, authentication,
// and request ID.
func (s *server) wrap(next http.HandlerFunc, perm string) http.Handler {
	var h http.Handler = next
	if perm != "" {
		h = s.requirePermission(perm, h)
	}
	h = s.csrfProtect(h)
	h = s.authenticate(h)
	h = s.requestID(h)
	return h
}

type healthResponse struct {
	Service string `json:"service"`
	Status  string `json:"status"`
}

func health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(healthResponse{Service: "axivow-backend", Status: "ok"})
}
