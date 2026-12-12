package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func hashPayload(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:16])
}

// currentEventID returns the EventID of the observation the adapter wrote for
// this request, so policy decisions can carry the same target_event_id. It only
// scans records appended after the pre-handler spool offset.
func currentEventID(spoolPath string, offset int64, envelope Envelope) string {
	if spoolPath == "" {
		return ""
	}
	records, _, err := runtime.ReadEventRecords(spoolPath, offset)
	if err != nil {
		return ""
	}
	for i := len(records) - 1; i >= 0; i-- {
		rec := records[i]
		switch rec.NativeEventName {
		case "AxivowPolicyDecision", runtime.CoverageGapEventName:
			continue
		}
		if envelope.SessionID != "" && rec.NativeSessionID != "" && rec.NativeSessionID != envelope.SessionID {
			continue
		}
		if envelope.EventName != "" && rec.NativeEventName != envelope.EventName {
			continue
		}
		if rec.EventID != "" {
			return rec.EventID
		}
	}
	return ""
}

// sessionIDFor 返回归一化后的原生会话 ID（顶层与桥接嵌套字段）。
func sessionIDFor(event map[string]any) string {
	return NormalizeEnvelope(event).SessionID
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

// resolvingSessions single-flights background PID resolution per product and
// session so a burst of hook events cannot enumerate the process table N times.
var resolvingSessions sync.Map

// resolveSessionPIDInBackground resolves the owning AI client after the hook
// response was written. hookPID is the CLI process captured before the adapter
// handler ran; 0 falls back to the current session record. Failures only affect
// the Kill Switch's precision and never change the decision.
func resolveSessionPIDInBackground(spoolPath, sessionID, product string, hookPID int) {
	key := product + "|" + sessionID
	if _, loaded := resolvingSessions.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	go func() {
		defer resolvingSessions.Delete(key)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = runtime.ResolveSessionClientPIDContextFrom(ctx, spoolPath, sessionID, product, hookPID)
	}()
}
