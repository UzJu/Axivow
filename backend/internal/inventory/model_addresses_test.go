package inventory

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAggregateModelAddressesGroupsByAuthority(t *testing.T) {
	items := []ModelEndpointUsage{
		{
			Name: "claude-sonnet",
			Addresses: []string{
				"https://api.anthropic.com/v1/messages",
				"https://relay.example.com:8443/v1",
			},
			Products: []ModelUsageProduct{
				{AgentProduct: "claudecode"},
				{AgentProduct: "codex"},
			},
		},
		{
			Name:      "gpt-4o",
			Addresses: []string{"https://api.anthropic.com"},
			Products:  []ModelUsageProduct{{AgentProduct: "codex"}},
		},
	}

	entries, keysByAuthority := AggregateModelAddresses(items)
	if len(entries) != 2 {
		t.Fatalf("地址行数 = %d，期望 2: %+v", len(entries), entries)
	}
	if entries[0].Host != "api.anthropic.com" || entries[0].Port != 443 {
		t.Fatalf("首行 = %+v，期望按 host 排序", entries[0])
	}
	if entries[0].ModelCount != 2 {
		t.Fatalf("关联模型数 = %d，期望 2", entries[0].ModelCount)
	}
	if len(entries[0].Models) != 2 {
		t.Fatalf("模型样本 = %v", entries[0].Models)
	}
	if len(entries[0].Products) != 2 {
		t.Fatalf("产品 = %v，期望去重后的两个产品", entries[0].Products)
	}
	if entries[0].AddressClass == "" {
		t.Fatal("地址分类为空")
	}
	keys := keysByAuthority[addressAuthorityKey("api.anthropic.com", 443)]
	if len(keys) != 2 {
		t.Fatalf("同一 host:port 的规范化 key = %v，期望包含带路径和不带路径两种", keys)
	}
	if entries[1].Port != 8443 {
		t.Fatalf("第二行端口 = %d，期望 8443", entries[1].Port)
	}
}

func TestApplyModelAddressEgressSeparatesBlockedFromUnenforced(t *testing.T) {
	observedAt := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	entries := []ModelAddressEntry{{Host: "api.anthropic.com", Port: 443}}
	records := []ModelEgressRecord{
		{
			EndpointID: "e1", Host: "api.anthropic.com", Port: 443,
			Expectation: "block", DeliveryState: "delivered",
			Enforcement: json.RawMessage(`[{"layer":"dns","state":"applied"}]`),
			Observed:    json.RawMessage(`{"state":"blocked_by_resolver"}`),
			ObservedAt:  observedAt,
		},
		{
			EndpointID: "e2", Host: "api.anthropic.com", Port: 443,
			Expectation: "block", DeliveryState: "delivered",
			Enforcement: json.RawMessage(`[{"layer":"dns","state":"failed"}]`),
		},
		{
			EndpointID: "e3", Host: "api.anthropic.com", Port: 443,
			Expectation: "observe", DeliveryState: "delivered",
			Enforcement: json.RawMessage(`[]`),
		},
		{
			EndpointID: "e4", Host: "api.anthropic.com", Port: 443,
			Expectation: "block", DeliveryState: "withheld",
		},
	}

	entries = ApplyModelAddressEgress(entries, records)
	egress := entries[0].Egress
	if egress == nil {
		t.Fatal("未附上 egress 证据")
	}
	if egress.EndpointCount != 4 {
		t.Fatalf("端点计数 = %d，期望 4", egress.EndpointCount)
	}
	if egress.Blocked != 1 || egress.Unenforced != 1 || egress.Observe != 1 || egress.Withheld != 1 {
		t.Fatalf("状态计数 = %+v，期望各 1", egress)
	}
	if egress.Expectation != "block" {
		t.Fatalf("最严格期望 = %q", egress.Expectation)
	}
	if len(egress.AppliedLayers) != 1 || egress.AppliedLayers[0] != "dns" {
		t.Fatalf("已应用层 = %v", egress.AppliedLayers)
	}
	if egress.ObservedState != "blocked_by_resolver" {
		t.Fatalf("观测状态 = %q", egress.ObservedState)
	}
}

func TestFilterModelAddressesMatchesHostModelAndProduct(t *testing.T) {
	entries := []ModelAddressEntry{
		{Host: "a.example.com", Address: "https://a.example.com:443", Models: []string{"gpt-4o"}, Products: []string{"codex"}},
		{Host: "b.example.com", Address: "https://b.example.com:443", Models: []string{"claude"}, Products: []string{"claude-code"}},
	}
	if got := FilterModelAddresses(entries, "CLAUDE"); len(got) != 1 || got[0].Host != "b.example.com" {
		t.Fatalf("按模型/产品过滤 = %+v", got)
	}
	if got := FilterModelAddresses(entries, "a.example"); len(got) != 1 || got[0].Host != "a.example.com" {
		t.Fatalf("按主机过滤 = %+v", got)
	}
	if got := FilterModelAddresses(entries, "  "); len(got) != 2 {
		t.Fatalf("空查询应返回全部，实际 %d", len(got))
	}
}
