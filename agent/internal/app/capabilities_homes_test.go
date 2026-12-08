package app

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// homeCapabilityAdapter is a fake product with presence evidence whose single
// capability depends on the user home it is probed for. It records every probed
// home so tests can assert which homes were actually inspected.
type homeCapabilityAdapter struct {
	id         string
	present    map[string]bool
	capability map[string]adapter.Capability

	mu    sync.Mutex
	calls []string
}

func (p *homeCapabilityAdapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{ID: adapter.ProductID(p.id), DisplayName: p.id, Version: "v-" + p.id}
}
func (p *homeCapabilityAdapter) InstanceID(home string) string { return p.id + ":" + home }
func (p *homeCapabilityAdapter) Capabilities(home string) []adapter.Capability {
	p.mu.Lock()
	p.calls = append(p.calls, home)
	p.mu.Unlock()
	if capability, ok := p.capability[home]; ok {
		return []adapter.Capability{capability}
	}
	return nil
}
func (p *homeCapabilityAdapter) Present(home string) bool { return p.present[home] }
func (p *homeCapabilityAdapter) Discover(context.Context, string, []string) inventory.Snapshot {
	return inventory.Snapshot{}
}
func (p *homeCapabilityAdapter) Paths(string, string) integration.InstallPaths {
	return integration.InstallPaths{}
}
func (p *homeCapabilityAdapter) Install(integration.InstallOptions) error { return nil }
func (p *homeCapabilityAdapter) Uninstall(integration.UninstallOptions) error {
	return nil
}

func (p *homeCapabilityAdapter) probedHomes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := append([]string(nil), p.calls...)
	sort.Strings(out)
	return out
}

// countingCapabilityAdapter has no PresenceChecker; it only records probes.
type countingCapabilityAdapter struct {
	productStubAdapter

	mu    sync.Mutex
	calls []string
}

func (c *countingCapabilityAdapter) Capabilities(home string) []adapter.Capability {
	c.mu.Lock()
	c.calls = append(c.calls, home)
	c.mu.Unlock()
	return []adapter.Capability{{Name: "counted.cap", State: adapter.CapabilitySupported, Reason: "ok"}}
}

func (c *countingCapabilityAdapter) probedHomes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.calls...)
}

func newCapabilityTestApp(t *testing.T, adapters ...integration.Adapter) *App {
	t.Helper()
	registry := integration.NewRegistry()
	for _, agentAdapter := range adapters {
		if err := registry.Register(agentAdapter); err != nil {
			t.Fatal(err)
		}
	}
	return &App{logger: slog.Default(), version: "1.2.3", config: config.Config{}, adapters: registry}
}

func findProductCapability(caps []*agentv1.AgentCapability, product, name string) []*agentv1.AgentCapability {
	var out []*agentv1.AgentCapability
	for _, capability := range caps {
		if capability.AgentProduct == product && capability.Capability == name {
			out = append(out, capability)
		}
	}
	return out
}

// 机器服务枚举多个真实用户 home 时，能力必须合并为最差状态：A 用户已安装、
// B 用户未安装时不能报告 supported，且 reason 只写 N/M 计数，不写用户名或路径。
func TestAggregateCapabilitiesForHomesKeepsWorstHomeState(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	product := &homeCapabilityAdapter{
		id:      "presence-test",
		present: map[string]bool{homeA: true, homeB: true},
		capability: map[string]adapter.Capability{
			homeA: {Name: "hook:runtime", Surface: "hook", State: adapter.CapabilitySupported, Reason: "A 已安装", ProductVersion: "1.0.0"},
			homeB: {Name: "hook:runtime", Surface: "hook", State: adapter.CapabilityUnsupported, Reason: "B 未安装", ProductVersion: "2.0.0", NativeSince: "1.5.0"},
		},
	}
	a := newCapabilityTestApp(t, product)

	caps := a.aggregateCapabilitiesForHomes([]string{homeA, homeB})
	entries := findProductCapability(caps, "presence-test", "hook:runtime")
	if len(entries) != 1 {
		t.Fatalf("同一能力键应合并为 1 条，得到 %d：%+v", len(entries), entries)
	}
	got := entries[0]
	if got.State != agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED {
		t.Fatalf("合并状态 = %v（%s），期望 unsupported（B 用户未覆盖不能被 A 用户覆盖）", got.State, got.Reason)
	}
	if got.ProductVersion != "2.0.0" {
		t.Fatalf("合并条目应保留最差条目的产品版本，得到 %q", got.ProductVersion)
	}
	// NativeSince 只在 adapter 能力上存在（wire 协议不带该字段），直接校验合并结果。
	merged := mergeHomeCapabilities([][]adapter.Capability{
		{product.capability[homeA]},
		{product.capability[homeB]},
	})
	if len(merged) != 1 || merged[0].NativeSince != "1.5.0" {
		t.Fatalf("合并条目应保留最差条目的 NativeSince，得到 %+v", merged)
	}
	if got.Reason != "1/2 个已检测用户已安装" {
		t.Fatalf("多 home 未全部 supported 时 reason = %q，期望 N/M 计数", got.Reason)
	}
	for _, home := range []string{homeA, homeB} {
		if strings.Contains(got.Reason, home) || strings.Contains(got.Reason, filepath.Base(home)) {
			t.Fatalf("reason 不得包含 home 路径或用户名：%q", got.Reason)
		}
	}
	wantProbed := []string{homeA, homeB}
	sort.Strings(wantProbed)
	if probed := product.probedHomes(); !slices.Equal(probed, wantProbed) {
		t.Fatalf("已检测用户都应被探测一次，得到 %v，期望 %v", probed, wantProbed)
	}
}

// 所有已检测用户都 supported 时沿用原条目，不引入无意义的 N/M reason 变化。
func TestAggregateCapabilitiesForHomesAllSupportedKeepsOriginal(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	product := &homeCapabilityAdapter{
		id:      "presence-test",
		present: map[string]bool{homeA: true, homeB: true},
		capability: map[string]adapter.Capability{
			homeA: {Name: "hook:runtime", Surface: "hook", State: adapter.CapabilitySupported, Reason: "两端均已安装", ProductVersion: "1.0.0"},
			homeB: {Name: "hook:runtime", Surface: "hook", State: adapter.CapabilitySupported, Reason: "两端均已安装", ProductVersion: "1.0.0"},
		},
	}
	a := newCapabilityTestApp(t, product)

	caps := a.aggregateCapabilitiesForHomes([]string{homeA, homeB})
	entries := findProductCapability(caps, "presence-test", "hook:runtime")
	if len(entries) != 1 {
		t.Fatalf("同一能力键应合并为 1 条，得到 %d", len(entries))
	}
	got := entries[0]
	if got.State != agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED {
		t.Fatalf("全部 supported 时状态 = %v，期望 supported", got.State)
	}
	if got.Reason != "两端均已安装" {
		t.Fatalf("全部 supported 时不应改写 reason，得到 %q", got.Reason)
	}
}

// 没有 PresenceChecker 的 adapter 只在单 home 上探测一次，不能按用户数重复执行
// OS probe。
func TestAggregateCapabilitiesForHomesProbesOnceWithoutPresence(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	product := &countingCapabilityAdapter{productStubAdapter: productStubAdapter{id: "counted"}}
	a := newCapabilityTestApp(t, product)

	caps := a.aggregateCapabilitiesForHomes([]string{homeA, homeB})
	probed := product.probedHomes()
	if len(probed) != 1 {
		t.Fatalf("无 presence adapter 应只探测 1 次，得到 %v", probed)
	}
	if probed[0] != a.capabilityHome() {
		t.Fatalf("无 presence adapter 应使用 capabilityHome() 单 home 探测，得到 %q", probed[0])
	}
	entries := findProductCapability(caps, "counted", "counted.cap")
	if len(entries) != 1 || entries[0].State != agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED {
		t.Fatalf("单 home 探测的能力应保留 supported，得到 %+v", entries)
	}
	if entries[0].Reason != "ok" {
		t.Fatalf("单 home 探测不应改写 reason，得到 %q", entries[0].Reason)
	}
}

// presence 只命中部分 home 时只探测命中的 home；未命中时回退 capabilityHome()
// 单次探测以保留“未安装”上报。
func TestAggregateCapabilitiesForHomesPresenceGatesProbes(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	product := &homeCapabilityAdapter{
		id:      "presence-test",
		present: map[string]bool{homeA: true},
		capability: map[string]adapter.Capability{
			homeA: {Name: "hook:runtime", Surface: "hook", State: adapter.CapabilitySupported, Reason: "已安装"},
			homeB: {Name: "hook:runtime", Surface: "hook", State: adapter.CapabilityUnknown, Reason: "不应被探测"},
		},
	}
	a := newCapabilityTestApp(t, product)

	caps := a.aggregateCapabilitiesForHomes([]string{homeA, homeB})
	if probed := product.probedHomes(); len(probed) != 1 || probed[0] != homeA {
		t.Fatalf("只应探测 presence 命中的 home %q，得到 %v", homeA, probed)
	}
	entries := findProductCapability(caps, "presence-test", "hook:runtime")
	if len(entries) != 1 || entries[0].State != agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED || entries[0].Reason != "已安装" {
		t.Fatalf("单 home 命中时应保留原条目，得到 %+v", entries)
	}
}

// capabilityHomes 枚举真实用户 home：过滤系统账户，保持顺序且去重，空集合
// 回退 capabilityHome()。
func TestCapabilityHomesEnumeratesRealUserHomes(t *testing.T) {
	root := t.TempDir()
	alice := filepath.Join(root, "alice")
	bob := filepath.Join(root, "bob")
	setup := filepath.Join(root, "_mbsetupuser")
	for _, dir := range []string{alice, bob, setup} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	disabled := false
	a := &App{logger: slog.Default(), config: config.Config{Discovery: config.DiscoveryConfig{
		UserHomesGlob:      filepath.Join(root, "*"),
		EnumerateUserHomes: &disabled,
	}}}

	homes := a.capabilityHomes()
	seen := map[string]bool{}
	for _, home := range homes {
		if seen[home] {
			t.Fatalf("capabilityHomes 未去重：%v", homes)
		}
		seen[home] = true
		if !isScannableHomeDir(home) {
			t.Fatalf("capabilityHomes 返回了非真实用户 home %q", home)
		}
	}
	if !seen[alice] || !seen[bob] {
		t.Fatalf("capabilityHomes 缺少真实用户 home：%v", homes)
	}
	if seen[setup] {
		t.Fatalf("capabilityHomes 不应包含系统账户 home：%v", homes)
	}
	if indexOf(homes, alice) > indexOf(homes, bob) {
		t.Fatalf("capabilityHomes 应保持枚举顺序（alice 在 bob 前）：%v", homes)
	}
}

func indexOf(homes []string, want string) int {
	for i, home := range homes {
		if home == want {
			return i
		}
	}
	return -1
}
