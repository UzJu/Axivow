package runtime

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/UzJu/Axivow/backend/internal/authorization"
)

type fakeActionStore struct {
	Store

	actions      map[string]Action
	events       map[string][]ActionEvent
	created      []Action
	createErr    error
	seq          int
	nextEvent    int64
	sessions     map[string]Session
	agentTargets map[string]ActionTarget
}

func newFakeActionStore() *fakeActionStore {
	return &fakeActionStore{
		actions:      map[string]Action{},
		events:       map[string][]ActionEvent{},
		sessions:     map[string]Session{},
		agentTargets: map[string]ActionTarget{},
	}
}

func (s *fakeActionStore) GetAgentSession(_ context.Context, orgID, sessionID string) (Session, error) {
	session, ok := s.sessions[sessionID]
	if !ok || session.OrganizationID != orgID {
		return Session{}, ErrNotFound
	}
	return session, nil
}

func (s *fakeActionStore) ResolveActionTarget(_ context.Context, orgID, targetType, targetID string) (ActionTarget, error) {
	target, ok := s.agentTargets[targetID]
	if !ok || targetType != TargetTypeAgent {
		return ActionTarget{}, ErrNotFound
	}
	return target, nil
}

func (s *fakeActionStore) ListActionTargets(context.Context, string, string, string) ([]ActionTarget, error) {
	return nil, nil
}

func (s *fakeActionStore) CreateAction(_ context.Context, orgID string, action Action) (Action, error) {
	if s.createErr != nil {
		return Action{}, s.createErr
	}
	for _, existing := range s.actions {
		if existing.IdempotencyKey != "" && existing.IdempotencyKey == action.IdempotencyKey {
			return Action{}, ErrDuplicateAction
		}
	}
	s.seq++
	action.ID = fmt.Sprintf("act-%d", s.seq)
	action.OrganizationID = orgID
	action.CreatedAt = time.Now().UTC()
	action.UpdatedAt = action.CreatedAt
	s.actions[action.ID] = action
	s.created = append(s.created, action)
	return action, nil
}

func (s *fakeActionStore) GetAction(_ context.Context, orgID, actionID string) (Action, error) {
	action, ok := s.actions[actionID]
	if !ok || action.OrganizationID != orgID {
		return Action{}, ErrNotFound
	}
	return action, nil
}

func (s *fakeActionStore) ListActions(_ context.Context, orgID string, filter ActionListFilter) ([]Action, string, error) {
	statuses := make(map[ActionStatus]struct{}, len(filter.Statuses))
	for _, status := range filter.Statuses {
		statuses[CanonicalActionStatus(status)] = struct{}{}
	}
	out := make([]Action, 0, len(s.actions))
	for _, action := range s.actions {
		_, statusOK := statuses[CanonicalActionStatus(action.Status)]
		if action.OrganizationID != orgID ||
			(len(statuses) > 0 && !statusOK) ||
			(filter.Type != "" && action.Type != filter.Type) ||
			(filter.TargetType != "" && action.TargetType != filter.TargetType) ||
			(filter.TargetID != "" && action.TargetID != filter.TargetID) ||
			(filter.CommandID != "" && action.ID != filter.CommandID) ||
			(filter.Cursor != "" && action.ID <= filter.Cursor) {
			continue
		}
		out = append(out, action)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if filter.Limit > 0 && len(out) > filter.Limit {
		next := out[filter.Limit-1].ID
		return out[:filter.Limit], next, nil
	}
	return out, "", nil
}

func (s *fakeActionStore) ListActionEvents(_ context.Context, orgID, actionID string) ([]ActionEvent, error) {
	action, ok := s.actions[actionID]
	if !ok || action.OrganizationID != orgID {
		return nil, ErrNotFound
	}
	return s.events[actionID], nil
}

func (s *fakeActionStore) TransitionAction(_ context.Context, orgID, actionID string, from, to ActionStatus, actorType, actorID, reason string, _ map[string]any) (Action, error) {
	action, err := s.GetAction(context.Background(), orgID, actionID)
	if err != nil {
		return Action{}, err
	}
	if !ActionStatusEquivalent(action.Status, from) {
		return Action{}, ErrActionStateConflict
	}
	if !CanTransitionAction(action.Type, action.Status, to) {
		return Action{}, ErrInvalidActionTransition
	}
	action.Status = CanonicalActionStatus(to)
	action.Reason = reason
	action.StateVersion++
	s.actions[actionID] = action
	s.nextEvent++
	s.events[actionID] = append(s.events[actionID], ActionEvent{
		ID: s.nextEvent, OrganizationID: orgID, ActionID: actionID, Seq: s.nextEvent,
		EventType: ActionEventStatusTransition, FromStatus: from, ToStatus: action.Status,
		ActorType: actorType, ActorID: actorID, Reason: reason, CreatedAt: time.Now().UTC(),
	})
	return action, nil
}

type fakeAuthLookups struct {
	endpoints     map[string]authorization.EndpointInfo
	installations map[string]authorization.InstallationInfo
	sessions      map[string]authorization.SessionInfo
	actions       map[string]authorization.ActionInfo
}

func (l *fakeAuthLookups) LookupEndpoint(_ context.Context, endpointID string) (authorization.EndpointInfo, error) {
	info, ok := l.endpoints[endpointID]
	if !ok {
		return authorization.EndpointInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *fakeAuthLookups) LookupInstallation(_ context.Context, installationID string) (authorization.InstallationInfo, error) {
	info, ok := l.installations[installationID]
	if !ok {
		return authorization.InstallationInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *fakeAuthLookups) LookupSession(_ context.Context, sessionID string) (authorization.SessionInfo, error) {
	info, ok := l.sessions[sessionID]
	if !ok {
		return authorization.SessionInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

func (l *fakeAuthLookups) LookupAction(_ context.Context, actionID string) (authorization.ActionInfo, error) {
	info, ok := l.actions[actionID]
	if !ok {
		return authorization.ActionInfo{}, authorization.ErrNotFound
	}
	return info, nil
}

type actionTestEnv struct {
	store   *fakeActionStore
	lookups *fakeAuthLookups
	service *ActionService
}

func newActionTestEnv(endpointCaps map[string]string) *actionTestEnv {
	lookups := &fakeAuthLookups{
		endpoints: map[string]authorization.EndpointInfo{
			"ep-1": {OrgID: "org-1", Capabilities: endpointCaps},
		},
		installations: map[string]authorization.InstallationInfo{},
		sessions:      map[string]authorization.SessionInfo{},
		actions:       map[string]authorization.ActionInfo{},
	}
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	store := newFakeActionStore()
	service := NewActionService(store, evaluator)
	fixed := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return fixed }
	return &actionTestEnv{store: store, lookups: lookups, service: service}
}

func userPrincipal(role string) authorization.Principal {
	return authorization.Principal{Kind: authorization.PrincipalUser, OrgID: "org-1", UserID: "user-1", Role: role}
}

func scanIntent() ActionIntent {
	return ActionIntent{
		Type:           "scan",
		TargetType:     "endpoint",
		TargetID:       "ep-1",
		Parameters:     map[string]string{"depth": "quick", "paths": "/tmp"},
		Reason:         "例行扫描",
		IdempotencyKey: "idem-scan-1",
	}
}
