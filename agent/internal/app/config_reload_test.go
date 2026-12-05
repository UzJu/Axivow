package app

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

// writeReloadConfig writes a minimal valid Agent config whose only variable is
// runtime.egress.verified.
func writeReloadConfig(t *testing.T, path string, verified bool) {
	t.Helper()
	dir := filepath.Dir(path)
	body := fmt.Sprintf(`backend:
  endpoint: "http://127.0.0.1:8000"
  grpc_addr: "127.0.0.1:9443"
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
runtime:
  egress:
    verified: %t
`, filepath.Join(dir, "identity"), filepath.Join(dir, "policy-cache.json"), filepath.Join(dir, "events.jsonl"), verified)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestReloadEgressConfigAppliesVerifiedWithoutRestart 验证修改配置文件后
// runtime.egress.verified 立即生效，且非法文件不会覆盖当前运行值。
func TestReloadEgressConfigAppliesVerifiedWithoutRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.yaml")
	writeReloadConfig(t, path, false)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("加载初始配置: %v", err)
	}
	app := &App{
		logger:     slog.New(slog.DiscardHandler),
		config:     cfg,
		configPath: path,
	}
	app.egressVerified.Store(cfg.Runtime.Egress.VerifiedEnabled())

	writeReloadConfig(t, path, true)
	app.reloadEgressConfig()
	if !app.egressVerified.Load() {
		t.Fatal("runtime.egress.verified=true 未热加载")
	}

	// 非法配置必须保留当前值，不能把服务带进未验证状态。
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.reloadEgressConfig()
	if !app.egressVerified.Load() {
		t.Fatal("非法配置覆盖了已验证的运行值")
	}
}

// TestModelEgressCapabilityTracksHotReload 验证能力状态跟随热加载值变化。
func TestModelEgressCapabilityTracksHotReload(t *testing.T) {
	if !platformegress.Supported() {
		t.Skip("当前平台没有系统出口规则实现")
	}
	app := &App{logger: slog.New(slog.DiscardHandler), version: "test"}
	app.egressVerified.Store(true)
	if got := app.modelEgressCapability().State; got != adapter.CapabilitySupported {
		t.Fatalf("verified=true 时能力状态 = %q，期望 supported", got)
	}
	app.egressVerified.Store(false)
	if got := app.modelEgressCapability().State; got != adapter.CapabilityPendingReview {
		t.Fatalf("verified=false 时能力状态 = %q，期望 pending_review", got)
	}
}
