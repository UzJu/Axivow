package detection

import (
	"context"
	"strings"
	"time"
)

// Detection pass statuses. Exactly one status is recorded per semantic pass so
// a skipped or degraded pass never looks like a completed detection.
const (
	PassStatusSucceeded     = "succeeded"
	PassStatusFailed        = "failed"
	PassStatusSkipped       = "skipped"
	PassStatusBudgetStopped = "budget_stopped"
)

// PassRecord is the bounded, evidence-free summary of one detection pass. It
// records the model budget outcome and the coverage gap, never fact text:
// coverage only says what the model could and could not see.
type PassRecord struct {
	OrganizationID string
	// SessionID is the internal runtime session. It may be empty for a
	// synchronous judgment that has not been mapped to an internal session yet.
	SessionID string
	EventID   string
	// Mode mirrors the pass mode: full, incremental or sync.
	Mode string
	// WindowIndex/WindowTotal describe an optional slicing of a long session.
	// Zero means the pass was not split into windows.
	WindowIndex int
	WindowTotal int
	// Status is one of the PassStatus constants.
	Status    string
	ErrorCode string
	Coverage  Coverage
	// TruncationReasons duplicates Coverage.TruncationReasons for indexed
	// querying; it is populated by the engine.
	TruncationReasons []string
	// ContextOverflow marks a pass whose evidence did not fit the model context
	// budget (the current event is never trimmed to fit).
	ContextOverflow bool
	InputTokens     int
	OutputTokens    int
	LatencyMS       int64
	ContextHash     string
	CreatedAt       time.Time
}

// PassRecorder persists detection pass records. It is an optional store
// capability: without it detection keeps working and the gap stays in logs.
type PassRecorder interface {
	RecordDetectionPass(ctx context.Context, record PassRecord) error
}

// contextOverflowTokens are the stable error tokens that mean a pass could not
// fit its evidence into the model context budget.
var contextOverflowTokens = []string{
	"analyzer_current_event_over_budget",
	"analyzer_context_budget_exceeded",
	"context_overflow",
}

// IsContextOverflowError reports whether err is a context budget failure. The
// platform distinguishes this class from transport or model errors because it
// is a coverage gap owned by the detector, not a provider incident.
func IsContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, token := range contextOverflowTokens {
		if strings.Contains(message, token) {
			return true
		}
	}
	return false
}

// passErrorCode extracts the stable machine token from a pass error. Wrapped
// errors keep their leading token ("model_generate: ..." -> "model_generate")
// so the pass table never stores unbounded provider text.
func passErrorCode(err error) string {
	if err == nil {
		return ""
	}
	code := strings.TrimSpace(err.Error())
	if idx := strings.Index(code, ":"); idx > 0 {
		code = strings.TrimSpace(code[:idx])
	}
	runes := []rune(code)
	if len(runes) > 96 {
		code = string(runes[:96])
	}
	return code
}

// passRecorder returns the optional pass-recording capability of the store.
func (e *Engine) passRecorder() PassRecorder {
	if e.Store == nil {
		return nil
	}
	recorder, ok := e.Store.(PassRecorder)
	if !ok {
		return nil
	}
	return recorder
}

// recordPass writes one evidence-free pass record. A write failure only logs:
// the observability row must never fail or alter a detection result.
func (e *Engine) recordPass(ctx context.Context, recorder PassRecorder, record PassRecord, result SessionResult, err error) {
	if recorder == nil {
		return
	}
	record.Coverage = result.Coverage
	record.TruncationReasons = append([]string(nil), result.Coverage.TruncationReasons...)
	record.InputTokens = result.InputTokens
	record.OutputTokens = result.OutputTokens
	record.LatencyMS = result.LatencyMS
	record.ContextHash = result.ContextHash
	switch {
	case err != nil && IsContextOverflowError(err):
		record.Status = PassStatusBudgetStopped
		record.ContextOverflow = true
		record.ErrorCode = passErrorCode(err)
	case err != nil:
		record.Status = PassStatusFailed
		record.ErrorCode = passErrorCode(err)
	case result.SkippedBySampling:
		record.Status = PassStatusSkipped
		record.ErrorCode = "sampling_skipped"
	case result.SkippedByGate:
		record.Status = PassStatusSkipped
		record.ErrorCode = "risk_gate_skipped"
	case !result.Analyzed:
		// No supported event produced a fact: this is a skip, never a clean
		// detection. Coverage keeps the finer reason (no_supported_events).
		record.Status = PassStatusSkipped
		record.ErrorCode = "no_facts"
	default:
		record.Status = PassStatusSucceeded
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = e.now()
	}
	// The record must survive a cancelled or timed-out detection context: a
	// pass that stopped early is exactly what this row documents. Bound the
	// write so a slow or unreachable database cannot extend inline detection
	// latency; the row is observability, never a gate.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if writeErr := recorder.RecordDetectionPass(recordCtx, record); writeErr != nil {
		if e.Logger != nil {
			e.Logger.Warn("写入检测 pass 记录失败",
				"session", record.SessionID, "event", record.EventID, "status", record.Status, "error", writeErr)
		}
	}
}
