package jobs

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

type testAuditSigner struct {
	priv ed25519.PrivateKey
}

func newTestAuditSigner(t *testing.T) testAuditSigner {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成测试签名密钥: %v", err)
	}
	return testAuditSigner{priv: priv}
}

func (s testAuditSigner) Sign(data []byte) []byte { return ed25519.Sign(s.priv, data) }
func (s testAuditSigner) KeyID() string {
	return audit.KeyIDForPublicKey(s.priv.Public().(ed25519.PublicKey))
}
func (s testAuditSigner) PublicKey() ed25519.PublicKey {
	return s.priv.Public().(ed25519.PublicKey)
}

type fakeExportStore struct {
	job       audit.ExportJob
	claimOK   bool
	claimErr  error
	claimNow  time.Time
	entries   []audit.Entry
	listErr   error
	listCalls int

	completed   bool
	completeErr error
	attempt     int
	path        string
	digest      string
	signature   string
	sigPath     string
	keyID       string
	records     int64

	retried  bool
	retryAt  time.Time
	retryMsg string
	failed   bool
	failMsg  string
}

func (f *fakeExportStore) ClaimAuditExportJob(_ context.Context, now time.Time, _ time.Duration) (audit.ExportJob, bool, error) {
	f.claimNow = now
	if f.claimErr != nil {
		return audit.ExportJob{}, false, f.claimErr
	}
	if !f.claimOK {
		return audit.ExportJob{}, false, nil
	}
	f.claimOK = false
	return f.job, true, nil
}

func (f *fakeExportStore) ListAuditEvents(_ context.Context, _ string, filter audit.ListFilter) ([]audit.Entry, string, error) {
	f.listCalls++
	if f.listErr != nil {
		return nil, "", f.listErr
	}
	if filter.Cursor != "" {
		return nil, "", nil
	}
	return f.entries, "", nil
}

func (f *fakeExportStore) CompleteAuditExportJob(_ context.Context, _ string, attempt int,
	artifactPath, sha256Hex, signature, signaturePath, keyID string, recordCount int64, _ time.Time) error {
	f.completed = true
	f.attempt = attempt
	f.path = artifactPath
	f.digest = sha256Hex
	f.signature = signature
	f.sigPath = signaturePath
	f.keyID = keyID
	f.records = recordCount
	return f.completeErr
}

func (f *fakeExportStore) RetryAuditExportJob(_ context.Context, _ string, _ int, message string, retryAt time.Time) error {
	f.retried = true
	f.retryMsg = message
	f.retryAt = retryAt
	return nil
}

func (f *fakeExportStore) FailAuditExportJob(_ context.Context, _ string, _ int, message string, _ time.Time) error {
	f.failed = true
	f.failMsg = message
	return nil
}

func exportTestJob() audit.ExportJob {
	return audit.ExportJob{
		ID:          "11111111-1111-4111-8111-111111111111",
		OrgID:       "00000000-0000-4000-8000-000000000001",
		Status:      audit.ExportJobPending,
		Format:      "jsonl",
		Filter:      map[string]any{"action": "endpoint"},
		Attempts:    2,
		RequestedBy: "user-1",
	}
}

func TestAuditExportWorkerWritesSignedJSONL(t *testing.T) {
	signer := newTestAuditSigner(t)
	dir := t.TempDir()
	store := &fakeExportStore{
		claimOK: true,
		job:     exportTestJob(),
		entries: []audit.Entry{
			{ID: "e1", Seq: 1, Action: "endpoint.disable", Hash: "h1", ChainID: "default"},
			{ID: "e2", Seq: 2, Action: "endpoint.enable", PrevHash: "h1", Hash: "h2", ChainID: "default"},
		},
	}
	w := NewAuditExportWorker(nil, store, signer, dir, time.Minute).
		WithClock(func() time.Time { return time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC) })

	processed, err := w.ProcessOnce(context.Background())
	if err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	if !processed {
		t.Fatal("应领取一个任务")
	}
	if !store.completed || store.attempt != 2 || store.records != 2 {
		t.Fatalf("完成回调 = completed:%v attempt:%d records:%d", store.completed, store.attempt, store.records)
	}
	if !strings.HasSuffix(store.path, store.job.ID+".jsonl") {
		t.Fatalf("产物路径 = %q", store.path)
	}
	raw, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatalf("读取导出文件: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("JSONL 行数 = %d", len(lines))
	}
	var first audit.Entry
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil || first.Seq != 1 {
		t.Fatalf("首行不是账本事件: %v %s", err, lines[0])
	}
	sum := sha256.Sum256(raw)
	if store.digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("摘要 = %q，期望 %q", store.digest, hex.EncodeToString(sum[:]))
	}
	if store.keyID != signer.KeyID() {
		t.Fatalf("key_id = %q", store.keyID)
	}
	sigRaw, err := os.ReadFile(store.sigPath)
	if err != nil {
		t.Fatalf("读取签名文件: %v", err)
	}
	sig, err := hex.DecodeString(strings.TrimSpace(string(sigRaw)))
	if err != nil {
		t.Fatalf("签名文件不是十六进制: %v", err)
	}
	if !ed25519.Verify(signer.PublicKey(), sum[:], sig) {
		t.Fatal("签名文件未覆盖 SHA-256 摘要")
	}
}

func TestAuditExportWorkerRetriesThenFails(t *testing.T) {
	signer := newTestAuditSigner(t)
	now := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	store := &fakeExportStore{
		claimOK: true,
		job:     exportTestJob(),
		listErr: errors.New("数据库暂时不可用"),
	}
	w := NewAuditExportWorker(nil, store, signer, t.TempDir(), time.Minute).
		WithClock(func() time.Time { return now })

	if _, err := w.ProcessOnce(context.Background()); err == nil {
		t.Fatal("导出失败应返回错误")
	}
	if !store.retried || store.failed {
		t.Fatalf("首次失败应进入重试，retried=%v failed=%v", store.retried, store.failed)
	}
	if store.retryAt != now.Add(2*time.Minute) {
		t.Fatalf("attempt 2 的退避 = %v，期望 2m", store.retryAt.Sub(now))
	}

	terminal := exportTestJob()
	terminal.Attempts = auditExportMaxAttempts
	store2 := &fakeExportStore{
		claimOK: true,
		job:     terminal,
		listErr: errors.New("仍然失败"),
	}
	w2 := NewAuditExportWorker(nil, store2, signer, t.TempDir(), time.Minute).
		WithClock(func() time.Time { return now })
	if _, err := w2.ProcessOnce(context.Background()); err == nil {
		t.Fatal("终态失败应返回错误")
	}
	if !store2.failed || store2.retried {
		t.Fatalf("达到上限应终态失败，retried=%v failed=%v", store2.retried, store2.failed)
	}
}

func TestAuditExportWorkerNoJobAndNoSigner(t *testing.T) {
	store := &fakeExportStore{}
	w := NewAuditExportWorker(nil, store, newTestAuditSigner(t), t.TempDir(), time.Minute)
	processed, err := w.ProcessOnce(context.Background())
	if err != nil || processed {
		t.Fatalf("无任务时应返回 false,nil，实际 %v,%v", processed, err)
	}

	none := NewAuditExportWorker(nil, store, nil, t.TempDir(), time.Minute)
	if _, err := none.ProcessOnce(context.Background()); err == nil {
		t.Fatal("没有签名器时必须拒绝导出")
	}
}

func TestAuditListFilterFromMap(t *testing.T) {
	filter, err := auditListFilterFromMap(map[string]any{
		"action":   " endpoint ",
		"from_seq": float64(3),
		"to_seq":   float64(9),
		"since":    "2026-11-01T00:00:00Z",
		"until":    "2026-11-02T00:00:00Z",
		"outcome":  "succeeded",
	})
	if err != nil {
		t.Fatalf("解析过滤条件: %v", err)
	}
	if filter.Action != "endpoint" || filter.FromSeq != 3 || filter.ToSeq != 9 ||
		filter.Outcome != "succeeded" || filter.Since == nil || filter.Until == nil {
		t.Fatalf("过滤条件 = %+v", filter)
	}

	for _, values := range []map[string]any{
		{"from_seq": float64(-1)},
		{"from_seq": 1.5},
		{"since": "yesterday"},
		{"since": "2026-11-02T00:00:00Z", "until": "2026-11-01T00:00:00Z"},
		{"from_seq": float64(5), "to_seq": float64(2)},
	} {
		if _, err := auditListFilterFromMap(values); err == nil {
			t.Errorf("%+v 应被拒绝", values)
		}
	}
}
