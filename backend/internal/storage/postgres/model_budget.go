package postgres

import (
	"context"
	"errors"
)

func (s *Store) ReserveModelTokens(ctx context.Context, profile, day string, tokens, limit int64) error {
	if tokens <= 0 || limit < tokens {
		return errors.New("model daily budget exceeded")
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO model_daily_usage(profile_id,usage_day,reserved_tokens) VALUES($1,$4::date,$2) ON CONFLICT(profile_id,usage_day) DO UPDATE SET reserved_tokens=model_daily_usage.reserved_tokens+EXCLUDED.reserved_tokens WHERE model_daily_usage.reserved_tokens <= $3-EXCLUDED.reserved_tokens`, profile, tokens, limit, day)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("model daily budget exceeded")
	}
	return nil
}
func (s *Store) ReleaseModelTokens(ctx context.Context, profile, day string, tokens int64) error {
	if tokens <= 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE model_daily_usage SET reserved_tokens=GREATEST(0,reserved_tokens-$2) WHERE profile_id=$1 AND usage_day=$3::date`, profile, tokens, day)
	return err
}
