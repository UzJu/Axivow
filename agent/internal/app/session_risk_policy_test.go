package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// sessionRiskHelperMaxAge mirrors helper.sessionRiskMaxAge; the daemon cadence
// must keep every written cache file fresher than this bound.
const sessionRiskHelperMaxAge = 30 * time.Second

func sessionRiskTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type sessionRiskFakeTransport struct {
	mu       sync.Mutex
	calls    int
	lastAuth string
	lastPath string
}

func (f *sessionRiskFakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.lastAuth = req.Header.Get("Authorization")
	f.lastPath = req.URL.Path
	f.mu.Unlock()
	body := fmt.Sprintf(`{"sessions":[{"native_session_id":"s1","risk_score":%d,"verdict":"malicious","control_point":"PreToolUse","rule_id":"r1","updated_at":"2026-01-01T00:00:00Z"}]}`, n)
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func (f *sessionRiskFakeTransport) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *sessionRiskFakeTransport) auth() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastAuth
}

func (f *sessionRiskFakeTransport) path() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastPath
}

func sessionRiskTestPolicyYAML(enabled, shadow bool, threshold float64) []byte {
	return []byte(fmt.Sprintf(`apiVersion: axivow/v1
kind: RuntimePolicyBundle
metadata:
  name: session-risk-test
spec:
  runtime:
    version: rev-1
    mode: observe
    judgment:
      sync:
        enabled: %t
        timeout_ms: 2000
        risk_block_threshold: %g
        shadow: %t
  sensitive:
    version: rev-1
    mode: observe
`, enabled, threshold, shadow))
}

func sessionRiskTestBundle(t *testing.T, enabled, shadow bool, threshold float64, expiresAt int64) agentruntime.PolicyBundle {
	t.Helper()
	bundle, err := agentruntime.ParsePolicyBundle(sessionRiskTestPolicyYAML(enabled, shadow, threshold), "rev-test", expiresAt)
	if err != nil {
		t.Fatalf("解析测试策略失败: %v", err)
	}
	return bundle
}

func newSessionRiskTestApp(endpoint, identityDir, cachePath string, transport http.RoundTripper) *App {
	return &App{
		logger: sessionRiskTestLogger(),
		config: config.Config{
			Backend: config.BackendConfig{Endpoint: endpoint},
			State: config.StateConfig{
				IdentityDir:     identityDir,
				PolicyCacheFile: cachePath,
			},
		},
		sessionRiskTransport: transport,
	}
}

func readSessionRiskTestCache(t *testing.T, path string) sessionRiskCacheFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取会话风险缓存失败: %v", err)
	}
	var cache sessionRiskCacheFile
	if err := json.Unmarshal(data, &cache); err != nil {
		t.Fatalf("会话风险缓存不是有效 JSON: %v", err)
	}
	return cache
}

func sessionRiskCacheRaw(t *testing.T, path string) ([]byte, bool) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false
	}
	if err != nil {
		t.Fatalf("读取会话风险缓存失败: %v", err)
	}
	return data, true
}

func TestSessionRiskPollerSkipsRequestsWithoutEffectivePolicy(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, cachePath string)
	}{
		{name: "no cache", setup: func(*testing.T, string) {}},
		{
			name: "default threshold zero",
			setup: func(t *testing.T, cachePath string) {
				t.Helper()
				if err := agentruntime.SavePolicyBundle(cachePath, sessionRiskTestBundle(t, true, false, 0, 0)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "shadow enabled",
			setup: func(t *testing.T, cachePath string) {
				t.Helper()
				if err := agentruntime.SavePolicyBundle(cachePath, sessionRiskTestBundle(t, true, true, 70, 0)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "corrupt cache",
			setup: func(t *testing.T, cachePath string) {
				t.Helper()
				if err := os.WriteFile(cachePath, []byte("{not-json"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "expired cache",
			setup: func(t *testing.T, cachePath string) {
				t.Helper()
				expired := time.Now().Add(-time.Minute).UnixNano()
				if err := agentruntime.SavePolicyBundle(cachePath, sessionRiskTestBundle(t, true, false, 70, expired)); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				dir := t.TempDir()
				cachePath := filepath.Join(dir, "policy.json")
				tc.setup(t, cachePath)
				riskPath := filepath.Join(dir, sessionRiskCacheName)
				fake := &sessionRiskFakeTransport{}
				a := newSessionRiskTestApp("https://cp.test", dir, cachePath, fake)
				ctx, cancel := context.WithCancel(context.Background())
				defer func() {
					cancel()
					synctest.Wait()
				}()
				a.startSessionRiskPoller(ctx, func() string { return "tok" })
				synctest.Wait()

				time.Sleep(60 * time.Second)
				synctest.Wait()

				if got := fake.callCount(); got != 0 {
					t.Fatalf("无有效风险阈值策略时 60s 内 GET 次数 = %d，期望 0", got)
				}
				if _, ok := sessionRiskCacheRaw(t, riskPath); ok {
					t.Fatal("无有效风险阈值策略时不得写会话风险缓存")
				}
			})
		})
	}
}

func TestSessionRiskPollerPollsAsyncJudgmentThreshold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		cachePath := filepath.Join(dir, "policy.json")
		expires := time.Now().Add(time.Hour).UnixNano()
		// Sync.Enabled=false models async-only adjudication with a risk threshold.
		bundle := sessionRiskTestBundle(t, false, false, 70, expires)
		if err := agentruntime.SavePolicyBundle(cachePath, bundle); err != nil {
			t.Fatal(err)
		}
		riskPath := filepath.Join(dir, sessionRiskCacheName)
		fake := &sessionRiskFakeTransport{}
		a := newSessionRiskTestApp("https://cp.test/", dir, cachePath, fake)
		ctx, cancel := context.WithCancel(context.Background())
		defer func() {
			cancel()
			synctest.Wait()
		}()

		var token atomic.Value
		token.Store("tok-1")
		a.startSessionRiskPoller(ctx, func() string { return token.Load().(string) })
		synctest.Wait()

		if got := fake.callCount(); got != 1 {
			t.Fatalf("启用后应立即刷新一次，GET 次数 = %d", got)
		}
		if got := fake.path(); got != "/api/v1/agent/session-risks" {
			t.Fatalf("请求路径 = %q", got)
		}
		if got := fake.auth(); got != "Bearer tok-1" {
			t.Fatalf("Authorization = %q", got)
		}
		cache := readSessionRiskTestCache(t, riskPath)
		if cache.Sessions["s1"].RiskScore != 1 {
			t.Fatalf("首次缓存内容 = %+v", cache.Sessions)
		}

		// Token rotation must be observed on the next poll.
		token.Store("tok-2")
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != 2 {
			t.Fatalf("5s 后 GET 次数 = %d，期望 2", got)
		}
		if got := fake.auth(); got != "Bearer tok-2" {
			t.Fatalf("轮换后 Authorization = %q", got)
		}
		cache = readSessionRiskTestCache(t, riskPath)
		if cache.Sessions["s1"].RiskScore != 2 {
			t.Fatalf("第二次缓存内容 = %+v", cache.Sessions)
		}

		time.Sleep(25 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != 7 {
			t.Fatalf("30s 内 GET 次数 = %d，期望 7", got)
		}
		cache = readSessionRiskTestCache(t, riskPath)
		if cache.Sessions["s1"].RiskScore != 7 {
			t.Fatalf("周期刷新后缓存内容 = %+v", cache.Sessions)
		}
		updated, err := time.Parse(time.RFC3339, cache.UpdatedAt)
		if err != nil {
			t.Fatalf("解析缓存 updated_at 失败: %v", err)
		}
		if age := time.Since(updated); age < 0 || age > sessionRiskHelperMaxAge {
			t.Fatalf("缓存年龄 = %v，必须不超过 helper 有效期 %v", age, sessionRiskHelperMaxAge)
		}
	})
}

func signSessionRiskTestPolicy(priv ed25519.PrivateKey, version string, expires int64, policyYAML []byte) []byte {
	return ed25519.Sign(priv, agentruntime.PolicySignPayload(version, expires, policyYAML))
}

func writeSessionRiskTestPublicKey(t *testing.T, dir string, pub ed25519.PublicKey) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	if err := os.WriteFile(filepath.Join(dir, "policy_public_key.pem"), pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSessionRiskApplyPolicyStartsAndStopsPolling(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		writeSessionRiskTestPublicKey(t, dir, pub)
		cachePath := filepath.Join(dir, "policy.json")
		riskPath := filepath.Join(dir, sessionRiskCacheName)
		fake := &sessionRiskFakeTransport{}
		a := newSessionRiskTestApp("https://cp.test", dir, cachePath, fake)
		ctx, cancel := context.WithCancel(context.Background())
		defer func() {
			cancel()
			synctest.Wait()
		}()
		a.startSessionRiskPoller(ctx, func() string { return "tok" })
		synctest.Wait()

		time.Sleep(10 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != 0 {
			t.Fatalf("未收到策略时 GET 次数 = %d，期望 0", got)
		}
		if _, ok := sessionRiskCacheRaw(t, riskPath); ok {
			t.Fatal("未收到策略时不得写会话风险缓存")
		}

		apply := func(version string, expires int64, enabled, shadow bool, threshold float64) {
			t.Helper()
			yaml := sessionRiskTestPolicyYAML(enabled, shadow, threshold)
			sig := signSessionRiskTestPolicy(priv, version, expires, yaml)
			if err := a.applyPolicy(context.Background(), version, expires, yaml, sig); err != nil {
				t.Fatalf("applyPolicy(%s) 失败: %v", version, err)
			}
			synctest.Wait()
		}

		expires := time.Now().Add(time.Hour).UnixNano()
		apply("rev-enable", expires, false, false, 70)
		if got := fake.callCount(); got != 1 {
			t.Fatalf("策略启用后应立即刷新，GET 次数 = %d", got)
		}
		if _, ok := sessionRiskCacheRaw(t, riskPath); !ok {
			t.Fatal("策略启用后应写入会话风险缓存")
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != 2 {
			t.Fatalf("启用后 5s GET 次数 = %d，期望 2", got)
		}
		beforeDisable, ok := sessionRiskCacheRaw(t, riskPath)
		if !ok {
			t.Fatal("缺少启用后的会话风险缓存")
		}

		apply("rev-shadow", expires, true, true, 70)
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != 2 {
			t.Fatalf("切换 shadow 后应停止请求，GET 次数 = %d", got)
		}
		afterDisable, ok := sessionRiskCacheRaw(t, riskPath)
		if !ok || string(afterDisable) != string(beforeDisable) {
			t.Fatal("停用后不得写会话风险缓存")
		}

		// A failing signature must not re-enable polling.
		badYAML := sessionRiskTestPolicyYAML(true, false, 70)
		badSig := signSessionRiskTestPolicy(priv, "rev-bad", expires, badYAML)
		badYAML = append(badYAML, []byte("# tampered\n")...)
		if err := a.applyPolicy(context.Background(), "rev-bad", expires, badYAML, badSig); err == nil {
			t.Fatal("篡改后的策略必须被拒绝")
		}
		synctest.Wait()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != 2 {
			t.Fatalf("无效策略不得启用轮询，GET 次数 = %d", got)
		}

		// Applying a valid policy again resumes polling immediately.
		apply("rev-enable-2", expires, true, false, 70)
		if got := fake.callCount(); got != 3 {
			t.Fatalf("重新启用后应立即刷新，GET 次数 = %d", got)
		}

		// Runtime expiry stops requests once the snapshot is past its expiry.
		shortExpiry := time.Now().Add(12 * time.Second).UnixNano()
		apply("rev-expiring", shortExpiry, true, false, 70)
		afterApply := fake.callCount()
		if afterApply != 4 {
			t.Fatalf("新策略快照应立即刷新，GET 次数 = %d", afterApply)
		}
		time.Sleep(15 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != afterApply+2 {
			t.Fatalf("过期前应只在 T+5s/T+10s 刷新，GET 次数 = %d，期望 %d", got, afterApply+2)
		}
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != afterApply+2 {
			t.Fatalf("策略过期后不得继续请求，GET 次数 = %d", got)
		}

		// An already-expired snapshot is rejected and leaves polling stopped.
		past := time.Now().Add(-time.Second).UnixNano()
		expiredYAML := sessionRiskTestPolicyYAML(true, false, 70)
		expiredSig := signSessionRiskTestPolicy(priv, "rev-expired", past, expiredYAML)
		if err := a.applyPolicy(context.Background(), "rev-expired", past, expiredYAML, expiredSig); err == nil {
			t.Fatal("已过期策略必须被拒绝")
		}
		synctest.Wait()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if got := fake.callCount(); got != afterApply+2 {
			t.Fatalf("拒绝过期策略后不得请求，GET 次数 = %d", got)
		}
	})
}
