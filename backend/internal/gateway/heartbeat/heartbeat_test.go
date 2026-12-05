package heartbeat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSendPostsInstanceReport(t *testing.T) {
	type report struct {
		InstanceID string    `json:"instance_id"`
		Version    string    `json:"version"`
		StartedAt  time.Time `json:"started_at"`
	}
	var got report
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/gateway/heartbeat" {
			t.Errorf("请求 = %s %s", r.Method, r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("解码心跳: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	started := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	r := NewReporter(srv.URL, "ingest-token", "gw-1", "1.2.3", started, nil)
	if err := r.Send(context.Background()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if auth != "Bearer ingest-token" {
		t.Fatalf("Authorization = %q", auth)
	}
	if got.InstanceID != "gw-1" || got.Version != "1.2.3" || !got.StartedAt.Equal(started) {
		t.Fatalf("心跳内容 = %+v", got)
	}
}

func TestSendReportsErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()

	r := NewReporter(srv.URL, "bad", "gw-1", "", time.Now(), nil)
	if err := r.Send(context.Background()); err == nil {
		t.Fatal("非 2xx 状态未返回错误")
	}
}
