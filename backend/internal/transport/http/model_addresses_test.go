package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeAddressUsage answers only the address page; the embedded interface
// supplies the remaining ModelUsageStore methods.
type fakeAddressUsage struct {
	inventory.ModelUsageStore
	page   inventory.ModelAddressPage
	query  string
	offset int
	limit  int
	err    error
}

func (f *fakeAddressUsage) ListModelAddresses(_ context.Context, _ string, query string, offset, limit int) (inventory.ModelAddressPage, error) {
	f.query = query
	f.offset = offset
	f.limit = limit
	return f.page, f.err
}

type fakeModelEgress struct {
	inventory.ModelEgressStore
	records []inventory.ModelEgressRecord
	keys    []string
}

func (f *fakeModelEgress) ListModelEgressByKeys(_ context.Context, _ string, keys []string) ([]inventory.ModelEgressRecord, error) {
	f.keys = append(f.keys, keys...)
	return f.records, nil
}

func TestListModelAddressesPagesInStoreAndJoinsEgress(t *testing.T) {
	usage := &fakeAddressUsage{page: inventory.ModelAddressPage{
		Items: []inventory.ModelAddressEntry{{
			Address:      "https://api.anthropic.com:443/v1",
			Host:         "api.anthropic.com",
			Port:         443,
			AddressClass: inventory.EndpointClassOfficial,
			Models:       []string{"claude"},
			Products:     []string{"claudecode"},
			ModelCount:   2,
			Keys: []string{
				"https://api.anthropic.com:443/v1",
				"https://api.anthropic.com:443",
			},
		}},
		Total:         3,
		ScannedModels: 7,
	}}
	egress := &fakeModelEgress{records: []inventory.ModelEgressRecord{{
		EndpointID:  "e1",
		Host:        "api.anthropic.com",
		Port:        443,
		Expectation: "block",
		Enforcement: json.RawMessage(`[{"layer":"dns","state":"applied"}]`),
	}}}
	s := &server{modelUsage: usage, modelEgress: egress}
	rec := httptest.NewRecorder()
	s.handleListModelAddresses(rec, modelUsageRequest(http.MethodGet,
		"/api/v1/model-endpoints/addresses?query=anthropic&page=2&limit=20"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if usage.query != "anthropic" || usage.offset != 20 || usage.limit != 20 {
		t.Fatalf("存储分页参数 = query %q offset %d limit %d", usage.query, usage.offset, usage.limit)
	}
	var body inventory.ModelAddressList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 3 || body.Page != 2 || body.Limit != 20 || body.ScannedModels != 7 || body.Truncated {
		t.Fatalf("分页字段 = total %d page %d limit %d scanned %d truncated %v",
			body.Total, body.Page, body.Limit, body.ScannedModels, body.Truncated)
	}
	if len(body.Items) != 1 {
		t.Fatalf("地址行数 = %d", len(body.Items))
	}
	item := body.Items[0]
	if item.Host != "api.anthropic.com" || item.Port != 443 || item.ModelCount != 2 {
		t.Fatalf("地址行 = %+v", item)
	}
	if item.Egress == nil || item.Egress.Blocked != 1 || item.Egress.EndpointCount != 1 {
		t.Fatalf("egress = %+v", item.Egress)
	}
	if len(egress.keys) != 2 ||
		egress.keys[0] != "https://api.anthropic.com:443" ||
		egress.keys[1] != "https://api.anthropic.com:443/v1" {
		t.Fatalf("查询 key = %v", egress.keys)
	}
	if strings.Contains(rec.Body.String(), `"keys"`) {
		t.Fatalf("内部规范化 key 不应出现在响应中: %s", rec.Body.String())
	}
}

func TestListModelAddressesEmptyPageKeepsExactTotal(t *testing.T) {
	usage := &fakeAddressUsage{page: inventory.ModelAddressPage{Total: 5, ScannedModels: 9}}
	s := &server{modelUsage: usage}
	rec := httptest.NewRecorder()
	s.handleListModelAddresses(rec, modelUsageRequest(http.MethodGet,
		"/api/v1/model-endpoints/addresses?page=9"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items   []inventory.ModelAddressEntry `json:"items"`
		Total   int                           `json:"total"`
		Scanned int                           `json:"scanned_models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Items == nil || len(body.Items) != 0 {
		t.Fatalf("空页应为空数组而不是 null: %s", rec.Body.String())
	}
	if body.Total != 5 || body.Scanned != 9 {
		t.Fatalf("越过末页时 total/scanned = %d/%d", body.Total, body.Scanned)
	}
}

func TestListModelAddressesReportsStorageFailure(t *testing.T) {
	s := &server{modelUsage: &fakeAddressUsage{err: errors.New("boom")}}
	rec := httptest.NewRecorder()
	s.handleListModelAddresses(rec, modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/addresses"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d，期望 500", rec.Code)
	}
}
