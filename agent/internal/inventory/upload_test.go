package inventory

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testArchive() SkillArchive {
	return SkillArchive{
		Archive:  []byte("archive-bytes"),
		SHA256:   strings.Repeat("a", 64),
		Manifest: []byte(`[{"path":"SKILL.md","size":1,"mode":420,"hash":"b"}]`),
	}
}

// fastUploadOptions 让重试测试无需真实等待。
func fastUploadOptions() UploadOptions {
	return UploadOptions{MaxAttempts: 3, BaseDelay: time.Millisecond}
}

func TestUploadSkillSendsBearerToken(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	exists, err := UploadSkill(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive())
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("新上传应返回 exists=false")
	}
	if gotAuth != "Bearer tok-1" {
		t.Fatalf("Authorization = %q，期望 Bearer tok-1", gotAuth)
	}
}

// TestUploadSkillSendsManifestHeader 验证 manifest 以 base64 JSON 放入 X-Axivow-Manifest。
func TestUploadSkillSendsManifestHeader(t *testing.T) {
	archive := testArchive()
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Axivow-Manifest")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	exists, err := UploadSkill(context.Background(), srv.Client(), srv.URL, "tok-1", archive)
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("204 应返回 exists=true")
	}
	decoded, err := base64.StdEncoding.DecodeString(got)
	if err != nil {
		t.Fatalf("X-Axivow-Manifest 不是 base64：%v", err)
	}
	if string(decoded) != string(archive.Manifest) {
		t.Fatalf("manifest 内容 = %s", decoded)
	}
}

func TestUploadSkillRejectsMissingToken(t *testing.T) {
	if _, err := UploadSkill(context.Background(), http.DefaultClient, "http://127.0.0.1:1", "", testArchive()); err == nil {
		t.Fatal("缺少令牌时应报错")
	}
}

func TestUploadSkillUnauthorized(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":"unauthorized"}`))
	}))
	defer srv.Close()

	_, err := UploadSkillWithOptions(context.Background(), srv.Client(), srv.URL, "revoked-token", testArchive(), fastUploadOptions())
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("401 应返回 ErrUnauthorized，实际 %v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("401 不应重试，实际尝试 %d 次", got)
	}
}

// TestUploadSkillTooLarge 验证 413 返回可区分的 ErrTooLarge 且不重试。
func TestUploadSkillTooLarge(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte(`{"code":"too_large"}`))
	}))
	defer srv.Close()

	_, err := UploadSkillWithOptions(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive(), fastUploadOptions())
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("413 应返回 ErrTooLarge，实际 %v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("413 不应重试，实际尝试 %d 次", got)
	}
}

// TestUploadSkillNoRetryOn4xx 验证其他 4xx 不重试。
func TestUploadSkillNoRetryOn4xx(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	_, err := UploadSkillWithOptions(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive(), fastUploadOptions())
	if err == nil {
		t.Fatal("400 应返回错误")
	}
	if errors.Is(err, ErrUnauthorized) || errors.Is(err, ErrTooLarge) {
		t.Fatalf("400 不应映射为认证/大小错误：%v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 1 {
		t.Fatalf("400 不应重试，实际尝试 %d 次", got)
	}
}

// TestUploadSkillRetriesServerErrors 验证 5xx 后重试并最终成功。
func TestUploadSkillRetriesServerErrors(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&attempts, 1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	exists, err := UploadSkillWithOptions(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive(), fastUploadOptions())
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("201 应返回 exists=false")
	}
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("尝试次数 = %d，期望 3", got)
	}
}

// TestUploadSkillRetryLimit 验证重试次数上限默认为 3。
func TestUploadSkillRetryLimit(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	_, err := UploadSkillWithOptions(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive(), fastUploadOptions())
	if err == nil {
		t.Fatal("持续 5xx 应返回错误")
	}
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("尝试次数 = %d，期望最多 3 次", got)
	}
}

// roundTripFunc 允许测试注入网络错误。
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// TestUploadSkillRetriesNetworkErrors 验证网络错误后重试并最终成功。
func TestUploadSkillRetriesNetworkErrors(t *testing.T) {
	var attempts int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if atomic.AddInt32(&attempts, 1) <= 2 {
			return nil, errors.New("connection reset")
		}
		return &http.Response{
			StatusCode: http.StatusCreated,
			Body:       io.NopCloser(strings.NewReader("")),
			Header:     make(http.Header),
			Request:    r,
		}, nil
	})}

	_, err := UploadSkillWithOptions(context.Background(), client, "https://example.invalid", "tok-1", testArchive(), fastUploadOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("尝试次数 = %d，期望 3", got)
	}
}

// TestUploadSkillContextCanceledDuringBackoff 验证退避期间尊重上下文取消。
func TestUploadSkillContextCanceledDuringBackoff(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&attempts, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := UploadSkillWithOptions(ctx, srv.Client(), srv.URL, "tok-1", testArchive(), UploadOptions{MaxAttempts: 3, BaseDelay: time.Hour})
	if err == nil {
		t.Fatal("上下文取消后应返回错误")
	}
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("错误应包含上下文取消：%v", err)
	}
}
