package httptransport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeModelUsage struct {
	inventory.ModelUsageStore
	filter       inventory.ModelUsageFilter
	listCalls    []inventory.ModelUsageFilter
	summaryCalls []inventory.ModelUsageFilter
	offset       int
	limit        int
	items        []inventory.ModelEndpointUsage
	summary      inventory.ModelUsageSummary
	groupKey     string
	product      string
	query        string
	observations []inventory.ModelEndpointObservation
	total        int64
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (f *fakeModelUsage) ListModelUsage(_ context.Context, _ string, filter inventory.ModelUsageFilter, offset, limit int) ([]inventory.ModelEndpointUsage, error) {
	f.filter = filter
	f.listCalls = append(f.listCalls, filter)
	f.offset = offset
	f.limit = limit
	out := make([]inventory.ModelEndpointUsage, 0, len(f.items))
	for _, item := range f.items {
		if filter.GroupKeys != nil && !containsString(filter.GroupKeys, item.Key) {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func (f *fakeModelUsage) ModelUsageSummary(_ context.Context, _ string, filter inventory.ModelUsageFilter) (inventory.ModelUsageSummary, error) {
	f.filter = filter
	f.summaryCalls = append(f.summaryCalls, filter)
	return f.summary, nil
}

func (f *fakeModelUsage) ListModelUsageObservations(_ context.Context, _, groupKey, agentProduct, query string, offset, limit int) ([]inventory.ModelEndpointObservation, int64, error) {
	f.groupKey = groupKey
	f.product = agentProduct
	f.query = query
	f.offset = offset
	f.limit = limit
	return f.observations, f.total, nil
}

func modelUsageRequest(method, target string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1"},
	}))
}

func TestListModelUsageEncodesKeysAndReturnsSummary(t *testing.T) {
	fake := &fakeModelUsage{
		items: []inventory.ModelEndpointUsage{{
			Key:           "url:https://api.deepseek.com",
			Name:          "deepseek",
			EndpointCount: 1284,
			AssetCount:    96,
			Products:      []inventory.ModelUsageProduct{{AgentProduct: "codex", EndpointCount: 1284, AssetCount: 96}},
		}},
		summary: inventory.ModelUsageSummary{ModelCount: 87, EndpointCount: 1284, ProductCount: 2, PendingAssets: 3},
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints?query=deep&agent_product=codex&approved=false&page=3&limit=20")
	rec := httptest.NewRecorder()
	s.handleListModelUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.filter.Query != "deep" || fake.filter.AgentProduct != "codex" || fake.filter.Approved == nil || *fake.filter.Approved {
		t.Fatalf("过滤参数 = %+v", fake.filter)
	}
	if fake.limit != 20 || fake.offset != 40 {
		t.Fatalf("分页参数 = offset %d limit %d，期望 40/20", fake.offset, fake.limit)
	}
	var body struct {
		Items   []inventory.ModelEndpointUsage `json:"items"`
		Page    int                            `json:"page"`
		Limit   int                            `json:"limit"`
		Summary inventory.ModelUsageSummary    `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Page != 3 || body.Limit != 20 {
		t.Fatalf("page/limit = %d/%d", body.Page, body.Limit)
	}
	if body.Summary.ModelCount != 87 {
		t.Fatalf("summary = %+v", body.Summary)
	}
	item := body.Items[0]
	decoded, err := base64.RawURLEncoding.DecodeString(item.Key)
	if err != nil || string(decoded) != "url:https://api.deepseek.com" {
		t.Fatalf("编码后的 key = %q，解码失败: %v", item.Key, err)
	}
}

func TestListModelUsageObservationsDecodesKeyAndPassesPaging(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString([]byte("model:deepseek:deepseek-chat:api.deepseek.com"))
	fake := &fakeModelUsage{
		observations: []inventory.ModelEndpointObservation{{
			EndpointID: "e1", EndpointHostname: "mac-studio", AgentProduct: "codex",
			State: "observed", PermissionState: "observed",
		}},
		total: 42,
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/"+token+"/endpoints?agent_product=codex&query=mac&page=2&limit=30")
	req.SetPathValue("key", token)
	rec := httptest.NewRecorder()
	s.handleListModelUsageObservations(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.groupKey != "model:deepseek:deepseek-chat:api.deepseek.com" {
		t.Fatalf("group key = %q", fake.groupKey)
	}
	if fake.product != "codex" || fake.query != "mac" || fake.offset != 30 || fake.limit != 30 {
		t.Fatalf("分页/过滤参数 = %q %q %d %d", fake.product, fake.query, fake.offset, fake.limit)
	}
	var body struct {
		Items []inventory.ModelEndpointObservation `json:"items"`
		Total int64                                `json:"total"`
		Page  int                                  `json:"page"`
		Limit int                                  `json:"limit"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 42 || body.Page != 2 || body.Limit != 30 || body.Items[0].EndpointHostname != "mac-studio" {
		t.Fatalf("响应 = %+v", body)
	}
}

func TestListModelUsageClassifiesAddressEvidence(t *testing.T) {
	fake := &fakeModelUsage{
		items: []inventory.ModelEndpointUsage{{
			Key:       "model:deepseek:deepseek-chat",
			Name:      "deepseek",
			Addresses: []string{"https://api.deepseek.com", "https://relay.example.com/v1"},
			Products:  []inventory.ModelUsageProduct{},
		}},
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints")
	rec := httptest.NewRecorder()
	s.handleListModelUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []inventory.ModelEndpointUsage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	item := body.Items[0]
	if item.AddressClass != inventory.EndpointClassMixed {
		t.Fatalf("address_class = %q，期望 mixed", item.AddressClass)
	}
	if len(item.AddressClasses) != 2 ||
		item.AddressClasses[0].Class != inventory.EndpointClassRelay || item.AddressClasses[0].Count != 1 ||
		item.AddressClasses[1].Class != inventory.EndpointClassOfficial || item.AddressClasses[1].Count != 1 {
		t.Fatalf("address_classes = %+v", item.AddressClasses)
	}
	if strings.Contains(rec.Body.String(), "relay.example.com") {
		t.Fatalf("原始地址集合不应出现在响应中: %s", rec.Body.String())
	}
}

func TestListModelUsageFiltersByAddressClass(t *testing.T) {
	fake := &fakeModelUsage{
		items: []inventory.ModelEndpointUsage{
			{Key: "model:official", Addresses: []string{"https://api.openai.com/v1"}, Products: []inventory.ModelUsageProduct{}},
			{Key: "model:relay", Addresses: []string{"https://relay.example.com/v1"}, Products: []inventory.ModelUsageProduct{}},
		},
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints?address_class=relay")
	rec := httptest.NewRecorder()
	s.handleListModelUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []inventory.ModelEndpointUsage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("筛选后行数 = %d，期望 1: %+v", len(body.Items), body.Items)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(body.Items[0].Key)
	if err != nil || string(decoded) != "model:relay" {
		t.Fatalf("筛选结果 key = %q，期望 model:relay", string(decoded))
	}
	if len(fake.listCalls) != 2 {
		t.Fatalf("列表查询次数 = %d，期望 2（先扫描分类，再按 key 分页）", len(fake.listCalls))
	}
	if fake.listCalls[0].AddressClass != inventory.EndpointClassRelay {
		t.Fatalf("候选扫描未携带地址类型: %+v", fake.listCalls[0])
	}
	if len(fake.listCalls[1].GroupKeys) != 1 || fake.listCalls[1].GroupKeys[0] != "model:relay" {
		t.Fatalf("分页查询未按分类结果收窄: %+v", fake.listCalls[1].GroupKeys)
	}
	if len(fake.summaryCalls) != 1 ||
		len(fake.summaryCalls[0].GroupKeys) != 1 ||
		fake.summaryCalls[0].GroupKeys[0] != "model:relay" {
		t.Fatalf("汇总未按分类结果收窄: %+v", fake.summaryCalls)
	}
}

func TestListModelUsageRejectsUnknownAddressClass(t *testing.T) {
	fake := &fakeModelUsage{}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints?address_class=third_party")
	rec := httptest.NewRecorder()
	s.handleListModelUsage(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400", rec.Code)
	}
	if len(fake.listCalls) != 0 {
		t.Fatalf("非法筛选不应查询存储: %+v", fake.listCalls)
	}
}

func TestModelAddressSummaryCountsClasses(t *testing.T) {
	fake := &fakeModelUsage{
		items: []inventory.ModelEndpointUsage{
			{Key: "official", Addresses: []string{"https://api.openai.com/v1"}},
			{Key: "relay", Addresses: []string{"https://relay.example.com/v1"}},
		},
		summary: inventory.ModelUsageSummary{ModelCount: 2, EndpointCount: 3},
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/address-summary")
	rec := httptest.NewRecorder()
	s.handleModelAddressSummary(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body inventory.ModelAddressSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ModelCount != 2 || body.EndpointCount != 3 || body.RelayModelCount != 1 {
		t.Fatalf("汇总 = %+v", body)
	}
	if len(body.Classes) != 2 ||
		body.Classes[0].Class != inventory.EndpointClassRelay ||
		body.Classes[1].Class != inventory.EndpointClassOfficial {
		t.Fatalf("分类计数 = %+v", body.Classes)
	}
}

func TestListModelUsageObservationsClassifiesAddressEvidence(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString([]byte("model:deepseek:deepseek-chat"))
	fake := &fakeModelUsage{
		observations: []inventory.ModelEndpointObservation{
			{EndpointID: "e1", EndpointHostname: "mac", Metadata: map[string]any{"endpoint": "https://api.anthropic.com"}},
			{EndpointID: "e2", EndpointHostname: "win", Metadata: map[string]any{"base_url": "https://relay.example.com/v1"}},
			{EndpointID: "e3", EndpointHostname: "linux", Metadata: map[string]any{"model": "claude"}},
		},
		total: 3,
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/"+token+"/endpoints")
	req.SetPathValue("key", token)
	rec := httptest.NewRecorder()
	s.handleListModelUsageObservations(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []inventory.ModelEndpointObservation `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := []inventory.EndpointAddressClass{
		inventory.EndpointClassOfficial,
		inventory.EndpointClassRelay,
		inventory.EndpointClassUnknown,
	}
	for i, class := range want {
		if body.Items[i].AddressClass != class {
			t.Fatalf("第 %d 条 address_class = %q，期望 %q", i, body.Items[i].AddressClass, class)
		}
	}
}

func TestListModelUsageObservationsRejectsBadKey(t *testing.T) {
	s := &server{modelUsage: &fakeModelUsage{}}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints/not*base64/endpoints")
	req.SetPathValue("key", "not*base64")
	rec := httptest.NewRecorder()
	s.handleListModelUsageObservations(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400", rec.Code)
	}
}

func TestListModelUsageFiltersByDeepLinkKey(t *testing.T) {
	fake := &fakeModelUsage{
		items: []inventory.ModelEndpointUsage{
			{Key: "model:relay"},
			{Key: "model:official"},
		},
	}
	s := &server{modelUsage: fake}
	req := modelUsageRequest(http.MethodGet, "/api/v1/model-endpoints?key="+encodeModelUsageKey("model:relay")+"&limit=20")
	rec := httptest.NewRecorder()
	s.handleListModelUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(fake.listCalls) == 0 ||
		len(fake.listCalls[0].GroupKeys) != 1 ||
		fake.listCalls[0].GroupKeys[0] != "model:relay" {
		t.Fatalf("未按 key 收窄: %+v", fake.listCalls)
	}
	var body struct {
		Items []inventory.ModelEndpointUsage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %+v", body.Items)
	}
}
