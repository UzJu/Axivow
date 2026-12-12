package httptransport

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/audit"
	gatewayadmin "github.com/UzJu/Axivow/backend/internal/gateway/admin"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/policy"
	"github.com/UzJu/Axivow/backend/internal/productversion"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/internal/uninstallauth"
)

// Options carries the dependencies and bounded session/auth parameters the
// HTTP layer needs. The app package maps config.Config into it.
type Options struct {
	SandboxConfigured  bool
	Sandboxes          SandboxAPI
	SkillRunnerStatus  SkillRunnerStatus
	SandboxRuncEnabled bool
	ModelManager       *modelprovider.Manager
	Models             *modelprovider.Service
	// ModelTests persists the latest reachability result per profile.
	ModelTests  ModelTestStore
	Logger      *slog.Logger
	Identity    identity.Store
	Inventory   inventory.Store
	Assets      inventory.AssetStore
	ModelUsage  inventory.ModelUsageStore
	ModelEgress inventory.ModelEgressStore
	Policies    policy.Store
	Actions     *runtime.ActionService
	Runtime     runtime.Store
	Judgments   judgment.Store
	Assessments assessment.Store
	// Rollouts is the Agent upgrade rollout service; nil disables the
	// /api/v1/agent-rollouts routes.
	Rollouts rolloutAPI
	Ledger   audit.LedgerStore
	// AuditIntegrity reports the latest scheduled audit chain check. It is
	// process-local and starts as unknown after a restart.
	AuditIntegrity audit.IntegrityReporter
	// AuditExportDir enables asynchronous signed audit exports and bounds the
	// download endpoint to files inside this directory. Empty disables them.
	AuditExportDir             string
	SessionIdle                time.Duration
	SessionAbsolute            time.Duration
	EnrollmentTTL              time.Duration
	SkillUploadMaxBytes        int64
	AgentReleasesDir           string
	AgentReleasesPublicKeyPath string
	// AgentUploadsDir receives release bundles published from the console.
	// Empty writes into AgentReleasesDir when that directory is writable.
	AgentUploadsDir string
	// InstallKeys persists the organization's reusable install key.
	InstallKeys InstallKeyStore
	// InstallKeySecretPath is the 32-byte AES key file used to encrypt the
	// displayable install key. A missing file is created; empty disables the
	// install-settings endpoint.
	InstallKeySecretPath string
	// AgentCommandTTL 是人工升级 action 的 expires_at 偏移，与 Agent gRPC
	// 下发控制命令共用 agent.command_ttl；零值按 1h 处理。
	AgentCommandTTL time.Duration
	GatewayAdmin    http.Handler
	// GatewayPolicySync refreshes the in-process gateway DLP rules after a
	// sensitive-data policy publish. It must not publish a bundle: the console
	// reports the pending change and an operator with gateway:write publishes
	// it, matching the existing "save draft, publish explicitly" model.
	GatewayPolicySync  func(ctx context.Context) error
	PolicySigner       *identity.PolicySigner
	InstallerAgentPort int
	InstallerGRPCPort  int
	// InstallerGRPCTLS reports that Agents must use TLS for the gRPC control
	// stream: either the backend listener serves TLS, or a load balancer in
	// front of it terminates TLS (installer.external_grpc_tls).
	InstallerGRPCTLS   bool
	LoginMaxFailures   int
	LoginFailureWindow time.Duration
	LoginLockDuration  time.Duration
	// TLSEnabled marks session cookies Secure; false only for local plain-HTTP dev.
	TLSEnabled bool
	// CaptureOriginal asks the Agent to upload truncated plaintext samples via
	// the next published sensitive-data policy.
	CaptureOriginal bool
	// SandboxEvalRevision 参与沙箱策略修订；空值按 "1" 处理。
	SandboxEvalRevision string
	// AutoEnqueuer 在 Skill 内容上传后触发自动评估；nil 表示关闭。
	AutoEnqueuer assessment.AutoEnqueuer
	// AutoDetectors 是上传触发自动评估的快速阶段检测器（ai|static）；空值
	// 按 [ai] 处理。只含 static 时不需要模型配置。
	AutoDetectors []string
	// AutoModelProfile 是上传触发自动评估使用的模型 Profile；空值使用
	// models.default_profile。
	AutoModelProfile string

	LocalUninstallTrustedTLSProxyIPs []netip.Addr
}

type channelCatalog interface {
	Channels(context.Context, string, string, map[string]bool) []productversion.Channel
}

type server struct {
	sandboxConfigured  bool
	sandboxes          SandboxAPI
	skillRunnerStatus  SkillRunnerStatus
	sandboxRuncEnabled bool
	modelManager       *modelprovider.Manager
	models             *modelprovider.Service
	modelTests         ModelTestStore
	// modelTestCancels maps an in-flight profile test to its cancel function so
	// the console can stop work that a disconnected client cannot cancel
	// through a reverse proxy.
	modelTestCancels           sync.Map
	logger                     *slog.Logger
	identity                   identity.Store
	inventory                  inventory.Store
	assets                     inventory.AssetStore
	modelUsage                 inventory.ModelUsageStore
	modelEgress                inventory.ModelEgressStore
	policies                   policy.Store
	actions                    *runtime.ActionService
	runtime                    runtime.Store
	productVersions            channelCatalog
	judgments                  judgment.Store
	assessments                assessment.Store
	rollouts                   rolloutAPI
	ledger                     audit.LedgerStore
	auditIntegrity             audit.IntegrityReporter
	auditExportDir             string
	sessionIdle                time.Duration
	sessionAbsolute            time.Duration
	enrollmentTTL              time.Duration
	skillUploadMax             int64
	agentReleasesDir           string
	agentUploadsDir            string
	agentReleasesPublicKeyPath string
	installKeys                InstallKeyStore
	installKeySecret           []byte
	agentCommandTTL            time.Duration
	policySigner               *identity.PolicySigner
	installerAgentPort         int
	installerGRPCPort          int
	installerGRPCTLS           bool
	secureCookies              bool
	captureOriginal            bool
	sandboxEvalRevision        string
	autoEnqueuer               assessment.AutoEnqueuer
	autoDetectors              []string
	autoModelProfile           string
	gatewayPolicySync          func(context.Context) error
	limiter                    *loginRateLimiter

	localUninstallTrustedTLSProxyIPs []netip.Addr
}

// gatewayBodyReadPath reports whether a console gateway GET returns captured
// plaintext request/response bodies. Those reads require gateway:body_read,
// which is stricter than the gateway:read used by metadata views.
func gatewayBodyReadPath(path string) bool {
	if strings.HasPrefix(path, "/api/v1/gateway/request-logs/") {
		// The metadata endpoint reports availability only; it never returns
		// captured plaintext.
		return !strings.HasSuffix(path, "/metadata")
	}
	return strings.HasPrefix(path, "/api/v1/gateway/traces/") && strings.HasSuffix(path, "/content")
}

// gatewayRoutePermission maps a console gateway request to its permission:
// reads of captured bodies need gateway:body_read, other reads gateway:read and
// mutations gateway:write.
func gatewayRoutePermission(method, path string) string {
	if method != http.MethodGet && method != http.MethodHead {
		return identity.PermGatewayWrite
	}
	if gatewayBodyReadPath(path) {
		return identity.PermGatewayBodyRead
	}
	return identity.PermGatewayRead
}

// withGatewayActorHeaders forwards the authenticated principal to the gateway
// admin handler through internal actor headers. The headers are rewritten on
// every request, so a client-supplied value is always replaced, and removed
// when no principal is present. Console sessions are attributed as users;
// OpenAPI keys as api_key actors. They exist only between this router and the
// in-process gateway admin handler; the gateway never forwards them to the data
// plane or upstream providers.
func withGatewayActorHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		switch {
		case ok && p.APIKey != nil:
			r.Header.Set(gatewayadmin.ActorTypeHeader, gatewayadmin.ActorKindAPIKey)
			r.Header.Set(gatewayadmin.ActorIDHeader, p.APIKey.ID)
			if p.APIKey.Name != "" {
				r.Header.Set(gatewayadmin.ActorNameHeader, p.APIKey.Name)
			} else {
				r.Header.Del(gatewayadmin.ActorNameHeader)
			}
		case ok && p.User.ID != "":
			r.Header.Set(gatewayadmin.ActorTypeHeader, gatewayadmin.ActorKindUser)
			r.Header.Set(gatewayadmin.ActorIDHeader, p.User.ID)
			if p.User.Username != "" {
				r.Header.Set(gatewayadmin.ActorNameHeader, p.User.Username)
			} else {
				r.Header.Del(gatewayadmin.ActorNameHeader)
			}
		default:
			r.Header.Del(gatewayadmin.ActorTypeHeader)
			r.Header.Del(gatewayadmin.ActorIDHeader)
			r.Header.Del(gatewayadmin.ActorNameHeader)
		}
		next.ServeHTTP(w, r)
	})
}

// NewRouter assembles the HTTP routes and middleware.
func NewRouter(opts Options) http.Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &server{
		sandboxConfigured:          opts.SandboxConfigured,
		sandboxes:                  opts.Sandboxes,
		skillRunnerStatus:          opts.SkillRunnerStatus,
		sandboxRuncEnabled:         opts.SandboxRuncEnabled,
		modelManager:               opts.ModelManager,
		models:                     opts.Models,
		modelTests:                 opts.ModelTests,
		logger:                     logger,
		identity:                   opts.Identity,
		inventory:                  opts.Inventory,
		assets:                     opts.Assets,
		modelUsage:                 opts.ModelUsage,
		modelEgress:                opts.ModelEgress,
		policies:                   opts.Policies,
		actions:                    opts.Actions,
		runtime:                    opts.Runtime,
		productVersions:            productversion.NewCatalog(),
		judgments:                  opts.Judgments,
		assessments:                opts.Assessments,
		rollouts:                   opts.Rollouts,
		ledger:                     opts.Ledger,
		auditIntegrity:             opts.AuditIntegrity,
		auditExportDir:             opts.AuditExportDir,
		sessionIdle:                opts.SessionIdle,
		sessionAbsolute:            opts.SessionAbsolute,
		enrollmentTTL:              opts.EnrollmentTTL,
		skillUploadMax:             opts.SkillUploadMaxBytes,
		agentReleasesDir:           opts.AgentReleasesDir,
		agentUploadsDir:            opts.AgentUploadsDir,
		agentReleasesPublicKeyPath: opts.AgentReleasesPublicKeyPath,
		installKeys:                opts.InstallKeys,
		agentCommandTTL:            opts.AgentCommandTTL,
		policySigner:               opts.PolicySigner,
		installerAgentPort:         opts.InstallerAgentPort,
		installerGRPCPort:          opts.InstallerGRPCPort,
		installerGRPCTLS:           opts.InstallerGRPCTLS,
		secureCookies:              opts.TLSEnabled,
		captureOriginal:            opts.CaptureOriginal,
		sandboxEvalRevision:        opts.SandboxEvalRevision,
		autoEnqueuer:               opts.AutoEnqueuer,
		autoDetectors:              append([]string(nil), opts.AutoDetectors...),
		autoModelProfile:           opts.AutoModelProfile,
		gatewayPolicySync:          opts.GatewayPolicySync,
		limiter:                    newLoginRateLimiter(opts.LoginMaxFailures, opts.LoginFailureWindow, opts.LoginLockDuration),

		localUninstallTrustedTLSProxyIPs: append([]netip.Addr(nil), opts.LocalUninstallTrustedTLSProxyIPs...),
	}
	if opts.InstallKeySecretPath != "" {
		secret, err := identity.LoadOrCreateInstallKeySecret(opts.InstallKeySecretPath)
		if err != nil {
			logger.Error("安装密钥封装密钥不可用，安装配置接口将返回 503", "error", err)
		} else {
			s.installKeySecret = secret
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", health)
	mux.HandleFunc("GET /api/v1/health", health)
	if opts.GatewayAdmin != nil {
		// The gateway fetches signed bundles with its own bearer token; the
		// admin handler verifies it. Everything else is console-authenticated.
		mux.Handle("/api/v1/gateway/bundles", opts.GatewayAdmin)
		mux.Handle("/api/v1/gateway/ingest/traces", opts.GatewayAdmin)
		mux.Handle("/api/v1/gateway/ingest/events", opts.GatewayAdmin)
		mux.Handle("/api/v1/gateway/ingest/audit", opts.GatewayAdmin)
		mux.Handle("/api/v1/gateway/ingest/request-log", opts.GatewayAdmin)
		mux.Handle("/api/v1/gateway/heartbeat", opts.GatewayAdmin)
		mux.Handle("/api/v1/gateway/internal/credentials/", opts.GatewayAdmin)
		mux.Handle("/api/v1/gateway/", s.wrapComputed(func(w http.ResponseWriter, r *http.Request) {
			withGatewayActorHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				opts.GatewayAdmin.ServeHTTP(w, r)
			})).ServeHTTP(w, r)
		}, func(r *http.Request) string {
			return gatewayRoutePermission(r.Method, r.URL.Path)
		}))
	}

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
	mux.Handle("POST /api/v1/roles", s.wrap(s.handleCreateRole, identity.PermRolesWrite))
	mux.Handle("PATCH /api/v1/roles/{id}", s.wrap(s.handleUpdateRole, identity.PermRolesWrite))
	mux.Handle("DELETE /api/v1/roles/{id}", s.wrap(s.handleDeleteRole, identity.PermRolesWrite))

	// Endpoints and groups.
	mux.Handle("GET /api/v1/endpoints", s.wrap(s.handleListEndpoints, identity.PermEndpointsRead))
	mux.Handle("GET /api/v1/endpoints/inventory-summary", s.wrap(s.handleEndpointInventorySummary, identity.PermEndpointsRead))
	mux.Handle("GET /api/v1/endpoints/{id}", s.wrap(s.handleGetEndpoint, identity.PermEndpointsRead))
	mux.Handle("PATCH /api/v1/endpoints/{id}", s.wrap(s.handleUpdateEndpoint, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/endpoints/department-assignments", s.wrap(s.handleBulkAssignDepartments, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/endpoints/owner-assignments", s.wrap(s.handleBulkAssignOwners, identity.PermEndpointsUpdate))
	mux.Handle("GET /api/v1/endpoints/{id}/inventory", s.wrap(s.handleGetEndpointInventory, identity.PermEndpointsRead))
	mux.Handle("POST /api/v1/endpoints/{id}/upgrade-jobs", s.wrap(s.handleCreateUpgradeJob, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/endpoints/{id}/scan-jobs", s.wrap(s.handleCreateScanJob, identity.PermEndpointsUpdate))
	mux.Handle("POST /api/v1/endpoints/{id}/uninstall-jobs", s.wrap(s.handleCreateUninstallJob, identity.PermEndpointsRevoke))
	mux.Handle("GET /api/v1/endpoints/{id}/uninstall-jobs/{action}/verification", s.wrap(s.handleUninstallVerification, identity.PermEndpointsRevoke))
	mux.Handle("POST /api/v1/endpoints/{id}/uninstall-jobs/{action}/verification", s.wrap(s.handleUninstallVerification, identity.PermEndpointsRevoke))
	mux.Handle("POST /api/v1/endpoints/{id}/uninstall-jobs/{action}/revoke", s.wrap(s.handleRevokeUninstallCredential, identity.PermEndpointsRevoke))
	mux.Handle("POST /api/v1/endpoints/{id}/revoke", s.wrap(s.handleRevokeEndpoint, identity.PermEndpointsRevoke))
	mux.Handle("DELETE /api/v1/endpoints/{id}", s.wrap(s.handleDeleteEndpoint, identity.PermEndpointsDelete))
	mux.Handle("GET /api/v1/endpoint-groups", s.wrap(s.handleListEndpointGroups, identity.PermEndpointsRead))
	mux.Handle("POST /api/v1/endpoint-groups", s.wrap(s.handleCreateEndpointGroup, identity.PermEndpointsUpdate))
	mux.Handle("PATCH /api/v1/endpoint-groups/{id}", s.wrap(s.handleUpdateEndpointGroup, identity.PermEndpointsUpdate))

	// Organization directory (department tree) and endpoint ownership.
	mux.Handle("GET /api/v1/departments", s.wrap(s.handleListDepartments, identity.PermEndpointsRead))
	mux.Handle("GET /api/v1/departments/{id}", s.wrap(s.handleGetDepartment, identity.PermEndpointsRead))
	mux.Handle("POST /api/v1/departments", s.wrap(s.handleCreateDepartment, identity.PermEndpointsUpdate))
	mux.Handle("PATCH /api/v1/departments/{id}", s.wrap(s.handleUpdateDepartment, identity.PermEndpointsUpdate))
	mux.Handle("DELETE /api/v1/departments/{id}", s.wrap(s.handleDeleteDepartment, identity.PermEndpointsUpdate))

	// Enrollment and agent releases.
	mux.Handle("POST /api/v1/enrollment-tokens", s.wrap(s.handleCreateEnrollmentToken, identity.PermEndpointsEnroll))
	mux.Handle("GET /api/v1/install-settings", s.wrap(s.handleGetInstallSettings, identity.PermEndpointsEnroll))
	mux.Handle("POST /api/v1/install-keys/rotate", s.wrap(s.handleRotateInstallKey, identity.PermInstallKeysWrite))
	mux.Handle("POST /api/v1/install-keys/revoke", s.wrap(s.handleRevokeInstallKey, identity.PermInstallKeysWrite))
	// 安装器与制品为公开只读资源（签名产物），使一条命令安装不需要先登录；
	// 注册码仍是唯一秘密且只交互输入。
	mux.Handle("GET /api/v1/install/agent.sh", s.requestID(http.HandlerFunc(s.handleInstallScript)))
	mux.Handle("GET /api/v1/install/agent.ps1", s.requestID(http.HandlerFunc(s.handleInstallScriptPS1)))
	mux.Handle("GET /api/v1/install/uninstall-agent.ps1", s.requestID(http.HandlerFunc(s.handleUninstallScriptPS1)))
	mux.Handle("POST "+uninstallauth.Route, s.requestID(http.HandlerFunc(s.handleLocalUninstallAuthorization)))
	mux.Handle("GET /api/v1/agent-releases", s.requestID(http.HandlerFunc(s.handleListAgentReleases)))
	mux.Handle("POST /api/v1/agent-releases", s.wrap(s.handlePublishAgentReleases, identity.PermAgentReleasesWrite))
	mux.Handle("GET /api/v1/agent-releases/{version}/{os}/{arch}", s.requestID(http.HandlerFunc(s.handleGetAgentRelease)))
	// Agent-facing endpoints: enrollment is authenticated by the one-time code
	// header; Skill upload is authenticated by the per-Agent Bearer token. No
	// web session or client certificate is involved.
	mux.Handle("POST /api/v1/agent/enroll", s.requestID(http.HandlerFunc(s.handleEnrollAgent)))
	// Side-effect-free token check used by `axivow-agent verify` before the
	// installer decides to keep or replace an existing identity.
	mux.Handle("GET /api/v1/agent/auth-check", s.requestID(http.HandlerFunc(s.handleAgentAuthCheck)))
	mux.Handle("PUT /api/v1/agent/skill-contents/{sha256}", s.requestID(http.HandlerFunc(s.handleUploadSkillContent)))
	// Session risks are pulled by the Agent daemon for local sync blocking; the
	// installation token is the only scope input.
	mux.Handle("GET /api/v1/agent/session-risks", s.requestID(http.HandlerFunc(s.handleAgentSessionRisks)))

	// Agent upgrade rollouts (manual, wave-based; service optional).
	s.registerAgentRolloutRoutes(mux)

	// Assets.
	mux.Handle("GET /api/v1/assets", s.wrap(s.handleListAssets, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/inventory/stats", s.wrap(s.handleInventoryStats, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/inventory/products", s.wrap(s.handleListProducts, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/inventory/unattributed", s.wrap(s.handleListUnattributedAssets, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/assets/risk-summary", s.wrap(s.handleAssetRiskSummary, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/assets/{id}", s.wrap(s.handleGetAsset, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/assets/{id}/observations", s.wrap(s.handleListAssetObservations, identity.PermAssetsRead))
	mux.Handle("PATCH /api/v1/assets/{id}/approval", s.wrap(s.handleApproveAsset, identity.PermAssetsApprove))
	mux.Handle("GET /api/v1/assets/{id}/content", s.wrap(s.handleGetAssetContent, identity.PermAssetsContentRead))
	mux.Handle("GET /api/v1/assets/{id}/runtime-invocations", s.wrap(s.handleSkillRuntimeInvocations, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/mcp-servers", s.wrap(s.handleListMCPServers, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/mcp-servers/risk", s.wrap(s.handleListMCPServerRisks, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/mcp-servers/{id}/usage", s.wrap(s.handleListMCPUsage, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/mcp-servers/{id}/risk", s.wrap(s.handleGetMCPServerRisk, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/mcp-tools", s.wrap(s.handleListMCPTools, identity.PermAssetsRead))
	// MCP 工具定义按哈希审批。审批绑定 (asset, hash_kind, hash)，读取沿用
	// assets:read，写入沿用 assets:approve。
	mux.Handle("GET /api/v1/mcp-tools/definitions", s.wrap(s.handleListRuntimeToolDefinitions, identity.PermAssetsRead))
	mux.Handle("POST /api/v1/mcp-tools/definitions/approve", s.wrap(s.handleApproveMCPToolHash, identity.PermAssetsApprove))
	mux.Handle("POST /api/v1/mcp-tools/definitions/revoke", s.wrap(s.handleRevokeMCPToolHash, identity.PermAssetsApprove))
	mux.Handle("GET /api/v1/model-endpoints", s.wrap(s.handleListModelUsage, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/model-endpoints/addresses", s.wrap(s.handleListModelAddresses, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/model-endpoints/addresses/evidence", s.wrap(s.handleListModelAddressEvidence, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/model-endpoints/address-summary", s.wrap(s.handleModelAddressSummary, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/model-endpoints/egress-summary", s.wrap(s.handleEgressSummary, identity.PermAssetsRead))
	mux.Handle("GET /api/v1/model-endpoints/{key}/endpoints", s.wrap(s.handleListModelUsageObservations, identity.PermAssetsRead))

	mux.Handle("GET /api/v1/system/model-configuration", s.wrap(s.handleModelConfiguration, identity.PermModelsRead))
	mux.Handle("PUT /api/v1/system/model-configuration", s.wrap(s.handleSaveModelConfiguration, identity.PermModelsWrite))
	mux.Handle("GET /api/v1/system/model-profile-tests", s.wrap(s.handleListModelProfileTests, identity.PermModelsRead))
	mux.Handle("POST /api/v1/system/model-profiles/{id}/test", s.wrap(s.handleTestModelProfile, identity.PermModelsTest))
	mux.Handle("POST /api/v1/system/model-profiles/{id}/test/cancel", s.wrap(s.handleCancelModelTest, identity.PermModelsTest))
	mux.Handle("PUT /api/v1/model-configuration", s.wrap(s.handleSaveModelConfiguration, identity.PermModelsWrite))
	mux.Handle("GET /api/v1/model-configuration", s.wrap(s.handleModelConfiguration, identity.PermModelsRead))
	mux.Handle("GET /api/v1/model-profile-tests", s.wrap(s.handleListModelProfileTests, identity.PermModelsRead))
	mux.Handle("POST /api/v1/model-profiles/{id}/test", s.wrap(s.handleTestModelProfile, identity.PermModelsTest))
	mux.Handle("POST /api/v1/model-profiles/{id}/test/cancel", s.wrap(s.handleCancelModelTest, identity.PermModelsTest))

	// Reference catalogs for forms that must reference configured resources.
	// references:read is intentionally separate from the managing permissions so
	// policy/tool/audit writers can render pickers without models:read or
	// users:read.
	mux.Handle("GET /api/v1/references/model-profiles", s.wrap(s.handleListModelProfileReferences, identity.PermReferencesRead))
	mux.Handle("GET /api/v1/references/model-profiles/{id}/usages", s.wrap(s.handleModelProfileUsages, identity.PermReferencesRead))
	mux.Handle("GET /api/v1/references/users", s.wrap(s.handleListUserReferences, identity.PermReferencesRead))
	mux.Handle("GET /api/v1/references/agents", s.wrap(s.handleListAgentReferences, identity.PermReferencesRead))
	mux.Handle("GET /api/v1/references/endpoints", s.wrap(s.handleListEndpointReferences, identity.PermReferencesRead))

	// Policies.
	mux.Handle("GET /api/v1/policies", s.wrap(s.handleListPolicies, identity.PermPoliciesRead))
	mux.Handle("POST /api/v1/policies", s.wrap(s.handleCreatePolicy, identity.PermPoliciesDraft))
	mux.Handle("GET /api/v1/policies/{id}", s.wrap(s.handleGetPolicy, identity.PermPoliciesRead))
	mux.Handle("PUT /api/v1/policies/{id}/revisions/{revision}", s.wrap(s.handlePutPolicyRevision, identity.PermPoliciesDraft))
	mux.Handle("POST /api/v1/policies/{id}/publish", s.wrap(s.handlePublishPolicy, ""))
	mux.Handle("POST /api/v1/policies/{id}/rollback", s.wrap(s.handleRollbackPolicy, identity.PermPoliciesRollback))

	// Sensitive data protection (DLP detectors and rules).
	mux.Handle("GET /api/v1/sensitive-protection", s.wrap(s.handleGetSensitiveProtection, identity.PermPoliciesRead))
	mux.Handle("PUT /api/v1/sensitive-protection", s.wrap(s.handleSaveSensitiveProtection, identity.PermPoliciesDraft))
	mux.Handle("POST /api/v1/sensitive-protection/publish", s.wrap(s.handlePublishSensitiveProtection, ""))
	mux.Handle("POST /api/v1/sensitive-protection/validate", s.wrap(s.handleValidateSensitivePattern, identity.PermPoliciesRead))
	mux.Handle("GET /api/v1/sensitive-events", s.wrap(s.handleListSensitiveEvents, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sensitive-events/summary", s.wrap(s.handleSensitiveEventSummary, identity.PermRuntimeRead))
	mux.Handle("POST /api/v1/sensitive-events/{eventID}/reveal", s.wrap(s.handleRevealSensitiveOriginal, identity.PermDlpReveal))

	// Model endpoint egress policy (blocked/allowed model URLs per product).
	mux.Handle("GET /api/v1/egress-policy", s.wrap(s.handleGetEgressPolicy, identity.PermPoliciesRead))
	mux.Handle("PUT /api/v1/egress-policy", s.wrap(s.handleSaveEgressPolicy, identity.PermPoliciesDraft))
	mux.Handle("POST /api/v1/egress-policy/publish", s.wrap(s.handlePublishEgressPolicy, ""))
	mux.Handle("POST /api/v1/egress-policy/rollback", s.wrap(s.handleRollbackEgressPolicy, identity.PermPoliciesRollback))
	mux.Handle("POST /api/v1/egress-policy/validate", s.wrap(s.handleValidateEgressPolicy, identity.PermPoliciesRead))

	// Runtime judgment settings (organization-level AI adjudication switches).
	mux.Handle("GET /api/v1/runtime/judgment-settings", s.wrap(s.handleGetJudgmentSettings, identity.PermPoliciesRead))
	mux.Handle("PUT /api/v1/runtime/judgment-settings", s.wrap(s.handleSaveJudgmentSettings, identity.PermPoliciesDraft))
	mux.Handle("GET /api/v1/runtime/protection-settings", s.wrap(s.handleGetProtectionSettings, identity.PermPoliciesRead))
	mux.Handle("PUT /api/v1/runtime/protection-settings", s.wrap(s.handleSaveProtectionSettings, identity.PermPoliciesDraft))
	// Runtime alerts: deduplicated protection hits and their triage lifecycle.
	mux.Handle("GET /api/v1/runtime/alerts", s.wrap(s.handleListAlerts, identity.PermRuntimeRead))
	mux.Handle("POST /api/v1/runtime/alerts/{alertID}/triage", s.wrap(s.handleTriageAlert, identity.PermRuntimeTriage))
	mux.Handle("GET /api/v1/runtime/alerts/{alertID}/related-skills", s.wrap(s.handleAlertRelatedSkills, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/runtime/alerts/{alertID}/conversation", s.wrap(s.handleGetAlertConversation, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/runtime/alerts/{alertID}/detections", s.wrap(s.handleListAlertDetections, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/runtime/detection-rollouts", s.wrap(s.handleListDetectionRollouts, identity.PermPoliciesRead))
	mux.Handle("POST /api/v1/runtime/detection-rollouts", s.wrap(s.handleCreateDetectionRollout, identity.PermPoliciesDraft))
	mux.Handle("GET /api/v1/runtime/detection-campaigns", s.wrap(s.handleListDetectionCampaigns, identity.PermRuntimeJudgmentRead))
	mux.Handle("GET /api/v1/runtime/behavior-baselines", s.wrap(s.handleListBehaviorBaselines, identity.PermRuntimeJudgmentRead))
	mux.Handle("GET /api/v1/runtime/detection-feedback-candidates", s.wrap(s.handleDetectionFeedbackCandidates, identity.PermRuntimeJudgmentRead))
	mux.Handle("GET /api/v1/runtime/detection-findings", s.wrap(s.handleListDetectionFindings, identity.PermRuntimeJudgmentRead))
	mux.Handle("GET /api/v1/runtime/detection-findings/{detectionID}", s.wrap(s.handleGetDetectionFinding, identity.PermRuntimeJudgmentRead))
	mux.Handle("PATCH /api/v1/runtime/detection-findings/{detectionID}", s.wrap(s.handleTriageDetectionFinding, identity.PermRuntimeTriage))
	mux.Handle("GET /api/v1/runtime/alerts/{alertID}/judgments", s.wrap(s.handleListAlertJudgments, identity.PermRuntimeJudgmentRead))
	mux.Handle("POST /api/v1/runtime/alerts/{alertID}/judgments", s.wrap(s.handleRunAlertJudgment, identity.PermRuntimeJudgmentRun))
	mux.Handle("GET /api/v1/runtime/judgments/status", s.wrap(s.handleJudgmentStatus, identity.PermRuntimeJudgmentRead))
	mux.Handle("GET /api/v1/runtime/judgments/{judgmentID}", s.wrap(s.handleGetJudgment, identity.PermRuntimeJudgmentRead))
	mux.Handle("POST /api/v1/runtime/judgments/{judgmentID}/feedback", s.wrap(s.handleJudgmentFeedback, identity.PermRuntimeTriage))
	// Continuous session judgments and their risk summary.
	mux.Handle("GET /api/v1/runtime/sessions/{sessionID}/judgments", s.wrap(s.handleListSessionJudgments, identity.PermRuntimeJudgmentRead))
	// Bounded deterministic session memory for long-session judgment context.
	mux.Handle("GET /api/v1/runtime/sessions/{sessionID}/memory", s.wrap(s.handleGetSessionMemory, identity.PermRuntimeJudgmentRead))
	mux.Handle("GET /api/v1/runtime/sessions/{sessionID}/memory/versions", s.wrap(s.handleListSessionMemoryVersions, identity.PermRuntimeJudgmentRead))
	mux.Handle("POST /api/v1/runtime/sessions/{sessionID}/memory/rebuild", s.wrap(s.handleRebuildSessionMemory, identity.PermRuntimeJudgmentRun))

	// Runtime sessions and control actions.
	mux.Handle("GET /api/v1/sessions", s.wrap(s.handleListSessions, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/page", s.wrap(s.handleListSessionPage, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/summary", s.wrap(s.handleSessionSummary, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/new-count", s.wrap(s.handleNewSessionCount, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/tree", s.wrap(s.handleSessionTree, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/{id}/trace", s.wrap(s.handleGetSessionTrace, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/{id}/conversation", s.wrap(s.handleGetSessionConversation, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/{id}/events/{eventID}", s.wrap(s.handleGetSessionEvent, identity.PermRuntimeRead))
	mux.Handle("GET /api/v1/sessions/{id}/stream", s.wrap(s.handleSessionStream, identity.PermRuntimeRead))
	// Control action intents: authorization gate before any runnable action.
	// action exists. When the action service is not wired (older embeddings) the
	// legacy read/create routes stay available.
	if opts.Actions != nil {
		mux.Handle("GET /api/v1/actions", s.wrap(s.handleActionList, identity.PermActionsRead))
		mux.Handle("POST /api/v1/actions", s.wrap(s.handleActionCreate, identity.PermActionsIssue))
		mux.Handle("GET /api/v1/actions/{id}", s.wrap(s.handleActionGet, identity.PermActionsRead))
		mux.Handle("POST /api/v1/actions/{id}/cancel", s.wrap(s.handleActionCancel, identity.PermActionsCancel))
	} else {
		mux.Handle("GET /api/v1/actions", s.wrap(s.handleListActions, identity.PermActionsIssue))
	}
	mux.Handle("POST /api/v1/actions/kill-switch", s.wrap(s.handleIssueKillSwitch, identity.PermActionsIssue))
	mux.Handle("POST /api/v1/actions/{id}/recover", s.wrap(s.handleRecoverAction, identity.PermActionsRecover))
	mux.Handle("POST /api/v1/actions/skill-disposition", s.wrap(s.handleSkillDisposition, identity.PermActionsIssue))

	mux.Handle("POST /api/v1/assessments/{id}/cancel", s.wrap(s.handleCancelAssessment, identity.PermAssessmentsRun))

	// Audit.
	mux.Handle("GET /api/v1/audit", s.wrap(s.handleListAudit, identity.PermAuditRead))
	// Scheduled chain verification status (in-memory, reset to unknown on restart).
	mux.Handle("GET /api/v1/audit/integrity", s.wrap(s.handleAuditIntegrity, identity.PermAuditRead))
	// Append-only ledger: seq-paged events, range verification and a bounded
	// synchronous JSONL export. The legacy audit_records listing stays above.
	mux.Handle("GET /api/v1/audit/events", s.wrap(s.handleListAuditEvents, identity.PermAuditRead))
	mux.Handle("GET /api/v1/audit/verify", s.wrap(s.handleVerifyAudit, identity.PermAuditVerify))
	mux.Handle("POST /api/v1/audit/export", s.wrap(s.handleExportAudit, identity.PermAuditExport))
	// Signed checkpoints anchor the chain hash outside the row stream; legal
	// holds block retention pruning for matching events.
	mux.Handle("POST /api/v1/audit/checkpoints", s.wrap(s.handleCreateAuditCheckpoint, identity.PermAuditVerify))
	mux.Handle("GET /api/v1/audit/checkpoints", s.wrap(s.handleListAuditCheckpoints, identity.PermAuditRead))
	mux.Handle("GET /api/v1/audit/checkpoints/{seq}/verify", s.wrap(s.handleVerifyAuditCheckpoint, identity.PermAuditVerify))
	mux.Handle("POST /api/v1/audit/legal-holds", s.wrap(s.handleCreateAuditLegalHold, identity.PermAuditVerify))
	mux.Handle("GET /api/v1/audit/legal-holds", s.wrap(s.handleListAuditLegalHolds, identity.PermAuditVerify))
	mux.Handle("POST /api/v1/audit/legal-holds/{id}/release", s.wrap(s.handleReleaseAuditLegalHold, identity.PermAuditVerify))
	// Asynchronous signed exports; downloads stay inside audit.export_dir.
	mux.Handle("POST /api/v1/audit/export-jobs", s.wrap(s.handleCreateAuditExportJob, identity.PermAuditExport))
	mux.Handle("GET /api/v1/audit/export-jobs/{id}", s.wrap(s.handleGetAuditExportJob, identity.PermAuditRead))
	mux.Handle("GET /api/v1/audit/export-jobs/{id}/download", s.wrap(s.handleDownloadAuditExportJob, identity.PermAuditRead))

	// 系统管理 → OpenAPI 密钥。只有 platform_admin 持有对应权限码。
	mux.Handle("GET /api/v1/openapi-keys", s.wrap(s.handleListOpenAPIKeys, identity.PermOpenAPIKeysRead))
	mux.Handle("POST /api/v1/openapi-keys", s.wrap(s.handleCreateOpenAPIKey, identity.PermOpenAPIKeysWrite))
	mux.Handle("GET /api/v1/openapi-keys/{id}", s.wrap(s.handleGetOpenAPIKey, identity.PermOpenAPIKeysRead))
	mux.Handle("PATCH /api/v1/openapi-keys/{id}", s.wrap(s.handleUpdateOpenAPIKey, identity.PermOpenAPIKeysWrite))
	mux.Handle("DELETE /api/v1/openapi-keys/{id}", s.wrap(s.handleDeleteOpenAPIKey, identity.PermOpenAPIKeysWrite))

	// Assessments and findings.
	mux.Handle("GET /api/v1/skill-assessments", s.wrap(s.handleSkillTasks, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/skill-assessments/{id}", s.wrap(s.handleSkillTask, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/skill-assessments/{id}/dispositions", s.wrap(s.handleTaskDispositions, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/skill-assessments/{id}/structure", s.wrap(s.handleSkillStructure, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/skill-assessments/{id}/sandbox", s.wrap(s.handleSkillSandboxEvidence, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/skill-assessments/{id}/ast", s.wrap(s.handleSkillASTView, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/assessment-assignees", s.wrap(s.handleAssessmentAssignees, identity.PermFindingsTriage))
	mux.Handle("GET /api/v1/assessment-readiness", s.wrap(s.handleAssessmentReadiness, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/assets/{id}/assessments", s.wrap(s.handleAssetAssessments, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/assessments", s.wrap(s.handleListAssessments, identity.PermFindingsRead))
	mux.Handle("POST /api/v1/assessments", s.wrap(s.handleCreateAssessment, identity.PermAssessmentsRun))
	mux.Handle("GET /api/v1/assessments/{id}", s.wrap(s.handleGetAssessment, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/findings", s.wrap(s.handleListFindings, identity.PermFindingsRead))
	mux.Handle("GET /api/v1/findings/{id}/trace", s.wrap(s.handleGetFindingTrace, identity.PermFindingsRead))
	mux.Handle("PATCH /api/v1/findings/{id}", s.wrap(s.handleTriageFinding, identity.PermFindingsTriage))

	// General sandbox runtime. Every handler re-checks organization ownership
	// through the Manager; the console never decides access locally.
	mux.Handle("GET /api/v1/sandboxes", s.wrap(s.handleListSandboxes, identity.PermSandboxesRead))
	mux.Handle("POST /api/v1/sandboxes", s.wrap(s.handleCreateSandbox, identity.PermSandboxesManage))
	mux.Handle("GET /api/v1/sandboxes/runtime-options", s.wrap(s.handleSandboxRuntimeOptions, identity.PermSandboxesRead))
	mux.Handle("GET /api/v1/sandboxes/{id}", s.wrap(s.handleGetSandbox, identity.PermSandboxesRead))
	mux.Handle("DELETE /api/v1/sandboxes/{id}", s.wrap(s.handleDeleteSandbox, identity.PermSandboxesManage))
	mux.Handle("POST /api/v1/sandboxes/{id}/exec", s.wrap(s.handleSandboxExec, identity.PermSandboxesExec))
	mux.Handle("POST /api/v1/sandboxes/{id}/stop", s.wrap(s.handleStopSandbox, identity.PermSandboxesManage))
	mux.Handle("POST /api/v1/sandboxes/{id}/start", s.wrap(s.handleStartSandbox, identity.PermSandboxesManage))
	mux.Handle("GET /api/v1/sandboxes/{id}/executions", s.wrap(s.handleSandboxExecutions, identity.PermSandboxesRead))
	mux.Handle("GET /api/v1/sandboxes/{id}/events", s.wrap(s.handleSandboxEvents, identity.PermSandboxesRead))
	mux.Handle("GET /api/v1/sandboxes/{id}/logs", s.wrap(s.handleSandboxLogs, identity.PermSandboxesRead))
	mux.Handle("GET /api/v1/sandboxes/{id}/network-events", s.wrap(s.handleSandboxNetworkEvents, identity.PermSandboxesRead))
	mux.Handle("GET /api/v1/sandboxes/{id}/files", s.wrap(s.handleSandboxFiles, identity.PermSandboxesRead))
	mux.Handle("GET /api/v1/sandboxes/{id}/files/content", s.wrap(s.handleReadSandboxFile, identity.PermSandboxesRead))
	mux.Handle("PUT /api/v1/sandboxes/{id}/files/content", s.wrap(s.handleWriteSandboxFile, identity.PermSandboxesManage))
	mux.Handle("GET /api/v1/sandbox-workers", s.wrap(s.handleSandboxWorkers, identity.PermSandboxWorkersRead))
	mux.Handle("GET /api/v1/sandbox-egress-policies", s.wrap(s.handleListSandboxEgressPolicies, identity.PermSandboxesRead))
	mux.Handle("POST /api/v1/sandbox-egress-policies", s.wrap(s.handleCreateSandboxEgressPolicy, identity.PermSandboxesManage))
	mux.Handle("PUT /api/v1/sandbox-egress-policies/{id}", s.wrap(s.handleUpdateSandboxEgressPolicy, identity.PermSandboxesManage))
	mux.Handle("DELETE /api/v1/sandbox-egress-policies/{id}", s.wrap(s.handleDeleteSandboxEgressPolicy, identity.PermSandboxesManage))

	// Organization-level automatic and sandbox assessment settings.
	mux.Handle("GET /api/v1/skill-assessment-settings", s.wrap(s.handleGetSkillAssessmentSettings, identity.PermFindingsRead))
	mux.Handle("PUT /api/v1/skill-assessment-settings", s.wrap(s.handleSaveSkillAssessmentSettings, identity.PermAssessmentsRun))

	return mux
}

// wrap applies, from the inside out: permission check（无权限码时拒绝 API key）,
// CSRF, authentication, and request ID.
func (s *server) wrap(next http.HandlerFunc, perm string) http.Handler {
	var h http.Handler = next
	if perm != "" {
		h = s.requirePermission(perm, h)
	} else {
		// 无权限码的路由面向控制台会话，OpenAPI 密钥一律拒绝。
		h = s.rejectAPIKey(h)
	}
	h = s.csrfProtect(h)
	h = s.authenticate(h)
	h = s.requestID(h)
	return h
}

// wrapComputed applies a request-dependent permission code. Routes registered
// here always enforce a non-empty code, so OpenAPI keys are authenticated and
// checked against their scopes instead of being rejected by rejectAPIKey.
func (s *server) wrapComputed(next http.HandlerFunc, perm func(*http.Request) string) http.Handler {
	checked := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requirePermission(perm(r), next).ServeHTTP(w, r)
	})
	var h http.Handler = checked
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
