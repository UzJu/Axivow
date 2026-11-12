package admin

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

var (
	reencryptOldKEK = bytes.Repeat([]byte{0x31}, 32)
	reencryptNewKEK = bytes.Repeat([]byte{0x42}, 32)
)

func newReencryptStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	pool := newGatewayTestPool(t)
	s := New(nil)
	s.SetPG(NewPG(pool))
	return s, pool
}

func sealLegacy(t *testing.T, kek, plaintext []byte) []byte {
	t.Helper()
	sealed, err := upstream.Seal(kek, plaintext)
	if err != nil {
		t.Fatalf("封存旧格式密文: %v", err)
	}
	return sealed
}

func sealV2(t *testing.T, kek, plaintext, aad []byte) []byte {
	t.Helper()
	sealed, err := upstream.SealWithAAD(kek, plaintext, aad)
	if err != nil {
		t.Fatalf("封存 v2 密文: %v", err)
	}
	return sealed
}

func mustOpenV2(t *testing.T, kek, sealed, aad, want []byte) {
	t.Helper()
	if !upstream.IsV2(sealed) {
		t.Fatal("重加密后应为 v2 格式")
	}
	got, err := upstream.OpenWithAAD(kek, sealed, aad)
	if err != nil {
		t.Fatalf("用 current KEK 与正确 AAD 解密失败: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("重加密后内容变化: got %q want %q", got, want)
	}
}

// TestReencryptLegacyReencryptsAllTables covers the three encrypted tables,
// both current- and previous-KEK legacy ciphertext, a second organization and
// already-v2 rows that must be skipped.
func TestReencryptLegacyReencryptsAllTables(t *testing.T) {
	s, pool := newReencryptStore(t)
	ctx := context.Background()

	openaiPlain := []byte("sk-legacy-org-a")
	anthropicPlain := []byte("sk-legacy-org-b")
	tracePlain := []byte(`{"request":"trace body"}`)
	requestPlain := []byte("POST /v1/chat HTTP/1.1\r\n\r\n{}")
	v2ProviderPlain := []byte("sk-already-v2")
	v2TracePlain := []byte(`{"request":"v2 body"}`)
	v2RequestPlain := []byte("already v2 request")

	openaiSealed := sealLegacy(t, reencryptOldKEK, openaiPlain)
	anthropicSealed := sealLegacy(t, reencryptNewKEK, anthropicPlain)
	traceSealed := sealLegacy(t, reencryptOldKEK, tracePlain)
	requestSealed := sealLegacy(t, reencryptOldKEK, requestPlain)
	v2ProviderSealed := sealV2(t, reencryptNewKEK, v2ProviderPlain, upstream.CredentialAAD("openai-v2"))
	base := time.Now().UTC().Truncate(time.Second)
	v2TraceSealed := sealV2(t, reencryptNewKEK, v2TracePlain, upstream.TraceContentAAD("t-v2"))
	v2RequestSealed := sealV2(t, reencryptNewKEK, v2RequestPlain, upstream.RequestLogAAD("req-v2"))

	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_provider_credentials (organization_id, provider_id, sealed) VALUES
  ($1::text::uuid, 'openai', $2),
  ($3::text::uuid, 'anthropic', $4),
  ($1::text::uuid, 'openai-v2', $5)`,
		testOrgA, openaiSealed, testOrgB, anthropicSealed, v2ProviderSealed); err != nil {
		t.Fatalf("插入凭证: %v", err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_trace_content (organization_id, trace_id, created_at, content) VALUES
  ($1::text::uuid, 't-legacy', $2, $3),
  ($1::text::uuid, 't-v2', $4, $5)`,
		testOrgA, base, traceSealed, base.Add(time.Second), v2TraceSealed); err != nil {
		t.Fatalf("插入 trace 正文: %v", err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_request_logs (organization_id, request_id, captured_at, content) VALUES
  ($1::text::uuid, 'req-legacy', $2, $3),
  ($1::text::uuid, 'req-v2', $2, $4)`,
		testOrgA, base, requestSealed, v2RequestSealed); err != nil {
		t.Fatalf("插入请求记录: %v", err)
	}

	// Current KEK is new; the old KEK is kept only for opening legacy rows.
	s.SetKEKs(reencryptNewKEK, reencryptOldKEK)
	stats, err := s.ReencryptLegacy(ctx)
	if err != nil {
		t.Fatalf("重加密失败: %v", err)
	}
	if stats.ProviderCredentials.Moved != 2 || stats.ProviderCredentials.Skipped != 1 || stats.ProviderCredentials.Failed != 0 {
		t.Fatalf("provider 统计 = %+v", stats.ProviderCredentials)
	}
	if stats.TraceContent.Moved != 1 || stats.TraceContent.Skipped != 1 || stats.TraceContent.Failed != 0 {
		t.Fatalf("trace 统计 = %+v", stats.TraceContent)
	}
	if stats.RequestLogs.Moved != 1 || stats.RequestLogs.Skipped != 1 || stats.RequestLogs.Failed != 0 {
		t.Fatalf("request log 统计 = %+v", stats.RequestLogs)
	}

	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT sealed FROM gateway_provider_credentials WHERE organization_id = $1::text::uuid AND provider_id = 'openai'`, testOrgA).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	mustOpenV2(t, reencryptNewKEK, sealed, upstream.CredentialAAD("openai"), openaiPlain)
	if _, err := upstream.OpenWithAAD(reencryptNewKEK, sealed, upstream.CredentialAAD("other")); err == nil {
		t.Fatal("重加密后的凭证应绑定 provider ID，换 AAD 必须解密失败")
	}
	if err := pool.QueryRow(ctx, `SELECT sealed FROM gateway_provider_credentials WHERE organization_id = $1::text::uuid AND provider_id = 'anthropic'`, testOrgB).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	mustOpenV2(t, reencryptNewKEK, sealed, upstream.CredentialAAD("anthropic"), anthropicPlain)

	var traceAt time.Time
	if err := pool.QueryRow(ctx, `SELECT created_at, content FROM gateway_trace_content WHERE trace_id = 't-legacy'`).Scan(&traceAt, &sealed); err != nil {
		t.Fatal(err)
	}
	mustOpenV2(t, reencryptNewKEK, sealed, upstream.TraceContentAAD("t-legacy"), tracePlain)
	if _, err := upstream.OpenWithAAD(reencryptNewKEK, sealed, upstream.TraceContentAAD("t-other")); err == nil {
		t.Fatal("重加密后的 trace 正文应绑定 trace ID，换 AAD 必须解密失败")
	}

	if err := pool.QueryRow(ctx, `SELECT content FROM gateway_request_logs WHERE request_id = 'req-legacy'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	mustOpenV2(t, reencryptNewKEK, sealed, upstream.RequestLogAAD("req-legacy"), requestPlain)
	if _, err := upstream.OpenWithAAD(reencryptNewKEK, sealed, upstream.RequestLogAAD("req-other")); err == nil {
		t.Fatal("重加密后的请求记录应绑定 request ID，换 AAD 必须解密失败")
	}

	// Idempotency: already-v2 rows are skipped and nothing moves.
	again, err := s.ReencryptLegacy(ctx)
	if err != nil {
		t.Fatalf("二次重加密失败: %v", err)
	}
	if again.Moved() != 0 || again.Failed() != 0 {
		t.Fatalf("二次重加密应全部跳过: %+v", again)
	}
	if again.ProviderCredentials.Skipped != 3 || again.TraceContent.Skipped != 2 || again.RequestLogs.Skipped != 2 {
		t.Fatalf("二次重加密跳过统计 = %+v", again)
	}
}

// TestReencryptLegacyCountsFailedRowsAndKeepsGoing verifies a corrupted row is
// counted as failed without blocking the remaining rows, and that the failure
// is reported again on a rerun.
func TestReencryptLegacyCountsFailedRowsAndKeepsGoing(t *testing.T) {
	s, pool := newReencryptStore(t)
	ctx := context.Background()

	goodPlain := []byte("sk-good")
	goodSealed := sealLegacy(t, reencryptOldKEK, goodPlain)
	broken := []byte("not-a-sealed-box")
	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_provider_credentials (organization_id, provider_id, sealed) VALUES
  ($1::text::uuid, 'good', $2),
  ($1::text::uuid, 'broken', $3)`, testOrgA, goodSealed, broken); err != nil {
		t.Fatalf("插入凭证: %v", err)
	}

	s.SetKEKs(reencryptNewKEK, reencryptOldKEK)
	stats, err := s.ReencryptLegacy(ctx)
	if err != nil {
		t.Fatalf("重加密失败: %v", err)
	}
	if stats.ProviderCredentials.Moved != 1 || stats.ProviderCredentials.Failed != 1 {
		t.Fatalf("provider 统计 = %+v", stats.ProviderCredentials)
	}
	if len(stats.FailedSamples) != 1 || !strings.Contains(stats.FailedSamples[0], "broken") {
		t.Fatalf("失败样本 = %v", stats.FailedSamples)
	}

	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT sealed FROM gateway_provider_credentials WHERE provider_id = 'good'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	mustOpenV2(t, reencryptNewKEK, sealed, upstream.CredentialAAD("good"), goodPlain)
	if err := pool.QueryRow(ctx, `SELECT sealed FROM gateway_provider_credentials WHERE provider_id = 'broken'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sealed, broken) {
		t.Fatal("失败行不得被改写")
	}

	again, err := s.ReencryptLegacy(ctx)
	if err != nil {
		t.Fatalf("二次重加密失败: %v", err)
	}
	if again.ProviderCredentials.Moved != 0 || again.ProviderCredentials.Skipped != 1 || again.ProviderCredentials.Failed != 1 {
		t.Fatalf("二次重加密 provider 统计 = %+v", again.ProviderCredentials)
	}
}

// TestReencryptLegacyRequiresCurrentKEK asserts the operation refuses to run
// without a current KEK instead of touching rows.
func TestReencryptLegacyRequiresCurrentKEK(t *testing.T) {
	s, _ := newReencryptStore(t)
	_, err := s.ReencryptLegacy(context.Background())
	if err == nil || !strings.Contains(err.Error(), "kek_file") {
		t.Fatalf("无 KEK 应返回明确错误，得到 %v", err)
	}
}

// TestRunReencryptLegacyRequiresCurrentKEKPath covers the CLI entry before any
// database connection is opened.
func TestRunReencryptLegacyRequiresCurrentKEKPath(t *testing.T) {
	if _, err := RunReencryptLegacy(context.Background(), "postgres://example.invalid/db", "", ""); err == nil || !strings.Contains(err.Error(), "kek_file") {
		t.Fatalf("缺少 gateway.kek_file 应返回明确错误，得到 %v", err)
	}
	if _, err := RunReencryptLegacy(context.Background(), "postgres://example.invalid/db", "", "previous.kek"); err == nil || !strings.Contains(err.Error(), "kek_file") {
		t.Fatalf("仅配置 previous KEK 应返回明确错误，得到 %v", err)
	}
}

// TestRunReencryptLegacyLoadsKEKFilesAndOpensOwnPool exercises the CLI entry
// end to end: KEK files are read from disk and the dedicated pool points at the
// same isolated schema through the connection search_path.
func TestRunReencryptLegacyLoadsKEKFilesAndOpensOwnPool(t *testing.T) {
	pool := newGatewayTestPool(t)
	ctx := context.Background()

	plain := []byte("sk-run-entry")
	sealed := sealLegacy(t, reencryptOldKEK, plain)
	if _, err := pool.Exec(ctx, `
INSERT INTO gateway_provider_credentials (organization_id, provider_id, sealed)
VALUES ($1::text::uuid, 'run-entry', $2)`, testOrgA, sealed); err != nil {
		t.Fatalf("插入凭证: %v", err)
	}

	dir := t.TempDir()
	currentPath := filepath.Join(dir, "current-kek")
	previousPath := filepath.Join(dir, "previous-kek")
	if err := os.WriteFile(currentPath, reencryptNewKEK, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(previousPath, reencryptOldKEK, 0o600); err != nil {
		t.Fatal(err)
	}

	// pgx treats unknown URL query parameters as run-time parameters, so the
	// dedicated pool opened by RunReencryptLegacy sees the test schema.
	dsn := gatewayTestDSN + "&search_path=gwadmin,public"
	stats, err := RunReencryptLegacy(ctx, dsn, currentPath, previousPath)
	if err != nil {
		t.Fatalf("RunReencryptLegacy: %v", err)
	}
	if stats.ProviderCredentials.Moved != 1 {
		t.Fatalf("provider 统计 = %+v", stats.ProviderCredentials)
	}
	var resealed []byte
	if err := pool.QueryRow(ctx, `SELECT sealed FROM gateway_provider_credentials WHERE provider_id = 'run-entry'`).Scan(&resealed); err != nil {
		t.Fatal(err)
	}
	mustOpenV2(t, reencryptNewKEK, resealed, upstream.CredentialAAD("run-entry"), plain)
}
