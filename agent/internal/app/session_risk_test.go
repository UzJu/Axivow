package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func discardingLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func readSessionRiskCache(t *testing.T, path string) sessionRiskCacheFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cache sessionRiskCacheFile
	if err := json.Unmarshal(data, &cache); err != nil {
		t.Fatalf("缓存不是有效 JSON: %v (%s)", err, data)
	}
	return cache
}

func TestSessionRiskPollerWritesCacheAndSendsAuth(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sessions":[
			{"native_session_id":"s1","risk_score":70,"verdict":"malicious","control_point":"pre_tool_call","rule_id":"rt-1","updated_at":"2026-11-03T10:00:00Z"},
			{"native_session_id":"","risk_score":99}
		]}`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "secrets", "session-risk.json")
	p := NewSessionRiskPoller(discardingLogger(), srv.URL+"/", "tok-1", path)
	n, err := p.pollOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("sessions = %d，期望 1（空 session id 必须丢弃）", n)
	}
	if gotPath != "/api/v1/agent/session-risks" {
		t.Fatalf("path = %s", gotPath)
	}
	if gotAuth != "Bearer tok-1" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	cache := readSessionRiskCache(t, path)
	entry, ok := cache.Sessions["s1"]
	if !ok {
		t.Fatalf("缓存缺少 s1: %+v", cache)
	}
	if entry.RiskScore != 70 || entry.Verdict != "malicious" ||
		entry.ControlPoint != "pre_tool_call" || entry.RuleID != "rt-1" ||
		entry.UpdatedAt != "2026-11-03T10:00:00Z" {
		t.Fatalf("s1 内容 = %+v", entry)
	}
	if _, err := time.Parse(time.RFC3339, cache.UpdatedAt); err != nil {
		t.Fatalf("顶层 updated_at 无效: %q", cache.UpdatedAt)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 && runtime.GOOS != "windows" {
		t.Fatalf("缓存权限 = %o，期望 644（helper 需要读取）", perm)
	}
}

func TestSessionRiskPollerKeepsOldCacheOnFailure(t *testing.T) {
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"sessions":[{"native_session_id":"s1","risk_score":80,"verdict":"malicious"}]}`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "session-risk.json")
	p := NewSessionRiskPoller(discardingLogger(), srv.URL, "tok", path)
	if _, err := p.pollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := readSessionRiskCache(t, path)

	fail.Store(true)
	if _, err := p.pollOnce(context.Background()); err == nil {
		t.Fatal("500 响应应返回错误")
	}
	after := readSessionRiskCache(t, path)
	if after.UpdatedAt != before.UpdatedAt || after.Sessions["s1"].RiskScore != 80 {
		t.Fatalf("失败后必须保留旧缓存，got %+v", after)
	}

	// 传输错误（端点已关闭）同样不能删除旧缓存。
	srv.Close()
	if _, err := p.pollOnce(context.Background()); err == nil {
		t.Fatal("端点关闭应返回错误")
	}
	last := readSessionRiskCache(t, path)
	if last.Sessions["s1"].RiskScore != 80 {
		t.Fatalf("传输失败后缓存被修改: %+v", last)
	}

	// 无法解析的响应也不得覆盖现有缓存。
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sessions":`))
	}))
	defer srv2.Close()
	p2 := NewSessionRiskPoller(discardingLogger(), srv2.URL, "tok", path)
	if _, err := p2.pollOnce(context.Background()); err == nil {
		t.Fatal("畸形响应应返回错误")
	}
	if got := readSessionRiskCache(t, path); got.Sessions["s1"].RiskScore != 80 {
		t.Fatalf("畸形响应后缓存被修改: %+v", got)
	}
}

func TestSessionRiskPollerRejectsRedirect(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"sessions":[{"native_session_id":"s1","risk_score":99}]}`))
	}))
	defer target.Close()
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer redirector.Close()

	path := filepath.Join(t.TempDir(), "session-risk.json")
	p := NewSessionRiskPoller(discardingLogger(), redirector.URL, "tok", path)
	if _, err := p.pollOnce(context.Background()); err == nil {
		t.Fatal("重定向必须被拒绝")
	}
	if hits.Load() != 0 {
		t.Fatal("Bearer 令牌不得被转发到重定向目标")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("重定向后不应写缓存: %v", err)
	}
}

func TestSessionRiskPollerRunStopsOnCancel(t *testing.T) {
	p := NewSessionRiskPoller(discardingLogger(), "", "", filepath.Join(t.TempDir(), "session-risk.json"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() {
		p.Run(ctx)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 Run 未退出")
	}
}
