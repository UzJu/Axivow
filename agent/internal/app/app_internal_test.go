package app

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// productStubAdapter returns one deterministic asset and capability per product.
type productStubAdapter struct {
	id string
}

func (p productStubAdapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{ID: adapter.ProductID(p.id), DisplayName: p.id, Version: "v-" + p.id}
}
func (p productStubAdapter) InstanceID(home string) string { return p.id + ":" + home }
func (p productStubAdapter) Capabilities(string) []adapter.Capability {
	return []adapter.Capability{{Name: p.id + ".cap", State: adapter.CapabilitySupported}}
}
func (p productStubAdapter) Discover(context.Context, string, []string) inventory.Snapshot {
	return inventory.Snapshot{
		Complete: true,
		Assets: []inventory.Asset{{
			AssetID:     "shared-asset-id",
			AssetType:   inventory.AssetSkill,
			SourceScope: "shared-scope",
			SourceKey:   "shared-key",
		}},
	}
}
func (p productStubAdapter) Paths(string, string) integration.InstallPaths {
	return integration.InstallPaths{}
}
func (p productStubAdapter) Install(integration.InstallOptions) error     { return nil }
func (p productStubAdapter) Uninstall(integration.UninstallOptions) error { return nil }

func TestDiscoverySnapshotsPerProduct(t *testing.T) {
	registry := integration.NewRegistry()
	for _, id := range []string{"alpha", "beta"} {
		if err := registry.Register(productStubAdapter{id: id}); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{logger: slog.Default(), config: config.Config{}, adapters: registry}
	snapshots := a.discoverySnapshots(context.Background(), []string{t.TempDir()})
	var productSnapshots []inventory.Snapshot
	var sharedSnapshots []inventory.Snapshot
	for _, snap := range snapshots {
		if snap.SourceScope == "shared-workspace" {
			sharedSnapshots = append(sharedSnapshots, snap)
			continue
		}
		productSnapshots = append(productSnapshots, snap)
	}
	if len(productSnapshots) != 2 {
		t.Fatalf("应产生 2 个产品快照，得到 %d", len(productSnapshots))
	}
	if len(sharedSnapshots) != 1 || sharedSnapshots[0].AgentProduct != "" {
		t.Fatalf("应产生 1 个未归属共享工作区快照，得到 %+v", sharedSnapshots)
	}
	seen := map[string]bool{}
	for _, snap := range productSnapshots {
		seen[snap.AgentProduct] = true
		if snap.SourceScope != snap.AgentProduct {
			t.Fatalf("SourceScope = %q, AgentProduct = %q", snap.SourceScope, snap.AgentProduct)
		}
		if len(snap.Assets) != 1 {
			t.Fatalf("%s 快照资产数 = %d", snap.AgentProduct, len(snap.Assets))
		}
		if snap.Assets[0].AgentProduct != snap.AgentProduct {
			t.Fatalf("资产 AgentProduct = %q，期望 %q", snap.Assets[0].AgentProduct, snap.AgentProduct)
		}
	}
	if !seen["alpha"] || !seen["beta"] {
		t.Fatalf("快照产品不完整: %v", seen)
	}
}

func TestDedupeKeepsSameAssetIDAcrossProducts(t *testing.T) {
	assets := []inventory.Asset{
		{AgentProduct: "alpha", AssetID: "shared"},
		{AgentProduct: "beta", AssetID: "shared"},
		{AgentProduct: "alpha", AssetID: "shared"},
	}
	out := dedupeAssetIDs(assets)
	if len(out) != 2 {
		t.Fatalf("跨产品同 ID 不应合并，得到 %d 条", len(out))
	}
	if out[0].AgentProduct != "alpha" || out[1].AgentProduct != "beta" {
		t.Fatalf("去重结果错误: %+v", out)
	}
}

func TestAggregateCapabilitiesUsesPerAdapterVersion(t *testing.T) {
	registry := integration.NewRegistry()
	for _, id := range []string{"alpha", "beta"} {
		if err := registry.Register(productStubAdapter{id: id}); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{logger: slog.Default(), config: config.Config{}, adapters: registry}
	caps := a.aggregateCapabilities(t.TempDir())
	byProduct := map[string]string{}
	for _, capability := range caps {
		// 核心动作按 axivow-agent 上报，不属于产品 adapter。
		if capability.AgentProduct == coreCapabilityProductID {
			continue
		}
		byProduct[capability.AgentProduct] = capability.AdapterVersion
	}
	if len(byProduct) != 2 {
		t.Fatalf("产品能力数 = %d，期望 2", len(byProduct))
	}
	if byProduct["alpha"] != "v-alpha" || byProduct["beta"] != "v-beta" {
		t.Fatalf("能力聚合版本错误: %v", byProduct)
	}
}

// settingsAwareStub 记录 aggregateCapabilities 传入的集成设置（R20 seam）。
type settingsAwareStub struct {
	productStubAdapter
	settings integration.HookSettings
}

func (s *settingsAwareStub) CapabilitiesWithSettings(_ string, settings integration.HookSettings) []adapter.Capability {
	s.settings = settings
	return []adapter.Capability{{Name: "hermes.cap", State: adapter.CapabilitySupported, Reason: "ok"}}
}

func TestAggregateCapabilitiesPassesIntegrationSettings(t *testing.T) {
	registry := integration.NewRegistry()
	stub := &settingsAwareStub{productStubAdapter: productStubAdapter{id: "hermes"}}
	if err := registry.Register(stub); err != nil {
		t.Fatal(err)
	}
	a := &App{
		logger: slog.Default(),
		config: config.Config{Integrations: config.IntegrationsConfig{Hermes: config.HermesIntegrationConfig{
			Enabled: false, HookTimeoutSeconds: 12, FailClosed: true,
		}}},
		adapters: registry,
	}
	caps := a.aggregateCapabilities(t.TempDir())
	var found *agentv1.AgentCapability
	for _, capability := range caps {
		if capability.AgentProduct == "hermes" && capability.Capability == "hermes.cap" {
			found = capability
			break
		}
	}
	if found == nil {
		t.Fatalf("能力聚合结果缺少 hermes.cap: %+v", caps)
	}
	want := integration.HookSettings{Enabled: false, TimeoutSeconds: 12, FailClosed: true}
	if stub.settings != want {
		t.Fatalf("集成设置未传入 adapter: got %+v，want %+v", stub.settings, want)
	}
}

func TestEventSpoolPathsIncludesGlob(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "own.jsonl")
	userDir := filepath.Join(dir, "users", "alice", ".axivow")
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userEvents := filepath.Join(userDir, "events.jsonl")
	userDenials := filepath.Join(userDir, agentruntime.UninstallDenialFile)
	for _, p := range []string{own, userEvents, userDenials} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{logger: slog.Default(), config: config.Config{
		State: config.StateConfig{
			EventSpoolFile: own,
			EventSpoolGlob: filepath.Join(dir, "users", "*", ".axivow", "events.jsonl"),
		},
	}}
	paths := a.eventSpoolPaths()
	// 每个事件文件都按「上一段 → 活动段」返回；段文件此时可能尚不存在，
	// 读者按缺失文件为空处理。
	for _, base := range []string{own, userEvents, userDenials} {
		i := slices.Index(paths, base)
		if i < 1 || paths[i-1] != base+".1" {
			t.Fatalf("eventSpoolPaths = %v, missing ordered pair for %s", paths, base)
		}
	}
}

func TestClaudeProcessMatcher(t *testing.T) {
	match := ProcessMatcherFor(agentruntime.ProductClaudeCode)
	cases := []struct {
		name string
		proc platform.Process
		want bool
	}{
		{"executable", platform.Process{Executable: "/usr/local/bin/claude"}, true},
		{"name fallback", platform.Process{Name: "claude.exe"}, true},
		{"agent itself", platform.Process{Executable: "/opt/axivow/axivow-agent"}, false},
		{"unrelated", platform.Process{Executable: "/usr/bin/python3"}, false},
		{"empty", platform.Process{}, false},
	}
	for _, c := range cases {
		if got := match(c.proc); got != c.want {
			t.Fatalf("%s: matcher=%v, want %v", c.name, got, c.want)
		}
	}
}

func TestDedupeAssetIDsKeepsFirst(t *testing.T) {
	assets := []inventory.Asset{
		{AssetID: "a", SourceKey: "first"},
		{AssetID: "a", SourceKey: "second"},
		{AssetID: "b", SourceKey: "third"},
		{AssetID: "", SourceKey: "empty"},
	}
	out := dedupeAssetIDs(assets)
	if len(out) != 3 {
		t.Fatalf("dedupe 后 %d 条，期望 3", len(out))
	}
	if out[0].SourceKey != "first" || out[1].AssetID != "b" || out[2].SourceKey != "empty" {
		t.Fatalf("去重结果不符合预期: %+v", out)
	}
}

func TestDiscoveryHomesIncludesGlobMatches(t *testing.T) {
	dir := t.TempDir()
	alice := filepath.Join(dir, "alice")
	bob := filepath.Join(dir, "bob")
	for _, d := range []string{alice, bob} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	a := &App{logger: slog.Default(), config: config.Config{
		Discovery: config.DiscoveryConfig{UserHomesGlob: filepath.Join(dir, "*")},
	}}
	homes := a.discoveryHomes()
	found := map[string]bool{}
	for _, h := range homes {
		found[h] = true
	}
	if !found[alice] || !found[bob] {
		t.Fatalf("discoveryHomes 未包含 glob 匹配: %v", homes)
	}
}

func TestDiscoveryHomesEnumeratesOwnHomeOnlyWhenDisabled(t *testing.T) {
	own, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("无法解析当前用户 home: %v", err)
	}
	disabled := false
	homes := DiscoveryHomes(&config.Config{Discovery: config.DiscoveryConfig{
		EnumerateUserHomes: &disabled,
	}})
	if len(homes) != 1 || filepath.Clean(homes[0]) != filepath.Clean(own) {
		t.Fatalf("enumerate_user_homes=false 且 glob 为空时应只包含当前 home %q，实际 %v", own, homes)
	}
}

func TestDiscoveryHomesExplicitGlobOverridesEnumeration(t *testing.T) {
	dir := t.TempDir()
	alice := filepath.Join(dir, "alice")
	if err := os.MkdirAll(alice, 0o700); err != nil {
		t.Fatal(err)
	}
	disabled := false
	homes := DiscoveryHomes(&config.Config{Discovery: config.DiscoveryConfig{
		UserHomesGlob:      filepath.Join(dir, "*"),
		EnumerateUserHomes: &disabled,
	}})
	found := false
	for _, home := range homes {
		if home == alice {
			found = true
		}
	}
	if !found {
		t.Fatalf("显式 user_homes_glob 应优先于 enumerate_user_homes=false: %v", homes)
	}
}

func TestScannableHomeName(t *testing.T) {
	cases := map[string]bool{
		"alice":        true,
		"bob":          true,
		"Shared":       false,
		"shared":       false,
		"Guest":        false,
		"guest":        false,
		".hidden":      false,
		"_mbsetupuser": false,
		"Public":       false,
		"Default":      false,
		".":            false,
		"..":           false,
		"":             false,
	}
	for name, want := range cases {
		if got := scannableHomeName(name); got != want {
			t.Errorf("scannableHomeName(%q) = %v，期望 %v", name, got, want)
		}
	}
}

func TestDiscoveryHomesSkipsSharedGuestHiddenAndFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"alice", "Shared", "Guest", ".hidden", "_mbsetupuser", "Administrator", "AppData", "GLCache", "defaultuser100000"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	regularFile := filepath.Join(dir, "bob")
	if err := os.WriteFile(regularFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{logger: slog.Default(), config: config.Config{
		Discovery: config.DiscoveryConfig{UserHomesGlob: filepath.Join(dir, "*")},
	}}
	homes := a.discoveryHomes()
	found := map[string]bool{}
	for _, h := range homes {
		found[h] = true
	}
	if !found[filepath.Join(dir, "alice")] {
		t.Fatalf("discoveryHomes 应包含普通用户 home: %v", homes)
	}
	for _, skipped := range []string{
		filepath.Join(dir, "Shared"),
		filepath.Join(dir, "Guest"),
		filepath.Join(dir, ".hidden"),
		// macOS/BSD 系统账户：默认 /Users/* 枚举不得把它当作用户 home，
		// 否则会向该账户 home 写入 Agent 状态文件。
		filepath.Join(dir, "_mbsetupuser"),
		filepath.Join(dir, "Administrator"),
		filepath.Join(dir, "AppData"),
		filepath.Join(dir, "GLCache"),
		filepath.Join(dir, "defaultuser100000"),
		regularFile,
	} {
		if found[skipped] {
			t.Fatalf("discoveryHomes 不应包含 %s: %v", skipped, homes)
		}
	}
}
