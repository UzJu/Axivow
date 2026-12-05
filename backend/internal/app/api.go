package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/jobs"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/rollout"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
	"github.com/UzJu/Axivow/backend/internal/toolgrant"
	"github.com/UzJu/Axivow/backend/internal/transport/agentgrpc"
	"os"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/admin"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
	httptransport "github.com/UzJu/Axivow/backend/internal/transport/http"
)

// grpcMaxMessageBytes bounds a single Agent gRPC message. It sits well above the
// Agent's 1 MiB event batch budget so a legitimate batch always fits.
const grpcMaxMessageBytes = 8 << 20

// bootstrapAdminUsername and bootstrapAdminPassword are the initial
// credentials seeded only on an empty database. The password is forced to
// change on first login and is never logged or returned by the API.
const (
	bootstrapAdminUsername = "admin"
	bootstrapAdminPassword = "123456"
	bootstrapOrgName       = "default"
	migrationsDir          = "backend/migrations"
)

// loadGatewayKEKs reads the configured current KEK and the optional previous
// KEK kept for ciphertext written before a rotation. Startup fails when a
// configured file is missing or does not hold a valid 32-byte KEK, and when a
// previous KEK is configured without a current one. An empty current path
// means encryption is disabled, preserving the single-key behavior.
func loadGatewayKEKs(currentPath, previousPath string) ([]byte, [][]byte, error) {
	if currentPath == "" {
		if previousPath != "" {
			return nil, nil, fmt.Errorf("gateway.previous_kek_file 已配置但 gateway.kek_file 为空")
		}
		return nil, nil, nil
	}
	current, err := upstream.LoadKEK(currentPath)
	if err != nil {
		return nil, nil, fmt.Errorf("读取 gateway.kek_file: %w", err)
	}
	if previousPath == "" {
		return current, nil, nil
	}
	previous, err := upstream.LoadKEK(previousPath)
	if err != nil {
		return nil, nil, fmt.Errorf("读取 gateway.previous_kek_file: %w", err)
	}
	return current, [][]byte{previous}, nil
}

// gatewayAuditLedger appends entries to the platform hash-chained audit ledger.
// *postgres.Store satisfies it; tests inject a fake.
type gatewayAuditLedger interface {
	AppendAuditEvent(ctx context.Context, orgID string, e audit.Entry) (audit.Entry, error)
}

// newGatewayLedgerAppender projects Gateway control-plane and sensitive-read
// audit events onto the platform audit ledger. Per-request ingest audits never
// reach this appender: only control-plane actions and captured-body reads are
// appended, so high-volume request auditing stays in gateway_audit.
//
// The console user identity reaches this appender through the internal actor
// headers set by the Backend router; events without an actor (service tokens,
// background work) keep the system attribution. Payloads carry only
// identifiers, versions and short denial reasons; bodies and secrets are never
// included.
func newGatewayLedgerAppender(ledger gatewayAuditLedger, orgID string) admin.LedgerAppender {
	return func(ctx context.Context, ev admin.ControlAuditEvent) error {
		actorType, actorID := ev.Event.ActorType, ev.Event.ActorID
		if actorType == "" {
			actorType = admin.ActorKindSystem
		}
		if actorID == "" {
			actorID = admin.ActorKindSystem
		}
		entry := audit.Entry{
			OccurredAt: ev.Event.OccurredAt,
			Source:     audit.SourceSystem,
			ActorType:  actorType,
			ActorID:    actorID,
			Action:     ev.Event.Action,
			Outcome:    audit.OutcomeSucceeded,
			RequestID:  ev.Event.RequestID,
			Reason:     ev.Reason,
			Payload:    map[string]any{},
		}
		// The username is the only actor attribute recorded beyond the id; it
		// is a ledger snapshot, never an authorization input.
		if actorType == admin.ActorKindUser && ev.Event.ActorName != "" {
			entry.ActorSnapshot = map[string]any{"username": ev.Event.ActorName}
		}
		if ev.Outcome == admin.ControlOutcomeDenied {
			entry.Outcome = audit.OutcomeDenied
		}
		if ev.Reason != "" {
			entry.Payload["reason"] = ev.Reason
		}
		switch ev.Event.Action {
		case admin.ActionKeyCreate, admin.ActionKeyDisable:
			entry.TargetType = "gateway_key"
			entry.TargetID = ev.Event.KeyID
			if ev.Event.AppID != "" {
				entry.Payload["app_id"] = ev.Event.AppID
			}
		case admin.ActionPolicyPublish:
			entry.TargetType = "gateway_policy_revision"
			entry.TargetID = ev.Version
			if ev.Version != "" {
				entry.Payload["version"] = ev.Version
			}
		case admin.ActionPolicyRollback:
			entry.TargetType = "gateway_policy_revision"
			if ev.SourceRevisionID > 0 {
				entry.TargetID = strconv.Itoa(ev.SourceRevisionID)
				entry.Payload["source_revision_id"] = ev.SourceRevisionID
			}
			if ev.Version != "" {
				entry.Payload["version"] = ev.Version
			}
		case admin.ActionRequestLogRead:
			entry.TargetType = "gateway_request_log"
			entry.TargetID = ev.Event.RequestID
		case admin.ActionTraceContentRead:
			entry.TargetType = "gateway_trace_content"
			entry.TargetID = ev.Event.RequestID
		default:
			entry.TargetType = "gateway"
			entry.TargetID = ev.Event.KeyID
		}
		_, err := ledger.AppendAuditEvent(ctx, orgID, entry)
		return err
	}
}

func RunAPI(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.DLP.CaptureOriginal && !cfg.GRPCTLS.Enabled {
		logger.Warn("dlp.capture_original 已开启，但 Agent gRPC 未启用 TLS：原文样本可能以明文经过网络，生产环境应启用 grpc_tls")
	}

	pgCfg := postgres.Config{
		Host:     cfg.Database.Host,
		Port:     cfg.Database.Port,
		Database: cfg.Database.Name,
		User:     cfg.Database.User,
		Password: cfg.Database.Password,
		SSLMode:  cfg.Database.SSLMode,
	}
	if err := postgres.Migrate(pgCfg, migrationsDir); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}

	store, err := postgres.New(ctx, pgCfg)
	if err != nil {
		return err
	}
	defer store.Close()
	store.ConfigureJudgmentDefaults(
		cfg.RuntimeJudgment.ProfileID,
		cfg.RuntimeJudgment.DataPolicy,
		cfg.RuntimeJudgment.MaxEvents,
		cfg.RuntimeJudgment.MaxInputTokens,
	)
	store.ConfigureSessionMemory(
		cfg.RuntimeJudgment.SessionMemory.Enabled,
		cfg.RuntimeJudgment.DataPolicy,
	)
	store.ConfigureSessionMemorySummary(cfg.RuntimeJudgment.SessionMemory.Summary.Enabled)
	store.ConfigureSessionMemorySummaryDefaults(
		cfg.RuntimeJudgment.SessionMemory.Summary.ProfileID,
		cfg.RuntimeJudgment.SessionMemory.Summary.SegmentEvents,
		cfg.RuntimeJudgment.SessionMemory.Summary.SegmentBytes,
		cfg.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession,
		cfg.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens,
		cfg.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds,
	)
	store.ConfigureSkillAssessmentDefaults(skillAssessmentDefaults(cfg))

	if err := ensureBootstrapped(ctx, store, logger); err != nil {
		return fmt.Errorf("初始化组织与管理员失败: %w", err)
	}

	// 离线巡检：把超过阈值未心跳的 online 端点置为 offline，保留最后在线时间。
	// 与 API/gRPC 生命周期绑定，ctx 取消或 RunAPI 返回时退出。
	sweepCtx, stopSweep := context.WithCancel(ctx)
	defer stopSweep()
	go runOfflineSweeper(sweepCtx, logger, store, cfg.Agent.OfflineAfter(), cfg.Agent.SweepInterval())

	signer, signerCreated, err := identity.LoadOrCreatePolicySigner(cfg.PolicySigning.KeyPath)
	if err != nil {
		return fmt.Errorf("加载策略签名密钥: %w", err)
	}
	if signerCreated {
		logger.Info("已生成并持久化策略签名密钥", "key", cfg.PolicySigning.KeyPath)
	}
	auditSigner, err := auditSignerFromPolicy(signer)
	if err != nil {
		return fmt.Errorf("加载审计签名器: %w", err)
	}
	store.SetAuditSigner(auditSigner)
	// 审计链完整性巡检与 API 同进程运行：GET /api/v1/audit/integrity 读取的是
	// 同一份内存状态。状态不落库，进程重启后从 unknown 开始，不伪造历史。
	integrityMonitor := audit.NewIntegrityMonitor()
	go func() {
		if err := jobs.NewAuditIntegrityWorker(logger, store, integrityMonitor, 5*time.Minute).Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("审计完整性巡检 Worker 退出", "error", err)
		}
	}()
	if cfg.Audit.ExportDirPath != "" {
		if err := os.MkdirAll(cfg.Audit.ExportDirPath, 0o700); err != nil {
			return fmt.Errorf("创建 audit.export_dir: %w", err)
		}
	}

	modelManager, err := modelprovider.NewManager(cfg.ModelsPath, cfg.Models)
	if err != nil {
		return fmt.Errorf("初始化模型配置失败: %w", err)
	}
	modelManager.WithLedger(store)
	judgeRunner := &judgment.Runner{
		Store:           store,
		Models:          func() (judgment.Model, error) { return modelManager.Current() },
		EmbeddingSource: embeddingSource(modelManager),
		Config: judgment.Config{
			ProfileID:                   cfg.RuntimeJudgment.ProfileID,
			DataPolicy:                  judgment.DataPolicy(cfg.RuntimeJudgment.DataPolicy),
			MaxEvents:                   cfg.RuntimeJudgment.MaxEvents,
			MaxInputTokens:              cfg.RuntimeJudgment.MaxInputTokens,
			Shadow:                      cfg.RuntimeJudgment.Shadow,
			SessionMemoryEnabled:        cfg.RuntimeJudgment.SessionMemory.Enabled,
			RecentWindowEvents:          cfg.RuntimeJudgment.SessionMemory.RecentWindowEvents,
			RelevanceLimit:              cfg.RuntimeJudgment.SessionMemory.RelevanceLimit,
			SessionMemoryMaxInputTokens: cfg.RuntimeJudgment.SessionMemory.MaxInputTokens,
		},
		Logger: logger,
	}
	gwSecret, _ := os.ReadFile(cfg.PolicySigning.KeyPath)
	if len(gwSecret) == 0 {
		gwSecret = []byte("axivow-gateway-admin")
	}
	gwStore := admin.New(gwSecret)
	gwPG := admin.NewPG(store.Pool())
	gwStore.SetPG(gwPG)
	gwTraces := persist.NewTraces(store.Pool())
	gwStore.SetTraces(gwTraces)
	gwStore.SetContentStore(gwTraces)
	gwRequestLogs := persist.NewRequestLogs(store.Pool())
	gwStore.SetRequestLogStore(gwRequestLogs)
	gwAuditLogs := persist.NewAuditLogs(store.Pool())
	gwStore.SetEventWriter(persist.NewEvents(store.Pool()))
	gwStore.SetCredentialStore(gwPG)
	organizationID := ""
	if org, err := store.GetOrganization(ctx); err == nil {
		organizationID = org.ID
		gwStore.SetOrganizationID(org.ID)
		gwAuditLogs.SetOrganizationID(org.ID)
		// Control-plane actions and sensitive body reads are mirrored into the
		// platform audit ledger; the per-request ingest audit stream stays only
		// in gateway_audit.
		gwStore.SetLedgerAppender(newGatewayLedgerAppender(store, org.ID))
	} else {
		logger.Warn("读取组织失败，Gateway 数据不可用", "error", err)
	}
	if err := gwStore.LoadKeys(ctx); err != nil {
		logger.Warn("加载 Gateway 虚拟 Key 失败", "error", err)
	}
	// Resume the bundle version counter from the newest persisted revision so a
	// restart never republishes a label the gateway may still have cached.
	if err := gwStore.RestoreVersion(ctx); err != nil {
		logger.Warn("恢复 Gateway Bundle 版本失败", "error", err)
	}
	// Captured gateway bodies, request logs and audit rows expire on a fixed
	// schedule; the purge jobs run for the lifetime of the API process. Trace
	// metadata is partitioned by day and keeps its own create/drop schedule.
	purgeCtx, stopPurge := context.WithCancel(ctx)
	defer stopPurge()
	go runGatewayRetention(purgeCtx, logger, []retentionJob{
		{name: "trace content", retention: retentionDuration(cfg.Gateway.TraceContentRetentionDays), purge: gwTraces.PurgeContent},
		{name: "request log", retention: retentionDuration(cfg.Gateway.RequestLogRetentionDays), purge: gwRequestLogs.Purge},
		{name: "audit", retention: retentionDuration(cfg.Gateway.AuditRetentionDays), purge: gwAuditLogs.Purge},
	})
	go runTracePartitionKeeper(purgeCtx, logger, gwTraces, tracePartitionDaysAhead, retentionDuration(cfg.Gateway.TraceRetentionDays))
	kek, previousKEKs, err := loadGatewayKEKs(cfg.Gateway.KEKPath, cfg.Gateway.PreviousKEKPath)
	if err != nil {
		return err
	}
	if len(kek) > 0 {
		gwStore.SetKEKs(kek, previousKEKs...)
	} else {
		logger.Warn("gateway.kek_file 未配置，Provider 凭证功能不可用")
	}
	if routes, providers, err := gwPG.LoadConfig(ctx); err != nil {
		logger.Warn("加载 Gateway 路由配置失败", "error", err)
	} else if len(routes) > 0 || len(providers) > 0 {
		if err := gwStore.SetConfig(routes, providers, nil, nil); err != nil {
			logger.Warn("Gateway 路由配置无效", "error", err)
		}
	}
	gwStore.SetPolicySource(func(ctx context.Context) ([]dlp.Detector, []inspect.Rule, error) {
		org, err := store.GetOrganization(ctx)
		if err != nil {
			return nil, nil, err
		}
		yamlText, _, ok, err := store.PublishedSensitivePolicy(ctx, org.ID)
		if err != nil || !ok {
			return nil, nil, err
		}
		mode, _, detectors, rules, err := dlp.ParsePolicyConfig(yamlText)
		if err != nil {
			return nil, nil, err
		}
		if len(rules) == 0 {
			// Policies may ship detectors without explicit rules; apply the
			// policy mode to every enabled detector.
			for _, d := range detectors {
				if d.Enabled {
					rules = append(rules, dlp.Rule{ID: d.Category, Detector: d.Category, Action: "deny"})
				}
			}
		}
		return detectors, admin.GatewayRules(rules, mode), nil
	})
	if err := gwStore.LoadPolicy(ctx); err != nil {
		logger.Warn("加载 Gateway DLP 策略失败", "error", err)
	}
	if cfg.Gateway.TokenPath != "" {
		token, err := os.ReadFile(cfg.Gateway.TokenPath)
		switch {
		case err == nil:
			gwStore.SetControlToken(bytes.TrimSpace(token))
		case errors.Is(err, os.ErrNotExist):
			logger.Warn("gateway.token_file 不存在，Bundle 端点已禁用", "path", cfg.Gateway.TokenPath)
		default:
			return fmt.Errorf("读取 gateway.token_file: %w", err)
		}
	} else {
		logger.Warn("gateway.token_file 未配置，Gateway 无法拉取策略 Bundle")
	}
	// Scoped service tokens optionally separate bundle, credential and ingest
	// authorization. config.Load already verified any file referenced by a
	// non-empty field; re-read here so a rotated or truncated file fails startup
	// instead of silently degrading to the main token. Empty fields leave the
	// scope token nil, which falls back to the main token inside the store.
	readScopedGatewayToken := func(path, field string) ([]byte, error) {
		if path == "" {
			return nil, nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取 gateway.%s: %w", field, err)
		}
		token := bytes.TrimSpace(raw)
		if len(token) == 0 {
			return nil, fmt.Errorf("gateway.%s %s 为空", field, path)
		}
		return token, nil
	}
	bundleToken, err := readScopedGatewayToken(cfg.Gateway.BundleTokenPath, "bundle_token_file")
	if err != nil {
		return err
	}
	credentialToken, err := readScopedGatewayToken(cfg.Gateway.CredentialTokenPath, "credential_token_file")
	if err != nil {
		return err
	}
	ingestToken, err := readScopedGatewayToken(cfg.Gateway.IngestTokenPath, "ingest_token_file")
	if err != nil {
		return err
	}
	gwStore.SetScopeTokens(bundleToken, credentialToken, ingestToken)
	// The gateway verifies bundles with the same key Agents use for policy,
	// so the verification key is stable across Backend restarts.
	gatewayAdmin := gwStore.Handler(signer)

	// Tool/data grants back both the console registry API and the Agent's
	// synchronous AuthorizeRuntimeAction RPC. Audit writing is deferred to P3.3.
	toolGrantService := toolgrant.NewService(store)
	// One approval registry is shared by the approval API, the action intent
	// gate and ToolGrant approvals so a grant is always bound to the same
	// organization scope. On approval the tool context is materialized into a
	// short-lived ToolGrant; a failure is surfaced to the approver instead of
	// being swallowed, so the approval is never reported as effective on its own.
	approvalService := approval.NewService(store, approval.WithOnApproved(func(ctx context.Context, orgID string, req approval.Request, grant approval.Grant) error {
		if req.ToolContext == nil {
			return nil
		}
		scope := toolgrant.ResourceScope{}
		if len(req.ToolContext.Resource) > 0 {
			if err := json.Unmarshal(req.ToolContext.Resource, &scope); err != nil {
				logger.Error("审批工具上下文 resource 解析失败", "approval_request_id", req.ID, "error", err)
				return err
			}
		}
		created, err := toolGrantService.CreateFromApproval(ctx, orgID, toolgrant.ApprovalGrantInput{
			Principal: toolgrant.Principal{
				Type: toolgrant.PrincipalType(req.ToolContext.PrincipalType),
				ID:   req.ToolContext.PrincipalID,
			},
			Product:           req.ToolContext.Product,
			Tool:              req.ToolContext.Tool,
			Action:            toolgrant.Action(req.ToolContext.Action),
			ResourceScope:     scope,
			ParamsHash:        req.ToolContext.ParamsHash,
			ApprovalRequestID: req.ID,
			ExpiresAt:         &grant.ExpiresAt,
			CreatedBy:         grant.ApprovedBy,
		})
		if err != nil {
			logger.Error("审批通过后创建 ToolGrant 失败", "approval_request_id", req.ID, "approval_grant_id", grant.ID, "error", err)
			return err
		}
		logger.Info("审批通过后创建 ToolGrant", "approval_request_id", req.ID, "tool_grant_id", created.ID)
		return nil
	}))
	// Multi-agent delegations: a child agent's authorization is further bounded
	// by an active parent delegation. The same store backs the registry API and
	// the evaluator's runtime lookup, so a revoked delegation takes effect on the
	// next decision without a restart.
	delegationService := authorization.NewDelegationService(store)
	authorizationEvaluator := newAuthorizationEvaluator(organizationID, store, store)
	authorizationEvaluator.WithDelegations(delegationService)
	actionService := runtime.NewActionService(store, authorizationEvaluator, approvalService)

	// 上传触发的自动评估在每次请求时用当前模型配置构建策略；每小时上限与
	// 沙箱策略修订来自 assessment_auto 部署配置。
	wiring := buildAssessmentAutoWiring(cfg, modelManager, logger)
	autoEnqueuer := assessment.NewAutoRunEnqueuer(store, wiring.Policy, assessment.AutoEnqueuerConfig{
		MaxRunsPerHour: cfg.AssessmentAuto.MaxRunsPerHour,
		RequestConfig:  wiring.RequestConfig,
	}, logger).WithAudit(store)

	// Agent 升级计划服务由管理 API 与 Agent gRPC 结果回写共用。发布索引按
	// 请求读取 release-index.yaml；控制台上传的制品存放在 uploads_dir，按
	// 同一版本/平台覆盖部署自带条目，更新后无需重启。
	releaseLoader := func() ([]inventory.AgentRelease, error) {
		return inventory.LoadMergedReleases(cfg.AgentReleases.DirPath, cfg.AgentReleases.UploadsDirPath)
	}
	rolloutService := rollout.NewService(store, releaseLoader,
		rollout.WithUpgradeOfferTTL(cfg.Agent.UpgradeOfferTTL.D()))

	handler := httptransport.NewRouter(httptransport.Options{
		GatewayAdmin:               gatewayAdmin,
		SandboxConfigured:          cfg.Sandbox.URL != "",
		ModelManager:               modelManager,
		Logger:                     logger,
		Identity:                   store,
		Inventory:                  store,
		Assets:                     store,
		ModelUsage:                 store,
		ModelEgress:                store,
		Policies:                   store,
		Approvals:                  approvalService,
		ToolGrants:                 toolGrantService,
		Delegations:                delegationService,
		Actions:                    actionService,
		Rollouts:                   rolloutService,
		Runtime:                    store,
		Judgments:                  store,
		Assessments:                store,
		AutoEnqueuer:               autoEnqueuer,
		Ledger:                     store,
		AuditIntegrity:             integrityMonitor,
		AuditExportDir:             cfg.Audit.ExportDirPath,
		SessionIdle:                cfg.Session.IdleTimeout.D(),
		SessionAbsolute:            cfg.Session.AbsoluteTimeout.D(),
		EnrollmentTTL:              cfg.Enrollment.TokenTTL.D(),
		SkillUploadMaxBytes:        cfg.Assets.SkillUploadMaxBytes,
		AgentReleasesDir:           cfg.AgentReleases.DirPath,
		AgentUploadsDir:            cfg.AgentReleases.UploadsDirPath,
		AgentReleasesPublicKeyPath: cfg.AgentReleases.PublicKeyPath,
		InstallKeys:                store,
		InstallKeySecretPath:       cfg.Installer.SecretPath,
		AgentCommandTTL:            cfg.Agent.CommandTTL.D(),
		PolicySigner:               signer,
		// 管理与 Agent API 共用同一监听，安装器不再需要独立的 Agent 端口。
		InstallerAgentPort: 0,
		InstallerGRPCPort:  portOf(cfg.GRPCAddr),
		// 安装脚本按真实监听配置决定是否生成 grpc_tls，避免后端未启用 TLS
		// 时安装出永远连不上的 Agent。
		InstallerGRPCTLS:    cfg.GRPCTLS.Enabled,
		LoginMaxFailures:    cfg.Auth.LoginMaxFailures,
		LoginFailureWindow:  cfg.Auth.LoginFailureWindow.D(),
		LoginLockDuration:   cfg.Auth.LoginLockDuration.D(),
		TLSEnabled:          cfg.Session.CookiesSecure,
		CaptureOriginal:     cfg.DLP.CaptureOriginal,
		SandboxEvalRevision: cfg.Sandbox.EffectiveEvalRevision(),
		AutoDetectors:       cfg.AssessmentAuto.Detectors,
		AutoModelProfile:    cfg.AssessmentAuto.ModelProfile,
	})

	// Single HTTP listener: management API, agent enrollment and Skill upload
	// all share http_addr. Agent endpoints are authorized by the per-Agent
	// Bearer token, never by a client certificate.
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Agent gRPC control stream: no TLS credentials; every RPC carries
	// `authorization: Bearer <agent_token>` and is validated by interceptors.
	// 投递层用 runtime store 的 GetRollout/GetRolloutTarget 守卫已中止计划的
	// upgrade offer；装配期断言防止 wrapper 静默关闭该守卫。
	if err := requireRolloutOfferGuard(store); err != nil {
		return err
	}
	control := agentgrpc.NewServer(logger, store, store, store, store, signer,
		agentgrpc.WithAgentReleaseLoader(releaseLoader),
		agentgrpc.WithCommandTTL(cfg.Agent.CommandTTL.D()),
		agentgrpc.WithUpgradeOfferTTL(cfg.Agent.UpgradeOfferTTL.D()),
		agentgrpc.WithJudgmentRunner(judgeRunner),
		// Same approval service as the HTTP approval API, so grants validated at
		// delivery time always reference the registry an approver wrote to.
		agentgrpc.WithApprovals(approvalService),
		agentgrpc.WithToolGrants(toolGrantService),
		agentgrpc.WithRolloutTracking(rolloutService),
		agentgrpc.WithEgressStore(store))
	grpcOpts := []grpc.ServerOption{
		// 先恢复 panic，再做认证：任何 handler 的崩溃都只结束这一条流，
		// 不能带走整个 Backend 进程。
		grpc.ChainUnaryInterceptor(agentgrpc.RecoveryUnaryInterceptor(logger), control.UnaryInterceptor),
		grpc.ChainStreamInterceptor(agentgrpc.RecoveryStreamInterceptor(logger), control.StreamInterceptor),
		// gRPC 默认只接收 4 MiB。超限批次会被拒绝，而未被 ACK 的批次会随
		// 重连无限重发，表现为端点永久无法上报。上限在这里显式声明。
		grpc.MaxRecvMsgSize(grpcMaxMessageBytes),
		grpc.MaxSendMsgSize(grpcMaxMessageBytes),
		// Agent 使用 max(10s,heartbeat)=30s 的客户端 keepalive。默认
		// EnforcementPolicy（MinTime 5m、禁止无流 ping）会以
		// GOAWAY(ENHANCE_YOUR_CALM) 拒绝，导致所有 Agent 反复重连。
		agentgrpc.KeepaliveServerOption(),
	}
	if cfg.GRPCTLS.Enabled {
		cert, err := tls.LoadX509KeyPair(cfg.GRPCTLS.CertPath, cfg.GRPCTLS.KeyPath)
		if err != nil {
			return fmt.Errorf("加载 Agent gRPC TLS 证书: %w", err)
		}
		grpcOpts = append(grpcOpts, grpc.Creds(credentials.NewTLS(&tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		})))
	}
	grpcServer := grpc.NewServer(grpcOpts...)
	agentv1.RegisterAgentControlServiceServer(grpcServer, control)

	grpcListener, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("监听 gRPC %s: %w", cfg.GRPCAddr, err)
	}

	serverErr := make(chan error, 2)
	go func() {
		logger.Info("Agent gRPC 已启动（Bearer 令牌认证）", "address", cfg.GRPCAddr, "tls", cfg.GRPCTLS.Enabled)
		serverErr <- grpcServer.Serve(grpcListener)
	}()
	go func() {
		if cfg.TLS.Enabled {
			logger.Info("HTTP API 已启动（TLS）", "address", cfg.HTTPAddr)
			serverErr <- server.ListenAndServeTLS(cfg.TLS.CertPath, cfg.TLS.KeyPath)
			return
		}
		logger.Info("HTTP API 已启动（HTTP，经 NGINX 终止浏览器 TLS）", "address", cfg.HTTPAddr)
		serverErr <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		// An Agent stream can stay open; GracefulStop would wait forever.
		done := make(chan struct{})
		go func() {
			grpcServer.GracefulStop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			grpcServer.Stop()
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return nil
	case err := <-serverErr:
		grpcServer.Stop()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// offlineSweeper 是离线巡检所需的最小存储能力，便于用 fake 测试。
type offlineSweeper interface {
	GetOrganization(ctx context.Context) (identity.Organization, error)
	MarkStaleEndpointsOffline(ctx context.Context, orgID string, threshold time.Duration) (int64, error)
}

// runOfflineSweeper 周期性把超过阈值的 online 端点标记为 offline。更新按
// 组织 ID 限定，只改 status，保留 last_seen_at；ctx 取消时退出。
func runOfflineSweeper(ctx context.Context, logger *slog.Logger, store offlineSweeper, threshold, interval time.Duration) {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}
	sweep := func() {
		org, err := store.GetOrganization(ctx)
		if err != nil {
			if ctx.Err() == nil {
				logger.Warn("离线巡检读取组织失败", "error", err)
			}
			return
		}
		n, err := store.MarkStaleEndpointsOffline(ctx, org.ID, threshold)
		if err != nil {
			if ctx.Err() == nil {
				logger.Warn("离线巡检更新端点状态失败", "organization_id", org.ID, "error", err)
			}
			return
		}
		if n > 0 {
			logger.Info("离线巡检已将超时端点标记为离线",
				"organization_id", org.ID, "count", n, "threshold", threshold.String())
		}
	}
	sweep()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweep()
		}
	}
}

// retentionJob is one gateway retention capability run by runGatewayRetention.
// purge deletes rows older than its before argument for the bound
// organization and returns the number of rows removed.
type retentionJob struct {
	name      string
	retention time.Duration
	purge     func(ctx context.Context, before time.Time) (int64, error)
}

// runGatewayRetention runs every gateway retention job once at startup and
// then hourly. Retentions come from the gateway.*_retention_days settings; ctx
// cancellation stops the loop. A zero retention keeps the historical 7-day
// fallback instead of deleting everything.
func runGatewayRetention(ctx context.Context, logger *slog.Logger, jobs []retentionJob) {
	if logger == nil {
		logger = slog.Default()
	}
	run := func() {
		for _, job := range jobs {
			retention := job.retention
			if retention <= 0 {
				retention = 7 * 24 * time.Hour
			}
			n, err := job.purge(ctx, time.Now().UTC().Add(-retention))
			if err != nil {
				if ctx.Err() == nil {
					logger.Warn("Gateway 保留期清理失败", "job", job.name, "error", err)
				}
				continue
			}
			if n > 0 {
				logger.Info("Gateway 保留期清理完成", "job", job.name, "rows", n, "retention", retention.String())
			}
		}
	}
	run()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

// tracePartitionDaysAhead keeps a week of future daily partitions prepared so
// an API outage over a weekend does not push writes into the default
// partition.
const tracePartitionDaysAhead = 7

// tracePartitionMaintainer is the partition capability needed by the API
// process, kept as an interface so it can be faked in tests.
type tracePartitionMaintainer interface {
	EnsurePartitions(ctx context.Context, today time.Time, daysAhead int) error
	DropExpiredPartitions(ctx context.Context, before time.Time) ([]string, error)
}

// runTracePartitionKeeper creates missing trace partitions and drops expired
// ones once at startup and then daily. Failures are logged (never swallowed):
// rows that cannot get a partition fall into the default partition, and a day
// whose rows already sit in the default partition is drained by the bounded
// backfill inside EnsurePartitions instead of being silently skipped. A day
// that could not be fully drained in one run is logged with its remaining row
// count and resumed by the next scheduled run. ctx cancellation stops the loop.
func runTracePartitionKeeper(ctx context.Context, logger *slog.Logger, partitions tracePartitionMaintainer, daysAhead int, retention time.Duration) {
	if logger == nil {
		logger = slog.Default()
	}
	if retention <= 0 {
		retention = 90 * 24 * time.Hour
	}
	maintain := func() {
		now := time.Now().UTC()
		if err := partitions.EnsurePartitions(ctx, now, daysAhead); err != nil {
			if ctx.Err() == nil {
				var pending *persist.DefaultPartitionPendingError
				if errors.As(err, &pending) {
					logger.Error("Gateway trace 默认分区自动回填未完成，下次调度继续",
						"day", pending.Day.Format("2006-01-02"), "remaining", pending.Remaining, "error", err)
				} else {
					logger.Error("Gateway trace 分区创建失败，相关日期的数据可能落入默认分区", "error", err)
				}
			}
		}
		dropped, err := partitions.DropExpiredPartitions(ctx, now.Add(-retention))
		if err != nil {
			if ctx.Err() == nil {
				logger.Error("Gateway trace 过期分区删除失败", "error", err, "dropped", dropped)
			}
			return
		}
		if len(dropped) > 0 {
			logger.Info("Gateway trace 过期分区已删除", "partitions", dropped, "retention", retention.String())
		}
	}
	maintain()
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			maintain()
		}
	}
}

// retentionDuration converts a validated day count into a purge window.
func retentionDuration(days int) time.Duration {
	return time.Duration(days) * 24 * time.Hour
}

// portOf returns the numeric port of a validated host:port address.
func portOf(addr string) int {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(portStr)
	if err != nil {
		return 0
	}
	return n
}

// ResetAdminPassword is the controlled offline recovery path: it sets a new
// one-time password for an account and forces a change on next login. It never
// recreates accounts or resets other data.
func ResetAdminPassword(ctx context.Context, logger *slog.Logger, cfg config.Config, username, password string) (string, error) {
	pgCfg := postgres.Config{
		Host: cfg.Database.Host, Port: cfg.Database.Port, Database: cfg.Database.Name,
		User: cfg.Database.User, Password: cfg.Database.Password, SSLMode: cfg.Database.SSLMode,
	}
	store, err := postgres.New(ctx, pgCfg)
	if err != nil {
		return "", err
	}
	defer store.Close()
	org, err := store.GetOrganization(ctx)
	if err != nil {
		return "", err
	}
	hash, err := identity.HashPassword(password)
	if err != nil {
		return "", err
	}
	if _, err := store.ResetPasswordByUsername(ctx, org.ID, username, hash, true); err != nil {
		return "", err
	}
	logger.Warn("已重置账号密码（离线恢复），下次登录必须改密", "username", username)
	return org.ID, nil
}

func RunWorker(ctx context.Context, logger *slog.Logger, cfg config.Config) error {
	if logger == nil {
		logger = slog.Default()
	}
	pgCfg := postgres.Config{
		Host: cfg.Database.Host, Port: cfg.Database.Port, Database: cfg.Database.Name,
		User: cfg.Database.User, Password: cfg.Database.Password, SSLMode: cfg.Database.SSLMode,
	}
	if err := postgres.Migrate(pgCfg, migrationsDir); err != nil {
		return fmt.Errorf("数据库迁移失败: %w", err)
	}
	store, err := postgres.New(ctx, pgCfg)
	if err != nil {
		return err
	}
	defer store.Close()
	store.ConfigureJudgmentDefaults(
		cfg.RuntimeJudgment.ProfileID,
		cfg.RuntimeJudgment.DataPolicy,
		cfg.RuntimeJudgment.MaxEvents,
		cfg.RuntimeJudgment.MaxInputTokens,
	)
	store.ConfigureSessionMemory(
		cfg.RuntimeJudgment.SessionMemory.Enabled,
		cfg.RuntimeJudgment.DataPolicy,
	)
	store.ConfigureSessionMemorySummary(cfg.RuntimeJudgment.SessionMemory.Summary.Enabled)
	store.ConfigureSessionMemorySummaryDefaults(
		cfg.RuntimeJudgment.SessionMemory.Summary.ProfileID,
		cfg.RuntimeJudgment.SessionMemory.Summary.SegmentEvents,
		cfg.RuntimeJudgment.SessionMemory.Summary.SegmentBytes,
		cfg.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession,
		cfg.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens,
		cfg.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds,
	)
	store.ConfigureSkillAssessmentDefaults(skillAssessmentDefaults(cfg))
	// The Worker signs audit entries, checkpoints and export artifacts with the
	// same policy_signing key the API uses, so a row written by either process
	// verifies with one pinned public key.
	workerSigner, _, err := identity.LoadOrCreatePolicySigner(cfg.PolicySigning.KeyPath)
	if err != nil {
		return fmt.Errorf("加载策略签名密钥: %w", err)
	}
	auditSigner, err := auditSignerFromPolicy(workerSigner)
	if err != nil {
		return fmt.Errorf("加载审计签名器: %w", err)
	}
	store.SetAuditSigner(auditSigner)
	if cfg.Audit.ExportDirPath != "" {
		if err := os.MkdirAll(cfg.Audit.ExportDirPath, 0o700); err != nil {
			return fmt.Errorf("创建 audit.export_dir: %w", err)
		}
	}
	models, err := modelprovider.NewManager(cfg.ModelsPath, cfg.Models)
	if err != nil {
		return err
	}
	wiring := buildAssessmentAutoWiring(cfg, models, logger)
	taskTimeout := time.Duration(cfg.AssessmentAuto.TaskTimeoutSeconds) * time.Second
	if taskTimeout <= 0 {
		taskTimeout = jobs.DefaultAssessmentTimeout
	}
	// 快速阶段领取窗口必须覆盖单次执行超时；否则长 AI 任务会被其他 Worker
	// 重复领取，首个执行的完成写入被 attempt 栅栏拒绝，最终 attempts_exhausted。
	store.ConfigureAssessmentLease(taskTimeout + 5*time.Minute)
	worker := jobs.NewAssessmentWorker(logger, store, 3*time.Second).
		WithModels(models.WithLedger(store).Current).
		WithTimeout(taskTimeout).
		WithAudit(store)
	// runner 同时供快速阶段的沙箱任务入队与队列 Worker 使用；Runner 未配置时
	// 沙箱 Worker 不启动，手动/自动沙箱任务保持排队。
	var runner sandbox.Evaluator
	if cfg.Sandbox.URL != "" {
		client, err := sandbox.NewClient(cfg.Sandbox)
		if err != nil {
			return err
		}
		runner = client
		worker.WithSandbox(runner)
	}
	var workers sync.WaitGroup
	fastWorkers := cfg.AssessmentAuto.Concurrency
	if fastWorkers <= 0 {
		fastWorkers = 1
	}
	for i := 0; i < fastWorkers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := worker.Run(ctx); err != nil && ctx.Err() == nil {
				logger.Error("评估 Worker 退出", "error", err)
			}
		}()
	}
	if runner != nil {
		// 沙箱队列独立于自动开关运行：手动提交的沙箱按 run 的请求配置执行，
		// 自动任务由 Worker 在领取时读取组织设置确认是否仍启用。
		sandboxWorker := jobs.NewSandboxWorker(logger, store, runner, cfg.AssessmentAuto.Sandbox.Concurrency).
			WithMaxAttempts(cfg.AssessmentAuto.Sandbox.MaxAttempts).
			WithRetryNotExercised(cfg.AssessmentAuto.Sandbox.RetryNotExercised).
			WithAudit(store)
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := sandboxWorker.Run(ctx); err != nil && ctx.Err() == nil {
				logger.Error("沙箱 Worker 退出", "error", err)
			}
		}()
	}
	// 模型配置通过 models_file 热更新；每轮 sweep 重新构造策略，避免启动时
	// 模型不可用永久禁用 AI 自动评估。沙箱修订保持部署静态值。
	policyProvider := func() (assessment.AutoPolicy, int64) {
		current := buildAssessmentAutoWiring(cfg, models, slog.New(slog.DiscardHandler))
		return current.Policy, current.DailyTokenBudget
	}
	sweeper := jobs.NewAssessmentSweeper(logger, store, jobs.SweeperConfig{
		Interval:              time.Duration(cfg.AssessmentAuto.SweepIntervalSeconds) * time.Second,
		BatchLimit:            cfg.AssessmentAuto.BatchLimit,
		MaxRunsPerHour:        cfg.AssessmentAuto.MaxRunsPerHour,
		RetryBackoff:          time.Duration(cfg.AssessmentAuto.RetryBackoffSeconds) * time.Second,
		ModelProfile:          cfg.AssessmentAuto.ModelProfile,
		PolicyProvider:        policyProvider,
		RequestConfig:         wiring.RequestConfig,
		SandboxEvalRevision:   cfg.Sandbox.EffectiveEvalRevision(),
		SandboxQueueLimit:     cfg.AssessmentAuto.Sandbox.QueueLimit,
		SandboxMaxRunsPerHour: cfg.AssessmentAuto.Sandbox.MaxRunsPerHour,
		Audit:                 store,
	})
	workers.Add(1)
	go func() {
		defer workers.Done()
		if err := sweeper.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("评估 Sweeper 退出", "error", err)
		}
	}()
	go func() {
		if err := jobs.NewRetentionWorker(logger, store, time.Hour).Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("运行时数据清理 Worker 退出", "error", err)
		}
	}()
	// 动作过期与保留清理同生命周期：离线未下发的动作到点收敛为 expired，
	// 已下发/执行中的动作仍由 Agent 回执驱动。
	go func() {
		if err := jobs.NewActionExpiryWorker(logger, store, 30*time.Second).Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("动作过期 Worker 退出", "error", err)
		}
	}()
	// Agent 升级计划自动推进：窗口内按 advance_interval 推进下一波；窗口结束
	// 或失败率严格超过计划阈值时自动暂停。状态迁移继续走 P1 的
	// ApplyRolloutTransition（From 状态 CAS），多个 Worker 并发扫描时只有一个
	// 生效，no-op 结果不写审计。端点仍只按控制面物化的 upgrade action 升级。
	rolloutService := rollout.NewService(store, func() ([]inventory.AgentRelease, error) {
		return inventory.LoadMergedReleases(cfg.AgentReleases.DirPath, cfg.AgentReleases.UploadsDirPath)
	}, rollout.WithAutoAdvanceInterval(time.Duration(cfg.AgentRollout.AdvanceIntervalSeconds)*time.Second),
		rollout.WithUpgradeOfferTTL(cfg.Agent.UpgradeOfferTTL.D()))
	go func() {
		if err := jobs.NewRolloutAutoAdvanceWorker(logger, rolloutService, store,
			time.Duration(cfg.AgentRollout.ScanIntervalSeconds)*time.Second).Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("Agent 灰度自动推进 Worker 退出", "error", err)
		}
	}()
	// Asynchronous signed audit exports. The worker is a no-op when
	// audit.export_dir is empty; the API also refuses to queue jobs then.
	go func() {
		if err := jobs.NewAuditExportWorker(logger, store, auditSigner,
			cfg.Audit.ExportDirPath, 5*time.Second).Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("审计导出 Worker 退出", "error", err)
		}
	}()
	// Audit retention is export-first: it never deletes without a signed
	// checkpoint, and is disabled by retention_days=0 or legal_hold=true.
	go func() {
		if err := jobs.NewAuditRetentionWorker(logger, store, cfg.Audit.RetentionDays,
			cfg.Audit.LegalHold, 24*time.Hour).Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("审计保留 Worker 退出", "error", err)
		}
	}()
	// Workers start regardless of the YAML feature flags. They only claim jobs
	// for organizations whose saved settings enable them, so the console is the
	// control plane and no restart is needed after a toggle.
	judgmentWorker := jobs.NewJudgmentWorker(logger, store, func() (judgment.Model, error) {
		return models.Current()
	}, judgment.Config{
		ProfileID:                   cfg.RuntimeJudgment.ProfileID,
		DataPolicy:                  judgment.DataPolicy(cfg.RuntimeJudgment.DataPolicy),
		MaxEvents:                   cfg.RuntimeJudgment.MaxEvents,
		MaxInputTokens:              cfg.RuntimeJudgment.MaxInputTokens,
		Shadow:                      cfg.RuntimeJudgment.Shadow,
		SessionMemoryEnabled:        cfg.RuntimeJudgment.SessionMemory.Enabled,
		RecentWindowEvents:          cfg.RuntimeJudgment.SessionMemory.RecentWindowEvents,
		RelevanceLimit:              cfg.RuntimeJudgment.SessionMemory.RelevanceLimit,
		SessionMemoryMaxInputTokens: cfg.RuntimeJudgment.SessionMemory.MaxInputTokens,
	}, time.Duration(cfg.RuntimeJudgment.IntervalSeconds)*time.Second).WithEmbeddingSource(embeddingSource(models)).WithConcurrency(2)
	go func() {
		if err := judgmentWorker.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("研判 Worker 退出", "error", err)
		}
	}()
	summaryWorker := jobs.NewSessionMemoryWorker(logger, store,
		func() (jobs.Model, error) { return models.Current() },
		jobs.SessionMemoryWorkerConfig{
			Enabled:            true,
			ProfileID:          cfg.RuntimeJudgment.SessionMemory.Summary.ProfileID,
			SegmentEvents:      cfg.RuntimeJudgment.SessionMemory.Summary.SegmentEvents,
			SegmentBytes:       cfg.RuntimeJudgment.SessionMemory.Summary.SegmentBytes,
			MaxCallsPerSession: cfg.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession,
			MaxInputTokens:     cfg.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens,
		}, 10*time.Second)
	go func() {
		if err := summaryWorker.Run(ctx); err != nil && ctx.Err() == nil {
			logger.Error("会话摘要 Worker 退出", "error", err)
		}
	}()
	// 评估 Worker、沙箱 Worker 和 Sweeper 都已在后台运行；收到关闭信号后等待
	// 在途执行完成（各自会以脱离取消的短上下文回写终态）再退出进程。
	<-ctx.Done()
	workers.Wait()
	return nil
}

// auditSignerFromPolicy adapts the deployment policy signing key to the audit
// Signer interface. The public key is parsed from the same key material so the
// store can pin it for checkpoint verification.
func auditSignerFromPolicy(signer *identity.PolicySigner) (audit.Signer, error) {
	pub, err := audit.ParsePublicKeyPEM(signer.PublicKeyPEM())
	if err != nil {
		return nil, err
	}
	return audit.FunctionSigner{
		SignFn:     signer.Sign,
		KeyIDValue: signer.KeyID(),
		Public:     pub,
	}, nil
}

// ensureBootstrapped seeds the single Organization, built-in roles and the
// admin account exactly once, on an empty database. It never re-creates the
// default credentials on an already-seeded database.
func ensureBootstrapped(ctx context.Context, store identity.Store, logger *slog.Logger) error {
	bootstrapped, err := store.IsBootstrapped(ctx)
	if err != nil {
		return err
	}
	if bootstrapped {
		return nil
	}

	adminHash, err := identity.HashPassword(bootstrapAdminPassword)
	if err != nil {
		return err
	}

	org := identity.Organization{ID: newUUID(), Name: bootstrapOrgName}
	roles := make([]identity.Role, 0, len(identity.BuiltinRoles))
	for name, perms := range identity.BuiltinRoles {
		roles = append(roles, identity.Role{
			Name:        name,
			DisplayName: identity.RoleDisplayNames[name],
			Permissions: perms,
		})
	}
	admin := identity.CreateUser{
		Username:           bootstrapAdminUsername,
		DisplayName:        "管理员",
		Role:               identity.RolePlatformAdmin,
		PasswordHash:       adminHash,
		MustChangePassword: true,
	}
	if err := store.Bootstrap(ctx, org, roles, admin); err != nil {
		return err
	}
	logger.Info("已初始化默认组织与管理员账号（首次登录需改密）")
	return nil
}

// newUUID returns a random RFC 4122 version 4 UUID string.
func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("crypto/rand 失败: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
