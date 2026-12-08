package egress

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

type managerFakeApplier struct {
	applies []RuleSet
	reverts []Source
	all     int
}

func (f *managerFakeApplier) ApplyRules(_ context.Context, set RuleSet) (platformegress.Result, error) {
	f.applies = append(f.applies, set)
	return platformegress.Result{Target: platformegress.DefaultTable}, nil
}

func (f *managerFakeApplier) RevertRules(_ context.Context, source Source) error {
	f.reverts = append(f.reverts, source)
	return nil
}

func (f *managerFakeApplier) RevertAllRules(context.Context) error { f.all++; return nil }
func (f *managerFakeApplier) ReconcileRules(context.Context) error { return nil }

func withHostsFakes(t *testing.T, apply func(context.Context, []string) (LayerResult, error), revert func(context.Context) (LayerResult, error)) {
	t.Helper()
	if apply == nil {
		apply = func(context.Context, []string) (LayerResult, error) {
			return LayerResult{Layer: "dns", State: StateApplied}, nil
		}
	}
	if revert == nil {
		revert = func(context.Context) (LayerResult, error) {
			return LayerResult{Layer: "dns", State: StateReverted}, nil
		}
	}
	previousApply, previousRevert := managerApplyHosts, managerRevertHosts
	managerApplyHosts = apply
	managerRevertHosts = revert
	t.Cleanup(func() { managerApplyHosts, managerRevertHosts = previousApply, previousRevert })
}

func testManager(t *testing.T, applier IPRuleApplier, dir string) *Manager {
	t.Helper()
	return NewManager(nil,
		WithIPRuleApplier(applier),
		WithLocalDNS(LocalDNSOptions{StateFile: filepath.Join(dir, "dns-state.json")}),
		WithProxy(ProxyOptions{
			Enabled:      true,
			Listen:       "127.0.0.1:0",
			StateFile:    filepath.Join(dir, "proxy-state.json"),
			PACStateFile: filepath.Join(dir, "pac-state.json"),
		}),
		WithConfigAdmission(ConfigAdmissionOptions{
			Enabled:   true,
			Path:      filepath.Join(dir, "managed.json"),
			StateFile: filepath.Join(dir, "config-state.json"),
		}),
	)
}

func enforcePolicy() Policy {
	policy := DefaultPolicy()
	policy.Revision = "rev-enforce"
	policy.Enforcement = Enforcement{
		Config: LayerModeEnforce, DNS: LayerModeEnforce, IPRules: LayerModeEnforce,
		Proxy: LayerModeEnforce, FailMode: FailHold,
	}
	return policy
}

func TestApplyDowngradeRevertsEveryLayer(t *testing.T) {
	dir := t.TempDir()
	hostsReverts := 0
	withHostsFakes(t, nil, func(context.Context) (LayerResult, error) {
		hostsReverts++
		return LayerResult{Layer: "dns", State: StateReverted}, nil
	})
	applier := &managerFakeApplier{}
	manager := testManager(t, applier, dir)
	ctx := context.Background()

	if err := manager.Apply(ctx, enforcePolicy(), "block"); err != nil {
		t.Fatalf("enforce Apply: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "managed.json")); err != nil {
		t.Fatalf("托管配置未写入: %v", err)
	}
	if manager.localProxy == nil {
		t.Fatal("enforce 模式应启动本地代理")
	}

	observe := enforcePolicy()
	observe.Revision = "rev-observe"
	observe.Enforcement = Enforcement{
		Config: LayerModeObserve, DNS: LayerModeObserve, IPRules: LayerModeObserve,
		Proxy: LayerModeObserve, FailMode: FailHold,
	}
	if err := manager.Apply(ctx, observe, "block"); err != nil {
		t.Fatalf("observe Apply: %v", err)
	}
	if hostsReverts == 0 {
		t.Fatal("DNS 层从 enforce 降到 observe 必须撤销 hosts")
	}
	if manager.localProxy != nil {
		t.Fatal("代理层从 enforce 降到 observe 必须关闭本地代理")
	}
	if _, err := os.Stat(filepath.Join(dir, "managed.json")); !os.IsNotExist(err) {
		t.Fatalf("托管配置应撤销，实际 err=%v", err)
	}
	if len(applier.reverts) == 0 {
		t.Fatal("IP 层从 enforce 降到 observe 必须撤销 model 来源")
	}
	for _, layer := range manager.Status().Layers {
		if layer.State == StateApplied || layer.State == StatePartial {
			t.Fatalf("降级后 %s 层仍报告 %s", layer.Layer, layer.State)
		}
	}
}

func TestScopedBlockRulesExcludedFromHostsDNSAndIP(t *testing.T) {
	policy := DefaultPolicy()
	policy.Rules = []Rule{
		{ID: "process", Action: ActionBlock, Hosts: []string{"api.example.com"}, Processes: []string{"/usr/bin/claude"}},
		{ID: "product", Action: ActionBlock, Hosts: []string{"api.example.com"}, Products: []string{"codex"}},
		{ID: "global", Action: ActionBlock, Hosts: []string{"api.example.com"}},
	}
	hosts, _ := blockedHosts(policy)
	if len(hosts) != 1 || hosts[0] != "api.example.com" {
		t.Fatalf("hosts 只应包含无作用域规则: %v", hosts)
	}
	targets := hostTargets(policy)
	if len(targets) != 1 || targets[0].Host != "api.example.com" {
		t.Fatalf("IP 层只应包含无作用域规则: %+v", targets)
	}
	if !policy.BlocksHost("api.example.com") {
		t.Fatal("全局 block 应命中")
	}

	scoped := DefaultPolicy()
	scoped.Rules = []Rule{
		{ID: "process", Action: ActionBlock, Hosts: []string{"api.example.com"}, Processes: []string{"/usr/bin/claude"}},
	}
	hosts, _ = blockedHosts(scoped)
	if len(hosts) != 0 {
		t.Fatalf("仅进程作用域的 block 不得进入 hosts: %v", hosts)
	}
	if len(hostTargets(scoped)) != 0 {
		t.Fatal("仅进程作用域的 block 不得进入 IP 层")
	}
	if scoped.BlocksHost("api.example.com") {
		t.Fatal("仅进程作用域的 block 不得被 DNS 层命中")
	}
}

func TestProductForProcess(t *testing.T) {
	cases := map[string]string{
		"/usr/local/bin/claude":   "claude-code",
		"C:\\tools\\Codex.exe":    "codex",
		"/opt/openclaw/openclaw":  "openclaw",
		"/usr/bin/cursor":         "cursor",
		"/usr/bin/hermes":         "hermes",
		"/usr/bin/qoder":          "qoder",
		"/usr/bin/kilo":           "kilocode",
		"/usr/bin/workbuddy":      "workbuddy",
		"/usr/bin/dsh":            "deepseek-harness",
		"/usr/bin/unknown-binary": "",
	}
	for process, want := range cases {
		if got := productForProcess(process); got != want {
			t.Errorf("productForProcess(%q) = %q，期望 %q", process, got, want)
		}
	}
}

func TestProxyProductScopeMatchesInferredProduct(t *testing.T) {
	policy := DefaultPolicy()
	policy.Rules = []Rule{{
		ID: "codex-only", Action: ActionBlock, Hosts: []string{"api.example.com"},
		Products: []string{"codex"},
	}}
	decision := policy.DecideForProcess("api.example.com", productForProcess("/usr/bin/codex"), "/usr/bin/codex")
	if decision.Expectation != ActionBlock {
		t.Fatalf("codex 进程应命中 product 作用域，实际 %+v", decision)
	}
	decision = policy.DecideForProcess("api.example.com", productForProcess("/usr/bin/claude"), "/usr/bin/claude")
	if decision.Expectation != ActionAllow {
		t.Fatalf("其他产品不应命中，实际 %+v", decision)
	}
}

func TestBlockedByReportsRuleAndEnforcement(t *testing.T) {
	m := NewManager(nil)
	m.policy = Policy{
		DefaultAction: ActionAllow,
		Rules: []Rule{{
			ID: "block-api", Action: ActionBlock,
			Hosts: []string{"api.deepseek.com"}, Ports: []int{443},
		}},
	}

	rule, blocked, enforced, notice := m.BlockedBy("api.deepseek.com", 443, "claude-code")
	if !blocked || rule != "block-api" || enforced {
		t.Fatalf("未应用执行层时 = rule %q blocked %v enforced %v", rule, blocked, enforced)
	}
	if notice != "请求已被 Axivow 模型访问策略拦截：api.deepseek.com:443（规则 block-api）。如需放行请在 Axivow 控制台调整策略。" {
		t.Fatalf("默认拦截文案 = %q", notice)
	}

	m.status = Status{Layers: []LayerResult{{Layer: "dns", State: StateApplied}}}
	rule, blocked, enforced, _ = m.BlockedBy("API.DEEPSEEK.COM", 443, "claude-code")
	if !blocked || !enforced || rule != "block-api" {
		t.Fatalf("执行层已应用时 = rule %q blocked %v enforced %v", rule, blocked, enforced)
	}

	if _, blocked, _, _ := m.BlockedBy("other.example.com", 443, ""); blocked {
		t.Fatal("未命中规则的主机不应报告阻断")
	}
}
