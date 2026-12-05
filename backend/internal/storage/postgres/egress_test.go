package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func egressRecord(endpointID, addressKey, host string, port int, observedAt time.Time) inventory.ModelEgressRecord {
	return inventory.ModelEgressRecord{
		EndpointID: endpointID, AgentProduct: "claudecode",
		AddressKey: addressKey, Host: host, Port: port,
		PolicyVersion: "5", PolicyRevision: "5", PolicySource: "platform",
		DeliveryState: "delivered", Expectation: "block", EffectiveAction: "block",
		Enforcement: json.RawMessage(`[{"layer":"dns","state":"applied"}]`),
		Observed:    json.RawMessage(`{"state":"blocked_by_resolver"}`),
		SnapshotSeq: 1, ObservedAt: observedAt,
	}
}

func TestListModelEgressByAuthority(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	first, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "egress-one", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint first: %v", err)
	}
	second, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "egress-two", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint second: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	rows := []inventory.ModelEgressRecord{
		egressRecord(first.ID, "https://api.deepseek.com:443/v1", "api.deepseek.com", 443, now),
		egressRecord(first.ID, "https://api.deepseek.com:443/v2", "api.deepseek.com", 443, now.Add(-time.Minute)),
		egressRecord(second.ID, "https://api.deepseek.com:443/v1", "api.deepseek.com", 443, now.Add(-2*time.Minute)),
		egressRecord(second.ID, "https://api.deepseek.com:8443/v1", "api.deepseek.com", 8443, now),
		egressRecord(second.ID, "https://other.example.com:443/v1", "other.example.com", 443, now),
	}
	if err := store.UpsertModelEgress(ctx, orgID, rows); err != nil {
		t.Fatalf("UpsertModelEgress: %v", err)
	}

	got, aggregate, err := store.PageModelEgressByAuthority(ctx, orgID, "api.deepseek.com", 443, 0, 50)
	if err != nil {
		t.Fatalf("PageModelEgressByAuthority: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("每台终端只返回最新一行，得到 %d 行：%+v", len(got), got)
	}
	for _, record := range got {
		if record.Host != "api.deepseek.com" || record.Port != 443 {
			t.Fatalf("越权返回其他 authority：%+v", record)
		}
	}
	if got[0].EndpointID != first.ID || got[0].AddressKey != "https://api.deepseek.com:443/v1" {
		t.Fatalf("排序或内容不符合预期：%+v", got[0])
	}
	if aggregate.EndpointCount != 2 || aggregate.RowCount != 3 {
		t.Fatalf("聚合 endpoint=%d rows=%d", aggregate.EndpointCount, aggregate.RowCount)
	}
	if aggregate.Delivery.Delivered != 2 || aggregate.Execution.Blocked != 2 {
		t.Fatalf("聚合分布 = %+v / %+v", aggregate.Delivery, aggregate.Execution)
	}
	if len(aggregate.PolicyVersions) != 1 || aggregate.PolicyVersions[0].Version != "5" ||
		aggregate.PolicyVersions[0].Count != 2 {
		t.Fatalf("策略版本聚合 = %+v", aggregate.PolicyVersions)
	}

	page, _, err := store.PageModelEgressByAuthority(ctx, orgID, "api.deepseek.com", 443, 1, 1)
	if err != nil {
		t.Fatalf("第二页查询报错：%v", err)
	}
	if len(page) != 1 || page[0].EndpointID != second.ID {
		t.Fatalf("第二页 = %+v", page)
	}

	none, empty, err := store.PageModelEgressByAuthority(ctx, orgID, "missing.example.com", 443, 0, 50)
	if err != nil {
		t.Fatalf("空结果查询报错：%v", err)
	}
	if len(none) != 0 || empty.EndpointCount != 0 || empty.RowCount != 0 {
		t.Fatalf("不存在的 authority 返回 %d 行 / %+v", len(none), empty)
	}
}
