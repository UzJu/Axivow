package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const upgradeTestDigest = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

func newKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

// writePlatformPublicKey 把 Ed25519 公钥按 enrollment 下发的 PEM 格式写入身份目录。
func writePlatformPublicKey(t *testing.T, dir string, pub ed25519.PublicKey) {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	block := &pem.Block{Type: "PUBLIC KEY", Bytes: der}
	if err := os.WriteFile(filepath.Join(dir, "policy_public_key.pem"), pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
}

// signUpgradeOfferV2 按共享契约构造 v2 载荷并签名；这里重复实现行格式，
// 用于从消费端锁定与 update.offerPayloadV2 的一致性。
func signUpgradeOfferV2(t *testing.T, priv ed25519.PrivateKey, o *agentv1.UpgradeOffer) {
	t.Helper()
	payload := fmt.Sprintf("axivow-upgrade-v2\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%t",
		o.Version, o.Os, o.Architecture, o.ArtifactSha256, o.DeadlineUnixNano,
		o.JobId, o.MinSourceVersion, o.RolloutId, o.Rollback)
	o.Signature = ed25519.Sign(priv, []byte(payload))
}

func newUpgradeTestApp(t *testing.T) (*App, ed25519.PrivateKey, *httptest.Server, *atomic.Int32) {
	t.Helper()
	dir := t.TempDir()
	pub, priv := newKeyPair(t)
	writePlatformPublicKey(t, dir, pub)
	var downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		http.Error(w, "不应到达下载", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	cfg := config.Config{}
	cfg.State.IdentityDir = dir
	cfg.Backend.Endpoint = srv.URL
	return &App{logger: slog.Default(), version: "0.4.0", config: cfg}, priv, srv, &downloads
}

func TestHandleUpgradeOfferRejectsBelowMinSourceVersionWithoutDownload(t *testing.T) {
	app, priv, _, downloads := newUpgradeTestApp(t)
	offer := &agentv1.UpgradeOffer{
		JobId: "job-1", Version: "0.5.0",
		Os: runtime.GOOS, Architecture: runtime.GOARCH,
		ArtifactSha256:   upgradeTestDigest,
		DeadlineUnixNano: time.Now().Add(time.Hour).UnixNano(),
		MinSourceVersion: "0.5.0",
		RolloutId:        "rollout-1",
	}
	signUpgradeOfferV2(t, priv, offer)

	res := app.handleUpgradeOffer(context.Background(), offer)
	if res.Outcome != agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED {
		t.Fatalf("Outcome = %v，期望 FAILED", res.Outcome)
	}
	if res.Stage != agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING {
		t.Fatalf("Stage = %v，期望 VERIFYING", res.Stage)
	}
	if res.Reason != "below_min_source_version" {
		t.Fatalf("Reason = %q，期望 below_min_source_version", res.Reason)
	}
	if n := downloads.Load(); n != 0 {
		t.Fatalf("最低来源版本不满足时不得下载，实际请求 %d 次", n)
	}
}

func TestHandleUpgradeOfferRejectsDowngradeWithoutDownload(t *testing.T) {
	app, priv, _, downloads := newUpgradeTestApp(t)
	offer := &agentv1.UpgradeOffer{
		JobId: "job-2", Version: "0.3.0",
		Os: runtime.GOOS, Architecture: runtime.GOARCH,
		ArtifactSha256:   upgradeTestDigest,
		DeadlineUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signUpgradeOfferV2(t, priv, offer) // 无 v2 字段；v2 载荷签名同样被新 Agent 接受

	res := app.handleUpgradeOffer(context.Background(), offer)
	if res.Stage != agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING || res.Reason != "downgrade_rejected" {
		t.Fatalf("普通 offer 降级应 failed(verifying)/downgrade_rejected，得到 stage=%v reason=%q", res.Stage, res.Reason)
	}
	if n := downloads.Load(); n != 0 {
		t.Fatalf("降级拒绝时不得下载，实际请求 %d 次", n)
	}
}
