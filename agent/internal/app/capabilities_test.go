package app

import (
	"log/slog"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// coreCapabilityNames are the Agent core actions the Control Plane gates
// endpoint actions on (P1.7 requiredCapabilityFor).
var coreCapabilityNames = []string{
	"agent:uninstall",
	"agent:scan",
	"skill:quarantine",
	"skill:delete",
	"skill:restore",
	"agent:upgrade",
	"agent:upgrade_offer_v2",
}

func capabilitiesByName(caps []adapter.Capability) map[string]adapter.Capability {
	byName := make(map[string]adapter.Capability, len(caps))
	for _, capability := range caps {
		byName[capability.Name] = capability
	}
	return byName
}

func TestCoreActionCapabilitiesReportImplementedActions(t *testing.T) {
	caps := coreActionCapabilities("darwin", coreCapabilityFacts{
		AgentVersion:       "1.2.3",
		ScanReady:          true,
		SkillRoots:         true,
		EndpointConfigured: true,
	})
	byName := capabilitiesByName(caps)
	for _, name := range coreCapabilityNames {
		capability, ok := byName[name]
		if !ok {
			t.Fatalf("核心能力缺少 %s：%+v", name, caps)
		}
		if capability.State != adapter.CapabilitySupported {
			t.Fatalf("%s 状态 = %s（%s），期望 supported", name, capability.State, capability.Reason)
		}
		if capability.ProductVersion != "1.2.3" {
			t.Fatalf("%s 版本 = %q，期望 Agent 版本", name, capability.ProductVersion)
		}
		if capability.Surface != coreCapabilitySurface {
			t.Fatalf("%s surface = %q，期望 %q", name, capability.Surface, coreCapabilitySurface)
		}
		if !strings.Contains(capability.Reason, "darwin") {
			t.Fatalf("%s reason 未包含平台信息：%q", name, capability.Reason)
		}
	}
	if _, ok := byName["os:process:kill"]; ok {
		t.Fatal("不得上报未实现的 os:process:kill")
	}
	if _, ok := byName["kill:session"]; ok {
		t.Fatal("核心能力不得覆盖 adapter 的 kill:session")
	}
}

func TestCoreActionCapabilitiesDoNotOverclaim(t *testing.T) {
	caps := coreActionCapabilities("darwin", coreCapabilityFacts{
		AgentVersion: "1.2.3",
		// 扫描通道未初始化、没有可用 Skill 根目录、未配置升级下载地址。
		ScanReady:          false,
		SkillRoots:         false,
		EndpointConfigured: false,
	})
	byName := capabilitiesByName(caps)
	for name, want := range map[string]adapter.CapabilityState{
		"agent:scan":             adapter.CapabilityUnsupported,
		"skill:quarantine":       adapter.CapabilityUnknown,
		"skill:delete":           adapter.CapabilityUnknown,
		"skill:restore":          adapter.CapabilityUnknown,
		"agent:upgrade":          adapter.CapabilityUnknown,
		"agent:upgrade_offer_v2": adapter.CapabilityUnknown,
		"agent:upgrade_offer_v3": adapter.CapabilityUnknown,
		"agent:uninstall":        adapter.CapabilitySupported,
	} {
		if got := byName[name].State; got != want {
			t.Fatalf("%s 状态 = %s（%s），期望 %s", name, got, byName[name].Reason, want)
		}
	}
}

// TestCoreCapabilitiesReportUpgradeOfferV2 锁定 v2 载荷能力与升级能力同源：
// 只有升级通道可用时才报 supported，且 reason 必须说明同时兼容 v1。
func TestCoreCapabilitiesReportUpgradeOfferV2(t *testing.T) {
	caps := coreActionCapabilities("darwin", coreCapabilityFacts{
		AgentVersion:       "1.2.3",
		ScanReady:          true,
		SkillRoots:         true,
		EndpointConfigured: true,
	})
	byName := capabilitiesByName(caps)
	v2, ok := byName[coreCapabilityUpgradeOfferV2]
	if !ok {
		t.Fatalf("核心能力缺少 %s：%+v", coreCapabilityUpgradeOfferV2, caps)
	}
	if v2.State != adapter.CapabilitySupported {
		t.Fatalf("%s 状态 = %s（%s），期望 supported", coreCapabilityUpgradeOfferV2, v2.State, v2.Reason)
	}
	if !strings.Contains(v2.Reason, "v1") {
		t.Fatalf("%s reason 未说明兼容 v1 载荷：%q", coreCapabilityUpgradeOfferV2, v2.Reason)
	}
	if v2.ProductVersion != "1.2.3" || v2.Surface != coreCapabilitySurface {
		t.Fatalf("%s 版本/surface 错误：%+v", coreCapabilityUpgradeOfferV2, v2)
	}
}

// TestCoreCapabilitiesReportUpgradeOfferV3 锁定 v3 只在本机有 endpoint 绑定时
// 上报 supported；否则控制面会签发本机无法重算的载荷。
func TestCoreCapabilitiesReportUpgradeOfferV3(t *testing.T) {
	base := coreCapabilityFacts{
		AgentVersion:       "1.2.3",
		ScanReady:          true,
		SkillRoots:         true,
		EndpointConfigured: true,
	}
	withBinding := base
	withBinding.UpgradeBindingAvailable = true
	caps := capabilitiesByName(coreActionCapabilities("darwin", withBinding))
	v3 := caps[coreCapabilityUpgradeOfferV3]
	if v3.State != adapter.CapabilitySupported {
		t.Fatalf("%s 状态 = %s（%s），期望 supported", coreCapabilityUpgradeOfferV3, v3.State, v3.Reason)
	}
	if !strings.Contains(v3.Reason, "v1/v2") {
		t.Fatalf("v3 reason 未说明兼容 v1/v2：%q", v3.Reason)
	}

	noBinding := capabilitiesByName(coreActionCapabilities("darwin", base))
	if got := noBinding[coreCapabilityUpgradeOfferV3].State; got != adapter.CapabilityUnknown {
		t.Fatalf("缺少 endpoint 绑定时 v3 状态 = %s，期望 unknown", got)
	}
}

func TestCoreActionCapabilitiesUnknownPlatformStaysUnknown(t *testing.T) {
	caps := coreActionCapabilities("plan9", coreCapabilityFacts{
		AgentVersion:       "1.2.3",
		ScanReady:          true,
		SkillRoots:         true,
		EndpointConfigured: true,
	})
	for _, capability := range caps {
		if capability.State != adapter.CapabilityUnknown {
			t.Fatalf("%s 在未知平台被标为 %s（%s），不能冒充 supported", capability.Name, capability.State, capability.Reason)
		}
	}
}

func TestCoreCapabilitiesFollowPlatformProcessEnumerateMatrix(t *testing.T) {
	a := &App{logger: slog.Default(), version: "1.2.3", config: config.Config{}}
	caps := capabilitiesByName(a.coreCapabilities())

	probe, ok := caps[platform.CapabilityProcessEnumerate]
	if !ok {
		t.Fatalf("核心能力缺少 %s：%+v", platform.CapabilityProcessEnumerate, caps)
	}
	if probe.Surface != coreProbeSurface {
		t.Fatalf("os 探针 surface = %q，期望 %q", probe.Surface, coreProbeSurface)
	}
	want := adapter.CapabilityUnknown
	for _, declared := range platform.CapabilitiesForOS(goruntime.GOOS) {
		if declared.Name == platform.CapabilityProcessEnumerate && declared.State == platform.StateSupported {
			want = adapter.CapabilitySupported
		}
	}
	if probe.State != want {
		t.Fatalf("os:process:enumerate 状态 = %s，与平台矩阵不一致（期望 %s）", probe.State, want)
	}
	if _, ok := caps["os:process:kill"]; ok {
		t.Fatal("不得上报未实现的 os:process:kill")
	}
}

func TestAggregateCapabilitiesKeepsAdapterCapabilities(t *testing.T) {
	registry := integration.NewRegistry()
	if err := registry.Register(productStubAdapter{id: "alpha"}); err != nil {
		t.Fatal(err)
	}
	a := &App{
		logger:   slog.Default(),
		version:  "1.2.3",
		config:   config.Config{},
		adapters: registry,
	}
	caps := a.aggregateCapabilities(t.TempDir())

	adapterCaps := map[string]*agentv1.AgentCapability{}
	coreCaps := map[string]*agentv1.AgentCapability{}
	for _, capability := range caps {
		if capability.AgentProduct == coreCapabilityProductID {
			coreCaps[capability.Capability] = capability
			continue
		}
		if capability.AgentProduct == "alpha" {
			adapterCaps[capability.Capability] = capability
		}
	}
	if adapterCaps["alpha.cap"] == nil {
		t.Fatalf("adapter 能力被核心上报覆盖：%+v", caps)
	}
	wantCore := append(append([]string{}, coreCapabilityNames...), platform.CapabilityProcessEnumerate)
	for _, name := range wantCore {
		if coreCaps[name] == nil {
			t.Fatalf("核心能力缺少 %s：%+v", name, coreCaps)
		}
	}
	if coreCaps["kill:session"] != nil {
		t.Fatal("核心上报不得覆盖 adapter 的 kill:session")
	}
	for name, capability := range coreCaps {
		if capability.AdapterVersion != "" {
			t.Fatalf("核心能力 %s 不应携带 adapter 版本，得到 %q", name, capability.AdapterVersion)
		}
	}
}

func TestToProtoCapabilitiesMapsPendingReviewToUnknown(t *testing.T) {
	caps := toProtoCapabilities("cursor", "0.1.0", []adapter.Capability{{
		Name:    "hook:runtime",
		State:   adapter.CapabilityPendingReview,
		Reason:  "等待首个 Cursor hook 事件",
		Surface: "unknown",
	}})
	if len(caps) != 1 {
		t.Fatalf("能力数 = %d", len(caps))
	}
	got := caps[0]
	if got.State != agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED {
		t.Fatalf("pending_review 应映射为 CAPABILITY_STATE_UNKNOWN（UNSPECIFIED），得到 %v", got.State)
	}
	if !strings.Contains(got.Reason, "等待首个 Cursor hook 事件") {
		t.Fatalf("pending_review reason 丢失：%q", got.Reason)
	}
	if got.Capability != "hook:runtime" || got.AgentProduct != "cursor" {
		t.Fatalf("能力标识错误：%+v", got)
	}
}

func TestToProtoCapabilitiesPendingReviewDefaultReason(t *testing.T) {
	caps := toProtoCapabilities("cursor", "0.1.0", []adapter.Capability{{
		Name:  "hook:runtime",
		State: adapter.CapabilityPendingReview,
	}})
	if got := caps[0].Reason; got != "等待首个 Cursor hook 事件" {
		t.Fatalf("空 reason 时应补充默认说明，得到 %q", got)
	}
}

func TestToProtoCapabilitiesKeepsKnownStates(t *testing.T) {
	caps := toProtoCapabilities("cursor", "0.1.0", []adapter.Capability{
		{Name: "a", State: adapter.CapabilitySupported},
		{Name: "b", State: adapter.CapabilityUnsupported},
		{Name: "c", State: adapter.CapabilityUnknown},
	})
	want := []agentv1.CapabilityState{
		agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED,
		agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED,
		agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED,
	}
	for i, state := range want {
		if caps[i].State != state {
			t.Fatalf("%s 状态 = %v，期望 %v", caps[i].Capability, caps[i].State, state)
		}
	}
}

func TestCapabilityFingerprintStable(t *testing.T) {
	a := []*agentv1.AgentCapability{
		{Capability: "b", State: agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED},
		{Capability: "a", State: agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED, Reason: "x"},
	}
	b := []*agentv1.AgentCapability{
		{Capability: "a", State: agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED, Reason: "x"},
		{Capability: "b", State: agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED},
	}
	if capabilityFingerprint(a) != capabilityFingerprint(b) {
		t.Fatal("指纹对顺序敏感")
	}
	changed := []*agentv1.AgentCapability{
		{Capability: "a", State: agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED},
		{Capability: "b", State: agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED},
	}
	if capabilityFingerprint(a) == capabilityFingerprint(changed) {
		t.Fatal("能力状态变化未改变指纹")
	}
}
