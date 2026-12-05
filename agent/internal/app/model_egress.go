package app

import (
	"context"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	modelegress "github.com/UzJu/Axivow/agent/internal/egress"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const modelEgressApplyTimeout = 20 * time.Second

// explainEgressBlock 让 Mods 插件把一次网络失败归因到当前出口策略。
// 只有策略要求阻断且至少一个执行层已应用时，插件才会向用户表述为
// “被 Axivow 拦截”；否则只能说明策略要求阻断但终端未生效。Message 是
// 策略配置的拦截文案（支持占位符），插件优先使用它。
func (a *App) explainEgressBlock(req modsbridge.ExplainRequest) modsbridge.ExplainResult {
	if a.egressManager == nil {
		return modsbridge.ExplainResult{}
	}
	ruleID, blocked, enforced, message := a.egressManager.BlockedBy(req.Host, req.Port, strings.TrimSpace(req.Product))
	return modsbridge.ExplainResult{Blocked: blocked, Enforced: enforced, RuleID: ruleID, Message: message}
}

// modelEgressCapability declares whether this Agent can consume
// spec.runtime.egress. It stays pending_review until the deployment asserts
// that this platform was validated in a test VM.
func (a *App) modelEgressCapability() adapter.Capability {
	cap := adapter.Capability{
		Name:           "policy:egress:v1",
		ProductVersion: a.version,
		Surface:        coreCapabilitySurface,
	}
	switch {
	case !platformegress.Supported():
		cap.State = adapter.CapabilityUnsupported
		cap.Reason = "当前平台没有系统出口规则实现"
	case !a.egressVerified.Load():
		cap.State = adapter.CapabilityPendingReview
		cap.Reason = "runtime.egress.verified 被显式设为 false；重新置 true 后自动上报 supported"
	default:
		cap.State = adapter.CapabilitySupported
		cap.Reason = "模型地址出口控制已启用：DNS 与 IP 规则层"
	}
	return cap
}

// initModelEgress builds the manager with the control-plane endpoints that
// must never be blocked. Resolution failure is logged; the manager then relies
// on the platform safety check.
func (a *App) initModelEgress(ctx context.Context) {
	spec := platformegress.Spec{Enabled: true, DefaultAction: string(platformegress.ActionDeny)}
	protected, err := a.egressProtectedEndpoints(spec, ctx)
	if err != nil {
		a.logger.Warn("模型出口保护端点解析失败，IP 规则层将缺少显式放行", "error", err)
	}
	dnsCfg := a.config.Runtime.Egress.LocalDNS
	stateFile := dnsCfg.StateFile
	if stateFile == "" {
		stateFile = filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "egress-dns-state.json")
	}
	// D3=B：YAML 与平台模型规则共用一个协调器、一张表、两条链。协调器状态
	// 与策略缓存同目录，启动时据此清理崩溃遗留的孤儿表。
	coordinator := modelegress.NewCoordinator(
		platformegress.NewExecutor(),
		modelegress.StatePathForDir(filepath.Dir(a.config.PolicyCachePath())),
	)
	a.egressManager = modelegress.NewManager(protected,
		modelegress.WithIPRuleApplier(coordinator),
		modelegress.WithLocalDNS(modelegress.LocalDNSOptions{
			Enabled:      dnsCfg.Enabled,
			Listen:       dnsCfg.Listen,
			Upstream:     dnsCfg.Upstream,
			SetSystemDNS: dnsCfg.SetSystemDNS,
			StateFile:    stateFile,
		}),
		modelegress.WithProxy(modelegress.ProxyOptions{
			Enabled:        a.config.Runtime.Egress.Proxy.Enabled,
			Listen:         a.config.Runtime.Egress.Proxy.Listen,
			SetSystemProxy: a.config.Runtime.Egress.Proxy.SetSystemProxy,
			StateFile:      proxyStateFile(a.config.Runtime.Egress.Proxy.StateFile, a.config.PolicyCachePath()),
			PACEnabled:     a.config.Runtime.Egress.Proxy.PACEnabled,
			PACFile:        pacFile(a.config.Runtime.Egress.Proxy.PACFile, a.config.PolicyCachePath()),
			PACStateFile:   pacStateFile(a.config.Runtime.Egress.Proxy.PACStateFile, a.config.PolicyCachePath()),
		}),
		modelegress.WithConfigAdmission(modelegress.ConfigAdmissionOptions{
			Enabled:   a.config.Runtime.Egress.ConfigAdmission.Enabled,
			Path:      managedSettingsPath(a.config.Runtime.Egress.ConfigAdmission.Path),
			StateFile: managedSettingsStateFile(a.config.Runtime.Egress.ConfigAdmission.StateFile, a.config.PolicyCachePath()),
		}),
		modelegress.WithProductConfigAdmission(productConfigOptions(a.discoveryHomes(), a.config.PolicyCachePath())),
	)
	reconcileCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := a.egressManager.Reconcile(reconcileCtx); err != nil {
		a.logger.Warn("启动清理遗留出口规则失败", "error", err)
	}
}

// applyModelEgress applies or reverts the platform egress policy after a
// signature-verified policy bundle has been cached.
func (a *App) applyModelEgress(bundle runtime.PolicyBundle) {
	if a.egressManager == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), modelEgressApplyTimeout)
	defer cancel()
	if bundle.Runtime.Egress != nil {
		policy := bundle.Runtime.Egress.ForInstallation(a.currentInstallationID())
		if err := a.egressManager.Apply(ctx, policy, policy.PublishMode(string(bundle.Runtime.Mode))); err != nil {
			a.logger.Error("模型地址出口策略应用失败", "error", err)
		}
	} else {
		// 即使本进程尚未报告任何 applied 层，也要按状态文件撤销上一进程遗留
		// 的 model 链（重启后策略不再包含 egress 的场景）。
		if err := a.egressManager.Revert(ctx, "policy_without_egress"); err != nil {
			a.logger.Warn("撤销模型地址出口策略失败", "error", err)
		}
	}
	a.sendEgressReport()
	a.scheduleEgressExpiry(bundle)
}

// scheduleEgressExpiry enforces fail_mode at snapshot expiry. A newer policy
// stops the previous timer before starting a new one, so concurrent snapshots
// cannot accumulate sleeping goroutines.
func (a *App) scheduleEgressExpiry(bundle runtime.PolicyBundle) {
	if a.egressManager == nil {
		return
	}
	gen := atomic.AddUint64(&a.egressExpiryGen, 1)
	expires := bundle.Runtime.ExpiresAtUnixNano
	// Any new snapshot supersedes the previous expiry, including one without
	// an expiration: a stale timer must never revert the new policy.
	a.egressExpiryMu.Lock()
	defer a.egressExpiryMu.Unlock()
	if a.egressExpiryTimer != nil {
		a.egressExpiryTimer.Stop()
		a.egressExpiryTimer = nil
	}
	if expires <= 0 {
		return
	}
	wait := time.Until(time.Unix(0, expires))
	if wait <= 0 {
		wait = 0
	}
	policy := a.egressManager.Policy()
	a.egressExpiryTimer = time.AfterFunc(wait, func() {
		if atomic.LoadUint64(&a.egressExpiryGen) != gen {
			return
		}
		if policy.Enforcement.FailMode == modelegress.FailHold {
			a.logger.Warn("模型地址出口策略已过期，按 fail_mode=hold 保留现有规则")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), modelEgressApplyTimeout)
		defer cancel()
		if err := a.egressManager.Revert(ctx, "policy_expired_revert"); err != nil {
			a.logger.Warn("策略过期后撤销出口规则失败", "error", err)
		}
		a.sendEgressReport()
	})
}

// sendEgressFrame 可在测试中替换，避免为观察一次上报构造真实控制流。
var sendEgressFrame = func(c *transport.Client, report *agentv1.EgressReport) {
	c.SendEgressReport(report)
}

// sendEgressReport publishes the current enforcement state. It never reports a
// block without an applied layer.
func (a *App) sendEgressReport() {
	if a.egressManager == nil || a.client == nil {
		return
	}
	a.snapshotMu.Lock()
	snapshots := append([]*agentv1.AssetSnapshot(nil), a.lastSnapshots...)
	a.snapshotMu.Unlock()
	status := a.egressManager.Status()
	addresses := make([]string, 0, len(snapshots))
	for _, snapshot := range snapshots {
		for _, item := range snapshot.GetItems() {
			if item.GetAssetType() != agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT {
				continue
			}
			if address := modelegress.AddressFromMetadata(item.GetMetadata().AsMap()); address != "" {
				addresses = append(addresses, address)
			}
		}
	}
	probes := probeModelAddresses(context.Background(), addresses)
	proxyByHost := map[string]modelegress.ProxyRecord{}
	for _, record := range a.egressManager.ProxyRecords() {
		proxyByHost[record.Host] = record
	}
	report := &agentv1.EgressReport{
		ReportId:           newCoverageEventID(),
		SnapshotSeq:        atomic.AddUint64(&a.egressSeq, 1),
		PolicyVersion:      a.egressManager.Policy().Revision,
		PolicyRevision:     a.egressManager.Policy().Revision,
		PolicySource:       status.PolicySource,
		HasEgressPolicy:    len(status.Layers) > 0 && status.PolicySource == "platform",
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
		Capabilities:       egressCapabilities(status),
		ApplyResults:       egressApplyResults(status),
	}
	for _, snapshot := range snapshots {
		for _, item := range snapshot.GetItems() {
			if item.GetAssetType() != agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT {
				continue
			}
			metadata := item.GetMetadata().AsMap()
			address := modelegress.AddressFromMetadata(metadata)
			if address == "" {
				continue
			}
			product := item.GetAgentProduct()
			host := modelegress.HostFromAddress(address)
			decision := a.egressManager.Decide(host, product)
			probe := probes[address]
			drift := egressDrift(decision, status)
			observedState, evidenceSource := observedStateForProbe(decision, probe), "probe"
			if record, ok := proxyByHost[host]; ok {
				evidenceSource = "proxy"
				if record.Decision == "blocked" {
					observedState = "blocked_by_proxy"
				} else {
					observedState = "allowed"
					if decision.Expectation == modelegress.ActionBlock {
						drift = appendDrift(drift, "policy_unenforced")
					}
				}
			}
			if decision.Expectation == modelegress.ActionBlock && observedState == "allowed" && layerApplied(status) {
				drift = appendDrift(drift, "policy_unenforced")
			}
			report.Endpoints = append(report.Endpoints, &agentv1.ModelEndpointEgress{
				AssetId:         item.GetAssetId(),
				AddressKey:      address,
				Host:            host,
				Port:            addressPort(address),
				AgentProduct:    product,
				Expectation:     decision.Expectation,
				EffectiveAction: decision.Expectation,
				Enforcement:     egressLayerResults(status),
				Observed: &agentv1.ObservedEvidence{
					State:          observedState,
					EvidenceSource: evidenceSource,
					AtUnixNano:     time.Now().UTC().UnixNano(),
				},
				Drift: drift,
			})
		}
	}
	sendEgressFrame(a.client, report)
}

func egressCapabilities(status modelegress.Status) []*agentv1.LayerCapability {
	seen := map[string]bool{}
	out := make([]*agentv1.LayerCapability, 0, len(status.Layers))
	for _, layer := range status.Layers {
		if layer.Layer == "" || seen[layer.Layer] {
			continue
		}
		seen[layer.Layer] = true
		capability := "unsupported"
		switch layer.State {
		case modelegress.StateApplied:
			capability = "enforce"
		case modelegress.StatePartial:
			// 部分生效（如 DNS 未真正接管）不得上报 enforce。
			capability = "pending_review"
		case modelegress.StateOff:
			capability = "observe"
		}
		out = append(out, &agentv1.LayerCapability{
			Layer:      layer.Layer,
			Capability: capability,
			Reason:     layer.Reason,
		})
	}
	return out
}

func egressApplyResults(status modelegress.Status) []*agentv1.LayerApplyResult {
	out := make([]*agentv1.LayerApplyResult, 0, len(status.Layers))
	for _, layer := range status.Layers {
		out = append(out, &agentv1.LayerApplyResult{Layer: layer.Layer, State: layer.State, Reason: layer.Reason})
	}
	return out
}

func egressLayerResults(status modelegress.Status) []*agentv1.LayerResult {
	out := make([]*agentv1.LayerResult, 0, len(status.Layers))
	for _, layer := range status.Layers {
		out = append(out, &agentv1.LayerResult{Layer: layer.Layer, State: layer.State, Reason: layer.Reason})
	}
	return out
}

func egressDrift(decision modelegress.Decision, status modelegress.Status) []string {
	if decision.Expectation != modelegress.ActionBlock {
		return nil
	}
	for _, layer := range status.Layers {
		if layer.State == modelegress.StateApplied || layer.State == modelegress.StatePartial {
			return nil
		}
	}
	return []string{"policy_unenforced"}
}

func layerApplied(status modelegress.Status) bool {
	for _, layer := range status.Layers {
		if layer.State == modelegress.StateApplied || layer.State == modelegress.StatePartial {
			return true
		}
	}
	return false
}

func appendDrift(drift []string, item string) []string {
	for _, existing := range drift {
		if existing == item {
			return drift
		}
	}
	return append(drift, item)
}

func observedStateForProbe(decision modelegress.Decision, probe modelProbeResult) string {
	if probe.State == "blocked_by_resolver" {
		return "blocked_by_resolver"
	}
	if probe.State == "allowed" {
		return "allowed"
	}
	if decision.Expectation != modelegress.ActionBlock {
		return ""
	}
	return "not_enforced_unknown"
}

func addressPort(address string) int32 {
	u, err := url.Parse(address)
	if err != nil {
		return 443
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port <= 0 {
		return 443
	}
	return int32(port)
}

func managedSettingsPath(configured string) string {
	if configured != "" {
		return configured
	}
	return modelegress.DefaultManagedSettingsPath()
}

func managedSettingsStateFile(configured, policyCachePath string) string {
	if configured != "" {
		return configured
	}
	return filepath.Join(filepath.Dir(policyCachePath), "egress-config-state.json")
}

func proxyStateFile(configured, policyCachePath string) string {
	if configured != "" {
		return configured
	}
	return filepath.Join(filepath.Dir(policyCachePath), "egress-proxy-state.json")
}

func pacFile(configured, policyCachePath string) string {
	if configured != "" {
		return configured
	}
	return filepath.Join(filepath.Dir(policyCachePath), "egress-proxy.pac")
}

func pacStateFile(configured, policyCachePath string) string {
	if configured != "" {
		return configured
	}
	return filepath.Join(filepath.Dir(policyCachePath), "egress-pac-state.json")
}

// productConfigOptions derives per-user product config paths from the same
// homes discovery scans. Files that do not exist are skipped by the enforcer.
func productConfigOptions(homes []string, policyCachePath string) modelegress.ProductConfigOptions {
	opts := modelegress.ProductConfigOptions{
		StateFile: filepath.Join(filepath.Dir(policyCachePath), "egress-product-config-state.json"),
	}
	for _, home := range homes {
		opts.OpenClawPaths = append(opts.OpenClawPaths, filepath.Join(home, ".openclaw", "openclaw.json"))
		opts.CodexPaths = append(opts.CodexPaths, filepath.Join(home, ".codex", "config.toml"))
		opts.ClinePaths = append(opts.ClinePaths, filepath.Join(home, ".cline", "data", "globalState.json"))
	}
	return opts
}

// shutdownEgress restores every layer and deletes the shared Axivow table on
// Run exit. Errors are logged; shutdown must not block process termination.
func (a *App) shutdownEgress() {
	// Invalidate any in-flight expiry callback before stopping the timer.
	atomic.AddUint64(&a.egressExpiryGen, 1)
	a.egressExpiryMu.Lock()
	if a.egressExpiryTimer != nil {
		a.egressExpiryTimer.Stop()
		a.egressExpiryTimer = nil
	}
	a.egressExpiryMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), egressRestoreTimeout)
	defer cancel()
	if a.egressManager == nil {
		// 离线模式没有 model manager；用独立协调器确保整表被删除。
		if err := a.egressApplier().RevertAllRules(ctx); err != nil {
			a.logger.Error("停机恢复出口规则失败", "error", err)
		}
		return
	}
	if err := a.egressManager.RevertAllRules(ctx); err != nil {
		a.logger.Error("停机恢复出口规则失败", "error", err)
	}
}
