package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeAddressEvidenceEgress struct {
	inventory.ModelEgressStore
	records   []inventory.ModelEgressRecord
	aggregate inventory.ModelEgressAuthorityAggregate
	host      string
	port      int
	offset    int
	limit     int
}

func (f *fakeAddressEvidenceEgress) PageModelEgressByAuthority(_ context.Context, _ string, host string, port, offset, limit int) ([]inventory.ModelEgressRecord, inventory.ModelEgressAuthorityAggregate, error) {
	f.host, f.port, f.offset, f.limit = host, port, offset, limit
	return f.records, f.aggregate, nil
}

type fakeAddressEvidenceInventory struct {
	inventory.Store
	endpoints map[string]inventory.Endpoint
}

func (f *fakeAddressEvidenceInventory) GetEndpoint(_ context.Context, _, endpointID string) (inventory.Endpoint, error) {
	endpoint, ok := f.endpoints[endpointID]
	if !ok {
		return inventory.Endpoint{}, inventory.ErrNotFound
	}
	return endpoint, nil
}

func TestListModelAddressEvidenceJoinsTerminals(t *testing.T) {
	observedAt := time.Date(2026, 12, 5, 8, 54, 0, 0, time.UTC)
	egress := &fakeAddressEvidenceEgress{
		records: []inventory.ModelEgressRecord{
			{
				EndpointID: "e1", AgentProduct: "claudecode",
				AddressKey: "https://api.deepseek.com:443/v1",
				Host:       "api.deepseek.com", Port: 443,
				PolicyVersion: "0", PolicyRevision: "0", PolicySource: "none",
				DeliveryState: "withheld", Expectation: "block", EffectiveAction: "block",
				Enforcement: json.RawMessage(`[{"layer":"dns","state":"unsupported"}]`),
				Observed:    json.RawMessage(`{"state":"allowed","evidence_source":"probe"}`),
				ObservedAt:  observedAt,
			},
			{
				EndpointID: "e2", AgentProduct: "claudecode",
				AddressKey: "https://api.deepseek.com:443/v1",
				Host:       "api.deepseek.com", Port: 443,
				DeliveryState: "delivered", Expectation: "block", EffectiveAction: "block",
				Enforcement: json.RawMessage(`[{"layer":"dns","state":"applied"}]`),
				Observed:    json.RawMessage(`{"state":"blocked_by_resolver"}`),
				ObservedAt:  observedAt.Add(-2 * time.Minute),
			},
		},
		aggregate: inventory.ModelEgressAuthorityAggregate{
			EndpointCount: 2,
			RowCount:      3,
			Delivery:      inventory.ModelEgressDeliveryCounts{Delivered: 1, Withheld: 1},
			Execution:     inventory.ModelEgressExecutionCounts{Blocked: 1, NoEvidence: 1},
			PolicyVersions: []inventory.ModelEgressVersionCount{
				{Version: "5", Count: 1},
				{Version: "0", Count: 1},
			},
		},
	}
	store := &fakeAddressEvidenceInventory{endpoints: map[string]inventory.Endpoint{
		"e1": {
			ID: "e1", Hostname: "ubuntu-gnu-linux-24-04-3", OS: "linux",
			Status: inventory.EndpointOnline, InstallationID: "install-1",
			AgentVersion: "0.1.0", LastSeenAt: &observedAt,
			PolicyVersion: "bundle-none-2-on-1-hash",
			Capabilities: []inventory.Capability{{
				Capability: "policy:egress:v1", State: "unknown",
				Reason: "模型地址出口控制尚未在测试 VM 验证；确认后设置 runtime.egress.verified=true",
			}},
		},
		"e2": {
			ID: "e2", Hostname: "macos-aixvow", OS: "darwin",
			Status: inventory.EndpointOffline, InstallationID: "install-2",
		},
	}}
	s := &server{modelEgress: egress, inventory: store}
	rec := httptest.NewRecorder()
	s.handleListModelAddressEvidence(rec, modelUsageRequest(http.MethodGet,
		"/api/v1/model-endpoints/addresses/evidence?host=API.DeepSeek.COM.&port=443"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body modelAddressEvidence
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if egress.host != "api.deepseek.com" || egress.port != 443 {
		t.Fatalf("查询 host/port = %q %d", egress.host, egress.port)
	}
	if egress.offset != 0 || egress.limit != 50 {
		t.Fatalf("默认分页 offset/limit = %d/%d", egress.offset, egress.limit)
	}
	if body.Page != 1 || body.Limit != 50 || len(body.Items) != 2 {
		t.Fatalf("分页 page=%d limit=%d items=%d", body.Page, body.Limit, len(body.Items))
	}
	if body.EndpointCount != 2 || body.RowCount != 3 {
		t.Fatalf("聚合 endpoint_count=%d row_count=%d", body.EndpointCount, body.RowCount)
	}
	if body.Delivery.Delivered != 1 || body.Delivery.Withheld != 1 ||
		body.Execution.Blocked != 1 || body.Execution.NoEvidence != 1 {
		t.Fatalf("聚合分布 = %+v / %+v", body.Delivery, body.Execution)
	}
	if len(body.PolicyVersions) != 2 || body.PolicyVersions[0].Version != "5" {
		t.Fatalf("策略版本聚合 = %+v", body.PolicyVersions)
	}
	first := body.Items[0]
	if first.EndpointHostname != "ubuntu-gnu-linux-24-04-3" ||
		first.EndpointOS != "linux" || first.EndpointStatus != "online" ||
		first.InstallationID != "install-1" || first.AgentVersion != "0.1.0" {
		t.Fatalf("终端元数据 = %+v", first)
	}
	if first.DeliveryState != "withheld" || string(first.Observed) == "" {
		t.Fatalf("出口证据 = %+v", first.ModelEgressRecord)
	}
	if first.EgressCapabilityState != "unknown" ||
		!strings.Contains(first.EgressCapabilityReason, "runtime.egress.verified=true") {
		t.Fatalf("终端出口能力 = %q / %q", first.EgressCapabilityState, first.EgressCapabilityReason)
	}
	if first.EndpointPolicyVersion != "bundle-none-2-on-1-hash" {
		t.Fatalf("终端策略包版本 = %q", first.EndpointPolicyVersion)
	}
	if body.Items[1].EndpointHostname != "macos-aixvow" {
		t.Fatalf("第二台终端 = %+v", body.Items[1])
	}
	if body.Items[1].EgressCapabilityState != "" {
		t.Fatalf("未上报能力的终端不应伪造状态 = %+v", body.Items[1])
	}
}

func TestListModelAddressEvidencePagesTenThousandTerminals(t *testing.T) {
	records := make([]inventory.ModelEgressRecord, 25)
	for i := range records {
		records[i] = inventory.ModelEgressRecord{
			EndpointID: "e" + string(rune('a'+i)),
			Host:       "api.example.com", Port: 443,
		}
	}
	egress := &fakeAddressEvidenceEgress{
		records: records,
		aggregate: inventory.ModelEgressAuthorityAggregate{
			EndpointCount: 10000, RowCount: 12345,
			Delivery:  inventory.ModelEgressDeliveryCounts{Withheld: 10000},
			Execution: inventory.ModelEgressExecutionCounts{NoEvidence: 10000},
		},
	}
	s := &server{modelEgress: egress, inventory: &fakeAddressEvidenceInventory{}}
	rec := httptest.NewRecorder()
	s.handleListModelAddressEvidence(rec, modelUsageRequest(http.MethodGet,
		"/api/v1/model-endpoints/addresses/evidence?host=api.example.com&port=443&page=2&limit=25"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if egress.offset != 25 || egress.limit != 25 {
		t.Fatalf("分页 offset/limit = %d/%d", egress.offset, egress.limit)
	}
	var body modelAddressEvidence
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Page != 2 || body.Limit != 25 || len(body.Items) != 25 {
		t.Fatalf("分页 page=%d limit=%d items=%d", body.Page, body.Limit, len(body.Items))
	}
	if body.EndpointCount != 10000 || body.RowCount != 12345 {
		t.Fatalf("全量聚合 endpoint=%d rows=%d", body.EndpointCount, body.RowCount)
	}
}

func TestListModelAddressEvidenceKeepsRowWhenEndpointMissing(t *testing.T) {
	egress := &fakeAddressEvidenceEgress{
		records: []inventory.ModelEgressRecord{{
			EndpointID: "gone", Host: "relay.example.com", Port: 8443,
			DeliveryState: "withheld", Expectation: "block", EffectiveAction: "block",
			Enforcement: json.RawMessage(`[]`), Observed: json.RawMessage(`{}`),
		}},
		aggregate: inventory.ModelEgressAuthorityAggregate{EndpointCount: 1, RowCount: 1},
	}
	s := &server{modelEgress: egress, inventory: &fakeAddressEvidenceInventory{}}
	rec := httptest.NewRecorder()
	s.handleListModelAddressEvidence(rec, modelUsageRequest(http.MethodGet,
		"/api/v1/model-endpoints/addresses/evidence?host=relay.example.com&port=8443"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body modelAddressEvidence
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 || body.Items[0].EndpointID != "gone" {
		t.Fatalf("终端缺失时仍应返回出口证据 = %+v", body.Items)
	}
	if body.Items[0].EndpointHostname != "" {
		t.Fatalf("不存在的终端不应伪造主机名 = %+v", body.Items[0])
	}
}

func TestListModelAddressEvidenceRejectsInvalidAuthority(t *testing.T) {
	s := &server{modelEgress: &fakeAddressEvidenceEgress{}}
	for _, target := range []string{
		"/api/v1/model-endpoints/addresses/evidence?host=&port=443",
		"/api/v1/model-endpoints/addresses/evidence?host=api.example.com&port=0",
		"/api/v1/model-endpoints/addresses/evidence?host=api.example.com&port=70000",
		"/api/v1/model-endpoints/addresses/evidence?host=api.example.com/path&port=443",
	} {
		rec := httptest.NewRecorder()
		s.handleListModelAddressEvidence(rec, modelUsageRequest(http.MethodGet, target))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d", target, rec.Code)
		}
	}
}
