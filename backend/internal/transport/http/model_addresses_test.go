package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeModelEgress struct {
	inventory.ModelEgressStore
	records []inventory.ModelEgressRecord
	keys    []string
}

func (f *fakeModelEgress) ListModelEgressByKeys(_ context.Context, _ string, keys []string) ([]inventory.ModelEgressRecord, error) {
	f.keys = append(f.keys, keys...)
	return f.records, nil
}

func TestListModelAddressesJoinsEgress(t *testing.T) {
	usage := &fakeModelUsage{items: []inventory.ModelEndpointUsage{{
		Name:          "claude",
		Addresses:     []string{"https://api.anthropic.com/v1"},
		Products:      []inventory.ModelUsageProduct{{AgentProduct: "claudecode"}},
		EndpointCount: 2,
	}}}
	egress := &fakeModelEgress{records: []inventory.ModelEgressRecord{{
		EndpointID:  "e1",
		Host:        "api.anthropic.com",
		Port:        443,
		Expectation: "block",
		Enforcement: json.RawMessage(`[{"layer":"dns","state":"applied"}]`),
	}}}
	s := &server{modelUsage: usage, modelEgress: egress}
	rec := httptest.NewRecorder()
	s.handleListModelAddresses(rec, modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/addresses"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body inventory.ModelAddressList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("地址行数 = %d", len(body.Items))
	}
	if body.Total != 1 || body.Page != 1 || body.Limit != 50 {
		t.Fatalf("分页字段 = total %d page %d limit %d", body.Total, body.Page, body.Limit)
	}
	item := body.Items[0]
	if item.Host != "api.anthropic.com" || item.Port != 443 || item.ModelCount != 1 {
		t.Fatalf("地址行 = %+v", item)
	}
	if item.Egress == nil || item.Egress.Blocked != 1 || item.Egress.EndpointCount != 1 {
		t.Fatalf("egress = %+v", item.Egress)
	}
	if len(egress.keys) != 1 || egress.keys[0] != "https://api.anthropic.com:443/v1" {
		t.Fatalf("查询 key = %v", egress.keys)
	}
}
