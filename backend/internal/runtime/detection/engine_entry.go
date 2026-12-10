package detection

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// AnalyzeSession runs detection over the supplied stored events. The caller
// owns event loading and authorization.
func (e *Engine) AnalyzeSession(ctx context.Context, orgID, sessionID, currentEventID string, events []runtime.StoredEvent, trigger string) (SessionResult, error) {
	return e.analyzeSession(ctx, orgID, sessionID, currentEventID, events, trigger, false, nil, false)
}

// AnalyzeSessionIncremental runs one delta pass: only events after the cursor
// are extracted into facts, and the persisted state is the starting point for
// goals/constraints/hypotheses. Prior state is never treated as evidence.
func (e *Engine) AnalyzeSessionIncremental(ctx context.Context, orgID, sessionID, currentEventID string, events []runtime.StoredEvent, trigger string, prior SemanticState) (SessionResult, error) {
	return e.analyzeSession(ctx, orgID, sessionID, currentEventID, events, trigger, false, &prior, false)
}

// AnalyzeSessionCarry runs a full-window pass while carrying the persisted
// goal/constraint claims forward. A full pass rewinds the event window; on a
// long session the prompt has long left it, and without the carried intent the
// coverage gate reports a false user_prompt gap. Carried claims are an index,
// never evidence.
func (e *Engine) AnalyzeSessionCarry(ctx context.Context, orgID, sessionID, currentEventID string, events []runtime.StoredEvent, trigger string, prior SemanticState) (SessionResult, error) {
	return e.analyzeSession(ctx, orgID, sessionID, currentEventID, events, trigger, false, &prior, true)
}

// AnalyzeSessionSync runs the compact synchronous pass: the same fact, graph,
// flow and risk-gate path with one bounded model call. Findings, graph and
// state are persisted so inline judgments keep quality metrics and campaign
// attribution; the async-owned incremental cursor in the state is preserved.
func (e *Engine) AnalyzeSessionSync(ctx context.Context, orgID, sessionID, currentEventID string, events []runtime.StoredEvent, trigger string) (SessionResult, error) {
	return e.analyzeSession(ctx, orgID, sessionID, currentEventID, events, trigger, true, nil, false)
}
