package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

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
		Addr:       "127.0.0.1:0",
		Capability: capability,
		Handler:    a.judgeRemote,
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
	return func() {
		_ = srv.Close()
		if err := a.closeModsBaselines(); err != nil {
			a.logger.Warn("关闭 Mods 工具基线失败", "error", err)
		}
	}, nil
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
		Explain:       a.explainEgressBlock,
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
	a.startUninstallDenialIngress(ctx)
	// 离线模式同样要维持每用户接入：本机安装/修复不依赖 Control Plane。
	// Linux 的 runUserRepair 是 no-op，由独立 systemd timer 执行。
	bg.Add(1)
	go func() {
		defer bg.Done()
		a.runUserRepair(ctx)
	}()
	a.logger.Info("Agent 以离线模式运行：不连接 Backend；资产写入 assets-snapshot.json，事件写入本地 spool",
		"installation_id", id, "event_spool", a.config.EventSpoolPath())
	<-ctx.Done()
	bg.Wait()
	return nil
}
