package inventory

import (
	"context"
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

// TestUploadSkillOmitsManifestHeader 验证文件清单不再随请求头发送。大清单
// 曾被 base64 后塞进 X-Axivow-Manifest，超过代理的单头 8 KiB 上限导致上传失败；
// Backend 会从归档自行重建清单，因此请求中不应再出现该头。
func TestUploadSkillOmitsManifestHeader(t *testing.T) {
	archive := testArchive()
	archive.Manifest = []byte(strings.Repeat(`{"path":"deep/nested/file-name.md","size":1,"mode":420,"hash":"`+strings.Repeat("b", 64)+`"},`, 200))
	if len(archive.Manifest) < 8192 {
		t.Fatalf("测试清单应超过 8 KiB，实际 %d", len(archive.Manifest))
	}
	var manifestHeader []string
	var present bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		manifestHeader, present = r.Header["X-Axivow-Manifest"]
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
	if present {
		t.Fatalf("不应再发送 X-Axivow-Manifest，实际出现 %d 个值", len(manifestHeader))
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
	if !errors.Is(err, ErrPermanent) {
		t.Fatalf("400 应归类为不可重试的永久错误：%v", err)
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

// TestUploadSkillRetriesTransient4xx 验证 408/425/429 按可重试错误处理并最终成功。
func TestUploadSkillRetriesTransient4xx(t *testing.T) {
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var attempts int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if atomic.AddInt32(&attempts, 1) <= 2 {
					w.WriteHeader(status)
					return
				}
				w.WriteHeader(http.StatusCreated)
			}))
			defer srv.Close()

			exists, err := UploadSkillWithOptions(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive(), fastUploadOptions())
			if err != nil {
				t.Fatalf("状态 %d 重试后应成功: %v", status, err)
			}
			if exists {
				t.Fatalf("状态 %d 后 201 应返回 exists=false", status)
			}
			if got := atomic.LoadInt32(&attempts); got != 3 {
				t.Fatalf("状态 %d 尝试次数 = %d，期望 3", status, got)
			}
		})
	}
}

// TestUploadSkillRetryable4xxExhaustedIsNotPermanent 验证可重试 4xx 达到尝试
// 上限后返回可重试错误，而不是 ErrPermanent。
func TestUploadSkillRetryable4xxExhaustedIsNotPermanent(t *testing.T) {
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var attempts int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&attempts, 1)
				w.WriteHeader(status)
			}))
			defer srv.Close()

			_, err := UploadSkillWithOptions(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive(), fastUploadOptions())
			if err == nil {
				t.Fatalf("状态 %d 持续失败应返回错误", status)
			}
			if errors.Is(err, ErrPermanent) {
				t.Fatalf("状态 %d 不应归类为 ErrPermanent: %v", status, err)
			}
			var retryable *RetryableError
			if !errors.As(err, &retryable) || retryable.StatusCode != status {
				t.Fatalf("状态 %d 应返回带状态码的 RetryableError: %v", status, err)
			}
			if got := atomic.LoadInt32(&attempts); got != 3 {
				t.Fatalf("状态 %d 尝试次数 = %d，期望 3", status, got)
			}
		})
	}
}

// TestUploadSkill429HonorsRetryAfter 验证 429 的 Retry-After 延迟生效。
func TestUploadSkill429HonorsRetryAfter(t *testing.T) {
	var attempts int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		n := atomic.AddInt32(&attempts, 1)
		header := make(http.Header)
		status := http.StatusTooManyRequests
		if n > 1 {
			status = http.StatusCreated
		} else {
			header.Set("Retry-After", "1")
		}
		return &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader("slow down")),
			Header:     header,
			Request:    r,
		}, nil
	})}
	start := time.Now()
	_, err := UploadSkillWithOptions(context.Background(), client, "https://example.invalid", "tok-1", testArchive(), fastUploadOptions())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Retry-After 后重试应成功: %v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 2 {
		t.Fatalf("尝试次数 = %d，期望 2", got)
	}
	if elapsed < 900*time.Millisecond {
		t.Fatalf("Retry-After=1 应至少等待约 1s，实际 %s", elapsed)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		value string
		want  time.Duration
	}{
		{"", 0},
		{"2", 2 * time.Second},
		{"0", 0},
		{"-3", 0},
		{"garbage", 0},
		{now.Add(5 * time.Second).Format(http.TimeFormat), 5 * time.Second},
		{now.Add(-5 * time.Second).Format(http.TimeFormat), 0},
	}
	for _, tc := range cases {
		if got := parseRetryAfter(tc.value, now); got != tc.want {
			t.Fatalf("parseRetryAfter(%q) = %s，期望 %s", tc.value, got, tc.want)
		}
	}
}
