package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// fakeUploadTransport 模拟 Backend 的 Skill PUT 端点，记录请求次数与幂等键。
type fakeUploadTransport struct {
	mu         sync.Mutex
	calls      int
	hang       bool
	status     int
	statuses   []int
	retryAfter string
	body       string
	idempotKey []string
	authHeader []string
	started    chan struct{}
	startOnce  sync.Once
}

func (f *fakeUploadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.idempotKey = append(f.idempotKey, req.Header.Get("Idempotency-Key"))
	f.authHeader = append(f.authHeader, req.Header.Get("Authorization"))
	hang := f.hang
	status := f.status
	if len(f.statuses) > 0 {
		index := call - 1
		if index >= len(f.statuses) {
			index = len(f.statuses) - 1
		}
		status = f.statuses[index]
	}
	retryAfter := f.retryAfter
	body := f.body
	started := f.started
	f.mu.Unlock()
	if started != nil {
		f.startOnce.Do(func() { close(started) })
	}
	if hang {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	header := make(http.Header)
	if status == http.StatusTooManyRequests && retryAfter != "" {
		header.Set("Retry-After", retryAfter)
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     header,
		Request:    req,
	}, nil
}

func (f *fakeUploadTransport) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeUploadTransport) headers() (keys, auths []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.idempotKey...), append([]string(nil), f.authHeader...)
}

func newUploadRetryTestApp() *App {
	disabled := false
	return &App{
		logger: slog.New(slog.DiscardHandler),
		config: config.Config{
			Backend:   config.BackendConfig{Endpoint: "https://backend.invalid"},
			Discovery: config.DiscoveryConfig{EnumerateUserHomes: &disabled},
		},
		agentToken: "tok-test",
	}
}

func testUploadArchive() inventory.SkillArchive {
	return inventory.SkillArchive{
		Archive:  []byte("archive-bytes"),
		SHA256:   strings.Repeat("a", 64),
		Manifest: []byte(`[{"path":"SKILL.md","size":1,"mode":420,"hash":"b"}]`),
	}
}

func newFakeUploader(app *App, transport http.RoundTripper) defaultSkillUploader {
	return defaultSkillUploader{
		app:    app,
		client: &http.Client{Timeout: 30 * time.Second, Transport: transport},
	}
}

// TestSkillUploadRetry503Bounded 验证持续 503 时只发生统一层的 3 次 PUT，
// 总耗时受退避上界约束，且每次请求携带相同幂等键与认证头。
func TestSkillUploadRetry503Bounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt := &fakeUploadTransport{status: http.StatusServiceUnavailable, body: "busy"}
		app := newUploadRetryTestApp()
		uploader := newFakeUploader(app, rt)
		archive := testUploadArchive()

		start := time.Now()
		exists, err := app.uploadSkillArchiveWithRetry(context.Background(), uploader, archive)
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("持续 503 应返回错误")
		}
		if exists {
			t.Fatal("失败时 exists 应为 false")
		}
		if got := rt.callCount(); got != skillUploadMaxAttempts {
			t.Fatalf("PUT 次数 = %d，期望 %d（不能出现 3×3 嵌套）", got, skillUploadMaxAttempts)
		}
		if elapsed > 10*time.Second {
			t.Fatalf("持续 503 总耗时 = %s，期望有界（约 6s）", elapsed)
		}
		keys, auths := rt.headers()
		for i := range keys {
			if keys[i] != archive.SHA256 {
				t.Fatalf("第 %d 次幂等键 = %q，期望归档 SHA256", i+1, keys[i])
			}
			if auths[i] != "Bearer tok-test" {
				t.Fatalf("第 %d 次 Authorization = %q", i+1, auths[i])
			}
		}
	})
}

// TestSkillUploadRetryHangingRequestBounded 验证请求挂起并命中 30s 客户端超时时，
// 总耗时被整轮预算限制在远小于旧实现 278.25s 的范围内。
func TestSkillUploadRetryHangingRequestBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt := &fakeUploadTransport{hang: true}
		app := newUploadRetryTestApp()
		uploader := newFakeUploader(app, rt)

		start := time.Now()
		_, err := app.uploadSkillArchiveWithRetry(context.Background(), uploader, testUploadArchive())
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("挂起请求超时后应返回错误")
		}
		if elapsed <= 0 || elapsed > skillUploadRoundBudget+time.Second {
			t.Fatalf("挂起请求总耗时 = %s，期望 <= 预算 %s", elapsed, skillUploadRoundBudget)
		}
		if elapsed >= 278*time.Second/4 {
			t.Fatalf("总耗时 %s 仍然过长", elapsed)
		}
		if got := rt.callCount(); got < 1 || got > skillUploadMaxAttempts {
			t.Fatalf("PUT 次数 = %d，超出重试上界", got)
		}
	})
}

// TestSkillUploadRetryTerminalStatuses 验证 400/401/413 不重试，201/204 成功语义不变。
func TestSkillUploadRetryTerminalStatuses(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		wantExists bool
		wantErr    error
		wantAnyErr bool
	}{
		{name: "400", status: http.StatusBadRequest, wantErr: inventory.ErrPermanent, wantAnyErr: true},
		{name: "401", status: http.StatusUnauthorized, wantErr: inventory.ErrUnauthorized, wantAnyErr: true},
		{name: "413", status: http.StatusRequestEntityTooLarge, wantErr: inventory.ErrTooLarge, wantAnyErr: true},
		{name: "201", status: http.StatusCreated, wantExists: false},
		{name: "204", status: http.StatusNoContent, wantExists: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rt := &fakeUploadTransport{status: tc.status, body: "response"}
				app := newUploadRetryTestApp()
				uploader := newFakeUploader(app, rt)
				archive := testUploadArchive()

				exists, err := app.uploadSkillArchiveWithRetry(context.Background(), uploader, archive)
				if got := rt.callCount(); got != 1 {
					t.Fatalf("状态 %d 应只请求 1 次，实际 %d", tc.status, got)
				}
				if tc.wantAnyErr {
					if err == nil {
						t.Fatalf("状态 %d 应返回错误", tc.status)
					}
					if !errors.Is(err, tc.wantErr) {
						t.Fatalf("状态 %d 错误 = %v，期望包含 %v", tc.status, err, tc.wantErr)
					}
					if exists {
						t.Fatalf("状态 %d 失败时 exists 应为 false", tc.status)
					}
				} else if err != nil {
					t.Fatalf("状态 %d 不应返回错误: %v", tc.status, err)
				}
				if exists != tc.wantExists {
					t.Fatalf("状态 %d exists = %v，期望 %v", tc.status, exists, tc.wantExists)
				}
				keys, _ := rt.headers()
				if len(keys) != 1 || keys[0] != archive.SHA256 {
					t.Fatalf("状态 %d 幂等键 = %v", tc.status, keys)
				}
			})
		})
	}
}

// TestSkillUploadRoundBudgetCapsMultipleSkills 验证同一轮发现中 4 个挂起 Skill
// 不会逐个数分钟累积，剩余项保持待上传状态且不写成功缓存。
func TestSkillUploadRoundBudgetCapsMultipleSkills(t *testing.T) {
	root := t.TempDir()
	assets := make([]inventory.Asset, 0, 4)
	for i := 0; i < 4; i++ {
		dir := filepath.Join(root, "skills", fmt.Sprintf("s%d", i))
		md := writeSkillFile(t, dir, "SKILL.md", []byte(fmt.Sprintf("---\nname: s%d\n---\n", i)))
		assets = append(assets, inventory.Asset{
			AssetID:      fmt.Sprintf("skill-%d", i),
			AssetType:    inventory.AssetSkill,
			SourcePath:   md,
			ContentState: "pending_upload",
		})
	}
	cache, err := loadSkillUploadCache(filepath.Join(root, "cache.json"), 64)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		rt := &fakeUploadTransport{hang: true}
		app := newUploadRetryTestApp()
		uploader := newFakeUploader(app, rt)

		start := time.Now()
		uploaded := app.uploadSkillArchivesCached(context.Background(), assets, uploader, cache)
		elapsed := time.Since(start)
		if uploaded != 0 {
			t.Fatalf("全部失败时 uploaded = %d，期望 0", uploaded)
		}
		if elapsed > skillUploadRoundBudget+time.Second {
			t.Fatalf("4 个 Skill 失败总耗时 = %s，期望受整轮预算 %s 限制", elapsed, skillUploadRoundBudget)
		}
		if got := rt.callCount(); got < 1 || got > skillUploadMaxAttempts {
			t.Fatalf("跨 Skill PUT 次数 = %d，期望被整轮预算截断", got)
		}
		for i := range assets {
			if assets[i].ContentState != "pending_upload" {
				t.Fatalf("Skill %d 失败后状态 = %q，应保持待上传", i, assets[i].ContentState)
			}
			if assets[i].ContentHash != "" {
				t.Fatalf("Skill %d 失败后 ContentHash 不应被写入: %q", i, assets[i].ContentHash)
			}
			fingerprint, err := skillDirFingerprint(filepath.Dir(assets[i].SourcePath))
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := cache.Lookup(skillAssetCacheKey(assets[i]), fingerprint); ok {
				t.Fatalf("Skill %d 失败不应写入上传成功缓存", i)
			}
		}
	})
}

// TestSkillUploadRetryContextCancelDuringRequest 验证请求挂起时取消上下文会立即
// 中止上传且不再重试。
func TestSkillUploadRetryContextCancelDuringRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt := &fakeUploadTransport{hang: true, started: make(chan struct{})}
		app := newUploadRetryTestApp()
		uploader := newFakeUploader(app, rt)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := app.uploadSkillArchiveWithRetry(ctx, uploader, testUploadArchive())
			done <- err
		}()
		<-rt.started
		cancel()
		err := <-done
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消后错误 = %v，期望 context.Canceled", err)
		}
		if got := rt.callCount(); got != 1 {
			t.Fatalf("取消后 PUT 次数 = %d，期望 1", got)
		}
	})
}

// TestSkillUploadRetryTransient4xx 验证 408/425/429 会被 app 层重试而不是当成
// 永久失败，最终成功返回。
func TestSkillUploadRetryTransient4xx(t *testing.T) {
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rt := &fakeUploadTransport{statuses: []int{status, http.StatusCreated}, body: "retry"}
				app := newUploadRetryTestApp()
				uploader := newFakeUploader(app, rt)
				exists, err := app.uploadSkillArchiveWithRetry(context.Background(), uploader, testUploadArchive())
				if err != nil {
					t.Fatalf("状态 %d 应重试后成功: %v", status, err)
				}
				if exists {
					t.Fatal("201 应返回 exists=false")
				}
				if got := rt.callCount(); got != 2 {
					t.Fatalf("状态 %d PUT 次数 = %d，期望 2", status, got)
				}
			})
		})
	}
}

// TestSkillUploadRetry429HonorsRetryAfter 验证 app 层退避尊重 429 的 Retry-After。
func TestSkillUploadRetry429HonorsRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rt := &fakeUploadTransport{
			statuses:   []int{http.StatusTooManyRequests, http.StatusNoContent},
			retryAfter: "7",
			body:       "slow down",
		}
		app := newUploadRetryTestApp()
		uploader := newFakeUploader(app, rt)
		start := time.Now()
		exists, err := app.uploadSkillArchiveWithRetry(context.Background(), uploader, testUploadArchive())
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("Retry-After 后应成功: %v", err)
		}
		if !exists {
			t.Fatal("204 应返回 exists=true")
		}
		if got := rt.callCount(); got != 2 {
			t.Fatalf("PUT 次数 = %d，期望 2", got)
		}
		if elapsed < 7*time.Second {
			t.Fatalf("应至少等待 Retry-After=7s，实际 %s", elapsed)
		}
	})
}

// TestSkillUploadSlowArchiveDoesNotExhaustBudget 验证慢归档不消耗上传回合预算，
// 归档完成后的 PUT 不会被跳过。
func TestSkillUploadSlowArchiveDoesNotExhaustBudget(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, "skills", "slow-archive")
	md := writeSkillFile(t, skillDir, "SKILL.md", []byte("---\nname: slow-archive\n---\n"))
	assets := []inventory.Asset{{
		AssetID: "skill-slow-archive", AssetType: inventory.AssetSkill,
		SourcePath: md, ContentState: "pending_upload",
	}}
	origArchive := skillUploadArchive
	t.Cleanup(func() { skillUploadArchive = origArchive })
	skillUploadArchive = func(dir string) (inventory.SkillArchive, error) {
		archive, err := origArchive(dir)
		if err != nil {
			return archive, err
		}
		time.Sleep(skillUploadRoundBudget + 10*time.Second)
		return archive, nil
	}
	cache, err := loadSkillUploadCache(filepath.Join(root, "cache.json"), 64)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		up := &countingUploader{}
		app := newUploadRetryTestApp()
		start := time.Now()
		uploaded := app.uploadSkillArchivesCached(context.Background(), assets, up, cache)
		elapsed := time.Since(start)
		if uploaded != 1 || up.calls != 1 {
			t.Fatalf("慢归档后仍应上传: uploaded=%d calls=%d", uploaded, up.calls)
		}
		if elapsed < skillUploadRoundBudget {
			t.Fatalf("测试应模拟慢归档，实际耗时 %s", elapsed)
		}
		if assets[0].ContentState != "uploaded" {
			t.Fatalf("状态 = %q，期望 uploaded", assets[0].ContentState)
		}
	})
}

// TestSkillUploadSlowFingerprintDoesNotExhaustBudget 验证候选指纹计算耗时不计入
// 上传预算，慢盘不会导致所有 PUT 被跳过。
func TestSkillUploadSlowFingerprintDoesNotExhaustBudget(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, "skills", "slow-fingerprint")
	md := writeSkillFile(t, skillDir, "SKILL.md", []byte("---\nname: slow-fingerprint\n---\n"))
	assets := []inventory.Asset{{
		AssetID: "skill-slow-fingerprint", AssetType: inventory.AssetSkill,
		SourcePath: md, ContentState: "pending_upload",
	}}
	origFingerprint := skillUploadFingerprint
	t.Cleanup(func() { skillUploadFingerprint = origFingerprint })
	skillUploadFingerprint = func(dir string) (string, error) {
		fingerprint, err := origFingerprint(dir)
		if err != nil {
			return fingerprint, err
		}
		time.Sleep(skillUploadRoundBudget + 10*time.Second)
		return fingerprint, nil
	}
	cache, err := loadSkillUploadCache(filepath.Join(root, "cache.json"), 64)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		up := &countingUploader{}
		app := newUploadRetryTestApp()
		start := time.Now()
		uploaded := app.uploadSkillArchivesCached(context.Background(), assets, up, cache)
		elapsed := time.Since(start)
		if uploaded != 1 || up.calls != 1 {
			t.Fatalf("慢指纹后仍应上传: uploaded=%d calls=%d", uploaded, up.calls)
		}
		if elapsed < skillUploadRoundBudget {
			t.Fatalf("测试应模拟慢指纹，实际耗时 %s", elapsed)
		}
		if assets[0].ContentState != "uploaded" {
			t.Fatalf("状态 = %q，期望 uploaded", assets[0].ContentState)
		}
	})
}
