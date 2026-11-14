package app

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/config"
	modelegress "github.com/UzJu/Axivow/agent/internal/egress"
	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

type fakeEgressExecutor struct {
	deletes int
	chains  []string
}

func (f *fakeEgressExecutor) Apply(_ context.Context, table string, _ []platformegress.Chain) (platformegress.Result, error) {
	return platformegress.Result{Target: table}, nil
}

func (f *fakeEgressExecutor) ApplyChain(_ context.Context, table string, chain platformegress.Chain) (platformegress.Result, error) {
	f.chains = append(f.chains, chain.Name)
	return platformegress.Result{Target: table}, nil
}

func (f *fakeEgressExecutor) DeleteChain(_ context.Context, _, chain string) error {
	f.chains = append(f.chains, "delete:"+chain)
	return nil
}

func (f *fakeEgressExecutor) Delete(_ context.Context, _ string) error {
	f.deletes++
	return nil
}

func (f *fakeEgressExecutor) List(context.Context, string) (string, error) { return "", nil }

type fakeApplier struct {
	applied []modelegress.RuleSet
	reverts []modelegress.Source
	all     int
}

func (f *fakeApplier) ApplyRules(_ context.Context, set modelegress.RuleSet) (platformegress.Result, error) {
	f.applied = append(f.applied, set)
	return platformegress.Result{OS: "test", Target: platformegress.DefaultTable, RuleCount: len(set.Rules)}, nil
}

func (f *fakeApplier) RevertRules(_ context.Context, source modelegress.Source) error {
	f.reverts = append(f.reverts, source)
	return nil
}

func (f *fakeApplier) RevertAllRules(context.Context) error {
	f.all++
	return nil
}

func (f *fakeApplier) ReconcileRules(context.Context) error { return nil }

func newCoordinatorTestApp(applier modelegress.IPRuleApplier, cfg config.Config) *App {
	manager := modelegress.NewManager(nil, modelegress.WithIPRuleApplier(applier))
	return &App{logger: slog.Default(), config: cfg, egressManager: manager}
}

func TestAppEgressUsesCoordinatorSources(t *testing.T) {
	applier := &fakeApplier{}
	cfg := config.Config{}
	cfg.Backend.Offline = true
	cfg.Runtime.Egress.Enabled = true
	cfg.Runtime.Egress.DefaultAction = "allow"
	cfg.Runtime.Egress.Rules = []platformegress.Rule{{
		CIDR: "203.0.113.0/24", Port: 443, Protocol: "tcp", Action: "deny",
	}}
	a := newCoordinatorTestApp(applier, cfg)
	restore := a.applyEgress(context.Background(), nil)
	if len(applier.applied) != 1 {
		t.Fatalf("YAML 必须通过协调器应用一次，实际 %d", len(applier.applied))
	}
	if applier.applied[0].Source != modelegress.SourceYAML {
		t.Fatalf("source = %q，期望 yaml", applier.applied[0].Source)
	}
	restore()
	if len(applier.reverts) != 1 || applier.reverts[0] != modelegress.SourceYAML {
		t.Fatalf("退出时只应撤销 yaml 来源，实际 %v", applier.reverts)
	}
}

func TestShutdownRevertsBothSources(t *testing.T) {
	applier := &fakeApplier{}
	a := newCoordinatorTestApp(applier, config.Config{})
	a.shutdownEgress()
	if applier.all != 1 {
		t.Fatalf("停机必须调用一次 RevertAll，实际 %d", applier.all)
	}
	if len(applier.reverts) != 1 || applier.reverts[0] != modelegress.SourceModel {
		t.Fatalf("停机应先撤销 model 来源，实际 %v", applier.reverts)
	}
}

// 离线模式没有 model manager；退出时必须仍用独立协调器删除整表。
func TestOfflineShutdownDeletesTable(t *testing.T) {
	previous := newEgressExecutor
	fake := &fakeEgressExecutor{}
	newEgressExecutor = func() platformegress.Executor { return fake }
	t.Cleanup(func() { newEgressExecutor = previous })

	cfg := config.Config{}
	cfg.State.PolicyCacheFile = filepath.Join(t.TempDir(), "policy-cache.json")
	a := &App{logger: slog.Default(), config: cfg}
	a.shutdownEgress()
	if fake.deletes != 1 {
		t.Fatalf("离线退出必须删除整表，实际 Delete %d 次", fake.deletes)
	}
}
