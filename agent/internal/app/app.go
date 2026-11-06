package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/spool"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const (
	adapterVersion = "0.1.0"
)

// App 装配 Agent 的生命周期：身份、发现、事件上报、策略接收与控制命令处理。
type App struct {
	logger         *slog.Logger
	version        string
	config         config.Config
	configPath     string
	installationID string
	organizationID string
	agentToken     string
	endpointID     string
	client         *transport.Client
	adapters       *integration.Registry

	runMu       sync.Mutex
	runByID     map[string]string // session id -> current run id
	modsSynthID string            // synthetic session id for Mods events without one
	stop        context.CancelFunc

	// Mods 事件是高频路径：策略文件只在启动/策略更新时读取一次，避免每条
	// 事件都读盘并重新解析 detector。
	modsPolicyMu       sync.RWMutex
	modsDetectors      agentruntime.DetectorSet
	modsDetectorsReady bool

	snapshotMu    sync.Mutex
	lastSnapshots []*agentv1.AssetSnapshot

	// assetIndex resolves Skill tool events to assets discovered by
	// discoveryLoop for the same product. Discovery replaces one product at a
	// time; event conversion only reads it.
	assetIndex *assetIndex

	// scanNow asks discoveryLoop to run a pass immediately. Buffered so a
	// command never blocks the control stream.
	scanNow chan struct{}
}

func New(logger *slog.Logger, version string, cfg config.Config, configPath string) *App {
	if logger == nil {
		logger = slog.Default()
	}
	registry := integration.DefaultAdapters()
	// 守护进程也可能触发安装/清理，必须使用 YAML 中的产品集成参数，而不是
	// adapter 默认值。发现同样要使用 YAML 指定的二进制与配置目录覆盖值。
	integration.ConfigureCursor(registry, cursorSettings(cfg))
	integration.ConfigureKiloCode(registry, cfg.Integrations.Kilocode.BinaryPath)
	integration.ConfigureQoder(registry, cfg.Integrations.Qoder.ConfigDir, cfg.Integrations.QoderCN.ConfigDir)
	integration.ConfigureDeepSeekHarness(registry, deepSeekHarnessSettings(cfg))
	return &App{
		logger:      logger,
		version:     version,
		config:      cfg,
		configPath:  configPath,
		runByID:     map[string]string{},
		modsSynthID: "synthetic-mods-" + newRunID(),
		adapters:    registry,
		assetIndex:  newAssetIndex(),
		scanNow:     make(chan struct{}, 1),
	}
}

// cursorSettings maps the YAML integrations.cursor block to adapter settings.
func cursorSettings(cfg config.Config) integration.CursorSettings {
	cursorCfg := cfg.Integrations.Cursor
	statePath := ""
	if cfg.PolicyCachePath() != "" {
		statePath = filepath.Join(filepath.Dir(cfg.PolicyCachePath()), "cursor-integration.json")
	}
	return integration.CursorSettings{
		Enabled:        cursorCfg.IsEnabled(),
		Scope:          cursorCfg.Scope,
		ProjectRoots:   cfg.CursorProjectRoots(),
		TimeoutSeconds: cursorCfg.TimeoutSeconds(),
		FailClosed:     cursorCfg.FailClosed,
		StatePath:      statePath,
		EvidencePath:   integration.EvidencePathForSpool(cfg.EventSpoolPath()),
	}
}

// deepSeekHarnessSettings maps integrations.deepseek_harness to the adapter
// settings. Profile and home decide instance identity, so the daemon applies
// them before any discovery or hook pass.
func deepSeekHarnessSettings(cfg config.Config) integration.DeepSeekHarnessSettings {
	dsh := cfg.Integrations.DeepSeekHarness
	return integration.DeepSeekHarnessSettings{
		Enabled:            dsh.IsEnabled(),
		Home:               dsh.Home,
		Profile:            dsh.Profile,
		BinaryPath:         dsh.BinaryPath,
		HookTimeoutSeconds: dsh.HookTimeoutSeconds,
		FailClosed:         dsh.FailClosed,
		MaxObserveInflight: dsh.MaxObserveInflight,
	}
}

// adapterList returns the registered adapters in stable product order. It
// falls back to the built-in registry so tests and offline callers can build an
// App without wiring every dependency.
func (a *App) adapterList() []integration.Adapter {
	registry := a.adapters
	if registry == nil {
		registry = integration.DefaultAdapters()
	}
	ids := registry.List()
	out := make([]integration.Adapter, 0, len(ids))
	for _, id := range ids {
		if adapter, ok := registry.Get(id); ok {
			out = append(out, adapter)
		}
	}
	return out
}

// claudeAdapter returns the Claude Code adapter when it is registered. Mods
// events are a Claude Code-specific surface.
func (a *App) claudeAdapter() (integration.Adapter, bool) {
	registry := a.adapters
	if registry == nil {
		registry = integration.DefaultAdapters()
	}
	return registry.Get("claude-code")
}

// Run 启动 Agent daemon，直到 ctx 取消。
func (a *App) Run(ctx context.Context) error {
	if a.config.Backend.Offline {
		return a.runOffline(ctx)
	}
	identity, err := enrollment.LoadIdentity(a.config.IdentityDirPath())
	if err != nil {
		a.logger.Error("Agent 身份不可用，请先运行 `axivow-agent enroll`", "error", err)
		return err
	}
	a.installationID = identity.InstallationID
	a.organizationID = identity.OrganizationID
	a.agentToken = identity.AgentToken
	a.endpointID = identity.EndpointID

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.stop = cancel
	ctx = runCtx
	a.logFullDiskAccess()
	// The helper cannot reach the Backend itself: the daemon keeps the token and
	// publishes session risk to the shared cache the helper reads per hook.
	a.startSessionRiskPoller(ctx)

	conn, err := a.dial(identity.AgentToken)
	if err != nil {
		a.logger.Error("建立 gRPC 连接失败", "error", err)
		return err
	}
	defer conn.Close()

	sp, err := spool.OpenFileSpool(filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "queue"), a.config.State.SpoolMaxBytes)
	if err != nil {
		a.logger.Error("打开本地事件队列失败", "error", err)
		return err
	}
	client := transport.NewClient(a.logger, conn, sp, identity.InstallationID, a.version, runtime.GOOS, runtime.GOARCH)
	client.SetHeartbeatInterval(time.Duration(a.config.Runtime.HeartbeatSeconds) * time.Second)
	client.SetStatus("ok")
	a.client = client
	client.SetCallbacks(transport.Callbacks{
		OnPolicy:       a.applyPolicy,
		OnCommand:      a.handleCommand,
		OnUpgradeOffer: a.handleUpgradeOffer,
		OnConnect:      a.resendSnapshots,
	})
	a.reportPendingUpgrade(client)

	// 系统层出口强制：在 Hook 被绕过时仍按本地 YAML 规则阻断。失败只记录
	// 覆盖缺口，不阻止 Agent 启动；退出时恢复本机网络。
	restoreEgress := a.applyEgress(ctx, client)
	defer restoreEgress()

	go a.discoveryLoop(ctx, client)
	go a.eventLoop(ctx, client)
	a.startCollectors(ctx, client)

	// Mods bridge: a loopback-only HTTP endpoint that the installed Claude Code
	// Mods plugin posts observations to. The capability is rotated on each
	// daemon start and persisted with the new URL; the plugin reloads the state.
	if closeMods, err := a.startModsBridge(ctx); err != nil {
		a.logger.Warn("Mods bridge 不可用，Mods 观察将不可用", "error", err)
		client.SetStatus("degraded")
	} else {
		defer closeMods()
	}
	if closeJudge, err := a.startJudgeBridge(ctx); err != nil {
		a.logger.Warn("Judge bridge 不可用，本次运行不做同步语义研判", "error", err)
	} else {
		defer closeJudge()
	}

	client.SetCapabilities(a.aggregateCapabilities(a.capabilityHome()))

	a.logger.Info("Agent 已启动", "installation_id", identity.InstallationID, "backend", a.config.Backend.Endpoint)
	if a.config.Backend.AllowPlaintext {
		a.logger.Warn("已启用 backend.allow_plaintext：注册码与设备令牌将以明文传输，仅限实验环境")
	}
	if strings.HasPrefix(a.config.Backend.Endpoint, "https://") && !a.config.Backend.GRPCTLS.Enabled {
		a.logger.Warn("控制平面使用 HTTPS，但 gRPC 控制流未启用 TLS；非回环部署应设置 backend.grpc_tls.enabled=true")
	}

	backoff := time.Second
	for {
		err := client.Run(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if status.Code(err) == codes.Unauthenticated {
			a.logger.Error("Agent 令牌无效或已被撤销（gRPC Unauthenticated），请重新运行 `axivow-agent enroll`", "error", err, "backoff", backoff)
		} else {
			a.logger.Warn("控制流断开，准备重连", "error", err, "backoff", backoff)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > time.Minute {
			backoff = time.Minute
		}
	}
}

// dial 建立 gRPC 连接。Agent 不使用客户端证书；每个 RPC 通过
// PerRPCCredentials 携带 `authorization: Bearer <agent_token>`。控制流是否
// 加密由 backend.grpc_tls 决定，非回环部署应启用。
func (a *App) dial(agentToken string) (*grpc.ClientConn, error) {
	auth, err := transport.NewBearerCredentials(agentToken)
	if err != nil {
		return nil, err
	}
	creds := credentials.TransportCredentials(insecure.NewCredentials())
	if a.config.Backend.GRPCTLS.Enabled {
		tlsConfig := &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: a.config.Backend.GRPCTLS.ServerName,
		}
		if caFile := a.config.Backend.GRPCTLS.CAFile; caFile != "" {
			pemBytes, err := os.ReadFile(caFile)
			if err != nil {
				return nil, fmt.Errorf("读取 gRPC CA 失败: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pemBytes) {
				return nil, errors.New("gRPC CA 文件不含有效证书")
			}
			tlsConfig.RootCAs = pool
		}
		creds = credentials.NewTLS(tlsConfig)
	}
	return grpc.NewClient(a.config.Backend.GRPCAddr,
		grpc.WithTransportCredentials(creds),
		grpc.WithPerRPCCredentials(auth),
		// The default 4 MiB receive limit rejected a 5.2 MiB upstream batch.
		// Batches are byte-capped in transport.flush; these limits also cover a
		// single large event and future policy snapshots.
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(8<<20),
			grpc.MaxCallSendMsgSize(8<<20),
		),
	)
}

// startJudgeBridge starts the loopback bridge used by the per-user helper for
// synchronous adjudication. The helper only sees a capability and URL; the
// daemon keeps the Backend token and the gRPC connection.
func (a *App) startJudgeBridge(ctx context.Context) (func(), error) {
	if a.client == nil {
		return nil, errors.New("Judge bridge 需要已建立的 Backend 连接")
	}
	statePath := filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "judge-bridge.json")
	capability, err := judgebridge.NewCapability()
	if err != nil {
		return nil, err
	}
	srv, err := judgebridge.Start(judgebridge.Options{
		Addr:             "127.0.0.1:0",
		Capability:       capability,
		Handler:          a.judgeRemote,
		AuthorizeHandler: a.authorizeRemote,
	})
	if err != nil {
		return nil, err
	}
	state := judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}
	if err := judgebridge.SaveState(statePath, state); err != nil {
		a.logger.Warn("写入 Judge bridge 状态失败", "error", err)
	} else {
		a.writeUserJudgeBridgeStates(state)
	}
	a.logger.Info("Judge bridge 已启动", "url", srv.URL())
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	return func() { _ = srv.Close() }, nil
}

func (a *App) judgeRemote(ctx context.Context, req judgebridge.Request) (judgebridge.Response, error) {
	if a.client == nil {
		return judgebridge.Response{}, errors.New("Backend 连接不可用")
	}
	protoReq := &agentv1.JudgeRuntimeEventRequest{
		RequestId:      req.RequestID,
		PolicyVersion:  req.PolicyVersion,
		RuleId:         req.RuleID,
		ControlPoint:   req.ControlPoint,
		CurrentEventId: req.CurrentEventID,
		DeadlineUnixNano: time.Now().Add(
			time.Duration(req.DeadlineMS) * time.Millisecond,
		).UnixNano(),
	}
	if req.DeadlineMS <= 0 {
		protoReq.DeadlineUnixNano = time.Now().Add(2 * time.Second).UnixNano()
	}
	for _, event := range req.Events {
		fields, err := structpb.NewStruct(event.Normalized)
		if err != nil {
			fields = &structpb.Struct{}
		}
		protoReq.Events = append(protoReq.Events, &agentv1.RuntimeEvent{
			EventId:             event.EventID,
			Sequence:            event.Sequence,
			AgentProduct:        event.AgentProduct,
			ProductVersion:      event.ProductVersion,
			AdapterVersion:      event.AdapterVersion,
			Surface:             event.Surface,
			NativeEventName:     event.NativeEventName,
			NativeSchemaVersion: event.NativeSchemaVersion,
			SessionId:           event.NativeSessionID,
			NativeSessionId:     event.NativeSessionID,
			NativeAgentId:       event.NativeAgentID,
			NativeToolId:        event.NativeToolID,
			OsUserId:            event.OSUserID,
			AgentInstanceId:     event.AgentInstanceID,
			NormalizedFields:    fields,
			ObservedAtUnixNano:  event.ObservedAt.UnixNano(),
		})
	}
	resp, err := a.client.Judge(ctx, protoReq)
	if err != nil {
		return judgebridge.Response{}, err
	}
	return judgebridge.Response{
		Verdict:           resp.Verdict,
		RiskScore:         int(resp.RiskScore),
		Confidence:        resp.Confidence,
		Categories:        resp.Categories,
		Rationale:         resp.Rationale,
		RecommendedAction: resp.RecommendedAction,
		ErrorCode:         resp.ErrorCode,
		LatencyMS:         resp.LatencyMs,
		ModelProfile:      resp.ModelProfile,
		PromptVersion:     resp.PromptVersion,
		JudgmentID:        resp.JudgmentId,
		AlertID:           resp.AlertId,
		EffectiveAction:   resp.EffectiveAction,
		Enforceable:       resp.Enforceable,
		Shadow:            resp.Shadow,
		SemanticsVersion:  resp.SemanticsVersion,
	}, nil
}

// authorizeRemote forwards one synchronous tool/data authorization request to
// the Backend over the daemon's authenticated connection. An RPC failure is
// returned as an error: the helper applies its fail-closed policy and no
// decision is fabricated here.
func (a *App) authorizeRemote(ctx context.Context, req judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
	if a.client == nil {
		return judgebridge.AuthorizeResponse{}, errors.New("Backend 连接不可用")
	}
	resp, err := a.client.AuthorizeRuntimeAction(ctx, &agentv1.AuthorizeRuntimeActionRequest{
		OrganizationId:  strings.TrimSpace(a.organizationID),
		InstallationId:  a.installationID,
		Product:         req.Product,
		NativeSessionId: req.NativeSessionID,
		ToolName:        req.ToolName,
		Action:          req.Action,
		ParamsHash:      req.ParamsHash,
		ResourceJson:    req.ResourceJSON,
	})
	if err != nil {
		return judgebridge.AuthorizeResponse{}, fmt.Errorf("工具授权请求失败: %w", err)
	}
	if resp == nil {
		return judgebridge.AuthorizeResponse{}, errors.New("工具授权响应为空")
	}
	return judgebridge.AuthorizeResponse{
		Effect:            resp.Effect,
		ReasonCode:        resp.ReasonCode,
		GrantID:           resp.GrantId,
		ConstraintsJSON:   resp.ConstraintsJson,
		ApprovalRequestID: resp.ApprovalRequestId,
	}, nil
}

// writeUserJudgeBridgeStates copies the bridge state into each user's
// ~/.axivow directory. The helper runs as that user and cannot read the
// root-owned shared state.
func (a *App) writeUserJudgeBridgeStates(state judgebridge.State) {
	for _, home := range a.discoveryHomes() {
		path := judgebridge.StatePath(home)
		if err := judgebridge.SaveState(path, state); err != nil {
			a.logger.Warn("写入用户 Judge bridge 状态失败", "home", home, "error", err)
			continue
		}
		if err := platform.ChownToHomeOwner(path, home); err != nil {
			a.logger.Warn("设置用户 Judge bridge 状态属主失败", "home", home, "error", err)
		}
	}
}

// startModsBridge starts the loopback Mods bridge and returns a closer. The
// capability is rotated on start and stored with the actual listen URL.
func (a *App) startModsBridge(ctx context.Context) (func(), error) {
	statePath := filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "mods-bridge.json")
	state, err := modsbridge.LoadOrCreateState(statePath)
	if err != nil {
		return nil, err
	}
	srv, err := modsbridge.Start(modsbridge.Options{
		Addr:       modsbridge.DefaultLoopbackAddr,
		Capability: state.Capability,
		Sink:       a.ingestModsEvent,
	})
	if err != nil {
		return nil, err
	}
	if err := srv.SaveState(statePath); err != nil {
		a.logger.Warn("写入 Mods bridge 状态失败", "error", err)
	} else {
		a.writeUserModBridgeStates(statePath)
	}
	a.logger.Info("Mods bridge 已启动", "url", srv.URL())
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	return func() { _ = srv.Close() }, nil
}

// runOffline runs the Agent without a Control Plane. It creates a local
// installation id, starts the Mods bridge, OS probes and discovery, and writes
// events and an asset snapshot to local files. It never fabricates a backend
// connection or upload success.
func (a *App) runOffline(ctx context.Context) error {
	id, err := enrollment.EnsureInstallationID(a.config.IdentityDirPath())
	if err != nil {
		return fmt.Errorf("准备离线安装 ID: %w", err)
	}
	a.installationID = id
	a.endpointID = "local"
	closeMods, err := a.startModsBridge(ctx)
	if err != nil {
		a.logger.Warn("Mods bridge 不可用，Mods 观察将不可用", "error", err)
	} else {
		defer closeMods()
	}
	a.startCollectors(ctx, nil)
	restoreEgress := a.applyEgress(ctx, nil)
	defer restoreEgress()
	go a.discoveryLoop(ctx, nil)
	a.logger.Info("Agent 以离线模式运行：不连接 Backend；资产写入 assets-snapshot.json，事件写入本地 spool",
		"installation_id", id, "event_spool", a.config.EventSpoolPath())
	<-ctx.Done()
	return nil
}
