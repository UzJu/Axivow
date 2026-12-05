package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/config"
	modelegress "github.com/UzJu/Axivow/agent/internal/egress"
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
	// identMu guards the identity snapshot above: a re-enroll hot-updates it
	// from the reconnect supervisor while other goroutines read it.
	identMu  sync.RWMutex
	client   *transport.Client
	adapters *integration.Registry

	// capMu guards capSig, the last reported capability fingerprint.
	capMu  sync.Mutex
	capSig string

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

	// egressManager applies the platform model-endpoint egress policy. It is
	// built before the control stream starts so the first policy can be
	// applied immediately.
	egressManager   *modelegress.Manager
	egressExpiryGen uint64
	egressExpiryMu  sync.Mutex
	// egressExpiryTimer is replaced (and the previous one stopped) on every
	// policy update so stale expiry goroutines cannot accumulate.
	egressExpiryTimer *time.Timer
	egressSeq         uint64
	// egressVerified 是 runtime.egress.verified 的运行期值。配置文件只支持
	// 这个开关热加载：它决定后端是否下发给本端 egress 策略，必须能在不重启
	// 服务的情况下生效；其余 egress 结构配置仍在启动时读取。
	egressVerified atomic.Bool

	// statusMu guards status, the last self-check status reported to the
	// Control Plane. The health snapshot reports a degraded transport from it.
	statusMu sync.Mutex
	status   string

	// The transport package exposes no reconnect counter, so Run wraps the
	// runner and counts every control-stream attempt after the first.
	transportReconnects atomic.Uint64
	transportRuns       atomic.Uint64

	// healthStats is a test seam for spool stats. Production reads them from
	// the control client's queue.
	healthStats func() spool.Stats

	// healthInterval overrides the default 30s snapshot cadence in tests.
	healthInterval time.Duration
	// healthStopped prevents the periodic writer from recreating the state
	// directory after a remote purge removed it.
	healthStopped atomic.Bool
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
	app := &App{
		logger:         logger,
		version:        version,
		config:         cfg,
		configPath:     configPath,
		runByID:        map[string]string{},
		modsSynthID:    "synthetic-mods-" + newRunID(),
		adapters:       registry,
		assetIndex:     newAssetIndex(),
		scanNow:        make(chan struct{}, 1),
		healthInterval: defaultHealthInterval,
	}
	app.egressVerified.Store(cfg.Runtime.Egress.Verified)
	return app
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
	holder, err := loadIdentityHolder(a.config.IdentityDirPath())
	if err != nil {
		a.logger.Error("Agent 身份不可用，请先运行 `axivow-agent enroll`", "error", err)
		return err
	}
	// 既有安装的身份目录可能仍是 ProgramData 继承 ACL；每次启动都收紧一次，
	// 保证设备令牌只有 SYSTEM/Administrators 可读（Windows）。
	if err := platform.SecurePrivateDir(a.config.IdentityDirPath()); err != nil {
		a.logger.Warn("收紧身份目录 ACL 失败，设备令牌可能被其他本机用户读取", "error", err)
	}
	a.applyIdentity(holder.Snapshot())

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.stop = cancel
	stopUpgradeDeadline := a.startUpgradeDeadline()
	defer stopUpgradeDeadline()
	ctx = runCtx
	a.logFullDiskAccess()
	// The helper cannot reach the Backend itself: the daemon keeps the token and
	// publishes session risk to the shared cache the helper reads per hook.
	a.startSessionRiskPoller(ctx, holder.Token)

	conn, err := a.dial(holder.Token)
	if err != nil {
		a.logger.Error("建立 gRPC 连接失败", "error", err)
		return err
	}
	defer conn.Close()

	queueDir := filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "queue")
	if err := os.MkdirAll(queueDir, 0o700); err != nil {
		a.logger.Error("创建本地事件队列目录失败", "error", err)
		return err
	}
	// Windows 上队列目录会继承 ProgramData 的 BUILTIN\Users 读取权限，
	// queue.key 必须在打开队列前收紧到 SYSTEM/Administrators。
	if err := platform.SecurePrivateDir(queueDir); err != nil {
		a.logger.Warn("收紧队列目录 ACL 失败，队列密钥可能被其他本机用户读取", "error", err)
	}
	sp, err := spool.OpenFileSpoolWithOptions(queueDir, spool.Options{
		MaxBytes:     a.config.State.SpoolMaxBytes,
		SegmentBytes: a.config.State.SpoolSegmentBytes,
		SyncMode:     spool.SyncModeFromString(a.config.State.SpoolSyncMode),
		SyncInterval: time.Duration(a.config.State.SpoolSyncIntervalMS) * time.Millisecond,
		// 迁移 v1 大队列时跟随 daemon ctx：服务停止能立即取消迁移并回滚，
		// 不再卡住 SCM 停止直到超时。
		Context: ctx,
	})
	if err != nil {
		a.logger.Error("打开本地事件队列失败", "error", err)
		return err
	}
	defer sp.Close()
	client := transport.NewClient(a.logger, conn, sp, holder.InstallationID(), a.version, runtime.GOOS, runtime.GOARCH)
	client.SetHeartbeatInterval(time.Duration(a.config.Runtime.HeartbeatSeconds) * time.Second)
	a.client = client
	a.setStatus("ok")
	a.initModelEgress(ctx)
	// 退出路径统一恢复出口规则：YAML 与平台模型链共用一张表，RevertAll 兜底。
	defer a.shutdownEgress()
	confirmStartupUpgrade := a.startupUpgradeReporter(client)
	client.SetCallbacks(transport.Callbacks{
		OnPolicy:       a.applyPolicy,
		OnCommand:      a.handleCommand,
		OnUpgradeOffer: a.handleUpgradeOffer,
		OnReady:        confirmStartupUpgrade,
		OnConnect: func() {
			a.setStatus("ok")
			a.resendSnapshots()
		},
	})
	// worker 生命周期绑定 daemon ctx（不是单条流）：断线不中断正在执行的
	// kill/uninstall，结果帧留在 outbox 等待下一条流。
	client.Start(ctx)

	// 系统层出口强制：在 Hook 被绕过时仍按本地 YAML 规则阻断。失败只记录
	// 覆盖缺口，不阻止 Agent 启动；退出时恢复本机网络。
	restoreEgress := a.applyEgress(ctx, client)
	defer restoreEgress()

	// 后台循环计入 bg：Run 退出前必须等它们停止，之后才允许关闭 spool。
	var bg sync.WaitGroup
	launch := func(fn func()) {
		bg.Add(1)
		go func() {
			defer bg.Done()
			fn()
		}()
	}
	launch(func() { a.discoveryLoop(ctx, client) })
	launch(func() { a.eventLoop(ctx, client) })
	launch(func() { a.watchEgressConfig(ctx) })
	a.startCollectors(ctx, client, &bg)
	// W6b 维护清理器：启动立即清理一次，之后按 maintenance_interval_seconds 周期执行。
	// 健康快照每 30 秒原子写入 state.health_file；两者都不阻塞事件路径。
	launch(func() { a.runMaintenance(ctx) })
	launch(func() { a.runHealthLoop(ctx) })

	// Mods bridge: a loopback-only HTTP endpoint that the installed Claude Code
	// Mods plugin posts observations to. The capability is rotated on each
	// daemon start and persisted with the new URL; the plugin reloads the state.
	closeMods := func() {}
	if c, err := a.startModsBridge(ctx); err != nil {
		a.logger.Warn("Mods bridge 不可用，Mods 观察将不可用", "error", err)
		a.setStatus("degraded")
	} else {
		closeMods = c
	}
	closeJudge := func() {}
	if c, err := a.startJudgeBridge(ctx); err != nil {
		a.logger.Warn("Judge bridge 不可用，本次运行不做同步语义研判", "error", err)
	} else {
		closeJudge = c
	}

	// 显式关闭序列（shutdown.go）：先 cancel，等后台循环与 transport worker
	// 退出（含正在执行的 kill/uninstall），再关 bridge；最后才由下方 defer
	// 关闭 egress/spool/conn。该 defer 最后注册，保证最先执行。
	defer func() {
		(&shutdownSequence{
			cancel:  cancel,
			loops:   &bg,
			client:  client,
			closers: []func(){closeMods, closeJudge},
		}).Close()
	}()

	// 首轮能力指纹上报；之后 discovery 每轮只在能力变化时重报。
	a.reportCapabilities(client)

	a.logger.Info("Agent 已启动", "installation_id", holder.InstallationID(), "backend", a.config.Backend.Endpoint)
	if a.config.Backend.AllowPlaintext {
		a.logger.Warn("已启用 backend.allow_plaintext：注册码与设备令牌将以明文传输，仅限实验环境")
	}
	if !a.config.Backend.GRPCTLS.EffectiveEnabled(a.config.Backend.GRPCAddr) && a.config.Backend.GRPCTLS.AllowInsecure {
		a.logger.Warn("已显式 backend.grpc_tls.allow_insecure：gRPC 设备令牌将明文传输，仅限实验环境", "grpc_addr", a.config.Backend.GRPCAddr)
	}

	supervisor := &reconnectSupervisor{
		Client: reconnectCountingRunner{
			inner:      client,
			runs:       &a.transportRuns,
			reconnects: &a.transportReconnects,
		},
		Reload:    func() (bool, error) { return holder.ReloadAndApply(a) },
		SetStatus: a.setStatus,
		Backoff:   newReconnectBackoff(),
		AuthRetry: authRetryInterval,
		Logger:    a.logger,
	}
	return supervisor.Loop(ctx)
}

// dial 建立 gRPC 连接。Agent 不使用客户端证书；每个 RPC 通过
// PerRPCCredentials 携带 `authorization: Bearer <agent_token>`。控制流是否
// 加密由 backend.grpc_tls 决定：显式 enabled 优先，省略时回环默认明文、
// 非回环默认 TLS；明文非回环必须显式 allow_insecure。
func (a *App) dial(token func() string) (*grpc.ClientConn, error) {
	auth, err := transport.NewBearerCredentialsFunc(token)
	if err != nil {
		return nil, err
	}
	tlsCfg := a.config.Backend.GRPCTLS
	tlsEnabled := tlsCfg.EffectiveEnabled(a.config.Backend.GRPCAddr)
	creds := credentials.TransportCredentials(insecure.NewCredentials())
	if tlsEnabled {
		tlsConfig := &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: tlsCfg.ServerName,
		}
		if caFile := tlsCfg.CAFile; caFile != "" {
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
	} else {
		host, _, splitErr := net.SplitHostPort(a.config.Backend.GRPCAddr)
		loopback := false
		if splitErr == nil {
			host = strings.Trim(host, "[]")
			ip := net.ParseIP(host)
			loopback = strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback())
		}
		if tlsCfg.AllowInsecure {
			a.logger.Warn("gRPC 控制流未加密：已显式 allow_insecure，设备令牌将明文传输，仅限实验环境", "grpc_addr", a.config.Backend.GRPCAddr)
		} else if !loopback {
			a.logger.Warn("gRPC 地址非回环但未启用 TLS，设备令牌将明文传输", "grpc_addr", a.config.Backend.GRPCAddr)
		}
	}
	return grpc.NewClient(a.config.Backend.GRPCAddr,
		grpc.WithTransportCredentials(creds),
		grpc.WithPerRPCCredentials(auth),
		// keepalive 负责发现死 TCP；应用层看门狗兜底“能发不能收”。Backend 的
		// EnforcementPolicy.MinTime 必须 ≤ keepalive.Time（发布门禁）。
		grpc.WithKeepaliveParams(keepaliveParams(time.Duration(a.config.Runtime.HeartbeatSeconds)*time.Second)),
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
		// D4：/run/axivow handoff 是 bridge 状态的权威来源；daemon 不再直接
		// 写每个用户的 home，helper 以用户身份读取 handoff 后写入自己的
		// ~/.axivow。这里重写一次 handoff，把刚启动的 Judge bridge 也带进去。
		a.writeUserModBridgeStates(filepath.Join(filepath.Dir(statePath), "mods-bridge.json"))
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
	ident := a.identitySnapshot()
	resp, err := a.client.AuthorizeRuntimeAction(ctx, &agentv1.AuthorizeRuntimeActionRequest{
		OrganizationId:  strings.TrimSpace(ident.OrganizationID),
		InstallationId:  ident.InstallationID,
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

// writeUserJudgeBridgeStates 已移除：/run/axivow handoff 是唯一权威来源，
// helper 以用户身份读取后写自己的 ~/.axivow。daemon 不再跨用户写 home。

// startModsBridge starts the loopback Mods bridge and returns a closer. The
// capability is rotated on start and stored with the actual listen URL.
func (a *App) startModsBridge(ctx context.Context) (func(), error) {
	statePath := filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "mods-bridge.json")
	state, err := modsbridge.LoadOrCreateState(statePath)
	if err != nil {
		return nil, err
	}
	srv, err := modsbridge.Start(a.modsBridgeOptions(state))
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

// modsBridgeOptions maps the YAML queue budget into the bridge. The bridge has
// its own 32 MiB default; passing the configured value keeps runtime and
// config in one place and lets operators lower the memory ceiling.
func (a *App) modsBridgeOptions(state modsbridge.State) modsbridge.Options {
	return modsbridge.Options{
		Addr:          modsbridge.DefaultLoopbackAddr,
		Capability:    state.Capability,
		QueueMaxBytes: a.config.Runtime.ModsQueueMaxBytes,
		Sink:          a.ingestModsEvent,
	}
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
	a.applyIdentity(enrollment.Identity{InstallationID: id, EndpointID: "local"})
	closeMods, err := a.startModsBridge(ctx)
	if err != nil {
		a.logger.Warn("Mods bridge 不可用，Mods 观察将不可用", "error", err)
	} else {
		defer closeMods()
	}
	var bg sync.WaitGroup
	a.startCollectors(ctx, nil, &bg)
	restoreEgress := a.applyEgress(ctx, nil)
	defer restoreEgress()
	// 离线模式同样在退出时删除整表，避免留下空的 axivow_egress 表。
	defer a.shutdownEgress()
	bg.Add(1)
	go func() {
		defer bg.Done()
		a.discoveryLoop(ctx, nil)
	}()
	a.logger.Info("Agent 以离线模式运行：不连接 Backend；资产写入 assets-snapshot.json，事件写入本地 spool",
		"installation_id", id, "event_spool", a.config.EventSpoolPath())
	<-ctx.Done()
	bg.Wait()
	return nil
}
