package rollout

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type fakeStore struct {
	rollouts    map[string]*inventory.AgentRollout
	waves       map[string]*inventory.RolloutWave
	targets     map[string]*inventory.RolloutTarget
	order       []string
	actions     map[string]runtime.Action
	endpoints   []inventory.Endpoint
	active      map[string]string
	transitions []inventory.RolloutTransition
	nextID      int
	creates     int
	// rollbackTargets/rollbackExcluded 是 ListVerifiedRollbackTargets 的返回，
	// 由回滚用例显式设置；rollbackListErr 模拟存储错误。
	rollbackTargets  []inventory.RolloutTarget
	rollbackExcluded int
	rollbackListErr  error
	// lastListFilter/lastTargetFilter pin the filters the service forwards.
	lastListFilter   inventory.RolloutFilter
	lastTargetFilter inventory.RolloutTargetFilter
	// scopeEndpoints/scopeErr 是 labels/percent scope 的候选集返回；fakeStore
	// 因此实现 rollout.ScopeStore，由 NewService 自动注入。
	scopeEndpoints []inventory.Endpoint
	scopeErr       error
}

func newFakeStore(endpoints ...inventory.Endpoint) *fakeStore {
	return &fakeStore{
		rollouts:  map[string]*inventory.AgentRollout{},
		waves:     map[string]*inventory.RolloutWave{},
		targets:   map[string]*inventory.RolloutTarget{},
		actions:   map[string]runtime.Action{},
		endpoints: endpoints,
		active:    map[string]string{},
	}
}

func (f *fakeStore) id(prefix string) string {
	f.nextID++
	return fmt.Sprintf("%s-%d", prefix, f.nextID)
}

func (f *fakeStore) ListGroupEndpoints(_ context.Context, _ string, _ []string) ([]inventory.Endpoint, error) {
	return append([]inventory.Endpoint(nil), f.endpoints...), nil
}

// ListEndpointsForScope 返回用例预置的 labels/percent 候选集（存储层只按
// 状态与标签过滤，不含版本排除；按 endpoint_id 升序稳定排序）。
func (f *fakeStore) ListEndpointsForScope(_ context.Context, _ string, _ string, _ inventory.RolloutScope) ([]inventory.Endpoint, error) {
	if f.scopeErr != nil {
		return nil, f.scopeErr
	}
	out := append([]inventory.Endpoint(nil), f.scopeEndpoints...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (f *fakeStore) ActiveRolloutEndpointIDs(_ context.Context, _ string) (map[string]string, error) {
	out := map[string]string{}
	for endpointID, rolloutID := range f.active {
		out[endpointID] = rolloutID
	}
	return out, nil
}

func (f *fakeStore) CreateRollout(_ context.Context, _ string, r inventory.AgentRollout, waves []inventory.RolloutWave, targets []inventory.RolloutTargetDraft) (inventory.AgentRollout, error) {
	f.creates++
	for _, t := range targets {
		if _, ok := f.active[t.EndpointID]; ok {
			return inventory.AgentRollout{}, inventory.ErrRolloutConflict
		}
	}
	r.ID = f.id("rollout")
	f.rollouts[r.ID] = &r
	waveIDs := map[int]string{}
	for _, w := range waves {
		w.ID = f.id("wave")
		w.RolloutID = r.ID
		waveIDs[w.Seq] = w.ID
		f.waves[w.ID] = &w
	}
	for _, t := range targets {
		target := inventory.RolloutTarget{
			ID: f.id("target"), RolloutID: r.ID, WaveID: waveIDs[t.WaveSeq],
			EndpointID: t.EndpointID, OS: t.OS, Arch: t.Arch, FromVersion: t.FromVersion,
			Status: inventory.RolloutTargetPending,
		}
		f.targets[target.ID] = &target
		f.order = append(f.order, target.ID)
		f.active[t.EndpointID] = r.ID
	}
	return r, nil
}

func (f *fakeStore) GetRollout(_ context.Context, _ string, rolloutID string) (inventory.AgentRollout, error) {
	r, ok := f.rollouts[rolloutID]
	if !ok {
		return inventory.AgentRollout{}, inventory.ErrNotFound
	}
	return *r, nil
}

func (f *fakeStore) ListRollouts(_ context.Context, _ string, filter inventory.RolloutFilter) ([]inventory.AgentRollout, string, error) {
	f.lastListFilter = filter
	var out []inventory.AgentRollout
	for _, r := range f.rollouts {
		if filter.Status != "" && string(r.Status) != filter.Status {
			continue
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, "", nil
}

func (f *fakeStore) ListRolloutWaves(_ context.Context, _, rolloutID string) ([]inventory.RolloutWave, error) {
	var out []inventory.RolloutWave
	for _, w := range f.waves {
		if w.RolloutID == rolloutID {
			out = append(out, *w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

func (f *fakeStore) ListRolloutTargets(_ context.Context, _ string, rolloutID string, filter inventory.RolloutTargetFilter) ([]inventory.RolloutTarget, string, error) {
	f.lastTargetFilter = filter
	var out []inventory.RolloutTarget
	for _, id := range f.order {
		t := f.targets[id]
		if t.RolloutID != rolloutID {
			continue
		}
		if filter.Status != "" && string(t.Status) != filter.Status {
			continue
		}
		if filter.OS != "" && t.OS != filter.OS {
			continue
		}
		if filter.WaveID != "" && t.WaveID != filter.WaveID {
			continue
		}
		out = append(out, *t)
	}
	return out, "", nil
}

func (f *fakeStore) GetRolloutTarget(_ context.Context, _ string, rolloutID, endpointID string) (inventory.RolloutTarget, error) {
	for _, t := range f.targets {
		if t.RolloutID == rolloutID && t.EndpointID == endpointID {
			return *t, nil
		}
	}
	return inventory.RolloutTarget{}, inventory.ErrNotFound
}

// GetRestartedTargetByEndpoint 复刻按端点索引读取 restarted target 的语义。
func (f *fakeStore) GetRestartedTargetByEndpoint(_ context.Context, _ string, endpointID string) (inventory.RolloutTarget, bool, error) {
	for _, t := range f.targets {
		if t.EndpointID == endpointID && t.Status == inventory.RolloutTargetRestarted {
			return *t, true, nil
		}
	}
	return inventory.RolloutTarget{}, false, nil
}

func (f *fakeStore) ApplyRolloutTransition(_ context.Context, _ string, tr inventory.RolloutTransition) error {
	f.transitions = append(f.transitions, tr)
	r, ok := f.rollouts[tr.RolloutID]
	if !ok || r.Status != tr.From {
		return inventory.ErrRolloutStateConflict
	}
	if tr.RequireStartedAtNil && r.StartedAt != nil {
		return inventory.ErrRolloutStateConflict
	}
	r.Status = tr.To
	if tr.PauseReason != "" || tr.To == inventory.RolloutPaused {
		r.PauseReason = tr.PauseReason
	}
	if tr.To == inventory.RolloutActive && tr.PauseReason == "" {
		r.PauseReason = ""
	}
	if tr.StartedAt != nil {
		r.StartedAt = tr.StartedAt
	}
	if tr.CompletedAt != nil {
		r.CompletedAt = tr.CompletedAt
	}
	for _, w := range tr.Waves {
		wave, ok := f.waves[w.WaveID]
		if !ok || wave.Status != w.From {
			return inventory.ErrRolloutStateConflict
		}
		wave.Status = w.To
		if w.StartedAt != nil {
			wave.StartedAt = w.StartedAt
		}
		if w.CompletedAt != nil {
			wave.CompletedAt = w.CompletedAt
		}
	}
	for _, t := range tr.Targets {
		target, ok := f.targets[t.TargetID]
		if !ok || target.Status != t.From {
			return inventory.ErrRolloutStateConflict
		}
		target.Status = t.To
		target.Stage = t.Stage
		target.ErrorCode = t.ErrorCode
		target.ErrorDetail = t.ErrorDetail
		if t.RestartedAt != nil {
			target.RestartedAt = t.RestartedAt
		}
		if t.VerifiedAt != nil {
			target.VerifiedAt = t.VerifiedAt
		}
		if inventory.RolloutTargetTerminal(t.To) {
			delete(f.active, target.EndpointID)
		}
	}
	return nil
}

func (f *fakeStore) CreateAction(_ context.Context, _ string, a runtime.Action) (runtime.Action, error) {
	if _, ok := f.actions[a.IdempotencyKey]; ok {
		return runtime.Action{}, runtime.ErrDuplicateAction
	}
	a.ID = f.id("action")
	f.actions[a.IdempotencyKey] = a
	return a, nil
}

func (f *fakeStore) ActionIDByIdempotencyKey(_ context.Context, _, key string) (string, error) {
	a, ok := f.actions[key]
	if !ok {
		return "", inventory.ErrNotFound
	}
	return a.ID, nil
}

// GetAction 按 action ID 反查，用于传输层外观方法把 action 解析回 target。
func (f *fakeStore) GetAction(_ context.Context, _ string, actionID string) (runtime.Action, error) {
	for _, a := range f.actions {
		if a.ID == actionID {
			return a, nil
		}
	}
	return runtime.Action{}, runtime.ErrNotFound
}

func (f *fakeStore) MarkTargetOffered(_ context.Context, _, targetID, actionID string) (bool, error) {
	t, ok := f.targets[targetID]
	if !ok || t.Status != inventory.RolloutTargetPending || t.ActionID != "" {
		return false, nil
	}
	now := time.Now().UTC()
	t.ActionID = actionID
	t.Status = inventory.RolloutTargetOffered
	t.OfferedAt = &now
	return true, nil
}

// actionByID returns the fake action with the given ID.
func (f *fakeStore) actionByID(actionID string) (runtime.Action, bool) {
	for _, a := range f.actions {
		if a.ID == actionID {
			return a, true
		}
	}
	return runtime.Action{}, false
}

// undeliverableActionStatuses mirrors the postgres candidate query: actions in
// these states never left the Control Plane.
func undeliverableActionStatuses(a runtime.Action) bool {
	if a.DeliveredAt != nil {
		return false
	}
	switch runtime.CanonicalActionStatus(a.Status) {
	case runtime.ActionRequested, runtime.ActionApproved,
		runtime.ActionExpired, runtime.ActionFailed, runtime.ActionUnsupported,
		runtime.ActionCancelled:
		return true
	default:
		return false
	}
}

// ListOfferedTargetCandidates 复刻 postgres 的收敛候选条件：未投递的
// undeliverable action 在终态计划或 TTL 过期时收敛；已投递的 action 只有在
// TTL 过期且没有任何回报时才收敛。
func (f *fakeStore) ListOfferedTargetCandidates(_ context.Context, now time.Time, offerTTL time.Duration, limit int) ([]ReconcileCandidate, error) {
	out := []ReconcileCandidate{}
	for _, t := range f.order {
		target := f.targets[t]
		if target.Status != inventory.RolloutTargetOffered || target.ActionID == "" || target.OfferedAt == nil {
			continue
		}
		action, ok := f.actionByID(target.ActionID)
		if !ok {
			continue
		}
		r, ok := f.rollouts[target.RolloutID]
		if !ok {
			continue
		}
		terminal := r.Status != inventory.RolloutActive && r.Status != inventory.RolloutPaused
		delivered := action.DeliveredAt != nil
		offerStale := target.OfferedAt.Add(offerTTL).Before(now)
		// 已投递 target 的过期口径以实际投递时间为准，而不是物化时间。
		deliveryStale := delivered && action.DeliveredAt.Add(offerTTL).Before(now)
		switch {
		case delivered && deliveryStale:
			// 已投递但超时无回报，需要收敛为 failed。
		case !delivered && undeliverableActionStatuses(action) && (terminal || offerStale):
			// 从未投递，计划终态或 TTL 过期，收敛为 skipped。
		default:
			continue
		}
		out = append(out, ReconcileCandidate{
			OrgID: "org-1", RolloutID: target.RolloutID, TargetID: target.ID,
			RolloutStatus: string(r.Status), PauseReason: r.PauseReason, Delivered: delivered,
		})
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TargetID < out[j].TargetID })
	return out, nil
}

// SkipOfferedTargets 复刻 abort 时跳过所有 offered target（含已投递但未
// 执行）的条件，并写入中止原因。
func (f *fakeStore) SkipOfferedTargets(_ context.Context, _ string, rolloutID, reason string) (int, error) {
	skipped := 0
	for _, t := range f.order {
		target := f.targets[t]
		if target.RolloutID != rolloutID || target.Status != inventory.RolloutTargetOffered {
			continue
		}
		target.Status = inventory.RolloutTargetSkipped
		target.ErrorCode = "rollout_aborted"
		target.ErrorDetail = reason
		delete(f.active, target.EndpointID)
		skipped++
	}
	return skipped, nil
}

// ListMaterializationCandidates 复刻 active 计划补物化候选：当前波仍有
// pending 且没有 action 的 target。
func (f *fakeStore) ListMaterializationCandidates(_ context.Context, limit int) ([]AutoAdvanceCandidate, error) {
	out := []AutoAdvanceCandidate{}
	for id, r := range f.rollouts {
		if r.Status != inventory.RolloutActive || r.StartedAt == nil {
			continue
		}
		var activeWaveID string
		for _, w := range f.waves {
			if w.RolloutID == id && w.Status == inventory.WaveActive {
				activeWaveID = w.ID
				break
			}
		}
		if activeWaveID == "" {
			continue
		}
		for _, t := range f.targets {
			if t.RolloutID == id && t.WaveID == activeWaveID &&
				t.Status == inventory.RolloutTargetPending && t.ActionID == "" {
				out = append(out, AutoAdvanceCandidate{OrgID: "org-1", RolloutID: id})
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RolloutID < out[j].RolloutID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ListVerifiedRollbackTargets 返回用例预置的可回滚 target 与排除数。
func (f *fakeStore) ListVerifiedRollbackTargets(_ context.Context, _, _, _ string) ([]inventory.RolloutTarget, int, error) {
	if f.rollbackListErr != nil {
		return nil, 0, f.rollbackListErr
	}
	return append([]inventory.RolloutTarget(nil), f.rollbackTargets...), f.rollbackExcluded, nil
}

// ListEndpointsByIDs 只返回 f.endpoints 中存在的请求 ID，数量不一致由服务层
// 与请求 ID 数比较后报错。
func (f *fakeStore) ListEndpointsByIDs(_ context.Context, _ string, endpointIDs []string) ([]inventory.Endpoint, error) {
	wanted := make(map[string]bool, len(endpointIDs))
	for _, id := range endpointIDs {
		wanted[id] = true
	}
	out := []inventory.Endpoint{}
	for _, ep := range f.endpoints {
		if wanted[ep.ID] {
			out = append(out, ep)
		}
	}
	return out, nil
}
