package egress

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

type fakeExecutor struct {
	applies       []platformegress.Chain
	deletedChains []string
	deletes       int
	list          string
	listErr       error
	applyErr      error
}

func (f *fakeExecutor) Apply(_ context.Context, table string, chains []platformegress.Chain) (platformegress.Result, error) {
	f.applies = append(f.applies, chains...)
	return platformegress.Result{OS: "test", Target: table}, f.applyErr
}

func (f *fakeExecutor) ApplyChain(_ context.Context, table string, chain platformegress.Chain) (platformegress.Result, error) {
	f.applies = append(f.applies, chain)
	return platformegress.Result{OS: "test", Target: table, RuleCount: len(chain.Rules)}, f.applyErr
}

func (f *fakeExecutor) DeleteChain(_ context.Context, _, chain string) error {
	f.deletedChains = append(f.deletedChains, chain)
	return nil
}

func (f *fakeExecutor) Delete(_ context.Context, _ string) error {
	f.deletes++
	return nil
}

func (f *fakeExecutor) List(_ context.Context, _ string) (string, error) {
	return f.list, f.listErr
}

func (f *fakeExecutor) last() platformegress.Chain {
	if len(f.applies) == 0 {
		return platformegress.Chain{}
	}
	return f.applies[len(f.applies)-1]
}

func mustNetwork(t *testing.T, cidr string) *net.IPNet {
	t.Helper()
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatalf("ParseCIDR(%q): %v", cidr, err)
	}
	return network
}

func yamlRuleSet(t *testing.T) RuleSet {
	t.Helper()
	return RuleSet{
		Source:        SourceYAML,
		DefaultAction: platformegress.ActionDeny,
		Revision:      "local-yaml",
		Rules: []platformegress.CompiledRule{
			{Network: mustNetwork(t, "203.0.113.0/24"), Port: 443, Protocol: platformegress.ProtocolTCP, Action: platformegress.ActionDeny, Comment: "yaml-deny"},
			{Action: platformegress.ActionDeny, Protocol: platformegress.ProtocolAny, Comment: "axivow:default-deny"},
		},
	}
}

func modelRuleSet(t *testing.T) RuleSet {
	t.Helper()
	return RuleSet{
		Source:        SourceModel,
		DefaultAction: platformegress.ActionAllow,
		Revision:      "policy-42",
		Rules: []platformegress.CompiledRule{
			{Network: mustNetwork(t, "198.51.100.0/24"), Port: 443, Protocol: platformegress.ProtocolTCP, Action: platformegress.ActionDeny, Comment: "axivow:model-egress"},
		},
	}
}

func TestCoordinatorSourcesDoNotDeleteEachOther(t *testing.T) {
	exec := &fakeExecutor{}
	c := NewCoordinator(exec, filepath.Join(t.TempDir(), "egress-state.json"))
	ctx := context.Background()

	if _, err := c.ApplyRules(ctx, yamlRuleSet(t)); err != nil {
		t.Fatalf("Apply yaml: %v", err)
	}
	if _, err := c.ApplyRules(ctx, modelRuleSet(t)); err != nil {
		t.Fatalf("Apply model: %v", err)
	}
	if len(exec.applies) != 2 {
		t.Fatalf("应按来源增量应用两次，实际 %d", len(exec.applies))
	}
	if exec.applies[0].Name != platformegress.ChainYAML || exec.applies[1].Name != platformegress.ChainModel {
		t.Fatalf("链名错误: %s, %s", exec.applies[0].Name, exec.applies[1].Name)
	}
	if exec.deletes != 0 || len(exec.deletedChains) != 0 {
		t.Fatalf("共存应用不应删除任何规则，deletes=%d chains=%v", exec.deletes, exec.deletedChains)
	}
}

func TestCoordinatorRevertModelKeepsYAML(t *testing.T) {
	exec := &fakeExecutor{}
	c := NewCoordinator(exec, filepath.Join(t.TempDir(), "egress-state.json"))
	ctx := context.Background()
	if _, err := c.ApplyRules(ctx, yamlRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ApplyRules(ctx, modelRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	if err := c.RevertRules(ctx, SourceModel); err != nil {
		t.Fatalf("Revert model: %v", err)
	}
	if len(exec.deletedChains) != 1 || exec.deletedChains[0] != platformegress.ChainModel {
		t.Fatalf("只应删除 model 链，实际 %v", exec.deletedChains)
	}
	if exec.deletes != 0 {
		t.Fatalf("撤销单个来源不应删除整表，实际 %d", exec.deletes)
	}
	status := c.Status()
	if _, ok := status.Sources[SourceModel]; ok {
		t.Fatal("Status 不应再包含 model 来源")
	}
	if _, ok := status.Sources[SourceYAML]; !ok {
		t.Fatal("Status 应保留 yaml 来源")
	}
}

func TestCoordinatorRevertLastSourceDeletesTable(t *testing.T) {
	exec := &fakeExecutor{}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	c := NewCoordinator(exec, statePath)
	ctx := context.Background()
	if _, err := c.ApplyRules(ctx, yamlRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	if err := c.RevertRules(ctx, SourceYAML); err != nil {
		t.Fatalf("Revert last source: %v", err)
	}
	if len(exec.deletedChains) != 1 || exec.deletedChains[0] != platformegress.ChainYAML {
		t.Fatalf("应先删除 yaml 链，实际 %v", exec.deletedChains)
	}
	if exec.deletes != 1 {
		t.Fatalf("撤销最后一个来源后必须删除整表，实际 Delete %d 次", exec.deletes)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("最后一个来源撤销后状态文件应删除: %v", err)
	}
}

func TestCoordinatorRevertAllDeletesTable(t *testing.T) {
	exec := &fakeExecutor{}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	c := NewCoordinator(exec, statePath)
	ctx := context.Background()
	if _, err := c.ApplyRules(ctx, yamlRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	if err := c.RevertAllRules(ctx); err != nil {
		t.Fatalf("RevertAll: %v", err)
	}
	if exec.deletes != 1 {
		t.Fatalf("RevertAll 必须恰好 Delete 一次，实际 %d", exec.deletes)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("RevertAll 后状态文件应删除，实际 err=%v", err)
	}
}

func TestCoordinatorModelDefaultDenyRejected(t *testing.T) {
	exec := &fakeExecutor{}
	c := NewCoordinator(exec, "")
	set := modelRuleSet(t)
	set.DefaultAction = platformegress.ActionDeny
	if _, err := c.ApplyRules(context.Background(), set); err == nil {
		t.Fatal("model 来源 default_action=deny 必须被拒绝")
	}
	set = modelRuleSet(t)
	set.Rules = append(set.Rules, platformegress.CompiledRule{
		Action: platformegress.ActionDeny, Protocol: platformegress.ProtocolAny,
	})
	if _, err := c.ApplyRules(context.Background(), set); err == nil {
		t.Fatal("model 规则级默认拒绝必须被拒绝")
	}
	if len(exec.applies) != 0 {
		t.Fatal("被拒绝的规则不应写入执行器")
	}
}

func TestCoordinatorReconcileRemovesOrphanTable(t *testing.T) {
	exec := &fakeExecutor{list: "table inet axivow_egress { chain yaml_out {} }"}
	c := NewCoordinator(exec, filepath.Join(t.TempDir(), "missing-state.json"))
	if err := c.ReconcileRules(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if exec.deletes != 1 {
		t.Fatalf("状态缺失且表存在时必须删除孤儿表，实际 %d", exec.deletes)
	}
}

func TestCoordinatorReconcileKeepsTableWithActiveState(t *testing.T) {
	exec := &fakeExecutor{list: "table inet axivow_egress {}"}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	state := CoordinatorState{Version: 1, Table: platformegress.DefaultTable, Sources: map[string]SourceState{
		"yaml": {Active: true, Revision: "local-yaml"},
	}}
	if err := writeCoordinatorState(statePath, state); err != nil {
		t.Fatal(err)
	}
	c := NewCoordinator(exec, statePath)
	if err := c.ReconcileRules(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if exec.deletes != 0 {
		t.Fatalf("状态仍标记活动时不得删除表，实际 %d", exec.deletes)
	}
}

func TestCoordinatorReconcileRemovesInactiveTable(t *testing.T) {
	exec := &fakeExecutor{list: "table inet axivow_egress {}"}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	state := CoordinatorState{Version: 1, Table: platformegress.DefaultTable, Sources: map[string]SourceState{
		"yaml": {Active: false},
	}}
	if err := writeCoordinatorState(statePath, state); err != nil {
		t.Fatal(err)
	}
	c := NewCoordinator(exec, statePath)
	if err := c.ReconcileRules(context.Background()); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if exec.deletes != 1 {
		t.Fatalf("无活动来源时必须删除表，实际 %d", exec.deletes)
	}
}

func TestCoordinatorStatePersisted(t *testing.T) {
	exec := &fakeExecutor{}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	c := NewCoordinator(exec, statePath)
	ctx := context.Background()
	if _, err := c.ApplyRules(ctx, yamlRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ApplyRules(ctx, modelRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state CoordinatorState
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if state.Table != platformegress.DefaultTable {
		t.Fatalf("state table = %q", state.Table)
	}
	for _, source := range []string{"yaml", "model"} {
		entry, ok := state.Sources[source]
		if !ok || !entry.Active {
			t.Fatalf("状态缺少活动来源 %q: %+v", source, state.Sources)
		}
		if entry.RulesHash == "" || entry.Revision == "" {
			t.Fatalf("来源 %q 缺少 hash/revision: %+v", source, entry)
		}
	}
	info, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("状态文件权限 = %o，期望 600", info.Mode().Perm())
	}
}

func TestCoordinatorApplyFailureKeepsPreviousState(t *testing.T) {
	exec := &fakeExecutor{}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	c := NewCoordinator(exec, statePath)
	ctx := context.Background()
	if _, err := c.ApplyRules(ctx, yamlRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	exec.applyErr = errors.New("nft failed")
	if _, err := c.ApplyRules(ctx, modelRuleSet(t)); err == nil {
		t.Fatal("执行器失败必须返回错误")
	}
	exec.applyErr = nil
	// 失败来源不得写入状态；下一次成功仍应只应用新来源并保留 yaml。
	state, err := loadCoordinatorState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Sources["model"]; ok {
		t.Fatal("失败的 model 不应出现在状态文件")
	}
	if _, err := c.ApplyRules(ctx, modelRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	if last := exec.last(); last.Name != platformegress.ChainModel {
		t.Fatalf("增量应用应只写 model 链，实际 %q", last.Name)
	}
}

func TestCoordinatorUnknownSourceRejected(t *testing.T) {
	c := NewCoordinator(&fakeExecutor{}, "")
	if _, err := c.ApplyRules(context.Background(), RuleSet{Source: "bogus"}); err == nil {
		t.Fatal("未知来源必须被拒绝")
	}
}

func TestCoordinatorRevertAfterRestartKeepsPersistedOtherSource(t *testing.T) {
	exec := &fakeExecutor{list: "table inet axivow_egress {}"}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	state := CoordinatorState{Version: 1, Table: platformegress.DefaultTable, Sources: map[string]SourceState{
		"model": {Active: true, Revision: "policy-42"},
	}}
	if err := writeCoordinatorState(statePath, state); err != nil {
		t.Fatal(err)
	}
	c := NewCoordinator(exec, statePath)
	if err := c.ReconcileRules(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.RevertRules(context.Background(), SourceYAML); err != nil {
		t.Fatal(err)
	}
	if exec.deletes != 0 {
		t.Fatalf("撤销单源不得删除整表，实际 %d", exec.deletes)
	}
	persisted, err := loadCoordinatorState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !persisted.Sources["model"].Active {
		t.Fatal("model 来源必须保持活动")
	}
}

// 重启后只有 YAML 规则时，首次 Apply 必须按来源增量应用，不得抹掉 model 链。
func TestCoordinatorApplyAfterRestartKeepsPersistedModelChain(t *testing.T) {
	exec := &fakeExecutor{list: "table inet axivow_egress {}"}
	statePath := filepath.Join(t.TempDir(), "egress-state.json")
	state := CoordinatorState{Version: 1, Table: platformegress.DefaultTable, Sources: map[string]SourceState{
		"model": {Active: true, Revision: "policy-42", RulesHash: "sha256:model"},
	}}
	if err := writeCoordinatorState(statePath, state); err != nil {
		t.Fatal(err)
	}
	c := NewCoordinator(exec, statePath)
	if err := c.ReconcileRules(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ApplyRules(context.Background(), yamlRuleSet(t)); err != nil {
		t.Fatal(err)
	}
	if exec.deletes != 0 || len(exec.deletedChains) != 0 {
		t.Fatalf("重启后 Apply 不得删除 model 链: deletes=%d chains=%v", exec.deletes, exec.deletedChains)
	}
	persisted, err := loadCoordinatorState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !persisted.Sources["model"].Active || persisted.Sources["model"].Revision != "policy-42" {
		t.Fatalf("model 状态未被保留: %+v", persisted.Sources)
	}
	if !persisted.Sources["yaml"].Active {
		t.Fatal("yaml 状态应新增")
	}
}

func TestChainsForOrderIsStable(t *testing.T) {
	chains := chainsFor(map[Source]RuleSet{
		SourceModel: modelRuleSet(t),
		SourceYAML:  yamlRuleSet(t),
	})
	if len(chains) != 2 || chains[0].Name != platformegress.ChainYAML || chains[1].Name != platformegress.ChainModel {
		t.Fatalf("链顺序错误: %+v", chains)
	}
}
