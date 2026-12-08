package postgres

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// ListEndpointSummaries 必须返回与 ListEndpoints 一致的行、排序和游标语义，
// 同时不加载能力矩阵（列表接口默认不下发 capabilities）。
func TestListEndpointSummariesOmitsCapabilitiesAndKeepsPaging(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	withCaps := enrollTargetVersionEndpoint(t, store, orgID, "host-with-caps", "tok-1")
	plain := enrollTargetVersionEndpoint(t, store, orgID, "host-plain", "tok-2")

	caps := []inventory.Capability{
		{AgentProduct: "claude-code", Surface: "cli", Capability: "hook:PreToolUse", State: "supported", Actions: []string{"observe"}},
	}
	if err := store.SetEndpointCapabilities(ctx, orgID, withCaps, caps); err != nil {
		t.Fatalf("SetEndpointCapabilities: %v", err)
	}

	// 完整查询仍加载能力矩阵，供详情和内部能力门控使用。
	full, _, err := store.ListEndpoints(ctx, orgID, "", 50, inventory.EndpointFilter{})
	if err != nil {
		t.Fatalf("ListEndpoints: %v", err)
	}
	fullByID := make(map[string]inventory.Endpoint, len(full))
	for _, ep := range full {
		fullByID[ep.ID] = ep
	}
	if got := fullByID[withCaps].Capabilities; len(got) != 1 || got[0].Capability != "hook:PreToolUse" {
		t.Fatalf("ListEndpoints 应返回能力矩阵，got %+v", got)
	}

	// 汇总查询按 limit=1 分页，逐页读取两行。
	seen := make(map[string]inventory.Endpoint, 2)
	cursor := ""
	for page := 0; page < 3; page++ {
		items, next, err := store.ListEndpointSummaries(ctx, orgID, cursor, 1, inventory.EndpointFilter{})
		if err != nil {
			t.Fatalf("ListEndpointSummaries: %v", err)
		}
		for _, ep := range items {
			if ep.Capabilities != nil {
				t.Fatalf("汇总行不得加载能力矩阵: %+v", ep.Capabilities)
			}
			seen[ep.ID] = ep
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 2 {
		t.Fatalf("分页应覆盖两个端点，got %d", len(seen))
	}
	if seen[withCaps].Hostname != "host-with-caps" || seen[plain].Hostname != "host-plain" {
		t.Fatalf("汇总行字段不完整: %+v", seen)
	}

	raw, err := json.Marshal(seen[withCaps])
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if _, ok := decoded["capabilities"]; ok {
		t.Fatalf("汇总行 JSON 不应包含 capabilities: %s", raw)
	}
}

// 过滤条件必须与 ListEndpoints 保持一致。
func TestListEndpointSummariesAppliesFilters(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	enrollTargetVersionEndpoint(t, store, orgID, "host-a", "tok-1")
	enrollTargetVersionEndpoint(t, store, orgID, "host-b", "tok-2")

	items, _, err := store.ListEndpointSummaries(ctx, orgID, "", 50, inventory.EndpointFilter{Query: "host-a"})
	if err != nil {
		t.Fatalf("ListEndpointSummaries: %v", err)
	}
	if len(items) != 1 || items[0].Hostname != "host-a" {
		t.Fatalf("Query 过滤未生效: %+v", items)
	}
}
