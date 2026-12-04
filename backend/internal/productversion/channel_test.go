package productversion

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestChannelUsesTagAndMaintainsFreshnessOnFailure(t *testing.T) {
	body := `{"stable":"2.1.332","latest":"2.1.336"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if body == "" {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	catalog := NewCatalog()
	catalog.client = server.Client()
	now := time.Date(2026, 12, 4, 17, 0, 0, 0, time.UTC)
	catalog.now = func() time.Time { return now }
	entry := source{"claude-code", "cli", "stable", "npm", server.URL}
	check := func(wantStatus, wantVersion string) Channel {
		t.Helper()
		got := catalog.channel(context.Background(), entry)
		if got.Status != wantStatus || got.Version != wantVersion {
			t.Fatalf("status/version = %q/%q, want %q/%q", got.Status, got.Version, wantStatus, wantVersion)
		}
		return got
	}
	first := check("confirmed", "2.1.332")
	body = ""
	now = now.Add(refreshInterval + time.Second)
	stale := check("cached", "2.1.332")
	if !stale.ConfirmedAt.Equal(*first.ConfirmedAt) || !stale.CheckedAt.After(*first.CheckedAt) {
		t.Fatalf("cached times: %+v", stale)
	}
	entry.tag = "latest"
	check("unknown", "")
	entry.tag = "stable"
	now = now.Add(maxCachedAge)
	check("unknown", "")
}

func TestObservationRequiresApprovedSource(t *testing.T) {
	for _, tc := range []struct {
		product, source string
		ok              bool
	}{
		{"codex", "codex-session-meta", true},
		{"cline", "cline-hook", true},
		{"cursor", "cursor-hook", true},
		{"claude-code", "codex-session-meta", false},
		{"kilocode", "", false},
		{"openclaw", "bridge.json", false},
	} {
		item := Observation{Product: tc.product, Source: tc.source, Version: "1.2.3", ProtocolVersion: "v1"}
		item.Validate()
		if (item.Version != "") != tc.ok || (item.Source != "") != tc.ok || item.ProtocolVersion != "v1" {
			t.Errorf("invalid result for %s: %+v", tc.product, item)
		}
	}
}

func TestChannelAgeAcrossRetryCooldown(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch requests.Add(1) {
		case 1:
			fmt.Fprint(w, `{"latest":"2.1.329"}`)
		case 2, 3:
			http.Error(w, "offline", http.StatusServiceUnavailable)
		default:
			fmt.Fprint(w, `{"latest":"2.1.330"}`)
		}
	}))
	defer server.Close()
	catalog := NewCatalog()
	catalog.client = server.Client()
	started := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	now := started
	catalog.now = func() time.Time { return now }
	entry := source{"claude-code", "cli", "latest", "npm", server.URL}
	for _, tc := range []struct {
		elapsed         time.Duration
		calls           int32
		status, version string
	}{
		{0, 1, "confirmed", "2.1.329"},
		{maxCachedAge - 30*time.Second, 2, "cached", "2.1.329"},
		{maxCachedAge, 2, "cached", "2.1.329"},
		{maxCachedAge + time.Second, 2, "unknown", ""},
		{maxCachedAge + 30*time.Second, 3, "unknown", ""},
		{maxCachedAge + 90*time.Second, 4, "confirmed", "2.1.330"},
	} {
		now = started.Add(tc.elapsed)
		got := catalog.channel(context.Background(), entry)
		if got.Status != tc.status || got.Version != tc.version || requests.Load() != tc.calls {
			t.Fatalf("t=%s calls=%d got=%+v", tc.elapsed, requests.Load(), got)
		}
		if got.Status == "confirmed" && (got.ConfirmedAt == nil || !got.ConfirmedAt.Equal(now)) {
			t.Fatalf("confirmation time: %+v", got)
		}
	}
}
