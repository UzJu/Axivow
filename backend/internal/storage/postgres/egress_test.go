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

// TestUpsertModelEgressAcceptsNewerReportAfterAgentRestart 覆盖 Agent 升级或
// 重启后 snapshot_seq 从 1 重新计数的情况。升级完成、策略已下发时，新回执
// 的序号必然小于升级前的旧值；若按序号拒绝，控制台会永远停在升级前的
// “未下发”状态，直到进程内序号追平旧值。
func TestUpsertModelEgressAcceptsNewerReportAfterAgentRestart(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "egress-restart", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	address := "https://api.deepseek.com:443/anthropic"
	upgradedAt := time.Now().UTC().Truncate(time.Second)

	before := egressRecord(endpoint.ID, address, "api.deepseek.com", 443, upgradedAt.Add(-time.Minute))
	before.SnapshotSeq = 25
	before.DeliveryState = "withheld"
	before.PolicySource = "none"
	before.PolicyVersion = "bundle-none-2-9a7db6f5"
	if err := store.UpsertModelEgress(ctx, orgID, []inventory.ModelEgressRecord{before}); err != nil {
		t.Fatalf("UpsertModelEgress before: %v", err)
	}

	// 升级后的新进程从 snapshot_seq=1 重新计数，但回执时间更新。
	after := egressRecord(endpoint.ID, address, "api.deepseek.com", 443, upgradedAt)
	after.SnapshotSeq = 1
	after.DeliveryState = "delivered"
	after.PolicyVersion = "bundle-none-2-eg-6-7dde8d36"
	if err := store.UpsertModelEgress(ctx, orgID, []inventory.ModelEgressRecord{after}); err != nil {
		t.Fatalf("UpsertModelEgress after: %v", err)
	}

	rows, _, err := store.PageModelEgressByAuthority(ctx, orgID, "api.deepseek.com", 443, 0, 50)
	if err != nil {
		t.Fatalf("PageModelEgressByAuthority: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("期望 1 行，得到 %d 行", len(rows))
	}
	if rows[0].DeliveryState != "delivered" || rows[0].SnapshotSeq != 1 ||
		rows[0].PolicyVersion != "bundle-none-2-eg-6-7dde8d36" {
		t.Fatalf("重启后的新回执被丢弃：%+v", rows[0])
	}
	if !rows[0].ObservedAt.Equal(upgradedAt) {
		t.Fatalf("observed_at 未更新：%v", rows[0].ObservedAt)
	}
}

// TestModelEgressExcludesRetiredEndpoints 覆盖终端重新注册后旧记录被吊销的
// 场景：旧 endpoint 的最后一次快照可能仍是“未下发”，但它已不属于终端集合，
// 不能继续计入地址的投递聚合，否则控制台会一直显示“部分下发”。
func TestModelEgressExcludesRetiredEndpoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	active, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "egress-active", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint active: %v", err)
	}
	retired, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "egress-retired", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRevoked,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint retired: %v", err)
	}
	address := "https://api.deepseek.com:443/anthropic"
	now := time.Now().UTC().Truncate(time.Second)

	live := egressRecord(active.ID, address, "api.deepseek.com", 443, now)
	stale := egressRecord(retired.ID, address, "api.deepseek.com", 443, now.Add(-time.Hour))
	stale.DeliveryState = "withheld"
	stale.PolicySource = "none"
	if err := store.UpsertModelEgress(ctx, orgID, []inventory.ModelEgressRecord{live, stale}); err != nil {
		t.Fatalf("UpsertModelEgress: %v", err)
	}

	items, aggregate, err := store.PageModelEgressByAuthority(ctx, orgID, "api.deepseek.com", 443, 0, 50)
	if err != nil {
		t.Fatalf("PageModelEgressByAuthority: %v", err)
	}
	if len(items) != 1 || items[0].EndpointID != active.ID {
		t.Fatalf("已吊销终端仍出现在地址证据中：%+v", items)
	}
	if aggregate.EndpointCount != 1 || aggregate.Delivery.Withheld != 0 || aggregate.Delivery.Delivered != 1 {
		t.Fatalf("投递聚合计入已吊销终端：%+v", aggregate.Delivery)
	}
	if aggregate.RowCount != 1 {
		t.Fatalf("证据行数计入已吊销终端：%d", aggregate.RowCount)
	}

	summary, err := store.SummarizeModelEgress(ctx, orgID)
	if err != nil {
		t.Fatalf("SummarizeModelEgress: %v", err)
	}
	if summary.Withheld != 0 || summary.Blocked != 1 {
		t.Fatalf("策略汇总计入已吊销终端：%+v", summary)
	}

	byKey, err := store.ListModelEgressByKeys(ctx, orgID, []string{address})
	if err != nil {
		t.Fatalf("ListModelEgressByKeys: %v", err)
	}
	if len(byKey) != 1 || byKey[0].EndpointID != active.ID {
		t.Fatalf("地址列表证据计入已吊销终端：%+v", byKey)
	}
}
func TestUpsertModelEgressRejectsStaleReportWithHigherSeq(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "egress-stale", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	address := "https://api.deepseek.com:443/anthropic"
	now := time.Now().UTC().Truncate(time.Second)

	fresh := egressRecord(endpoint.ID, address, "api.deepseek.com", 443, now)
	fresh.SnapshotSeq = 1
	fresh.DeliveryState = "delivered"
	if err := store.UpsertModelEgress(ctx, orgID, []inventory.ModelEgressRecord{fresh}); err != nil {
		t.Fatalf("UpsertModelEgress fresh: %v", err)
	}

	stale := egressRecord(endpoint.ID, address, "api.deepseek.com", 443, now.Add(-time.Minute))
	stale.SnapshotSeq = 25
	stale.DeliveryState = "withheld"
	stale.PolicySource = "none"
	if err := store.UpsertModelEgress(ctx, orgID, []inventory.ModelEgressRecord{stale}); err != nil {
		t.Fatalf("UpsertModelEgress stale: %v", err)
	}

	rows, _, err := store.PageModelEgressByAuthority(ctx, orgID, "api.deepseek.com", 443, 0, 50)
	if err != nil {
		t.Fatalf("PageModelEgressByAuthority: %v", err)
	}
	if len(rows) != 1 || rows[0].DeliveryState != "delivered" || rows[0].SnapshotSeq != 1 {
		t.Fatalf("旧回执回滚了状态：%+v", rows[0])
	}
}
