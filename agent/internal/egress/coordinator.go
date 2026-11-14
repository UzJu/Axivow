package egress

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

// Source 标识系统出口规则的来源。所有来源共享一张 Axivow 表，由 Coordinator
// 串行合并；任一来源都不能整表删除其他来源。
type Source string

const (
	// SourceYAML 是本地 YAML runtime.egress 规则。只有该来源允许 default-deny。
	SourceYAML Source = "yaml"
	// SourceModel 是平台下发的模型地址出口策略，只表达显式拒绝/放行。
	SourceModel Source = "model"
)

// RuleSet 是一个来源的完整规则集。DefaultAction 仅 SourceYAML 允许为 deny。
type RuleSet struct {
	Source        Source
	DefaultAction platformegress.Action
	Rules         []platformegress.CompiledRule
	Revision      string
}

// IPRuleApplier 抽出协调器供 Manager 注入，便于测试使用假执行器。
type IPRuleApplier interface {
	ApplyRules(ctx context.Context, set RuleSet) (platformegress.Result, error)
	RevertRules(ctx context.Context, source Source) error
	RevertAllRules(ctx context.Context) error
	ReconcileRules(ctx context.Context) error
}

// SourceState 是状态文件中单个来源的元数据，只保存 hash，不保存规则正文。
type SourceState struct {
	Active        bool      `json:"active"`
	Revision      string    `json:"revision"`
	RulesHash     string    `json:"rules_hash"`
	DefaultAction string    `json:"default_action"`
	AppliedAt     time.Time `json:"applied_at"`
}

// CoordinatorState 是 egress 自愈所需的持久化状态。
type CoordinatorState struct {
	Version int                    `json:"version"`
	Table   string                 `json:"table"`
	Sources map[string]SourceState `json:"sources"`
}

// CoordinatorStatus 是调用方用于日志/能力上报的只读视图。
type CoordinatorStatus struct {
	Table     string
	Sources   map[Source]SourceState
	LastError string
}

// Coordinator 独占一张 Axivow 表，按来源增量应用：每个来源只替换自己的链，
// 其他来源的链保持不变。只有 RevertAll 才删除整表。
type Coordinator struct {
	mu        sync.Mutex
	exec      platformegress.Executor
	table     string
	statePath string
	sets      map[Source]RuleSet
	lastError string
	now       func() time.Time
}

// NewCoordinator 创建协调器。statePath 为空时只做内存状态，不持久化。
func NewCoordinator(exec platformegress.Executor, statePath string) *Coordinator {
	if exec == nil {
		exec = platformegress.NewExecutor()
	}
	return &Coordinator{
		exec:      exec,
		table:     platformegress.DefaultTable,
		statePath: statePath,
		sets:      map[Source]RuleSet{},
		now:       time.Now,
	}
}

// Table 返回协调器独占的表/锚点前缀。
func (c *Coordinator) Table() string { return c.table }

// ApplyRules 只替换该来源的链，绝不触碰其他来源。重启后即使内存里只有
// YAML，平台模型链也不会被抹掉。
func (c *Coordinator) ApplyRules(ctx context.Context, set RuleSet) (platformegress.Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := validateRuleSet(set); err != nil {
		c.lastError = err.Error()
		return platformegress.Result{Target: c.table}, err
	}
	result, err := c.exec.ApplyChain(ctx, c.table, platformegress.Chain{
		Name:  chainNameFor(set.Source),
		Rules: append([]platformegress.CompiledRule(nil), set.Rules...),
	})
	if err != nil {
		c.lastError = err.Error()
		return result, err
	}
	c.sets[set.Source] = cloneRuleSet(set)
	c.lastError = ""
	if err := c.persistLocked(set.Source, false); err != nil {
		return result, err
	}
	return result, nil
}

// RevertRules 只删除指定来源的链；如果撤销后已没有任何活动来源，则删除
// 整表，避免留下 `table inet axivow_egress {}` 空表。
func (c *Coordinator) RevertRules(ctx context.Context, source Source) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if source != SourceYAML && source != SourceModel {
		return fmt.Errorf("未知出口规则来源 %q", source)
	}
	if err := c.exec.DeleteChain(ctx, c.table, chainNameFor(source)); err != nil {
		c.lastError = err.Error()
		return err
	}
	delete(c.sets, source)
	c.lastError = ""
	if err := c.persistLocked(source, true); err != nil {
		return err
	}
	if len(c.sets) > 0 {
		return nil
	}
	state, stateErr := loadCoordinatorState(c.statePath)
	if stateErr == nil && stateHasActiveSources(state) {
		return nil
	}
	if err := c.exec.Delete(ctx, c.table); err != nil {
		c.lastError = err.Error()
		return err
	}
	return nil
}

// RevertAllRules 删除整表并清空状态；用于停机、purge 和远程卸载。
func (c *Coordinator) RevertAllRules(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err := c.exec.Delete(ctx, c.table)
	// 即使 Delete 失败也清空内存与状态，避免下一次 Apply 继续合并已失效来源。
	c.sets = map[Source]RuleSet{}
	if err != nil {
		c.lastError = err.Error()
	} else {
		c.lastError = ""
	}
	clearErr := c.clearStateLocked()
	if err != nil {
		return err
	}
	return clearErr
}

// ReconcileRules 处理崩溃遗留：状态缺失/损坏或没有活动来源时删除孤儿表；
// 状态仍标记活动时保留表，等待本进程的首次 Apply 按来源增量更新。
func (c *Coordinator) ReconcileRules(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	state, stateErr := loadCoordinatorState(c.statePath)
	list, listErr := c.exec.List(ctx, c.table)
	if listErr != nil {
		c.lastError = listErr.Error()
		return listErr
	}
	hasTable := list != ""
	if stateErr != nil || !stateHasActiveSources(state) {
		if hasTable {
			if err := c.exec.Delete(ctx, c.table); err != nil {
				c.lastError = err.Error()
				return err
			}
		}
		if err := c.clearStateLocked(); err != nil {
			c.lastError = err.Error()
			return err
		}
	}
	c.sets = map[Source]RuleSet{}
	c.lastError = ""
	return nil
}

// Status 合并内存规则与状态文件中仍活动的来源。
func (c *Coordinator) Status() CoordinatorStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	sources := map[Source]SourceState{}
	if state, err := loadCoordinatorState(c.statePath); err == nil {
		for name, entry := range state.Sources {
			if entry.Active {
				sources[Source(name)] = entry
			}
		}
	}
	for source, set := range c.sets {
		sources[source] = SourceState{
			Active:        true,
			Revision:      set.Revision,
			RulesHash:     hashRuleSet(set),
			DefaultAction: string(set.DefaultAction),
			AppliedAt:     c.now().UTC(),
		}
	}
	return CoordinatorStatus{Table: c.table, Sources: sources, LastError: c.lastError}
}

// chainsFor 生成稳定的链顺序：yaml 在前、model 在后。
func chainsFor(sets map[Source]RuleSet) []platformegress.Chain {
	var chains []platformegress.Chain
	for _, source := range []Source{SourceYAML, SourceModel} {
		set, ok := sets[source]
		if !ok {
			continue
		}
		chains = append(chains, platformegress.Chain{
			Name:  chainNameFor(source),
			Rules: append([]platformegress.CompiledRule(nil), set.Rules...),
		})
	}
	return chains
}

func chainNameFor(source Source) string {
	if source == SourceModel {
		return platformegress.ChainModel
	}
	return platformegress.ChainYAML
}

func validateRuleSet(set RuleSet) error {
	switch set.Source {
	case SourceYAML:
	case SourceModel:
		if set.DefaultAction == platformegress.ActionDeny {
			return fmt.Errorf("model 出口规则不允许 default_action=deny：默认拒绝只能来自本地 YAML 链")
		}
		for _, rule := range set.Rules {
			if (rule.Network == nil && rule.Action == platformegress.ActionDeny) || rule.Comment == platformegress.DefaultDenyComment {
				return fmt.Errorf("model 出口规则不允许规则级默认拒绝：默认拒绝只能来自本地 YAML 链")
			}
		}
	default:
		return fmt.Errorf("未知出口规则来源 %q", set.Source)
	}
	if set.DefaultAction != "" && set.DefaultAction != platformegress.ActionAllow && set.DefaultAction != platformegress.ActionDeny {
		return fmt.Errorf("出口规则 default_action %q 无效", set.DefaultAction)
	}
	if len(set.Rules) > platformegress.MaxRules {
		return fmt.Errorf("出口规则最多 %d 条，实际 %d 条", platformegress.MaxRules, len(set.Rules))
	}
	return nil
}

func hashRuleSet(set RuleSet) string {
	h := sha256.New()
	fmt.Fprintf(h, "source=%s\nrevision=%s\ndefault=%s\n", set.Source, set.Revision, set.DefaultAction)
	for _, rule := range set.Rules {
		network := ""
		if rule.Network != nil {
			network = rule.Network.String()
		}
		fmt.Fprintf(h, "%s|%d|%s|%s|%s\n", network, rule.Port, rule.Protocol, rule.Action, rule.Comment)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func cloneRuleSet(set RuleSet) RuleSet {
	out := set
	out.Rules = append([]platformegress.CompiledRule(nil), set.Rules...)
	return out
}

func stateHasActiveSources(state CoordinatorState) bool {
	for _, source := range state.Sources {
		if source.Active {
			return true
		}
	}
	return false
}

// persistLocked 只更新单个来源的元数据，保留状态文件中其他来源的条目。
func (c *Coordinator) persistLocked(source Source, removed bool) error {
	if c.statePath == "" {
		return nil
	}
	state, err := loadCoordinatorState(c.statePath)
	if err != nil {
		state = CoordinatorState{Version: 1, Table: c.table, Sources: map[string]SourceState{}}
	}
	if state.Sources == nil {
		state.Sources = map[string]SourceState{}
	}
	state.Version = 1
	state.Table = c.table
	if removed {
		delete(state.Sources, string(source))
	} else if set, ok := c.sets[source]; ok {
		state.Sources[string(source)] = SourceState{
			Active:        true,
			Revision:      set.Revision,
			RulesHash:     hashRuleSet(set),
			DefaultAction: string(set.DefaultAction),
			AppliedAt:     c.now().UTC(),
		}
	}
	if len(state.Sources) == 0 {
		return removeCoordinatorState(c.statePath)
	}
	return writeCoordinatorState(c.statePath, state)
}

func (c *Coordinator) clearStateLocked() error {
	if c.statePath == "" {
		return nil
	}
	return removeCoordinatorState(c.statePath)
}

// StatePathForDir 返回与策略缓存同目录的 egress 状态文件路径。
func StatePathForDir(dir string) string {
	return filepath.Join(dir, "egress-state.json")
}
