package egress

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

// Status is the last applied egress state. It is reported as-is; callers must
// not upgrade a failed or off layer to "blocked".
type Status struct {
	PolicyRevision string
	PolicySource   string
	EmergencyOff   bool
	Layers         []LayerResult
	Resolutions    []HostResolution
	LastAppliedAt  time.Time
}

// LocalDNSOptions configures the wildcard resolver. Enabled is false by
// default; SetSystemDNS additionally rewrites the host resolver.
type LocalDNSOptions struct {
	Enabled      bool
	Listen       string
	Upstream     string
	SetSystemDNS bool
	StateFile    string
}

// ManagerOption customizes the manager.
type ManagerOption func(*Manager)

// WithLocalDNS enables wildcard resolution and optional system DNS rewriting.
func WithLocalDNS(opts LocalDNSOptions) ManagerOption {
	return func(m *Manager) { m.dnsOpts = opts }
}

// ProxyOptions configures the loopback CONNECT proxy.
type ProxyOptions struct {
	Enabled        bool
	Listen         string
	SetSystemProxy bool
	StateFile      string
	// PACEnabled scopes the proxy to blocked names instead of all traffic.
	PACEnabled   bool
	PACFile      string
	PACStateFile string
}

// WithProxy enables the local filtering proxy.
func WithProxy(opts ProxyOptions) ManagerOption {
	return func(m *Manager) { m.proxyOpts = opts }
}

// Manager applies and reverts the local enforcement layers.
type Manager struct {
	mu            sync.Mutex
	resolver      *Resolver
	protected     []platformegress.ProtectedEndpoint
	ipApplier     IPRuleApplier
	policy        Policy
	mode          string
	status        Status
	emergency     bool
	now           func() time.Time
	dnsOpts       LocalDNSOptions
	dnsMu         sync.Mutex
	localDNS      *LocalDNS
	dnsRev        string
	proxyOpts     ProxyOptions
	proxyMu       sync.Mutex
	localProxy    *LocalProxy
	proxyRev      string
	configOpts    ConfigAdmissionOptions
	productConfig ProductConfigOptions
}

// WithIPRuleApplier routes model IP rules through the shared egress coordinator
// so YAML and platform rules coexist instead of replacing the whole table.
func WithIPRuleApplier(applier IPRuleApplier) ManagerOption {
	return func(m *Manager) { m.ipApplier = applier }
}

// NewManager builds a manager with the protected endpoints that must never be
// blocked (control plane and explicitly allowed model endpoints).
func NewManager(protected []platformegress.ProtectedEndpoint, opts ...ManagerOption) *Manager {
	m := &Manager{
		resolver:  NewResolver(10 * time.Minute),
		protected: protected,
		policy:    DefaultPolicy(),
		mode:      "observe",
		now:       time.Now,
		status:    Status{Layers: []LayerResult{}, LastAppliedAt: time.Now()},
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// Reconcile removes rules left by a previous run. It runs before the first
// policy is applied so a crash cannot leave hosts, firewall or DNS state that
// the new policy neither expects nor can overwrite.
func (m *Manager) Reconcile(ctx context.Context) error {
	_ = m.RevertConfig()
	_ = RestoreSystemProxy(m.proxyOpts.StateFile)
	_ = RestoreSystemPAC(m.proxyOpts.PACStateFile)
	dnsErr := RestoreSystemDNS(m.dnsOpts.StateFile)
	var ipErr error
	if m.ipApplier != nil {
		ipErr = m.ipApplier.ReconcileRules(ctx)
	} else {
		_, ipErr = RevertIPRules(ctx)
	}
	_, hostsErr := RevertHosts(ctx)
	if ipErr != nil {
		return ipErr
	}
	if dnsErr != nil {
		return dnsErr
	}
	return hostsErr
}

// Policy returns the last applied policy.
func (m *Manager) Policy() Policy {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy
}

// HasApplied reports whether any layer last reported applied or partial.
func (m *Manager) HasApplied() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, layer := range m.status.Layers {
		if layer.State == StateApplied || layer.State == StatePartial {
			return true
		}
	}
	return false
}

// Status returns a copy of the last applied state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return cloneStatus(m.status)
}

// SetEmergencyOff toggles the local kill switch. Turning it on reverts every
// layer immediately; turning it off requires an explicit Apply.
func (m *Manager) SetEmergencyOff(ctx context.Context, off bool) error {
	m.mu.Lock()
	m.emergency = off
	m.mu.Unlock()
	if off {
		return m.Revert(ctx, "emergency_off")
	}
	return nil
}

// 可在测试中替换，避免触碰真实 /etc/hosts。
var (
	managerApplyHosts  = ApplyHosts
	managerRevertHosts = RevertHosts
)

// Apply installs the policy layers. A mode other than "block" clamps every
// block action to observe before anything is applied.
func (m *Manager) Apply(ctx context.Context, policy Policy, mode string) error {
	m.mu.Lock()
	if m.emergency {
		m.status = Status{
			PolicyRevision: policy.Revision,
			PolicySource:   "platform",
			EmergencyOff:   true,
			Layers:         []LayerResult{{Layer: "config", State: StateOff, Reason: "emergency_off"}},
			LastAppliedAt:  m.now(),
		}
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	normalized := policy.Normalize().Clamp(mode)
	if err := normalized.Validate(); err != nil {
		return err
	}
	blockedHosts, wildcardOnly := blockedHosts(normalized)

	layers := make([]LayerResult, 0, 4)
	var resolutions []HostResolution

	if normalized.Enforcement.DNS == LayerModeEnforce {
		layers = append(layers, m.applyDNS(ctx, normalized, blockedHosts, wildcardOnly))
	} else {
		// enforce→observe/off 必须显式撤销，不能保留旧 hosts/DNS 效果却报 off。
		layers = append(layers, m.revertDNSLayer(ctx, "策略未启用 DNS 层（已撤销）"))
	}

	if normalized.Enforcement.IPRules == LayerModeEnforce {
		targets := hostTargets(normalized)
		result, resolved := m.applyIPRules(ctx, targets, normalized.Revision)
		layers = append(layers, result)
		resolutions = resolved
	} else {
		// observe/off 模式下不得沿用上一轮已经生效的模型规则。
		if m.ipApplier != nil {
			if err := m.ipApplier.RevertRules(ctx, SourceModel); err != nil {
				layers = append(layers, LayerResult{Layer: "ip_rules", State: StateFailed, Reason: clipReason(err.Error())})
			} else {
				layers = append(layers, LayerResult{Layer: "ip_rules", State: StateOff, Reason: "策略未启用 IP 规则层"})
			}
		} else {
			layers = append(layers, LayerResult{Layer: "ip_rules", State: StateOff, Reason: "策略未启用 IP 规则层"})
		}
	}

	layers = append(layers, m.applyConfig(ctx, normalized, blockedHosts))
	if normalized.Enforcement.Proxy == LayerModeEnforce {
		layers = append(layers, m.applyProxy(ctx, normalized, blockedHosts))
	} else {
		layers = append(layers, m.revertProxyLayer("策略未启用代理层（已撤销）"))
	}
	if wildcardOnly > 0 {
		layers = append(layers, LayerResult{Layer: "dns", State: StatePartial,
			Reason: "部分规则为通配主机，hosts 层无法表达"})
	}

	m.mu.Lock()
	m.policy = normalized
	m.mode = mode
	m.status = Status{
		PolicyRevision: normalized.Revision,
		PolicySource:   "platform",
		Layers:         layers,
		Resolutions:    resolutions,
		LastAppliedAt:  m.now(),
	}
	m.mu.Unlock()
	return nil
}

// applyIPRules installs the model source rules. With a coordinator the rules
// merge with the YAML source; otherwise the legacy single-table apply is used.
func (m *Manager) applyIPRules(ctx context.Context, targets []HostTarget, revision string) (LayerResult, []HostResolution) {
	plan, result, resolutions, err := buildIPRules(ctx, targets, m.resolver, m.protected)
	if err != nil {
		return result, resolutions
	}
	if m.ipApplier == nil {
		if len(plan.Rules) == 0 {
			return result, resolutions
		}
		if _, err := platformegress.Apply(ctx, plan); err != nil {
			result.State = StateFailed
			result.Reason = clipReason(err.Error())
		}
		return result, resolutions
	}
	if len(plan.Rules) == 0 {
		if err := m.ipApplier.RevertRules(ctx, SourceModel); err != nil {
			result.State = StateFailed
			result.Reason = clipReason(err.Error())
		}
		return result, resolutions
	}
	if _, err := m.ipApplier.ApplyRules(ctx, RuleSet{
		Source:        SourceModel,
		DefaultAction: platformegress.ActionAllow,
		Rules:         plan.Rules,
		Revision:      revision,
	}); err != nil {
		result.State = StateFailed
		result.Reason = clipReason(err.Error())
	}
	return result, resolutions
}

func (m *Manager) applyDNS(ctx context.Context, policy Policy, blockedHosts []string, wildcards int) LayerResult {
	result, err := managerApplyHosts(ctx, blockedHosts)
	if err != nil {
		result.State = StateFailed
	}
	if wildcards == 0 {
		return result
	}
	if !m.dnsOpts.Enabled {
		result.State = StatePartial
		result.Reason = joinReason(result.Reason, "通配规则需要启用 runtime.egress.local_dns")
		return result
	}
	m.dnsMu.Lock()
	defer m.dnsMu.Unlock()
	if m.localDNS == nil || m.dnsRev != policy.Revision {
		upstream := m.dnsOpts.Upstream
		if upstream == "" {
			upstream = upstreamDNS()
		}
		if upstreamIsLoopback(upstream) {
			// A loopback upstream would forward into ourselves or the OS stub;
			// use the real resolvers captured before the system DNS is rewritten.
			if captured, err := CaptureSystemDNS(); err == nil {
				for _, server := range captured {
					if !isLoopbackHost(server) {
						upstream = net.JoinHostPort(server, "53")
						break
					}
				}
			}
		}
		if upstream == "" || upstreamIsLoopback(upstream) {
			result.State = StatePartial
			result.Reason = joinReason(result.Reason, "无法确定本地 DNS 上游，已拒绝启动以避免回环")
			return result
		}
		if m.localDNS != nil {
			_ = m.localDNS.Close()
			m.localDNS = nil
		}
		server := NewLocalDNS(m.dnsOpts.Listen, upstream, func(name string) bool {
			return policy.BlocksHost(name)
		})
		if err := server.Start(ctx); err != nil {
			result.State = StateFailed
			result.Reason = joinReason(result.Reason, err.Error())
			return result
		}
		m.localDNS = server
		m.dnsRev = policy.Revision
	}
	if m.dnsOpts.SetSystemDNS {
		if err := SetSystemDNS(m.localDNS.Addr(), m.dnsOpts.StateFile); err != nil {
			result.State = StatePartial
			result.Reason = joinReason(result.Reason, err.Error())
		}
	} else {
		result.State = StatePartial
		result.Reason = joinReason(result.Reason, "本地 DNS 已启动但系统 DNS 未指向它")
	}
	return result
}

// revertDNSLayer 关闭本地 resolver 并恢复 hosts/系统 DNS。
func (m *Manager) revertDNSLayer(ctx context.Context, reason string) LayerResult {
	m.dnsMu.Lock()
	var localErr error
	if m.localDNS != nil {
		localErr = m.localDNS.Close()
		m.localDNS = nil
		m.dnsRev = ""
	}
	m.dnsMu.Unlock()
	restoreErr := RestoreSystemDNS(m.dnsOpts.StateFile)
	result, hostsErr := managerRevertHosts(ctx)
	if err := firstError(localErr, restoreErr, hostsErr); err != nil {
		result.State = StateFailed
		result.Reason = joinReason(reason, err.Error())
		return result
	}
	result.State = StateOff
	result.Reason = reason
	return result
}

// revertProxyLayer 关闭本地代理并恢复系统代理/PAC。
func (m *Manager) revertProxyLayer(reason string) LayerResult {
	m.proxyMu.Lock()
	var localErr error
	if m.localProxy != nil {
		localErr = m.localProxy.Close()
		m.localProxy = nil
		m.proxyRev = ""
	}
	m.proxyMu.Unlock()
	proxyErr := RestoreSystemProxy(m.proxyOpts.StateFile)
	pacErr := RestoreSystemPAC(m.proxyOpts.PACStateFile)
	result := LayerResult{Layer: "proxy"}
	if err := firstError(localErr, proxyErr, pacErr); err != nil {
		result.State = StateFailed
		result.Reason = joinReason(reason, err.Error())
		return result
	}
	result.State = StateOff
	result.Reason = reason
	return result
}

// applyConfig merges blocked hosts into the product's managed configuration.
// It only removes entries it added; unknown keys stay untouched.
func (m *Manager) applyConfig(ctx context.Context, policy Policy, blockedHosts []string) LayerResult {
	if policy.Enforcement.Config != LayerModeEnforce {
		// 非 enforce 时显式撤销此前写入的托管配置。
		result := m.RevertConfig()
		if result.Reason == "" {
			result.Reason = configLayerReason(policy)
		}
		if result.State == StateOff {
			result.Reason = joinReason(result.Reason, "已撤销")
		}
		return result
	}
	if !m.configOpts.Enabled && !m.productConfigEnabled() {
		return LayerResult{Layer: "config", State: StateOff, Reason: "托管配置改写未启用"}
	}
	var results []LayerResult
	if m.configOpts.Enabled {
		result, err := ApplyConfigAdmission(m.configOpts.Path, m.configOpts.StateFile, blockedHosts)
		if err != nil {
			result.State = StateFailed
			result.Reason = err.Error()
		}
		results = append(results, result)
	}
	if m.productConfigEnabled() {
		result, err := ApplyProductConfigAdmission(m.productConfig, blockedHosts)
		if err != nil {
			result.State = StateFailed
			result.Reason = err.Error()
		}
		results = append(results, result)
	}
	return combineLayerResults("config", results)
}

func (m *Manager) productConfigEnabled() bool {
	return len(m.productConfig.OpenClawPaths) > 0 ||
		len(m.productConfig.CodexPaths) > 0 ||
		len(m.productConfig.ClinePaths) > 0
}

// RevertConfig removes only entries this agent added.
func (m *Manager) RevertConfig() LayerResult {
	var results []LayerResult
	if m.configOpts.Enabled {
		result, err := RevertConfigAdmission(m.configOpts.Path, m.configOpts.StateFile)
		if err != nil {
			result.State = StateFailed
			result.Reason = err.Error()
		}
		results = append(results, result)
	}
	if m.productConfigEnabled() {
		result, err := RevertProductConfigAdmission(m.productConfig)
		if err != nil {
			result.State = StateFailed
			result.Reason = err.Error()
		}
		results = append(results, result)
	}
	if len(results) == 0 {
		return LayerResult{Layer: "config", State: StateOff}
	}
	return combineLayerResults("config", results)
}

// applyProxy starts the loopback CONNECT proxy. It is reported partial until a
// client is configured to use it; a listening proxy nobody uses is not
// enforcement.
func (m *Manager) applyProxy(ctx context.Context, policy Policy, blockedHosts []string) LayerResult {
	result := LayerResult{Layer: "proxy"}
	if !m.proxyOpts.Enabled {
		result.State = StateOff
		result.Reason = "本地代理未启用（runtime.egress.proxy.enabled）"
		return result
	}
	m.proxyMu.Lock()
	defer m.proxyMu.Unlock()
	if m.localProxy == nil || m.proxyRev != policy.Revision {
		if m.localProxy != nil {
			_ = m.localProxy.Close()
			m.localProxy = nil
		}
		proxy := NewLocalProxy(m.proxyOpts.Listen, func(host string, pid int) bool {
			process := ProcessPath(pid)
			decision := policy.DecideForProcess(host, productForProcess(process), process)
			return decision.Expectation != ActionBlock
		})
		if err := proxy.Start(ctx); err != nil {
			result.State = StateFailed
			result.Reason = err.Error()
			return result
		}
		m.localProxy = proxy
		m.proxyRev = policy.Revision
	}
	result.State = StatePartial
	result.Reason = "本地代理已监听，客户端需配置为使用该代理；系统代理导入尚未启用"
	if m.proxyOpts.PACEnabled {
		if m.proxyOpts.PACFile == "" || m.proxyOpts.PACStateFile == "" {
			result.Reason = "PAC 已启用但缺少 pac_file 或 state_file"
			return result
		}
		if err := os.MkdirAll(filepath.Dir(m.proxyOpts.PACFile), 0o755); err != nil {
			result.State = StateFailed
			result.Reason = err.Error()
			return result
		}
		pac := BuildPAC(m.localProxy.Addr(), blockedHosts)
		if err := os.WriteFile(m.proxyOpts.PACFile, []byte(pac), 0o644); err != nil {
			result.State = StateFailed
			result.Reason = err.Error()
			return result
		}
		if err := SetSystemPAC(m.proxyOpts.PACFile, m.proxyOpts.PACStateFile); err != nil {
			result.State = StatePartial
			result.Reason = err.Error()
		} else {
			result.State = StateApplied
			result.Reason = "已启用按域名的 PAC：仅被禁主机走本地过滤代理，其余直连"
		}
		return result
	}
	if m.proxyOpts.SetSystemProxy {
		if err := SetSystemProxy(m.localProxy.Addr(), m.proxyOpts.StateFile); err != nil {
			result.State = StatePartial
			result.Reason = err.Error()
		} else {
			result.State = StateApplied
			result.Reason = "已把系统 HTTPS 代理指向本地 CONNECT 代理；HTTP 直连未覆盖"
		}
	}
	return result
}

// ProxyRecords returns the connection log from the local proxy.
func (m *Manager) ProxyRecords() []ProxyRecord {
	m.proxyMu.Lock()
	defer m.proxyMu.Unlock()
	if m.localProxy == nil {
		return nil
	}
	return m.localProxy.Records()
}

func joinReason(existing, next string) string {
	if existing == "" {
		return next
	}
	if next == "" {
		return existing
	}
	return existing + "；" + next
}

func (m *Manager) Revert(ctx context.Context, reason string) error {
	m.dnsMu.Lock()
	var localErr error
	if m.localDNS != nil {
		localErr = m.localDNS.Close()
		m.localDNS = nil
		m.dnsRev = ""
	}
	m.dnsMu.Unlock()
	m.proxyMu.Lock()
	if m.localProxy != nil {
		localErr = firstError(localErr, m.localProxy.Close())
		m.localProxy = nil
		m.proxyRev = ""
	}
	m.proxyMu.Unlock()
	proxyRestoreErr := RestoreSystemProxy(m.proxyOpts.StateFile)
	pacRestoreErr := RestoreSystemPAC(m.proxyOpts.PACStateFile)
	restoreErr := RestoreSystemDNS(m.dnsOpts.StateFile)
	configResult := m.RevertConfig()
	var ipResult LayerResult
	var ipErr error
	if m.ipApplier != nil {
		if ipErr = m.ipApplier.RevertRules(ctx, SourceModel); ipErr != nil {
			ipResult = LayerResult{Layer: "ip_rules", State: StateFailed, Reason: clipReason(ipErr.Error())}
		} else {
			ipResult = LayerResult{Layer: "ip_rules", State: StateReverted}
		}
	} else {
		ipResult, ipErr = RevertIPRules(ctx)
	}
	dnsResult, dnsErr := RevertHosts(ctx)
	m.mu.Lock()
	m.status = Status{
		PolicyRevision: m.policy.Revision,
		PolicySource:   "none",
		EmergencyOff:   m.emergency,
		Layers: []LayerResult{
			configResult,
			{State: StateOff, Layer: "proxy", Reason: reason},
			dnsResult,
			ipResult,
		},
		LastAppliedAt: m.now(),
	}
	m.mu.Unlock()
	return firstError(ipErr, dnsErr, proxyRestoreErr, pacRestoreErr, restoreErr, localErr)
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// ApplyRules 让 Manager 本身可作为 IPRuleApplier 注入：YAML 层与模型层共用
// 同一个协调器，任一来源只重建自己的链。
func (m *Manager) ApplyRules(ctx context.Context, set RuleSet) (platformegress.Result, error) {
	if m.ipApplier == nil {
		return platformegress.Result{}, fmt.Errorf("出口协调器未配置，无法应用 %s 规则", set.Source)
	}
	return m.ipApplier.ApplyRules(ctx, set)
}

// RevertRules 只撤销指定来源。
func (m *Manager) RevertRules(ctx context.Context, source Source) error {
	if m.ipApplier == nil {
		return fmt.Errorf("出口协调器未配置，无法撤销 %s 规则", source)
	}
	return m.ipApplier.RevertRules(ctx, source)
}

// RevertAllRules 在停机/卸载时恢复所有层并删除整张表。
func (m *Manager) RevertAllRules(ctx context.Context) error {
	err := m.Revert(ctx, "shutdown")
	if m.ipApplier != nil {
		if allErr := m.ipApplier.RevertAllRules(ctx); err == nil {
			err = allErr
		}
	}
	return err
}

// ReconcileRules 转发启动自愈，保持 Manager 与协调器一致。
func (m *Manager) ReconcileRules(ctx context.Context) error {
	if m.ipApplier != nil {
		return m.ipApplier.ReconcileRules(ctx)
	}
	return m.Reconcile(ctx)
}

// combineLayerResults merges several sub-results into one layer status using
// the worst state. Reasons are concatenated so an operator sees every failure.
func combineLayerResults(layer string, results []LayerResult) LayerResult {
	rank := map[string]int{
		StateFailed: 5, StatePartial: 4, StateApplied: 3, StateReverted: 3,
		StateOff: 2, StateUnsupported: 1,
	}
	out := LayerResult{Layer: layer, State: StateOff}
	var reasons []string
	for _, result := range results {
		if rank[result.State] > rank[out.State] {
			out.State = result.State
		}
		if result.Reason != "" {
			reasons = append(reasons, result.Reason)
		}
	}
	out.Reason = strings.Join(reasons, "；")
	return out
}

// BlockedHosts exposes the hosts the current policy denies, after clamping.
func (m *Manager) BlockedHosts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	hosts, _ := blockedHosts(m.policy)
	return hosts
}

// Decide delegates to the current policy for one host/product pair.
// Decide returns the policy expectation for one host and AI product.
func (m *Manager) Decide(host, product string) Decision {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.policy.Decide(host, product)
}

// BlockedBy 说明一次失败是否由当前模型访问策略造成：返回命中的阻断规则、
// 是否至少有一个执行层处于 applied/partial，以及按策略配置渲染的拦截说明。
// 调用方（Mods bridge）只能在 blocked && enforced 时把失败归因为 Axivow
// 拦截；blocked 但无执行层时应表述为策略要求阻断、终端未生效，不得声称已拦截。
func (m *Manager) BlockedBy(host string, port int, product string) (ruleID string, blocked, enforced bool, notice string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	decision := m.policy.Decide(host, product)
	if decision.Expectation != ActionBlock {
		return "", false, false, ""
	}
	for _, layer := range m.status.Layers {
		if layer.State == StateApplied || layer.State == StatePartial {
			enforced = true
			break
		}
	}
	return decision.RuleID, true, enforced, m.policy.RenderBlockedNotice(host, port, decision.RuleID)
}

func blockedHosts(p Policy) (hosts []string, wildcards int) {
	seen := map[string]bool{}
	for _, rule := range p.Rules {
		if rule.Action != ActionBlock {
			continue
		}
		// 进程/产品作用域只能由本地代理执行；hosts/DNS 无法归属连接。
		if len(rule.Processes) > 0 || len(rule.Products) > 0 {
			continue
		}
		for _, host := range rule.Hosts {
			h := NormalizeHost(host)
			if h == "" || seen[h] {
				continue
			}
			seen[h] = true
			if IsWildcard(h) {
				wildcards++
			}
			hosts = append(hosts, h)
		}
	}
	sort.Strings(hosts)
	return hosts, wildcards
}

func hostTargets(p Policy) []HostTarget {
	byHost := map[string]map[int]bool{}
	for _, rule := range p.Rules {
		if rule.Action != ActionBlock {
			continue
		}
		// IP 层无法按进程/产品归属，跳过后交给代理层。
		if len(rule.Processes) > 0 || len(rule.Products) > 0 {
			continue
		}
		ports := rule.Ports
		if len(ports) == 0 {
			ports = []int{80, 443}
		}
		for _, host := range rule.Hosts {
			h := NormalizeHost(host)
			if h == "" {
				continue
			}
			if byHost[h] == nil {
				byHost[h] = map[int]bool{}
			}
			for _, port := range ports {
				byHost[h][port] = true
			}
		}
	}
	hosts := make([]string, 0, len(byHost))
	for host := range byHost {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	out := make([]HostTarget, 0, len(hosts))
	for _, host := range hosts {
		ports := make([]int, 0, len(byHost[host]))
		for port := range byHost[host] {
			ports = append(ports, port)
		}
		sort.Ints(ports)
		out = append(out, HostTarget{Host: host, Ports: ports})
	}
	return out
}

// productForProcess 从内核报告的可执行文件名推断 AI 产品 ID，供代理侧
// 匹配 products 作用域。未知产品返回空，product 作用域规则不会误命中。
func productForProcess(process string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(process), "\\", "/")
	base := strings.ToLower(filepath.Base(normalized))
	base = strings.TrimSuffix(base, ".exe")
	switch {
	case base == "":
		return ""
	case strings.HasPrefix(base, "claude"):
		return "claude-code"
	case strings.HasPrefix(base, "codex"):
		return "codex"
	case strings.HasPrefix(base, "openclaw"):
		return "openclaw"
	case strings.HasPrefix(base, "cursor"):
		return "cursor"
	case strings.HasPrefix(base, "hermes"):
		return "hermes"
	case strings.HasPrefix(base, "qoder"):
		return "qoder"
	case strings.HasPrefix(base, "kilocode"), strings.HasPrefix(base, "kilo"):
		return "kilocode"
	case strings.HasPrefix(base, "workbuddy"):
		return "workbuddy"
	case base == "agy" || base == "antigravity":
		return "antigravity"
	case base == "dsh" || base == "deepseek harness" || base == "deepseek-harness":
		return "deepseek-harness"
	default:
		return ""
	}
}

func configLayerReason(p Policy) string {
	switch p.Enforcement.Config {
	case LayerModeEnforce:
		return "托管配置层尚未启用"
	case LayerModeObserve:
		return "托管配置层仅观察"
	default:
		return "策略未启用托管配置层"
	}
}

func cloneStatus(s Status) Status {
	out := s
	out.Layers = append([]LayerResult(nil), s.Layers...)
	out.Resolutions = append([]HostResolution(nil), s.Resolutions...)
	return out
}

// Summary returns a short log-safe description.
func (s Status) Summary() string {
	parts := make([]string, 0, len(s.Layers))
	for _, layer := range s.Layers {
		if layer.Layer == "" {
			continue
		}
		parts = append(parts, layer.Layer+"="+layer.State)
	}
	return strings.Join(parts, " ")
}
