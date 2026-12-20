package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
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

// SessionIDForPayload extracts the native session ID from a raw hook payload
// using the same per-product precedence the adapters use for NativeSessionID.
// The hook process uses it before delegating to the helper so the pre-recorded
// session PID matches the event actually written by the adapter.
func SessionIDForPayload(payload []byte, product string) (string, string) {
	env, _ := normalizePayloadForProduct(payload, product)
	return env.SessionID, env.SessionSource
}

// sessionKeySpec identifies one session ID field in a raw payload.
type sessionKeySpec struct {
	container string
	key       string
	source    string
}

func topSessionValue(raw map[string]any, key string) string {
	return strings.TrimSpace(stringValue(raw[key]))
}

func nestedSessionValue(raw map[string]any, container, key string) string {
	inner, ok := raw[container].(map[string]any)
	if !ok {
		return ""
	}
	return strings.TrimSpace(stringValue(inner[key]))
}

func lookupSessionSpec(raw map[string]any, spec sessionKeySpec) string {
	if spec.container == "" {
		return topSessionValue(raw, spec.key)
	}
	return nestedSessionValue(raw, spec.container, spec.key)
}

func firstSessionSpec(raw map[string]any, specs []sessionKeySpec) (string, string) {
	for _, spec := range specs {
		if value := lookupSessionSpec(raw, spec); value != "" {
			return value, spec.source
		}
	}
	return "", ""
}

// resolveSessionForProduct resolves the native session ID by product,
// matching the adapter's own priority (Cursor: conversation_id first;
// OpenClaw: event.sessionId before ctx.sessionId; DeepSeek Harness: ctx first).
// Unknown products keep the generic top-level then nested fallback order.
func resolveSessionForProduct(raw map[string]any, product string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(product)) {
	case "cursor":
		if id, source := firstSessionSpec(raw, []sessionKeySpec{
			{"", "conversation_id", "conversation_id"},
			{"", "conversationId", "conversationId"},
			{"", "session_id", "session_id"},
			{"", "sessionId", "sessionId"},
			{"", "taskId", "taskId"},
			{"", "run_id", "run_id"},
		}); id != "" {
			return id, source
		}
	case "openclaw":
		if id, source := firstSessionSpec(raw, []sessionKeySpec{
			{"event", "sessionId", "event.sessionId"},
			{"event", "session_id", "event.session_id"},
			{"ctx", "sessionId", "ctx.sessionId"},
			{"ctx", "session_id", "ctx.session_id"},
		}); id != "" {
			return id, source
		}
	case "deepseek-harness":
		if id, source := firstSessionSpec(raw, []sessionKeySpec{
			{"ctx", "session_id", "ctx.session_id"},
			{"event", "session_id", "event.session_id"},
			{"ctx", "sessionId", "ctx.sessionId"},
			{"event", "sessionId", "event.sessionId"},
		}); id != "" {
			return id, source
		}
	case "hermes":
		if id := topSessionValue(raw, "session_id"); id != "" {
			return id, "session_id"
		}
		if extra, ok := raw["extra"].(map[string]any); ok {
			if id := strings.TrimSpace(stringValue(extra["parent_session_id"])); id != "" {
				return id, "extra.parent_session_id"
			}
		}
	}
	for _, entry := range topLevelSessionKeys {
		if value := topSessionValue(raw, entry.key); value != "" {
			return value, entry.source
		}
	}
	for _, entry := range nestedSessionKeys {
		if value := nestedSessionValue(raw, entry.container, entry.key); value != "" {
			return value, entry.source
		}
	}
	return syntheticSessionForProduct(raw, product)
}

func stringList(value any) []string {
	switch typed := value.(type) {
	case []string:
		return append([]string(nil), typed...)
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

// syntheticSessionForProduct mirrors adapter-deterministic fallbacks (for
// transcript/workspace/session-key based keys) so hook pre-records and adapter
// event records share the same session file. Process-random fallbacks cannot
// be reproduced across processes and stay empty here.
func syntheticSessionForProduct(raw map[string]any, product string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(product)) {
	case "cursor":
		if roots := stringList(raw["workspace_roots"]); len(roots) > 0 {
			sort.Strings(roots)
			sum := sha256.Sum256([]byte("workspace\x00" + strings.Join(roots, "\x00")))
			return "cursor-synthetic-" + hex.EncodeToString(sum[:8]), "synthetic"
		}
		if cwd := topSessionValue(raw, "cwd"); cwd != "" {
			sum := sha256.Sum256([]byte("cwd\x00" + cwd))
			return "cursor-synthetic-" + hex.EncodeToString(sum[:8]), "synthetic"
		}
	case "codex", "claude-code", "qoder", "qoder-cn", "workbuddy":
		if transcript := topSessionValue(raw, "transcript_path"); transcript != "" {
			sum := sha256.Sum256([]byte(transcript))
			return "transcript-" + hex.EncodeToString(sum[:8]), "synthetic"
		}
	case "cline":
		if roots := stringList(raw["workspaceRoots"]); len(roots) > 0 {
			sum := sha256.Sum256([]byte(strings.Join(roots, "\x00")))
			return "workspace-" + hex.EncodeToString(sum[:8]), "synthetic"
		}
	case "openclaw":
		key := nestedSessionValue(raw, "event", "sessionKey")
		if key == "" {
			key = nestedSessionValue(raw, "ctx", "sessionKey")
		}
		if key != "" {
			sum := sha256.Sum256([]byte("openclaw-session\x00" + key))
			return "openclaw-" + hex.EncodeToString(sum[:8]), "synthetic"
		}
	}
	return "", ""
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
// handler ran; the runtime reuses a fresh same-product client or negative cache
// and enumerates at most once. Failures only affect Kill Switch precision.
func resolveSessionPIDInBackground(spoolPath, sessionID, product string, hookPID int) {
	key := product + "|" + sessionID
	if _, loaded := resolvingSessions.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	go func() {
		defer resolvingSessions.Delete(key)
		resolveSessionPIDNow(spoolPath, sessionID, product, hookPID)
	}()
}

func resolveSessionPIDNow(spoolPath, sessionID, product string, hookPID int) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = runtime.ResolveSessionClientPIDContextFrom(ctx, spoolPath, sessionID, product, hookPID)
}
