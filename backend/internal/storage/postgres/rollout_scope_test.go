package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

func scopeTestSetup(t *testing.T) (*Store, context.Context, string, string) {
	t.Helper()
	store, ctx, orgID := agentRolloutTestSetup(t)
	var otherOrg string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (id, name) VALUES ('00000000-0000-4000-8000-00000000001a', 'org-scope-other') RETURNING id`).
		Scan(&otherOrg); err != nil {
		t.Fatalf("插入第二组织: %v", err)
	}
	return store, ctx, orgID, otherOrg
}

func seedScopeGroup(t *testing.T, store *Store, ctx context.Context, orgID, name string, labels map[string]string) string {
	t.Helper()
	group, err := store.CreateEndpointGroup(ctx, orgID, inventory.EndpointGroupCreate{Name: name, Labels: labels})
	if err != nil {
		t.Fatalf("CreateEndpointGroup(%s): %v", name, err)
	}
	return group.ID
}

func seedScopeEndpoint(t *testing.T, store *Store, ctx context.Context, orgID, host, version string, groupID *string, status inventory.EndpointStatus) string {
	t.Helper()
	ep, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: host, OS: "darwin", Architecture: "arm64", Status: status, GroupID: groupID,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(%s): %v", host, err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO agent_installations (organization_id, endpoint_id, installation_id, agent_version, token_hash)
VALUES ($1, $2, $3, $4, $5)`,
		orgID, ep.ID, "installation-"+host, version, "hash-"+host); err != nil {
		t.Fatalf("插入安装记录: %v", err)
	}
	return ep.ID
}

func endpointIDSet(endpoints []inventory.Endpoint) map[string]bool {
	out := map[string]bool{}
	for _, ep := range endpoints {
		out[ep.ID] = true
	}
	return out
}

func TestListEndpointsForScopeLabelsRequiresAllPairsAndIsolatesOrg(t *testing.T) {
	store, ctx, orgID, otherOrg := scopeTestSetup(t)
	prodEast := seedScopeGroup(t, store, ctx, orgID, "prod-east", map[string]string{"env": "prod", "region": "us-east"})
	prodOnly := seedScopeGroup(t, store, ctx, orgID, "prod-only", map[string]string{"env": "prod"})
	staging := seedScopeGroup(t, store, ctx, orgID, "staging", map[string]string{"env": "staging", "region": "us-east"})
	otherGroup := seedScopeGroup(t, store, ctx, otherOrg, "prod-east", map[string]string{"env": "prod", "region": "us-east"})

	match := seedScopeEndpoint(t, store, ctx, orgID, "match", "0.4.6", &prodEast, inventory.EndpointOnline)
	seedScopeEndpoint(t, store, ctx, orgID, "partial", "0.4.6", &prodOnly, inventory.EndpointOnline)
	seedScopeEndpoint(t, store, ctx, orgID, "wrong-env", "0.4.6", &staging, inventory.EndpointOnline)
	seedScopeEndpoint(t, store, ctx, orgID, "no-group", "0.4.6", nil, inventory.EndpointOnline)
	seedScopeEndpoint(t, store, ctx, orgID, "target", "0.5.0", &prodEast, inventory.EndpointOnline)
	seedScopeEndpoint(t, store, ctx, orgID, "revoked", "0.4.6", &prodEast, inventory.EndpointRevoked)
	seedScopeEndpoint(t, store, ctx, orgID, "uninstalled", "0.4.6", &prodEast, inventory.EndpointUninstalled)
	seedScopeEndpoint(t, store, ctx, orgID, "uninstalling", "0.4.6", &prodEast, inventory.EndpointUninstalling)
	seedScopeEndpoint(t, store, ctx, otherOrg, "other-org", "0.4.6", &otherGroup, inventory.EndpointOnline)

	got, err := store.ListEndpointsForScope(ctx, orgID, "0.5.0", inventory.RolloutScope{
		Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": "prod", "region": "us-east"},
	})
	if err != nil {
		t.Fatalf("ListEndpointsForScope(labels): %v", err)
	}
	if len(got) != 1 || got[0].ID != match {
		t.Fatalf("labels 快照 = %+v，期望只含 %s", got, match)
	}
	if got[0].AgentVersion != "0.4.6" || got[0].OS != "darwin" || got[0].Architecture != "arm64" {
		t.Fatalf("快照字段不完整: %+v", got[0])
	}
}

func TestListEndpointsForScopePercentExcludesIneligible(t *testing.T) {
	store, ctx, orgID, _ := scopeTestSetup(t)
	var eligible []string
	for _, host := range []string{"ep-1", "ep-2", "ep-3", "ep-4", "ep-5"} {
		eligible = append(eligible, seedScopeEndpoint(t, store, ctx, orgID, host, "0.4.6", nil, inventory.EndpointOnline))
	}
	seedScopeEndpoint(t, store, ctx, orgID, "ep-target", "0.5.0", nil, inventory.EndpointOnline)
	seedScopeEndpoint(t, store, ctx, orgID, "ep-revoked", "0.4.6", nil, inventory.EndpointRevoked)
	seedScopeEndpoint(t, store, ctx, orgID, "ep-uninstalled", "0.4.6", nil, inventory.EndpointUninstalled)

	got, err := store.ListEndpointsForScope(ctx, orgID, "0.5.0", inventory.RolloutScope{Type: inventory.ScopeTypePercent})
	if err != nil {
		t.Fatalf("ListEndpointsForScope(percent): %v", err)
	}
	want := endpointIDSet([]inventory.Endpoint{})
	for _, id := range eligible {
		want[id] = true
	}
	if len(got) != len(want) || len(endpointIDSet(got)) != len(want) {
		t.Fatalf("percent 候选 = %+v，期望 %d 个未撤销且未在目标版本的端点", got, len(want))
	}
	for _, ep := range got {
		if !want[ep.ID] {
			t.Fatalf("percent 候选包含不应入选的端点 %s", ep.ID)
		}
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ID >= got[i].ID {
			t.Fatalf("percent 候选必须按 endpoint_id 升序: %v", got)
		}
	}

	// 快照与 Go 稳定哈希结果一致：重复查询并过滤得到相同子集。
	selected := map[string]bool{}
	for _, ep := range got {
		if rollout.PercentSelected("0.5.0", ep.ID, 40) {
			selected[ep.ID] = true
		}
	}
	again, err := store.ListEndpointsForScope(ctx, orgID, "0.5.0", inventory.RolloutScope{Type: inventory.ScopeTypePercent})
	if err != nil {
		t.Fatalf("第二次 ListEndpointsForScope(percent): %v", err)
	}
	if len(again) != len(got) {
		t.Fatalf("重复查询候选集不一致: %d vs %d", len(again), len(got))
	}
	for _, ep := range again {
		if rollout.PercentSelected("0.5.0", ep.ID, 40) != selected[ep.ID] {
			t.Fatalf("稳定哈希两次结果不一致: 端点 %s", ep.ID)
		}
	}
}

func TestListEndpointsForScopeRejectsGroupType(t *testing.T) {
	store, ctx, orgID, _ := scopeTestSetup(t)
	if _, err := store.ListEndpointsForScope(ctx, orgID, "0.5.0", inventory.RolloutScope{
		Type: inventory.ScopeTypeGroup, GroupIDs: []string{"g-1"},
	}); err == nil {
		t.Fatal("group 类型必须继续走 ListGroupEndpoints，ListEndpointsForScope 应拒绝")
	}
}
