package inventory

import (
	"encoding/json"
	"testing"
	"time"
)

func TestAddressKeysOfDedupesAndSorts(t *testing.T) {
	entries := []ModelAddressEntry{
		{Keys: []string{"https://api.anthropic.com:443/v1", "https://api.anthropic.com:443"}},
		{Keys: []string{"https://api.anthropic.com:443", "https://relay.example.com:8443/v1"}},
	}
	keys := AddressKeysOf(entries)
	want := []string{
		"https://api.anthropic.com:443",
		"https://api.anthropic.com:443/v1",
		"https://relay.example.com:8443/v1",
	}
	if len(keys) != len(want) {
		t.Fatalf("keys = %v", keys)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys = %v，期望 %v", keys, want)
		}
	}
	if keys := AddressKeysOf(nil); len(keys) != 0 {
		t.Fatalf("空输入应返回空切片: %v", keys)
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
