package app

import (
	"crypto/sha256"
	"fmt"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// capabilityProbeTimeout bounds one product's capability probe. Version
// detection executes product binaries; a probe that blocks in the OS (for
// example a TCC-gated executable) must not delay the control stream or hide
// the other products' capabilities.
const capabilityProbeTimeout = 4 * time.Second

// aggregateCapabilities is the single-home form of the capability report. It
// keeps existing callers (and tests) on one home while multi-user installs use
// aggregateCapabilitiesForHomes.
func (a *App) aggregateCapabilities(home string) []*agentv1.AgentCapability {
	return a.aggregateCapabilitiesForHomes([]string{home})
}

// aggregateCapabilitiesForHomes collects every registered adapter's capability
// report plus the Agent core's own action capabilities. Each adapter entry keeps
// its product ID and that adapter's Descriptor().Version, so one product's
// capability never masks another's. Core actions are attributed to a stable
// Agent identity (coreCapabilityProductID) instead of any AI product, because
// uninstall/scan/upgrade/Skill disposition are endpoint features that exist
// regardless of which products are installed. Adapters that need deployment
// settings (for example Hermes integrations.hermes.enabled) receive them
// through the optional CapabilitiesWithSettings seam.
//
// A machine service runs as root/SYSTEM and may enumerate several user homes;
// probing only the first would report one user's integration as the endpoint's
// capability. Per-adapter results are therefore probed per home and merged to
// the worst state, with a reason that only counts homes (never names them).
func (a *App) aggregateCapabilitiesForHomes(homes []string) []*agentv1.AgentCapability {
	settings := integration.HookSettings{
		Enabled:        a.config.Integrations.Hermes.Enabled,
		TimeoutSeconds: a.config.Integrations.Hermes.HookTimeoutSeconds,
		FailClosed:     a.config.Integrations.Hermes.FailClosed,
	}
	fallbackHome := a.capabilityHome()
	// Probe products in parallel so the bounded budget applies to the whole
	// report instead of accumulating per product.
	adapters := a.adapterList()
	results := make([][]adapter.Capability, len(adapters))
	var wg sync.WaitGroup
	for i, agentAdapter := range adapters {
		wg.Add(1)
		go func(i int, agentAdapter integration.Adapter) {
			defer wg.Done()
			results[i] = probeAdapterForHomes(agentAdapter, homes, fallbackHome, settings)
		}(i, agentAdapter)
	}
	wg.Wait()
	var out []*agentv1.AgentCapability
	for i, agentAdapter := range adapters {
		descriptor := agentAdapter.Descriptor()
		out = append(out, toProtoCapabilities(string(descriptor.ID), descriptor.Version, results[i])...)
	}
	// Core actions are reported once per Agent, never under a product adapter.
	out = append(out, toProtoCapabilities(coreCapabilityProductID, "", a.coreCapabilities())...)
	return out
}

// probeAdapterForHomes picks the homes one adapter is probed on. A
// PresenceChecker adapter is only probed on homes where the product exists, so
// an employee who never installed it cannot downgrade the endpoint and no
// product config is created for them; when no home reports presence it is still
// probed once on the fallback home to keep the "not installed" report. Adapters
// without presence evidence are probed on a single home (the only one, else
// the fallback), avoiding repeated OS probes for every user.
func probeAdapterForHomes(agentAdapter integration.Adapter, homes []string, fallbackHome string, settings integration.HookSettings) []adapter.Capability {
	presence, hasPresence := agentAdapter.(integration.PresenceChecker)
	if !hasPresence {
		if len(homes) == 1 {
			return probeCapabilities(agentAdapter, homes[0], settings)
		}
		return probeCapabilities(agentAdapter, fallbackHome, settings)
	}
	present := make([]string, 0, len(homes))
	for _, home := range homes {
		if presence.Present(home) {
			present = append(present, home)
		}
	}
	if len(present) == 0 {
		return probeCapabilities(agentAdapter, fallbackHome, settings)
	}
	return probeCapabilitiesForHomes(agentAdapter, present, settings)
}

// probeCapabilitiesForHomes probes one adapter on each home in parallel and
// merges the per-home reports. The per-probe timeout applies to each home, but
// homes run concurrently so the report budget does not grow with user count.
func probeCapabilitiesForHomes(agentAdapter integration.Adapter, homes []string, settings integration.HookSettings) []adapter.Capability {
	if len(homes) == 1 {
		return probeCapabilities(agentAdapter, homes[0], settings)
	}
	perHome := make([][]adapter.Capability, len(homes))
	var wg sync.WaitGroup
	for i, home := range homes {
		wg.Add(1)
		go func(i int, home string) {
			defer wg.Done()
			perHome[i] = probeCapabilities(agentAdapter, home, settings)
		}(i, home)
	}
	wg.Wait()
	return mergeHomeCapabilities(perHome)
}

// capabilityMergeKey groups the same capability reported for different homes.
// Actions participate because the same name/surface with different actions is a
// different capability, not an installation difference.
func capabilityMergeKey(capability adapter.Capability) string {
	return capability.Name + "\x00" + capability.Surface + "\x00" + strings.Join(capability.Actions, ",")
}

// capabilityStateRank orders states from best to worst so merged entries always
// carry the worst observed state: unsupported > unknown > pending_review >
// supported.
func capabilityStateRank(state adapter.CapabilityState) int {
	switch state {
	case adapter.CapabilityUnsupported:
		return 3
	case adapter.CapabilityUnknown:
		return 2
	case adapter.CapabilityPendingReview:
		return 1
	default:
		return 0
	}
}

// mergeHomeCapabilities merges one adapter's per-home capability reports. For
// each capability key the worst state wins and keeps that entry's fields
// (Reason/ProductVersion/NativeSince), because the worst observation is the
// honest description of the endpoint. When every participating home reports
// supported the original entry is kept as-is; otherwise the reason counts
// homes only ("N/M 个已检测用户已安装") and never contains a home path or user
// name.
func mergeHomeCapabilities(perHome [][]adapter.Capability) []adapter.Capability {
	type mergedCapability struct {
		entry     adapter.Capability
		homes     int
		supported int
	}
	order := make([]string, 0, len(perHome)*4)
	byKey := make(map[string]*mergedCapability)
	for _, caps := range perHome {
		for _, capability := range caps {
			key := capabilityMergeKey(capability)
			current, ok := byKey[key]
			if !ok {
				merged := &mergedCapability{entry: capability, homes: 1}
				if capability.State == adapter.CapabilitySupported {
					merged.supported = 1
				}
				byKey[key] = merged
				order = append(order, key)
				continue
			}
			current.homes++
			if capability.State == adapter.CapabilitySupported {
				current.supported++
			}
			if capabilityStateRank(capability.State) > capabilityStateRank(current.entry.State) {
				current.entry = capability
			}
		}
	}
	out := make([]adapter.Capability, 0, len(order))
	for _, key := range order {
		merged := byKey[key]
		entry := merged.entry
		if merged.supported < merged.homes {
			entry.Reason = fmt.Sprintf("%d/%d 个已检测用户已安装", merged.supported, merged.homes)
		}
		out = append(out, entry)
	}
	return out
}

const (
	// coreCapabilityProductID attributes Agent-core capabilities. It is not an
	// AI product adapter ID, so a core entry can never be mistaken for (or
	// overwrite) a product's Hook/Mods capability in the endpoint matrix.
	coreCapabilityProductID = "axivow-agent"
	// coreCapabilitySurface is the stable surface for Agent-core actions.
	coreCapabilitySurface = "agent"
	// coreProbeSurface matches the surface existing adapters use for OS probes.
	coreProbeSurface = "os-probe"
	// coreCapabilityUpgradeOfferV2 is the negotiated payload-version capability:
	// the Control Plane signs v2 offer payloads only when the endpoint reports it.
	coreCapabilityUpgradeOfferV2 = "agent:upgrade_offer_v2"
	// coreCapabilityUpgradeOfferV3 additionally binds the payload to the local
	// enrollment installation/endpoint IDs. It is only reported when both IDs
	// are available locally, because the Agent must be able to recompute the
	// payload before the Control Plane may sign v3.
	coreCapabilityUpgradeOfferV3 = "agent:upgrade_offer_v3"
)

// coreCapabilityFacts is the runtime evidence behind the core capability
// report. A capability is only reported supported when the path that executes
// it is actually present on this endpoint, not merely because the code
// compiles.
type coreCapabilityFacts struct {
	// AgentVersion is the running Agent version, copied to product_version.
	AgentVersion string
	// ScanReady reports whether the discovery loop accepted an immediate scan
	// request (a.scanNow is initialized by New).
	ScanReady bool
	// SkillRoots reports whether at least one user home/skills root is known,
	// which Skill disposition needs to resolve and validate target paths.
	SkillRoots bool
	// EndpointConfigured reports whether backend.endpoint is set, which the
	// upgrade installer needs to download a signed artifact.
	EndpointConfigured bool
	// UpgradeBindingAvailable reports whether the local enrollment identity
	// exposes both installation and endpoint IDs, which v3 offer verification
	// needs to recompute the signed payload.
	UpgradeBindingAvailable bool
}

// coreCapabilities returns the Agent core's own capability entries for the
// current platform. OS probe capabilities come from the platform package;
// action capabilities are derived from the same runtime facts the command gate
// uses, so the reported matrix and local execution cannot diverge.
func (a *App) coreCapabilities() []adapter.Capability {
	facts := coreCapabilityFacts{
		AgentVersion:            a.version,
		ScanReady:               a.scanNow != nil,
		SkillRoots:              len(a.discoveryHomes()) > 0,
		EndpointConfigured:      strings.TrimSpace(a.config.Backend.Endpoint) != "",
		UpgradeBindingAvailable: a.upgradeEndpointID() != "",
	}
	caps := make([]adapter.Capability, 0, 7)
	for _, probe := range platform.CapabilitiesForOS(goruntime.GOOS) {
		if probe.Name != platform.CapabilityProcessEnumerate {
			continue
		}
		caps = append(caps, adapter.Capability{
			Name:           probe.Name,
			State:          platformCapabilityToAdapterState(probe.State),
			Reason:         probe.Reason,
			ProductVersion: facts.AgentVersion,
			Surface:        coreProbeSurface,
		})
	}
	caps = append(caps, coreActionCapabilities(goruntime.GOOS, facts)...)
	caps = append(caps, a.modelEgressCapability())
	return caps
}

// coreActionCapabilities is the pure, GOOS-parameterized part of the core
// report so every platform branch stays testable without running on that OS.
// The OS list mirrors update.supportedPlatform (darwin/linux/windows): the
// installer can only replace the running executable on those platforms.
func coreActionCapabilities(goos string, facts coreCapabilityFacts) []adapter.Capability {
	platformOK := goos == "darwin" || goos == "linux" || goos == "windows"
	caps := make([]adapter.Capability, 0, 6)
	base := func(name string) adapter.Capability {
		return adapter.Capability{Name: name, ProductVersion: facts.AgentVersion, Surface: coreCapabilitySurface}
	}

	uninstall := base("agent:uninstall")
	switch {
	case !platformOK:
		uninstall.State = adapter.CapabilityUnknown
		uninstall.Reason = fmt.Sprintf("平台 %s 未验证端点卸载与远程清理路径", goos)
	default:
		uninstall.State = adapter.CapabilitySupported
		uninstall.Reason = fmt.Sprintf("平台 %s：已实现端点级卸载，清理 adapter 接入与 Axivow 自有用户文件后删除身份/队列/二进制（占用文件登记重启后删除）", goos)
	}
	caps = append(caps, uninstall)

	scan := base("agent:scan")
	switch {
	case !platformOK:
		scan.State = adapter.CapabilityUnknown
		scan.Reason = fmt.Sprintf("平台 %s 未验证资产发现扫描", goos)
	case !facts.ScanReady:
		scan.State = adapter.CapabilityUnsupported
		scan.Reason = "扫描通道未初始化，无法受理立即扫描"
	default:
		scan.State = adapter.CapabilitySupported
		scan.Reason = fmt.Sprintf("平台 %s：资产发现循环已运行，可受理立即扫描并在下一轮资产快照体现结果", goos)
	}
	caps = append(caps, scan)

	skillStates := map[string]string{
		"skill:quarantine": "已实现路径/内容哈希校验、隔离归档与处置日志，处置后由下次扫描确认资产状态",
		"skill:delete":     "已实现删除前归档校验、Skill 目录删除与处置日志，归档保留可供恢复",
		"skill:restore":    "已实现隔离记录与归档哈希校验后恢复 SKILL.md，不覆盖已存在的原文件",
	}
	for _, name := range []string{"skill:quarantine", "skill:delete", "skill:restore"} {
		capability := base(name)
		switch {
		case !platformOK:
			capability.State = adapter.CapabilityUnknown
			capability.Reason = fmt.Sprintf("平台 %s 未验证 Skill 处置路径", goos)
		case !facts.SkillRoots:
			capability.State = adapter.CapabilityUnknown
			capability.Reason = "未发现可处置的用户 home/skills 根目录，无法验证处置路径"
		default:
			capability.State = adapter.CapabilitySupported
			capability.Reason = fmt.Sprintf("平台 %s：%s", goos, skillStates[name])
		}
		caps = append(caps, capability)
	}

	upgrade := base("agent:upgrade")
	switch {
	case !platformOK:
		upgrade.State = adapter.CapabilityUnknown
		upgrade.Reason = fmt.Sprintf("平台 %s 不支持原地替换可执行文件", goos)
	case !facts.EndpointConfigured:
		upgrade.State = adapter.CapabilityUnknown
		upgrade.Reason = "未配置 backend.endpoint，无法下载升级包"
	default:
		upgrade.State = adapter.CapabilitySupported
		upgrade.Reason = fmt.Sprintf("平台 %s：已实现升级 offer 验签、下载、暂存自检、替换与回滚；成功后重启并由新版本确认", goos)
	}
	caps = append(caps, upgrade)

	offerV2 := base(coreCapabilityUpgradeOfferV2)
	switch upgrade.State {
	case adapter.CapabilitySupported:
		offerV2.State = adapter.CapabilitySupported
		offerV2.Reason = fmt.Sprintf("平台 %s：可校验 axivow-upgrade-v2 签名载荷（min_source_version/rollout_id/rollback），同时兼容 v1 载荷", goos)
	default:
		// v2 能力只对可执行的升级通道有意义；升级本身不可用时不得单独上报 supported。
		offerV2.State = upgrade.State
		offerV2.Reason = "升级通道不可用：" + upgrade.Reason
	}
	caps = append(caps, offerV2)

	offerV3 := base(coreCapabilityUpgradeOfferV3)
	switch {
	case upgrade.State != adapter.CapabilitySupported:
		offerV3.State = upgrade.State
		offerV3.Reason = "升级通道不可用：" + upgrade.Reason
	case !facts.UpgradeBindingAvailable:
		// 没有本地 endpoint_id 就无法重算 v3 载荷；此时声明 supported 会让
		// 控制面签发本机无法验证的 offer。保持 unknown，继续使用 v2。
		offerV3.State = adapter.CapabilityUnknown
		offerV3.Reason = "本地身份缺少 endpoint_id，无法重算 v3 载荷；升级继续使用 v2"
	default:
		offerV3.State = adapter.CapabilitySupported
		offerV3.Reason = fmt.Sprintf("平台 %s：可校验 axivow-upgrade-v3 载荷（绑定 installation_id/endpoint_id），同时兼容 v1/v2", goos)
	}
	caps = append(caps, offerV3)

	return caps
}

// probeCapabilities runs one adapter's capability report with a bounded budget.
func probeCapabilities(agentAdapter integration.Adapter, home string, settings integration.HookSettings) []adapter.Capability {
	type result struct{ caps []adapter.Capability }
	done := make(chan result, 1)
	go func() {
		var caps []adapter.Capability
		if withSettings, ok := agentAdapter.(integration.CapabilitiesWithSettings); ok {
			caps = withSettings.CapabilitiesWithSettings(home, settings)
		} else {
			caps = agentAdapter.Capabilities(home)
		}
		done <- result{caps: caps}
	}()
	select {
	case r := <-done:
		return r.caps
	case <-time.After(capabilityProbeTimeout):
		return []adapter.Capability{{
			Name:   string(agentAdapter.Descriptor().ID) + ".version",
			State:  adapter.CapabilityUnknown,
			Reason: "能力探测超时，未完成检测",
		}}
	}
}

// toProtoCapabilities maps adapter capabilities to the wire report.
func toProtoCapabilities(productID, adapterVersion string, caps []adapter.Capability) []*agentv1.AgentCapability {
	out := make([]*agentv1.AgentCapability, 0, len(caps))
	for _, c := range caps {
		state := agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		reason := c.Reason
		switch c.State {
		case adapter.CapabilitySupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED
		case adapter.CapabilityUnsupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED
		case adapter.CapabilityUnknown:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		case adapter.CapabilityPendingReview:
			// proto 能力枚举没有 pending_review；映射为 UNKNOWN 并在 reason 中
			// 保留语义，避免为单一产品状态修改共享契约。
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
			if strings.TrimSpace(reason) == "" {
				reason = "等待首个 Cursor hook 事件"
			}
		}
		out = append(out, &agentv1.AgentCapability{
			AgentProduct:       productID,
			ProductVersion:     c.ProductVersion,
			AdapterVersion:     adapterVersion,
			Surface:            c.Surface,
			Capability:         c.Name,
			State:              state,
			Actions:            c.Actions,
			Reason:             reason,
			ObservedAtUnixNano: time.Now().UnixNano(),
		})
	}
	return out
}

// capabilityFingerprint is a stable hash over the capability report, so a
// mid-stream resend only happens when capabilities actually changed. The
// entries are sorted so adapter/iteration order never causes a false change.
func capabilityFingerprint(caps []*agentv1.AgentCapability) string {
	entries := make([]string, 0, len(caps))
	for _, cap := range caps {
		entries = append(entries, fmt.Sprintf("%s|%d|%s", cap.GetCapability(), cap.GetState(), cap.GetReason()))
	}
	sort.Strings(entries)
	sum := sha256.Sum256([]byte(strings.Join(entries, "\n")))
	return fmt.Sprintf("%x", sum)
}

// reportCapabilities re-probes capabilities and reports them only when the
// fingerprint changed since the last report (first call always reports).
func (a *App) reportCapabilities(client *transport.Client) {
	if client == nil {
		return
	}
	caps := a.aggregateCapabilitiesForHomes(a.capabilityHomes())
	sig := capabilityFingerprint(caps)
	a.capMu.Lock()
	changed := sig != a.capSig
	if changed {
		a.capSig = sig
	}
	a.capMu.Unlock()
	if !changed {
		return
	}
	client.SetCapabilities(caps)
	client.SendCapabilities(caps)
}
