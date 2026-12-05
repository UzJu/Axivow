package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/events"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

// Request-log ingest limits. The batch envelope may carry up to
// maxRequestLogItems entries within maxRequestLogBodyBytes; each entry's
// plaintext request+response body stays capped at maxRequestLogItemBytes,
// matching the largest combined per-direction capture limits the gateway
// configuration allows (16 MiB request + 16 MiB response).
const (
	maxRequestLogBodyBytes = 32 << 20
	maxRequestLogItemBytes = 32 << 20
	maxRequestLogItems     = 100
)

// requestLogItem is one captured request/response pair in either the legacy
// single-object ingest body or a batched {"items":[...]} envelope.
type requestLogItem struct {
	RequestID  string    `json:"request_id"`
	Request    string    `json:"request"`
	Response   string    `json:"response"`
	Truncated  bool      `json:"truncated"`
	CapturedAt time.Time `json:"captured_at"`
}

// requestLogBatchStore is implemented by stores that upsert a batch in one
// round trip. Stores without it fall back to per-item Put.
type requestLogBatchStore interface {
	PutBatch(ctx context.Context, entries []persist.RequestLogEntry) error
}

// traceBatchStore is implemented by trace stores that insert a whole ingest
// batch in one round trip. Stores without it fall back to per-item Write.
type traceBatchStore interface {
	WriteBatch(ctx context.Context, traces []trace.Trace) error
}

// heartbeatStore persists gateway instance liveness. It is optional so test and
// legacy trace stores without it still answer the usage endpoints.
type heartbeatStore interface {
	RecordHeartbeat(ctx context.Context, hb persist.Heartbeat) error
}

// contentBatchStore is implemented by content stores that upsert a batch in
// one round trip. Stores without it fall back to per-item PutContent.
type contentBatchStore interface {
	PutContentBatch(ctx context.Context, entries []persist.TraceContentEntry) error
}

// traceFilterStore is implemented by trace stores that support the console
// search filters (q/status). Stores without it still serve unfiltered lists.
type traceFilterStore interface {
	QueryFiltered(ctx context.Context, f persist.TraceFilter) (trace.Page, error)
}

// Handler exposes the control-plane domain over HTTP. Authentication/RBAC is
// expected to be enforced by the embedding Backend router.
func (s *Store) Handler(sig Signer) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/gateway/keys", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var req struct {
				TenantID string   `json:"tenant_id"`
				AppID    string   `json:"app_id"`
				Name     string   `json:"name"`
				Group    string   `json:"group"`
				Models   []string `json:"models"`
				TTLSec   int      `json:"ttl_seconds"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				writeJSON(w, 400, map[string]string{"error": "invalid_body"})
				return
			}
			k, raw, err := s.CreateKey(req.TenantID, req.AppID, req.Models, time.Duration(req.TTLSec)*time.Second, KeyMeta{Name: req.Name, Group: req.Group})
			if err != nil {
				// A failed create is still an auditable control attempt; it only
				// carries the requested identifiers, never the secret.
				ev := controlEvent(r, ActionKeyCreate, "")
				ev.TenantID, ev.AppID, ev.Decision = req.TenantID, req.AppID, "deny"
				s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: "create_failed"})
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			ev := controlEvent(r, ActionKeyCreate, k.KeyID)
			ev.KeyID, ev.TenantID, ev.AppID = k.KeyID, k.TenantID, k.AppID
			if s.pg != nil {
				if err := s.pg.SaveKey(r.Context(), k); err != nil {
					ev.Decision = "deny"
					s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: "save_failed"})
					writeJSON(w, 500, map[string]string{"error": "save_failed"})
					return
				}
			}
			// The gateway only accepts keys from a published bundle, so a new
			// key is published immediately. A publish failure is reported as
			// an error even though the key row already exists.
			if _, err := s.publishRevision(r.Context(), sig); err != nil {
				reason := "publish_failed"
				if errors.Is(err, ErrSigningKeyMissing) {
					reason = "signing_key_missing"
				}
				ev.Decision = "deny"
				s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: reason})
				if errors.Is(err, ErrSigningKeyMissing) {
					writeJSON(w, 400, map[string]string{"error": "signing_key_missing"})
					return
				}
				writeJSON(w, 500, map[string]string{"error": "publish_failed", "message": "key 已保存但策略未发布，请重试发布"})
				return
			}
			ev.Decision = "allow"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeSucceeded})
			writeJSON(w, 201, map[string]any{"key": k, "secret": raw, "published": true})
		case http.MethodGet:
			if s.pg != nil {
				keys, err := s.pg.ListKeys(r.Context())
				if err != nil {
					writeJSON(w, 500, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"items": keys})
				return
			}
			s.mu.RLock()
			out := make([]any, 0, len(s.keys))
			for _, k := range s.keys {
				out = append(out, k)
			}
			s.mu.RUnlock()
			writeJSON(w, 200, map[string]any{"items": out})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/v1/gateway/keys/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/disable") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/gateway/keys/"), "/disable")
		ev := controlEvent(r, ActionKeyDisable, id)
		ev.KeyID = id
		if err := s.DisableKey(r.Context(), id); err != nil {
			reason := "save_failed"
			if errors.Is(err, ErrUnknownKey) {
				reason = "unknown_key"
			}
			ev.Decision = "deny"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: reason})
			if errors.Is(err, ErrUnknownKey) {
				writeJSON(w, 404, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 500, map[string]string{"error": "save_failed"})
			return
		}
		// A disabled key must disappear from the bundle the data plane loads,
		// so disabling publishes immediately. The caller must not see success
		// unless the new revision is actually in effect.
		if _, err := s.publishRevision(r.Context(), sig); err != nil {
			reason := "publish_failed"
			if errors.Is(err, ErrSigningKeyMissing) {
				reason = "signing_key_missing"
			}
			ev.Decision = "deny"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: reason})
			if errors.Is(err, ErrSigningKeyMissing) {
				writeJSON(w, 400, map[string]string{"error": "signing_key_missing"})
				return
			}
			writeJSON(w, 500, map[string]string{"error": "publish_failed"})
			return
		}
		ev.Decision = "allow"
		s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeSucceeded})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/v1/gateway/credentials/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/gateway/credentials/")
		if id == "" || strings.Contains(id, "/") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_provider"})
			return
		}
		if s.creds == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "credential_store_disabled"})
			return
		}
		switch r.Method {
		case http.MethodPut:
			if len(s.kek) != 32 {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "kek_not_configured"})
				return
			}
			var body struct {
				Credential string `json:"credential"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || body.Credential == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
				return
			}
			// Bind the ciphertext to the provider row so a sealed blob moved to
			// another provider cannot be decrypted as that provider's credential.
			sealed, err := upstream.SealWithAAD(s.kek, []byte(body.Credential), upstream.CredentialAAD(id))
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "seal_failed"})
				return
			}
			if err := s.creds.SaveCredential(r.Context(), id, sealed); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "save_failed"})
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			_, err := s.creds.GetCredential(r.Context(), id)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				writeJSON(w, http.StatusOK, map[string]any{"configured": false})
			case err != nil:
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read_failed"})
			default:
				writeJSON(w, http.StatusOK, map[string]any{"configured": true})
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/v1/gateway/internal/credentials/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAuthorized(r, scopeCredential) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if s.creds == nil || len(s.kek) != 32 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "credential_store_disabled"})
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/gateway/internal/credentials/")
		sealed, err := s.creds.GetCredential(r.Context(), id)
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read_failed"})
			return
		}
		plaintext, err := s.openSealed(sealed, upstream.CredentialAAD(id))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "open_failed"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"credential": string(plaintext)})
	})
	mux.HandleFunc("/api/v1/gateway/ingest/traces", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAuthorized(r, scopeIngest) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if s.traces == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "trace_storage_disabled"})
			return
		}
		var body struct {
			Items []trace.Trace `json:"items"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		if len(body.Items) > 1000 {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "too_many_items"})
			return
		}
		// Persist all trace metadata in one round trip; the batch stays within
		// the per-request item cap so a large batch cannot stall the ingest.
		if bs, ok := s.traces.(traceBatchStore); ok {
			if err := bs.WriteBatch(r.Context(), body.Items); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write_failed"})
				return
			}
		} else {
			for _, t := range body.Items {
				if err := s.traces.Write(r.Context(), t); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write_failed"})
					return
				}
			}
		}
		var contentEntries []persist.TraceContentEntry
		for _, t := range body.Items {
			if s.content == nil || t.Content == nil || (len(t.Content.Request) == 0 && len(t.Content.Response) == 0) {
				continue
			}
			if t.ID == "" {
				// AAD binding needs the trace id; an empty id cannot be bound,
				// so the body is dropped instead of stored unbound.
				slog.Warn("gateway trace content dropped: empty trace id")
				continue
			}
			payload, err := json.Marshal(t.Content)
			switch {
			case err != nil:
				slog.Warn("gateway trace content marshal failed", "trace_id", t.ID, "error", err)
				continue
			case len(s.kek) != 32:
				// Fail closed: never write plaintext bodies when the KEK is
				// not configured. Trace metadata is still stored.
				slog.Warn("gateway trace content dropped: kek not configured", "trace_id", t.ID)
				continue
			}
			sealed, err := upstream.SealWithAAD(s.kek, payload, upstream.TraceContentAAD(t.ID))
			if err != nil {
				slog.Warn("gateway trace content seal failed", "trace_id", t.ID, "error", err)
				continue
			}
			contentEntries = append(contentEntries, persist.TraceContentEntry{
				TraceID: t.ID, At: t.StartedAt, Payload: sealed,
			})
		}
		if len(contentEntries) > 0 {
			if bs, ok := s.content.(contentBatchStore); ok {
				if err := bs.PutContentBatch(r.Context(), contentEntries); err != nil {
					slog.Warn("gateway trace content batch store failed", "count", len(contentEntries), "error", err)
				}
			} else {
				for _, e := range contentEntries {
					if err := s.content.PutContent(r.Context(), e.TraceID, e.At, e.Payload); err != nil {
						slog.Warn("gateway trace content store failed", "trace_id", e.TraceID, "error", err)
					}
				}
			}
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": len(body.Items)})
	})
	mux.HandleFunc("/api/v1/gateway/ingest/request-log", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAuthorized(r, scopeIngest) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if s.requestLogs == nil || len(s.kek) != 32 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "request_log_disabled"})
			return
		}
		var body struct {
			RequestID  string           `json:"request_id"`
			Request    string           `json:"request"`
			Response   string           `json:"response"`
			Truncated  bool             `json:"truncated"`
			CapturedAt time.Time        `json:"captured_at"`
			Items      []requestLogItem `json:"items"`
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, maxRequestLogBodyBytes+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		if len(data) > maxRequestLogBodyBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "body_too_large"})
			return
		}
		if err := json.Unmarshal(data, &body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		items := body.Items
		if items == nil {
			// Legacy single-object body.
			items = []requestLogItem{{
				RequestID: body.RequestID, Request: body.Request, Response: body.Response,
				Truncated: body.Truncated, CapturedAt: body.CapturedAt,
			}}
		}
		if len(items) > maxRequestLogItems {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "too_many_items"})
			return
		}
		entries := make([]persist.RequestLogEntry, 0, len(items))
		for _, item := range items {
			if item.RequestID == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
				return
			}
			if len(item.Request)+len(item.Response) > maxRequestLogItemBytes {
				writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "item_too_large"})
				return
			}
			payload, err := json.Marshal(map[string]any{
				"request": item.Request, "response": item.Response, "truncated": item.Truncated,
			})
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "encode_failed"})
				return
			}
			sealed, err := upstream.SealWithAAD(s.kek, payload, upstream.RequestLogAAD(item.RequestID))
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "seal_failed"})
				return
			}
			entries = append(entries, persist.RequestLogEntry{
				RequestID: item.RequestID, CapturedAt: item.CapturedAt, Sealed: sealed,
			})
		}
		if bs, ok := s.requestLogs.(requestLogBatchStore); ok {
			if err := bs.PutBatch(r.Context(), entries); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write_failed"})
				return
			}
		} else {
			for _, e := range entries {
				if err := s.requestLogs.Put(r.Context(), e.RequestID, e.CapturedAt, e.Sealed); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write_failed"})
					return
				}
			}
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": len(entries)})
	})
	mux.HandleFunc("/api/v1/gateway/request-logs/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		rawID := strings.TrimPrefix(r.URL.Path, "/api/v1/gateway/request-logs/")
		// Metadata reports availability without returning or auditing content,
		// so the console can pre-check a body read before offering it.
		if metaID, ok := strings.CutSuffix(rawID, "/metadata"); ok {
			if metaID == "" || strings.Contains(metaID, "/") {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
				return
			}
			s.handleRequestLogMetadata(w, r, metaID)
			return
		}
		id := rawID
		if id == "" || strings.Contains(id, "/") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		if s.requestLogs == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "request_log_disabled"})
			return
		}
		if len(s.kek) != 32 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "kek_not_configured"})
			return
		}
		sealed, ok, err := s.requestLogs.Get(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read_failed"})
			return
		}
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": s.requestLogMissReason(r.Context(), id)})
			return
		}
		plain, err := s.openSealed(sealed, upstream.RequestLogAAD(id))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "content_unreadable"})
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(plain, &payload); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid_content"})
			return
		}
		// Every body read gets its own audit event (unique event_id) so repeated
		// reads stay traceable. The read fails closed when the audit cannot be
		// persisted: plaintext is never returned without a durable record.
		readEvent := audit.Event{
			EventID: newAuditEventID("reqlog", id), RequestID: id, Action: ActionRequestLogRead,
			Decision: "allow", OccurredAt: time.Now().UTC(),
		}
		withActor(&readEvent, r)
		if err := s.recordReadAudit(r.Context(), readEvent); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "audit_failed"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, payload)
	})
	mux.HandleFunc("/api/v1/gateway/ingest/audit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAuthorized(r, scopeIngest) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if s.pg == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "audit_storage_disabled"})
			return
		}
		var body struct {
			Items []audit.Event `json:"items"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		if len(body.Items) > 1000 {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "too_many_items"})
			return
		}
		for _, ev := range body.Items {
			if err := s.pg.RecordAudit(r.Context(), ev); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write_failed"})
				return
			}
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": len(body.Items)})
	})
	mux.HandleFunc("/api/v1/gateway/ingest/events", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAuthorized(r, scopeIngest) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if s.events == nil || s.orgID == "" {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "event_sink_disabled"})
			return
		}
		var body struct {
			Items []events.Event `json:"items"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		if len(body.Items) > 1000 {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "too_many_items"})
			return
		}
		for _, ev := range body.Items {
			if err := s.events.WriteRuntime(r.Context(), s.orgID, ev); err != nil {
				slog.Error("gateway event ingest failed", "error", err)
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write_failed"})
				return
			}
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": len(body.Items)})
	})
	mux.HandleFunc("/api/v1/gateway/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAuthorized(r, scopeIngest) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		hs, ok := s.traces.(heartbeatStore)
		if s.traces == nil || !ok {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "heartbeat_storage_disabled"})
			return
		}
		var body struct {
			InstanceID string    `json:"instance_id"`
			Version    string    `json:"version"`
			StartedAt  time.Time `json:"started_at"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		body.InstanceID = strings.TrimSpace(body.InstanceID)
		if body.InstanceID == "" || len(body.InstanceID) > 200 || len(body.Version) > 100 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_instance"})
			return
		}
		hb := persist.Heartbeat{InstanceID: body.InstanceID, Version: body.Version, StartedAt: body.StartedAt}
		if err := hs.RecordHeartbeat(r.Context(), hb); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "write_failed"})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"accepted": true})
	})
	mux.HandleFunc("/api/v1/gateway/bundles", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !s.controlAuthorized(r, scopeBundle) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		rev, ok, err := s.latestRevision(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no_bundle"})
			return
		}
		etag := bundleETag(rev.Raw)
		if etagMatches(r.Header.Get("If-None-Match"), etag) {
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("X-Axivow-Signature", base64.StdEncoding.EncodeToString(rev.Signature))
		w.Header().Set("Content-Type", "application/x-yaml")
		_, _ = w.Write(rev.Raw)
	})
	mux.HandleFunc("/api/v1/gateway/policy/publish", func(w http.ResponseWriter, r *http.Request) {
		ev := controlEvent(r, ActionPolicyPublish, "")
		if r.Method != http.MethodPost {
			writeJSON(w, 400, map[string]string{"error": "signing_key_missing"})
			return
		}
		if sig == nil {
			ev.Decision = "deny"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: "signing_key_missing"})
			writeJSON(w, 400, map[string]string{"error": "signing_key_missing"})
			return
		}
		if err := s.RefreshPolicy(r.Context()); err != nil {
			ev.Decision = "deny"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: "policy_refresh_failed"})
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		rev, err := s.publishRevision(r.Context(), sig)
		if err != nil {
			reason := "publish_failed"
			switch {
			case errors.Is(err, ErrSigningKeyMissing):
				reason = "signing_key_missing"
			case errors.Is(err, ErrNonNumericRevisionVersion):
				reason = "revision_version_invalid"
			case errors.Is(err, ErrBlockRequiresStrictStreaming):
				reason = "block_requires_strict_streaming"
			}
			ev.Decision = "deny"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: reason})
			if errors.Is(err, ErrSigningKeyMissing) {
				writeJSON(w, 400, map[string]string{"error": "signing_key_missing"})
				return
			}
			if errors.Is(err, ErrBlockRequiresStrictStreaming) {
				// The operator can fix this from the route editor; return the
				// actionable constraint instead of a generic publish failure.
				writeJSON(w, http.StatusConflict, map[string]string{
					"error":   "block_requires_strict_streaming",
					"message": err.Error(),
				})
				return
			}
			// The revision is only published once it is persisted; a store
			// failure must not be reported as a successful publish.
			body := map[string]string{"error": "publish_failed"}
			if errors.Is(err, ErrNonNumericRevisionVersion) {
				// Surface the actionable cause: the operator must fix the
				// out-of-band revision row before publishing can proceed.
				body["message"] = err.Error()
			}
			writeJSON(w, 500, body)
			return
		}
		ev.Decision = "allow"
		s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeSucceeded, Version: rev.Version})
		writeJSON(w, 201, map[string]any{"revision": rev.ID, "version": rev.Version, "signature": rev.Signature})
	})
	mux.HandleFunc("/api/v1/gateway/policy/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, 200, s.PublishStatus(r.Context()))
	})
	mux.HandleFunc("/api/v1/gateway/policy/revisions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 100 {
			limit = 20
		}
		if s.pg == nil {
			writeJSON(w, 200, map[string]any{"items": s.RevisionSummaries(limit)})
			return
		}
		items, err := s.pg.ListRevisions(r.Context(), limit)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"items": items})
	})
	mux.HandleFunc("/api/v1/gateway/policy/rollback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			RevisionID int `json:"revision_id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil || body.RevisionID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_body"})
			return
		}
		ev := controlEvent(r, ActionPolicyRollback, strconv.Itoa(body.RevisionID))
		rev, err := s.RollbackRevision(r.Context(), body.RevisionID)
		switch {
		case errors.Is(err, ErrRevisionNotFound):
			ev.Decision = "deny"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: "revision_not_found"})
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "revision_not_found"})
		case err != nil:
			ev.Decision = "deny"
			s.recordControlAudit(r.Context(), ControlAuditEvent{Event: ev, Outcome: ControlOutcomeDenied, Reason: "rollback_failed"})
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "rollback_failed"})
		default:
			ev.Decision = "allow"
			s.recordControlAudit(r.Context(), ControlAuditEvent{
				Event: ev, Outcome: ControlOutcomeSucceeded,
				Version: rev.Version, SourceRevisionID: body.RevisionID,
			})
			writeJSON(w, http.StatusCreated, map[string]any{
				"revision":        rev.ID,
				"version":         rev.Version,
				"source_revision": body.RevisionID,
			})
		}
	})
	mux.HandleFunc("/api/v1/gateway/audit", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		filter, code := parseAuditQuery(r)
		if code != "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": code})
			return
		}
		if s.pg != nil {
			want := limit
			if want <= 0 || want > 200 {
				want = 50
			}
			orgID, err := s.pg.orgID()
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			filter.OrganizationID = orgID
			filter.Limit = want
			filter.Offset = offset
			items, hasMore, err := persist.QueryAuditEvents(r.Context(), s.pg.pool, filter)
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			total, err := persist.CountAuditEvents(r.Context(), s.pg.pool, filter)
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			kindCounts, err := persist.CountAuditKinds(r.Context(), s.pg.pool, filter)
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{
				"items": items, "has_more": hasMore, "total": total, "kind_counts": kindCounts,
			})
			return
		}
		// In-memory fallback (tests and deployments without audit storage):
		// filters are applied to the bounded recent ring, then paginated here.
		all := s.inMemoryAudit(filter.Decision, filter.From, filter.To)
		matches := filterAuditFallback(all, filter)
		kindFilter := filter.Kind
		filter.Kind = ""
		kindCounts := map[string]int64{
			audit.KindRequest: 0, audit.KindBodyRead: 0,
			audit.KindManagement: 0, audit.KindOther: 0,
		}
		for _, ev := range filterAuditFallback(all, filter) {
			kindCounts[audit.Classify(ev)]++
		}
		filter.Kind = kindFilter
		total := len(matches)
		if offset < 0 {
			offset = 0
		}
		if offset > total {
			offset = total
		}
		want := limit
		if want <= 0 || want > 200 {
			want = 50
		}
		end := offset + want
		if end > total {
			end = total
		}
		writeJSON(w, 200, map[string]any{
			"items": matches[offset:end], "has_more": end < total,
			"total": total, "kind_counts": kindCounts,
		})
	})
	mux.HandleFunc("/api/v1/gateway/audit/export", s.handleAuditExport)
	mux.HandleFunc("/api/v1/gateway/requests/", s.handleRelatedEvents)
	mux.HandleFunc("/api/v1/gateway/routes", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var body struct {
				Items []routing.Route `json:"items"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSON(w, 400, map[string]string{"error": "invalid_body"})
				return
			}
			for i := range body.Items {
				if body.Items[i].ID == "" {
					body.Items[i].ID = body.Items[i].EffectiveID()
				}
			}
			if err := s.UpdateRoutes(r.Context(), body.Items); err != nil {
				writeConfigError(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"items": body.Items, "dirty": true})
			return
		}
		routes, _ := s.Config()
		for i := range routes {
			if routes[i].ID == "" {
				routes[i].ID = routes[i].EffectiveID()
			}
		}
		writeJSON(w, 200, map[string]any{"items": routes})
	})
	mux.HandleFunc("/api/v1/gateway/providers", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			var body struct {
				Items []policy.Provider `json:"items"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSON(w, 400, map[string]string{"error": "invalid_body"})
				return
			}
			if err := s.UpdateProviders(r.Context(), body.Items); err != nil {
				writeConfigError(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"items": body.Items, "dirty": true})
			return
		}
		_, providers := s.Config()
		writeJSON(w, 200, map[string]any{"items": providers})
	})
	mux.HandleFunc("/api/v1/gateway/traces", func(w http.ResponseWriter, r *http.Request) {
		if s.traces == nil {
			writeJSON(w, 200, trace.Page{Items: []trace.Trace{}})
			return
		}
		search := strings.TrimSpace(r.URL.Query().Get("q"))
		status := strings.TrimSpace(r.URL.Query().Get("status"))
		switch status {
		case "", "blocked", "error":
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_status"})
			return
		}
		q := trace.Query{
			From:   parseTimeOr(r.URL.Query().Get("from"), time.Now().Add(-24*time.Hour)),
			To:     parseTimeOr(r.URL.Query().Get("to"), time.Now()),
			AppID:  r.URL.Query().Get("app"),
			Model:  r.URL.Query().Get("model"),
			Cursor: r.URL.Query().Get("cursor"),
		}
		q.Limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
		// Offset is kept for compatibility; the store prefers Cursor when set.
		q.Offset, _ = strconv.Atoi(r.URL.Query().Get("offset"))
		if q.Offset < 0 {
			q.Offset = 0
		}
		var page trace.Page
		var err error
		if search != "" || status != "" {
			fs, ok := s.traces.(traceFilterStore)
			if !ok {
				// Never silently drop a filter: an unfiltered page would look
				// like a completed search to the caller.
				writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "filter_not_supported"})
				return
			}
			page, err = fs.QueryFiltered(r.Context(), persist.TraceFilter{Query: q, Search: search, Status: status})
		} else {
			page, err = s.traces.Query(r.Context(), q)
		}
		if errors.Is(err, trace.ErrInvalidCursor) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_cursor"})
			return
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if page.Items == nil {
			page.Items = []trace.Trace{}
		}
		writeJSON(w, 200, page)
	})
	mux.HandleFunc("/api/v1/gateway/traces/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/gateway/traces/")
		id = strings.TrimSuffix(id, "/content")
		if id == "" || strings.Contains(id, "/") || !strings.HasSuffix(r.URL.Path, "/content") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
			return
		}
		if s.content == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "content_store_disabled"})
			return
		}
		if len(s.kek) != 32 {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "kek_not_configured"})
			return
		}
		sealed, ok, err := s.content.GetContent(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read_failed"})
			return
		}
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "content_not_captured"})
			return
		}
		payload, err := s.openSealed(sealed, upstream.TraceContentAAD(id))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "content_unreadable"})
			return
		}
		var captured trace.CapturedContent
		if err := json.Unmarshal(payload, &captured); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid_content"})
			return
		}
		// Reading captured bodies is a sensitive action: audit every successful
		// read with the trace id, never the body. The read fails closed when the
		// audit cannot be persisted.
		readEvent := audit.Event{
			EventID:    newAuditEventID("trace-content", id),
			OccurredAt: time.Now().UTC(),
			Decision:   "allow",
			Action:     ActionTraceContentRead,
			RequestID:  id,
		}
		withActor(&readEvent, r)
		if err := s.recordReadAudit(r.Context(), readEvent); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "audit_failed"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]string{
			"request":  string(captured.Request),
			"response": string(captured.Response),
		})
	})
	mux.HandleFunc("/api/v1/gateway/usage", func(w http.ResponseWriter, r *http.Request) {
		if s.pg == nil {
			writeJSON(w, 200, UsageSummary{})
			return
		}
		f := usageFilter(r)
		since := parseTimeOr(r.URL.Query().Get("from"), time.Now().Add(-24*time.Hour))
		u, err := s.pg.UsageSummary(r.Context(), since, f)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, u)
	})
	mux.HandleFunc("/api/v1/gateway/usage/health", func(w http.ResponseWriter, r *http.Request) {
		// Derived health metrics, not a measured detection-coverage audit; the
		// console labels the coverage block accordingly. See persist.Health.
		if s.traces == nil {
			writeJSON(w, 200, persist.Health{})
			return
		}
		f := usageFilter(r)
		since := parseTimeOr(r.URL.Query().Get("from"), time.Now().Add(-24*time.Hour))
		h, err := s.traces.HealthFiltered(r.Context(), since, f)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, h)
	})
	mux.HandleFunc("/api/v1/gateway/usage/series", func(w http.ResponseWriter, r *http.Request) {
		if s.traces == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}})
			return
		}
		f := usageFilter(r)
		since := parseTimeOr(r.URL.Query().Get("from"), time.Now().Add(-24*time.Hour))
		items, err := s.traces.SeriesFiltered(r.Context(), since, f)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if items == nil {
			items = []persist.SeriesPoint{}
		}
		writeJSON(w, 200, map[string]any{"items": items})
	})
	mux.HandleFunc("/api/v1/gateway/usage/models", func(w http.ResponseWriter, r *http.Request) {
		if s.traces == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}})
			return
		}
		f := usageFilter(r)
		since := parseTimeOr(r.URL.Query().Get("from"), time.Now().Add(-24*time.Hour))
		items, err := s.traces.ModelsFiltered(r.Context(), since, f)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if items == nil {
			items = []persist.ModelUsage{}
		}
		writeJSON(w, 200, map[string]any{"items": items})
	})
	return mux
}

// publishRevision builds and persists a new bundle revision. The revision only
// counts as published once the revision store accepts it: on failure the
// in-memory publish is rolled back so the store stays dirty and the gateway
// keeps serving the last persisted bundle.
func (s *Store) publishRevision(ctx context.Context, sig Signer) (Revision, error) {
	if sig == nil {
		return Revision{}, ErrSigningKeyMissing
	}
	// Every bundle publish signs the current platform DLP policy. Without this
	// refresh, a key create/disable that auto-publishes right after a policy
	// change would re-sign the rules loaded at startup and could clear the
	// pending-change flag while shipping a stale policy to the data plane.
	if err := s.reloadPolicy(ctx, policyReloadQuiet); err != nil {
		return Revision{}, fmt.Errorf("refresh policy: %w", err)
	}
	// A restarted process must resume from the persisted version instead of
	// reusing labels the data plane may have already cached via ETag.
	if err := s.ensureVersionRestored(ctx); err != nil {
		return Revision{}, fmt.Errorf("restore version: %w", err)
	}
	rev, err := s.Publish(sig, 24*time.Hour)
	if err != nil {
		return Revision{}, err
	}
	if rs := s.revisionStoreForWrite(); rs != nil {
		if err := rs.SaveRevision(ctx, rev); err != nil {
			s.markPublishFailed(rev)
			return Revision{}, fmt.Errorf("save revision: %w", err)
		}
	}
	return rev, nil
}

// writeConfigError maps configuration validation failures to 400 and storage
// failures to 500. The message is returned verbatim, matching the rest of the
// control-plane API.
func writeConfigError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, ErrInvalidConfig) {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// bundleETag derives the HTTP entity tag from the bundle content itself. It is
// deliberately independent of the revision label: after a restart a reused
// label can no longer make a changed bundle look identical to the data plane.
func bundleETag(raw []byte) string {
	sum := sha256.Sum256(raw)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// etagMatches implements If-None-Match comparison for a single strong ETag,
// accepting comma-separated lists, weak prefixes and "*".
func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "W/")
		if part == etag || part == "*" {
			return true
		}
	}
	return false
}

func (s *Store) controlAuthorized(r *http.Request, scope tokenScope) bool {
	token := s.tokenFor(scope)
	if len(token) == 0 {
		return false
	}
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, prefix) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(auth[len(prefix):])), token) == 1
}

func (s *Store) latestRevision(ctx context.Context) (Revision, bool, error) {
	if s.pg == nil {
		rev, ok := s.CurrentRevision()
		return rev, ok, nil
	}
	rev, err := s.pg.LatestRevision(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return Revision{}, false, nil
	}
	return rev, err == nil, err
}

func parseTimeOr(raw string, fallback time.Time) time.Time {
	if raw == "" {
		return fallback
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if sec, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(sec, 0)
	}
	return fallback
}

// newAuditEventID returns a unique audit event id for one gateway audit row.
// Repeated control actions and sensitive body reads of the same record must each
// produce a distinct row, so the id carries a random suffix instead of relying
// on id-only deduplication.
func newAuditEventID(prefix, id string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		if id == "" {
			return fmt.Sprintf("%s:%d", prefix, time.Now().UnixNano())
		}
		return fmt.Sprintf("%s:%s:%d", prefix, id, time.Now().UnixNano())
	}
	if id == "" {
		return prefix + ":" + hex.EncodeToString(buf)
	}
	return prefix + ":" + id + ":" + hex.EncodeToString(buf)
}

// actorFromRequest reads the internal router actor headers. Only an explicit
// user or api_key actor with a non-empty id is honored; anything else keeps the
// previous (empty) attribution so a malformed header cannot claim a non-user
// actor. The name is recorded for the ledger snapshot only, never used for
// authorization.
func actorFromRequest(r *http.Request) (kind, id, name string) {
	kind = strings.TrimSpace(r.Header.Get(ActorTypeHeader))
	if kind != ActorKindUser && kind != ActorKindAPIKey {
		return "", "", ""
	}
	id = strings.TrimSpace(r.Header.Get(ActorIDHeader))
	if id == "" {
		return "", "", ""
	}
	return kind, id, strings.TrimSpace(r.Header.Get(ActorNameHeader))
}

// withActor copies the internal router actor headers onto an audit event.
func withActor(ev *audit.Event, r *http.Request) {
	ev.ActorType, ev.ActorID, ev.ActorName = actorFromRequest(r)
}

// controlEvent starts a control-plane audit event with a unique id. Callers add
// only identifiers (key/app/version) and the decision; secrets and request
// bodies are never part of a control event.
func controlEvent(r *http.Request, action, id string) audit.Event {
	ev := audit.Event{
		EventID:    newAuditEventID(action, id),
		OccurredAt: time.Now().UTC(),
		Action:     action,
	}
	withActor(&ev, r)
	return ev
}

// recordReadAudit persists a captured-body read audit event. Unlike best-effort
// pipeline audits, a failure here is returned to the caller: the handler must
// not hand out plaintext when the read cannot be recorded.
func (s *Store) recordReadAudit(ctx context.Context, ev audit.Event) error {
	if s.pg != nil {
		if err := s.pg.RecordAudit(ctx, ev); err != nil {
			slog.Warn("gateway body read audit failed", "action", ev.Action, "request_id", ev.RequestID, "error", err)
			return err
		}
	} else {
		s.RecordAudit(ev)
	}
	// The gateway_audit row is durable, so a ledger failure is logged but the
	// body is still returned: the read has already been recorded.
	s.appendLedgerAudit(ctx, ControlAuditEvent{Event: ev, Outcome: ControlOutcomeSucceeded})
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
