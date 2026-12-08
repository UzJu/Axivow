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
	target := seedScopeEndpoint(t, store, ctx, orgID, "target", "0.5.0", &prodEast, inventory.EndpointOnline)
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
	// 版本排除由 Service 统一执行；存储层返回标签匹配的状态合格候选，
	// 包括已在目标版本的端点（target），供 Service 计数 excluded。
	if len(got) != 2 {
		t.Fatalf("labels 候选 = %+v，期望 match 与 target 两个端点", got)
	}
	found := map[string]inventory.Endpoint{}
	for _, ep := range got {
		found[ep.ID] = ep
	}
	if _, ok := found[match]; !ok {
		t.Fatalf("labels 候选缺少 %s", match)
	}
	if _, ok := found[target]; !ok {
		t.Fatalf("labels 候选应包含目标版本端点供 Service 排除计数: %+v", got)
	}
	if found[match].AgentVersion != "0.4.6" || found[match].OS != "darwin" || found[match].Architecture != "arm64" {
		t.Fatalf("快照字段不完整: %+v", found[match])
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
	// 存储层只按状态过滤；版本排除由 Service 执行，因此候选包含 ep-target。
	want := endpointIDSet([]inventory.Endpoint{})
	for _, id := range eligible {
		want[id] = true
	}
	if len(got) != len(want)+1 || len(endpointIDSet(got)) != len(want)+1 {
		t.Fatalf("percent 候选 = %+v，期望 %d 个状态合格端点（含目标版本）", got, len(want)+1)
	}
	hasTarget := false
	for _, ep := range got {
		if ep.ID == "" || (!want[ep.ID] && ep.AgentVersion != "0.5.0") {
			t.Fatalf("percent 候选包含不应入选的端点 %+v", ep)
		}
		if ep.AgentVersion == "0.5.0" {
			hasTarget = true
		}
	}
	if !hasTarget {
		t.Fatal("percent 候选应包含目标版本端点供 Service 排除计数")
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].ID >= got[i].ID {
			t.Fatalf("percent 候选必须按 endpoint_id 升序: %v", got)
		}
	}

	// 快照与 Go 稳定哈希结果一致：对低于目标版本的端点重复查询并过滤得到
	// 相同子集（已在目标版本的端点由 Service 在哈希前排除）。
	selected := map[string]bool{}
	for _, ep := range got {
		if ep.AgentVersion != "0.5.0" && rollout.PercentSelected("0.5.0", ep.ID, 40) {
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
		if ep.AgentVersion == "0.5.0" {
			continue
		}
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
