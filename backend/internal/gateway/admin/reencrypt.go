package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

// reencryptBatchSize bounds how many rows one scan query returns. Rows are
// updated one by one after the batch is fully read, so a slow row never holds
// a database cursor open across the update.
const reencryptBatchSize = 500

// reencryptMaxFailedSamples caps how many failed record IDs are reported back
// in truncated form. Failed rows are never retried silently: they stay legacy
// ciphertext and are counted on every run until an operator repairs them.
const reencryptMaxFailedSamples = 10

// reencryptZeroOrg is the sort key used for rows whose organization_id is NULL
// (possible on deployments migrated before an organization was bootstrapped).
const reencryptZeroOrg = "00000000-0000-0000-0000-000000000000"

// ReencryptTableStats reports one encrypted table's outcome. Moved rows were
// re-sealed with the current KEK and record AAD; skipped rows were already v2
// or changed concurrently (the conditional update no longer matched); failed
// rows could not be opened, sealed or updated and remain untouched.
type ReencryptTableStats struct {
	Moved   int `json:"moved"`
	Skipped int `json:"skipped"`
	Failed  int `json:"failed"`
}

// ReencryptStats aggregates the one-shot re-encryption outcome. FailedSamples
// holds at most reencryptMaxFailedSamples truncated record IDs for triage; it
// never contains ciphertext or plaintext.
type ReencryptStats struct {
	ProviderCredentials ReencryptTableStats `json:"provider_credentials"`
	TraceContent        ReencryptTableStats `json:"trace_content"`
	RequestLogs         ReencryptTableStats `json:"request_logs"`
	FailedSamples       []string            `json:"failed_samples,omitempty"`
}

// Moved returns the total number of re-sealed rows.
func (s ReencryptStats) Moved() int {
	return s.ProviderCredentials.Moved + s.TraceContent.Moved + s.RequestLogs.Moved
}

// Skipped returns the total number of rows that needed no rewrite.
func (s ReencryptStats) Skipped() int {
	return s.ProviderCredentials.Skipped + s.TraceContent.Skipped + s.RequestLogs.Skipped
}

// Failed returns the total number of rows that could not be re-encrypted.
func (s ReencryptStats) Failed() int {
	return s.ProviderCredentials.Failed + s.TraceContent.Failed + s.RequestLogs.Failed
}

// ReencryptLegacy re-seals every non-v2 row in gateway_provider_credentials,
// gateway_trace_content and gateway_request_logs. Each row is opened with the
// Store's KEK list (current first, then previous) and re-sealed with the
// current KEK and the record's AAD. The scan is table-wide and intentionally
// not organization-scoped: the AAD never contains an organization, and a
// deployment may have rows from several organizations.
//
// Rows that are already v2 are skipped, so the command is idempotent and can
// be rerun after a partial failure. Individual row failures increment Failed
// and processing continues; the returned error is reserved for setup and scan
// failures. The function never logs or returns plaintext or ciphertext.
func (s *Store) ReencryptLegacy(ctx context.Context) (ReencryptStats, error) {
	var stats ReencryptStats
	if s.pg == nil || s.pg.pool == nil {
		return stats, errors.New("gateway PostgreSQL 适配器未配置")
	}
	if len(s.kek) == 0 {
		return stats, errors.New("gateway.kek_file 未配置，拒绝重加密旧密文")
	}
	if err := s.reencryptProviderCredentials(ctx, &stats); err != nil {
		return stats, err
	}
	if err := s.reencryptTraceContent(ctx, &stats); err != nil {
		return stats, err
	}
	if err := s.reencryptRequestLogs(ctx, &stats); err != nil {
		return stats, err
	}
	return stats, nil
}

// RunReencryptLegacy is the one-shot CLI entry behind
// --reencrypt-gateway-secrets. It loads the configured current/previous KEKs,
// opens a dedicated PostgreSQL pool from dsn, and re-encrypts every legacy row.
// It never starts the API or Worker and does not read any business config
// beyond the KEK files.
func RunReencryptLegacy(ctx context.Context, dsn, currentKEKPath, previousKEKPath string) (ReencryptStats, error) {
	var stats ReencryptStats
	if currentKEKPath == "" {
		return stats, errors.New("gateway.kek_file 未配置，拒绝重加密旧密文")
	}
	current, err := upstream.LoadKEK(currentKEKPath)
	if err != nil {
		return stats, fmt.Errorf("读取 gateway.kek_file: %w", err)
	}
	var previous [][]byte
	if previousKEKPath != "" {
		key, err := upstream.LoadKEK(previousKEKPath)
		if err != nil {
			return stats, fmt.Errorf("读取 gateway.previous_kek_file: %w", err)
		}
		previous = append(previous, key)
	}
	if dsn == "" {
		return stats, errors.New("PostgreSQL DSN 为空")
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return stats, fmt.Errorf("创建 PostgreSQL 连接池: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return stats, fmt.Errorf("连接 PostgreSQL: %w", err)
	}
	s := New(nil)
	s.SetPG(NewPG(pool))
	s.SetKEKs(current, previous...)
	return s.ReencryptLegacy(ctx)
}

// reseal opens one legacy row and seals it again with the current KEK and aad.
func (s *Store) reseal(sealed, aad []byte) ([]byte, error) {
	plain, err := s.openSealed(sealed, aad)
	if err != nil {
		return nil, err
	}
	return upstream.SealWithAAD(s.kek, plain, aad)
}

func (s *ReencryptStats) noteFailedSample(table, id string) {
	if len(s.FailedSamples) >= reencryptMaxFailedSamples {
		return
	}
	s.FailedSamples = append(s.FailedSamples, table+"/"+truncateRecordID(id))
}

// truncateRecordID shortens a record ID for operator-facing output. IDs are
// metadata, but full trace/request IDs are unnecessary and may be sensitive in
// aggregate; the first characters are enough to locate a row.
func truncateRecordID(id string) string {
	const limit = 12
	runes := []rune(id)
	if len(runes) <= limit {
		return id
	}
	return string(runes[:limit]) + "…"
}

func (s *Store) reencryptProviderCredentials(ctx context.Context, stats *ReencryptStats) error {
	const scanSQL = `
SELECT organization_id::text, provider_id, sealed
FROM gateway_provider_credentials
WHERE (COALESCE(organization_id::text, '` + reencryptZeroOrg + `'), provider_id) > ($1, $2)
ORDER BY COALESCE(organization_id::text, '` + reencryptZeroOrg + `'), provider_id
LIMIT $3`
	const updateSQL = `
UPDATE gateway_provider_credentials
SET sealed = $3, updated_at = now()
WHERE organization_id::text IS NOT DISTINCT FROM $1 AND provider_id = $2 AND sealed = $4`

	type row struct {
		org        *string
		providerID string
		sealed     []byte
	}
	cursorOrg, cursorID := reencryptZeroOrg, ""
	for {
		rows, err := s.pg.pool.Query(ctx, scanSQL, cursorOrg, cursorID, reencryptBatchSize)
		if err != nil {
			return fmt.Errorf("扫描 gateway_provider_credentials: %w", err)
		}
		var batch []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.org, &r.providerID, &r.sealed); err != nil {
				rows.Close()
				return fmt.Errorf("读取 gateway_provider_credentials: %w", err)
			}
			batch = append(batch, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("读取 gateway_provider_credentials: %w", err)
		}
		if len(batch) == 0 {
			return nil
		}
		for _, r := range batch {
			cursorID = r.providerID
			if r.org != nil {
				cursorOrg = *r.org
			} else {
				cursorOrg = reencryptZeroOrg
			}
			if upstream.IsV2(r.sealed) {
				stats.ProviderCredentials.Skipped++
				continue
			}
			aad := upstream.CredentialAAD(r.providerID)
			resealed, err := s.reseal(r.sealed, aad)
			if err != nil {
				stats.ProviderCredentials.Failed++
				stats.noteFailedSample("provider", r.providerID)
				continue
			}
			tag, err := s.pg.pool.Exec(ctx, updateSQL, r.org, r.providerID, resealed, r.sealed)
			if err != nil {
				stats.ProviderCredentials.Failed++
				stats.noteFailedSample("provider", r.providerID)
				continue
			}
			if tag.RowsAffected() == 0 {
				stats.ProviderCredentials.Skipped++
				continue
			}
			stats.ProviderCredentials.Moved++
		}
	}
}

func (s *Store) reencryptTraceContent(ctx context.Context, stats *ReencryptStats) error {
	const scanSQL = `
SELECT trace_id, created_at, content
FROM gateway_trace_content
WHERE (trace_id, created_at) > ($1, $2)
ORDER BY trace_id, created_at
LIMIT $3`
	const updateSQL = `
UPDATE gateway_trace_content
SET content = $4
WHERE trace_id = $1 AND created_at = $2 AND content = $3`

	type row struct {
		traceID   string
		createdAt time.Time
		content   []byte
	}
	cursorID := ""
	var cursorAt time.Time
	for {
		rows, err := s.pg.pool.Query(ctx, scanSQL, cursorID, cursorAt, reencryptBatchSize)
		if err != nil {
			return fmt.Errorf("扫描 gateway_trace_content: %w", err)
		}
		var batch []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.traceID, &r.createdAt, &r.content); err != nil {
				rows.Close()
				return fmt.Errorf("读取 gateway_trace_content: %w", err)
			}
			batch = append(batch, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("读取 gateway_trace_content: %w", err)
		}
		if len(batch) == 0 {
			return nil
		}
		for _, r := range batch {
			cursorID, cursorAt = r.traceID, r.createdAt
			if upstream.IsV2(r.content) {
				stats.TraceContent.Skipped++
				continue
			}
			aad := upstream.TraceContentAAD(r.traceID)
			resealed, err := s.reseal(r.content, aad)
			if err != nil {
				stats.TraceContent.Failed++
				stats.noteFailedSample("trace", r.traceID)
				continue
			}
			tag, err := s.pg.pool.Exec(ctx, updateSQL, r.traceID, r.createdAt, r.content, resealed)
			if err != nil {
				stats.TraceContent.Failed++
				stats.noteFailedSample("trace", r.traceID)
				continue
			}
			if tag.RowsAffected() == 0 {
				stats.TraceContent.Skipped++
				continue
			}
			stats.TraceContent.Moved++
		}
	}
}

func (s *Store) reencryptRequestLogs(ctx context.Context, stats *ReencryptStats) error {
	const scanSQL = `
SELECT request_id, content
FROM gateway_request_logs
WHERE request_id > $1
ORDER BY request_id
LIMIT $2`
	const updateSQL = `
UPDATE gateway_request_logs
SET content = $3
WHERE request_id = $1 AND content = $2`

	type row struct {
		requestID string
		content   []byte
	}
	cursorID := ""
	for {
		rows, err := s.pg.pool.Query(ctx, scanSQL, cursorID, reencryptBatchSize)
		if err != nil {
			return fmt.Errorf("扫描 gateway_request_logs: %w", err)
		}
		var batch []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.requestID, &r.content); err != nil {
				rows.Close()
				return fmt.Errorf("读取 gateway_request_logs: %w", err)
			}
			batch = append(batch, r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("读取 gateway_request_logs: %w", err)
		}
		if len(batch) == 0 {
			return nil
		}
		for _, r := range batch {
			cursorID = r.requestID
			if upstream.IsV2(r.content) {
				stats.RequestLogs.Skipped++
				continue
			}
			aad := upstream.RequestLogAAD(r.requestID)
			resealed, err := s.reseal(r.content, aad)
			if err != nil {
				stats.RequestLogs.Failed++
				stats.noteFailedSample("request_log", r.requestID)
				continue
			}
			tag, err := s.pg.pool.Exec(ctx, updateSQL, r.requestID, r.content, resealed)
			if err != nil {
				stats.RequestLogs.Failed++
				stats.noteFailedSample("request_log", r.requestID)
				continue
			}
			if tag.RowsAffected() == 0 {
				stats.RequestLogs.Skipped++
				continue
			}
			stats.RequestLogs.Moved++
		}
	}
}
