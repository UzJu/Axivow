package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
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
	"github.com/UzJu/Axivow/agent/internal/update"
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

// signUpgradeOfferV3 按共享 v3 契约签名，绑定 installation/endpoint ID。
func signUpgradeOfferV3(t *testing.T, priv ed25519.PrivateKey, o *agentv1.UpgradeOffer, installationID, endpointID string) {
	t.Helper()
	payload := fmt.Sprintf("axivow-upgrade-v3\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%t\n%s\n%s",
		o.Version, o.Os, o.Architecture, o.ArtifactSha256, o.DeadlineUnixNano,
		o.JobId, o.MinSourceVersion, o.RolloutId, o.Rollback, installationID, endpointID)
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

// TestHandleUpgradeOfferVerifiesV3Binding 锁定消费端：控制面按 v3 载荷签名
// 时，Agent 必须用本地 installation/endpoint ID 重算才能通过验签。
func TestHandleUpgradeOfferVerifiesV3Binding(t *testing.T) {
	app, priv, _, downloads := newUpgradeTestApp(t)
	app.installationID = "inst-1"
	app.endpointID = "ep-1"
	offer := &agentv1.UpgradeOffer{
		JobId: "job-v3", Version: "0.5.0",
		Os: runtime.GOOS, Architecture: runtime.GOARCH,
		ArtifactSha256:   upgradeTestDigest,
		DeadlineUnixNano: time.Now().Add(time.Hour).UnixNano(),
		RolloutId:        "ro-1",
	}
	signUpgradeOfferV3(t, priv, offer, "inst-1", "ep-1")
	// 验签通过后进入下载；测试服务器故意返回 500，用下载失败证明没有在验签阶段拒绝。
	res := app.handleUpgradeOffer(context.Background(), offer)
	if res.Reason == update.ReasonSignatureInvalid {
		t.Fatalf("匹配本机身份的 v3 offer 不应验签失败: %v", res.Reason)
	}
	if n := downloads.Load(); n != 1 {
		t.Fatalf("v3 验签通过后应尝试下载，实际 %d 次", n)
	}

	// 绑定到其他端点的 v3 offer 必须拒绝，且不得下载。
	downloads.Store(0)
	other := &agentv1.UpgradeOffer{
		JobId: "job-v3-other", Version: offer.Version,
		Os: offer.Os, Architecture: offer.Architecture,
		ArtifactSha256:   offer.ArtifactSha256,
		DeadlineUnixNano: offer.DeadlineUnixNano,
		RolloutId:        offer.RolloutId,
	}
	signUpgradeOfferV3(t, priv, other, "inst-1", "ep-2")
	res = app.handleUpgradeOffer(context.Background(), other)
	if res.Reason != update.ReasonSignatureInvalid {
		t.Fatalf("端点不匹配的 v3 offer 应验签失败，得到 %q", res.Reason)
	}
	if n := downloads.Load(); n != 0 {
		t.Fatalf("v3 验签失败后不得下载，实际 %d 次", n)
	}
}

func TestPendingUpgradeResultMapsFailure(t *testing.T) {
	cases := []struct {
		name     string
		pr       update.PendingResult
		want     agentv1.UpgradeOutcome
		reason   string
		wantSend bool
	}{
		{
			name: "success", wantSend: true,
			pr:   update.PendingResult{Status: update.PendingStatusSuccess, JobID: "j"},
			want: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED,
		},
		{
			name: "plain rollback", wantSend: true,
			pr:   update.PendingResult{Status: update.PendingStatusRolledBack, JobID: "j", RestoredVersion: "0.1.0"},
			want: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK,
		},
		{
			name: "failed pending", wantSend: true,
			pr: update.PendingResult{Status: update.PendingStatusRolledBack, JobID: "j",
				FailureCode: "health_check_failed"},
			want:   agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
			reason: "health_check_failed",
		},
		{
			name: "unknown status", wantSend: false,
			pr: update.PendingResult{Status: "other"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, ok := pendingUpgradeResult(tc.pr)
			if ok != tc.wantSend {
				t.Fatalf("send = %v，期望 %v", ok, tc.wantSend)
			}
			if !ok {
				return
			}
			if res.Outcome != tc.want {
				t.Fatalf("Outcome = %v，期望 %v", res.Outcome, tc.want)
			}
			if tc.reason != "" && res.Reason != tc.reason {
				t.Fatalf("Reason = %q，期望 %q", res.Reason, tc.reason)
			}
		})
	}
}

// TestReadinessTimeoutRestoresPrevious 锁定就绪超时行为：恢复旧二进制、写失败
// 标记并停止进程，让服务管理器拉起旧版本。
func TestReadinessTimeoutRestoresPrevious(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	if err := os.WriteFile(exe, []byte("new-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".previous", []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	pending := update.Pending{JobID: "job-1", Version: "0.2.0", PreviousVersion: "0.1.0", CreatedAt: time.Now().UTC()}
	data, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe+".pending", data, 0o600); err != nil {
		t.Fatal(err)
	}
	stopped := false
	app := &App{logger: slog.Default(), version: "0.2.0", stop: func() { stopped = true }}
	app.handleUpgradeReadinessTimeout(update.NewInstaller(exe), "0.2.0")

	if !stopped {
		t.Fatal("就绪超时应停止候选进程")
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != "old-binary" {
		t.Fatalf("ExePath 未恢复旧版本: %q, %v", got, err)
	}
	if _, err := os.Stat(exe + ".pending"); !os.IsNotExist(err) {
		t.Fatalf("pending 应已删除: %v", err)
	}
	if _, err := os.Stat(exe + ".rolled-back"); err != nil {
		t.Fatalf("失败标记未写入: %v", err)
	}
}
