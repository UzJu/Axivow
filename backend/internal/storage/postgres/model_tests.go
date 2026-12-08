package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

// SaveModelProfileTest 保存或覆盖某个模型 Profile 的最近一次测试结果。
func (s *Store) SaveModelProfileTest(ctx context.Context, item modelprovider.TestRecord) error {
	_, err := s.pool.Exec(ctx, `
INSERT INTO model_profile_tests
  (profile_id, status, latency_ms, input_tokens, output_tokens,
   error_code, error_message, config_fingerprint, tested_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
ON CONFLICT (profile_id) DO UPDATE SET
  status=EXCLUDED.status, latency_ms=EXCLUDED.latency_ms,
  input_tokens=EXCLUDED.input_tokens, output_tokens=EXCLUDED.output_tokens,
  error_code=EXCLUDED.error_code, error_message=EXCLUDED.error_message,
  config_fingerprint=EXCLUDED.config_fingerprint, tested_at=EXCLUDED.tested_at`,
		item.ProfileID, item.Status, item.LatencyMS, item.InputTokens, item.OutputTokens,
		item.ErrorCode, item.ErrorMessage, item.Fingerprint, item.TestedAt)
	return err
}

// ListModelProfileTests 返回全部已保存的测试结果，按 Profile ID 排序。
func (s *Store) ListModelProfileTests(ctx context.Context) ([]modelprovider.TestRecord, error) {
	rows, err := s.pool.Query(ctx, `
SELECT profile_id, status, latency_ms, input_tokens, output_tokens,
       error_code, error_message, config_fingerprint, tested_at
FROM model_profile_tests ORDER BY profile_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]modelprovider.TestRecord, 0)
	for rows.Next() {
		var item modelprovider.TestRecord
		if err := rows.Scan(&item.ProfileID, &item.Status, &item.LatencyMS, &item.InputTokens, &item.OutputTokens,
			&item.ErrorCode, &item.ErrorMessage, &item.Fingerprint, &item.TestedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// DeleteModelProfileTestsExcept 清理已从模型目录移除的 Profile 的测试记录。
func (s *Store) DeleteModelProfileTestsExcept(ctx context.Context, keep []string) error {
	if keep == nil {
		keep = []string{}
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM model_profile_tests WHERE NOT (profile_id = ANY($1))`, keep)
	return err
}
