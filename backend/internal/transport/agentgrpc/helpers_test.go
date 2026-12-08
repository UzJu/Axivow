package agentgrpc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// fakeActionStore implements just the runtime.Store methods the control
// server uses, so tests can assert delivery and status transitions.
type fakeActionStore struct {
	runtime.Store
	mu        sync.Mutex
	pending   []runtime.Action
	actions   map[string]runtime.Action
	events    map[string][]runtime.ActionEvent
	delivered []string
	updates   []actionUpdate
	pushErr   error
}

type actionUpdate struct {
	id     string
	status runtime.ActionStatus
	reason string
}

func (f *fakeActionStore) UninstallDispatchMatches(_ context.Context, _, _, installation, _ string) (bool, error) {
	return installation == endpointInst().InstallationID, nil
}

func (f *fakeActionStore) PendingActionsForEndpoint(_ context.Context, _, _ string) ([]runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pushErr != nil {
		return nil, f.pushErr
	}
	return append([]runtime.Action(nil), f.pending...), nil
}

func (f *fakeActionStore) setPending(actions ...runtime.Action) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = append([]runtime.Action(nil), actions...)
}

func (f *fakeActionStore) MarkActionDelivered(_ context.Context, _, actionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, actionID)
	// Mirror the real store: a delivered action leaves the pending set.
	remaining := f.pending[:0]
	for _, a := range f.pending {
		if a.ID != actionID {
			remaining = append(remaining, a)
		}
	}
	f.pending = remaining
	return nil
}

func (f *fakeActionStore) GetAction(_ context.Context, _, actionID string) (runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.actions[actionID]
	if !ok {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return a, nil
}

func (f *fakeActionStore) UpdateActionStatus(_ context.Context, _, actionID string, status runtime.ActionStatus, reason string) (runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, actionUpdate{id: actionID, status: status, reason: reason})
	a, ok := f.actions[actionID]
	if !ok {
		return runtime.Action{}, runtime.ErrNotFound
	}
	a.Status = status
	a.Reason = reason
	f.actions[actionID] = a
	return a, nil
}

func (f *fakeActionStore) RecordActionEvidence(_ context.Context, _, actionID string, evidence map[string]any) (runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.actions[actionID]
	if !ok {
		return runtime.Action{}, runtime.ErrNotFound
	}
	if a.ResultEvidence == nil {
		a.ResultEvidence = map[string]any{}
	}
	for k, v := range evidence {
		a.ResultEvidence[k] = v
	}
	f.actions[actionID] = a
	return a, nil
}

// TransitionAction mirrors the real store's whitelist semantics for tests that
// exercise the state machine through the fake.
func (f *fakeActionStore) TransitionAction(_ context.Context, _, actionID string, from, to runtime.ActionStatus, actorType, actorID, reason string, evidence map[string]any) (runtime.Action, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.actions[actionID]
	if !ok {
		return runtime.Action{}, runtime.ErrNotFound
	}
	if !runtime.ActionStatusEquivalent(from, a.Status) {
		return runtime.Action{}, runtime.ErrActionStateConflict
	}
	if runtime.ActionStatusEquivalent(from, to) {
		return a, nil
	}
	if !runtime.CanTransitionAction(a.Type, a.Status, to) {
		return runtime.Action{}, runtime.ErrInvalidActionTransition
	}
	a.ResultEvidence = evidence
	canonical := runtime.CanonicalActionStatus(to)
	a.Status = canonical
	a.Reason = reason
	a.StateVersion++
	f.actions[actionID] = a
	if f.events == nil {
		f.events = make(map[string][]runtime.ActionEvent)
	}
	f.events[actionID] = append(f.events[actionID], runtime.ActionEvent{
		ActionID:   actionID,
		Seq:        int64(len(f.events[actionID]) + 1),
		EventType:  runtime.ActionEventStatusTransition,
		FromStatus: runtime.CanonicalActionStatus(from),
		ToStatus:   canonical,
		ActorType:  actorType,
		ActorID:    actorID,
		Reason:     reason,
		Payload:    evidence,
	})
	return a, nil
}

func (f *fakeActionStore) ListActionEvents(_ context.Context, _, actionID string) ([]runtime.ActionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]runtime.ActionEvent(nil), f.events[actionID]...), nil
}

func (f *fakeActionStore) deliveredIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.delivered...)
}

func (f *fakeActionStore) updateLog() []actionUpdate {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]actionUpdate(nil), f.updates...)
}

// fakeStatusStore records endpoint status transitions.
type fakeStatusStore struct {
	inventory.Store
	mu       sync.Mutex
	statuses []inventory.EndpointStatus
}

func (f *fakeStatusStore) SetEndpointStatus(_ context.Context, _, _ string, status inventory.EndpointStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses = append(f.statuses, status)
	return nil
}

func (f *fakeStatusStore) recordedStatuses() []inventory.EndpointStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]inventory.EndpointStatus(nil), f.statuses...)
}

func endpointInst() inventory.AgentInstallation {
	return inventory.AgentInstallation{InstallationID: "inst-1", OrganizationID: "org-1", EndpointID: "ep-1"}
}

// testSigner 是使用内存中 ed25519 私钥的 PolicySigner，便于验证签名而不触碰
// 真实密钥文件。
type testSigner struct {
	priv ed25519.PrivateKey
}

func (s *testSigner) Sign(data []byte) []byte { return ed25519.Sign(s.priv, data) }
func (s *testSigner) PublicKeyPEM() []byte    { return nil }

func newTestSigner(t *testing.T) (*testSigner, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成测试密钥: %v", err)
	}
	return &testSigner{priv: priv}, pub
}
