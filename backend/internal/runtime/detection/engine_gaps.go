package detection

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// relatedCoverageGapReasons merges real-loss spool gaps that were never bound
// to this session. The store scopes rows by endpoint and OS user; this function
// only trusts the existing reason classification, so installation-state gaps
// stay informational and never block a benign verdict.
func (e *Engine) relatedCoverageGapReasons(ctx context.Context, orgID, sessionID string, events []runtime.StoredEvent) []string {
	reader, ok := e.Store.(RelatedCoverageGapReader)
	if !ok || sessionID == "" || len(events) == 0 {
		return nil
	}
	var until time.Time
	for _, event := range events {
		if event.ObservedAt.After(until) {
			until = event.ObservedAt
		}
	}
	gaps, err := reader.SessionCoverageGaps(ctx, orgID, sessionID, until)
	if err != nil {
		// A failed lookup is not evidence loss by itself; surface it without
		// fabricating a decisive gap.
		if e.Logger != nil {
			e.Logger.Warn("读取相关覆盖缺口失败", "session", sessionID, "error", err)
		}
		return nil
	}
	var reasons []string
	for _, gap := range gaps {
		_, reason := ExtractFact(sessionID, gap)
		if reason != "" {
			reasons = appendUniqueString(reasons, reason)
		}
	}
	return reasons
}
