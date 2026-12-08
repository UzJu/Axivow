package modelprovider

import (
	"context"
	"errors"
	"time"
)

var ErrBudgetExceeded = errors.New("model_budget_exceeded_or_unavailable")

// BudgetLedger atomically reserves deployment-level daily tokens. Ambiguous
// failures keep the reservation; only known actual usage releases the surplus.
type BudgetLedger interface {
	ReserveModelTokens(context.Context, string, string, int64, int64) error
	ReleaseModelTokens(context.Context, string, string, int64) error
}

func (s *Service) reserve(ctx context.Context, p *profileClient, inputBytes int, maxOutputTokens int) (func(int, int), error) {
	if p.profile.DailyTokenBudget == 0 {
		return func(int, int) {}, nil
	}
	if s.ledger == nil {
		return nil, ErrBudgetExceeded
	}
	day := time.Now().UTC().Format("2006-01-02")
	reserved := int64(inputBytes + maxOutputTokens + 8192)
	if err := s.ledger.ReserveModelTokens(ctx, p.profile.ID, day, reserved, p.profile.DailyTokenBudget); err != nil {
		return nil, ErrBudgetExceeded
	}
	return func(input, output int) {
		if input <= 0 || output < 0 {
			return
		}
		actual := int64(input + output)
		if actual < reserved {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = s.ledger.ReleaseModelTokens(releaseCtx, p.profile.ID, day, reserved-actual)
		}
	}, nil
}
