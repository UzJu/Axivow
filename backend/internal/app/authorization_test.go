package app

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type fakeAuthorizationInventory struct {
	endpoints     map[string]inventory.Endpoint
	installations map[string]inventory.AgentInstallation
}

func (f *fakeAuthorizationInventory) GetEndpoint(_ context.Context, orgID, endpointID string) (inventory.Endpoint, error) {
	endpoint, ok := f.endpoints[endpointID]
	if !ok || endpoint.OrganizationID != orgID {
		return inventory.Endpoint{}, inventory.ErrNotFound
	}
	return endpoint, nil
}

func (f *fakeAuthorizationInventory) GetAgentInstallation(_ context.Context, installationID string) (inventory.AgentInstallation, error) {
	installation, ok := f.installations[installationID]
	if !ok {
		return inventory.AgentInstallation{}, inventory.ErrNotFound
	}
	return installation, nil
}

type fakeAuthorizationRuntime struct {
	sessions map[string]runtime.Session
	actions  map[string]runtime.Action
}

func (f *fakeAuthorizationRuntime) GetAgentSession(_ context.Context, orgID, sessionID string) (runtime.Session, error) {
	session, ok := f.sessions[sessionID]
	if !ok || session.OrganizationID != orgID {
		return runtime.Session{}, runtime.ErrNotFound
	}
	return session, nil
}

func (f *fakeAuthorizationRuntime) GetAction(_ context.Context, orgID, actionID string) (runtime.Action, error) {
	action, ok := f.actions[actionID]
	if !ok || action.OrganizationID != orgID {
		return runtime.Action{}, runtime.ErrNotFound
	}
	return action, nil
}

func testAuthorizationLookups() (*authorizationLookups, *fakeAuthorizationInventory, *fakeAuthorizationRuntime) {
	inventoryStore := &fakeAuthorizationInventory{
		endpoints: map[string]inventory.Endpoint{
			"ep-1": {
				ID: "ep-1", OrganizationID: "org-1",
				Capabilities: []inventory.Capability{
					{Capability: "agent:scan", State: "supported"},
					{Capability: "kill:session", State: "supported"},
					{Capability: "os:process:enumerate", State: "supported"},
				},
			},
			"ep-other": {ID: "ep-other", OrganizationID: "org-2"},
		},
		installations: map[string]inventory.AgentInstallation{
			"inst-1": {InstallationID: "inst-1", OrganizationID: "org-1", EndpointID: "ep-1"},
			"inst-2": {InstallationID: "inst-2", OrganizationID: "org-2", EndpointID: "ep-other"},
		},
	}
	runtimeStore := &fakeAuthorizationRuntime{
		sessions: map[string]runtime.Session{
			"sess-1": {ID: "sess-1", OrganizationID: "org-1", EndpointID: "ep-1"},
			"sess-2": {ID: "sess-2", OrganizationID: "org-2", EndpointID: "ep-other"},
		},
		actions: map[string]runtime.Action{
			"act-1": {ID: "act-1", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-1"},
			"act-2": {ID: "act-2", OrganizationID: "org-2", Type: "kill_switch", TargetType: "endpoint", TargetID: "ep-other"},
		},
	}
	lookups := &authorizationLookups{orgID: "org-1", endpoints: inventoryStore, runtime: runtimeStore}
	return lookups, inventoryStore, runtimeStore
}

func testUserPrincipal() authorization.Principal {
	return authorization.Principal{Kind: authorization.PrincipalUser, OrgID: "org-1", UserID: "user-1", Role: identity.RoleSecurityAdmin}
}

func TestAuthorizationLookupsMapEndpointCapabilities(t *testing.T) {
	lookups, _, _ := testAuthorizationLookups()
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	decision := evaluator.Evaluate(context.Background(), testUserPrincipal(), authorization.ActionEndpointScan, authorization.Resource{
		Type: authorization.ResourceEndpoint, ID: "ep-1", OwnerOrgID: "org-1",
	})
	if decision.Effect != authorization.EffectAllow {
		t.Fatalf("effect = %s (%s)，期望 allow", decision.Effect, decision.ReasonCode)
	}
}

func TestAuthorizationLookupsMissingCapabilityDenies(t *testing.T) {
	lookups, inventoryStore, _ := testAuthorizationLookups()
	inventoryStore.endpoints["ep-1"] = inventory.Endpoint{ID: "ep-1", OrganizationID: "org-1"}
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	decision := evaluator.Evaluate(context.Background(), testUserPrincipal(), authorization.ActionEndpointScan, authorization.Resource{
		Type: authorization.ResourceEndpoint, ID: "ep-1", OwnerOrgID: "org-1",
	})
	if decision.Effect != authorization.EffectDeny || decision.ReasonCode != authorization.ReasonCapabilityUnknown {
		t.Fatalf("decision = %+v", decision)
	}
}

func TestAuthorizationLookupsCrossOrgAndMissingReturnNotFound(t *testing.T) {
	lookups, _, _ := testAuthorizationLookups()
	if _, err := lookups.LookupEndpoint(context.Background(), "ep-other"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("跨组织端点 err = %v，期望 authorization.ErrNotFound", err)
	}
	if _, err := lookups.LookupEndpoint(context.Background(), "ep-missing"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("不存在端点 err = %v，期望 authorization.ErrNotFound", err)
	}
	if _, err := lookups.LookupInstallation(context.Background(), "inst-2"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("跨组织安装 err = %v，期望 authorization.ErrNotFound", err)
	}
	if _, err := lookups.LookupSession(context.Background(), "sess-2"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("跨组织会话 err = %v，期望 authorization.ErrNotFound", err)
	}
	if _, err := lookups.LookupAction(context.Background(), "act-2"); !errors.Is(err, authorization.ErrNotFound) {
		t.Fatalf("跨组织动作 err = %v，期望 authorization.ErrNotFound", err)
	}
}

func TestAuthorizationLookupsInstallationUsesEndpointCapabilities(t *testing.T) {
	lookups, _, _ := testAuthorizationLookups()
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	decision := evaluator.Evaluate(context.Background(), testUserPrincipal(), authorization.ActionRuntimeKillAgent, authorization.Resource{
		Type: authorization.ResourceAgentInstallation, ID: "inst-1", OwnerOrgID: "org-1",
	})
	if decision.Effect != authorization.EffectRequireApproval {
		t.Fatalf("effect = %s (%s)，期望 require_approval", decision.Effect, decision.ReasonCode)
	}
}

func TestAuthorizationLookupsSessionResolvesEndpointCapabilities(t *testing.T) {
	lookups, _, _ := testAuthorizationLookups()
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	decision := evaluator.Evaluate(context.Background(), testUserPrincipal(), authorization.ActionRuntimeKillSession, authorization.Resource{
		Type: authorization.ResourceSession, ID: "sess-1", OwnerOrgID: "org-1",
	})
	if decision.Effect != authorization.EffectRequireApproval {
		t.Fatalf("effect = %s (%s)，期望 require_approval", decision.Effect, decision.ReasonCode)
	}
}

func TestAuthorizationLookupsActionTargetForRecover(t *testing.T) {
	lookups, _, _ := testAuthorizationLookups()
	evaluator := authorization.NewEvaluator(lookups, lookups, lookups)
	decision := evaluator.Evaluate(context.Background(), testUserPrincipal(), authorization.ActionRecover, authorization.Resource{
		Type: authorization.ResourceControlAction, ID: "act-1", OwnerOrgID: "org-1",
	})
	if decision.Effect != authorization.EffectRequireApproval {
		t.Fatalf("effect = %s (%s)，期望 require_approval", decision.Effect, decision.ReasonCode)
	}
}
