package httptransport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// recordAudit appends a scrubbed audit record for the authenticated caller.
// It is best-effort: an audit write failure never fails the originating
// request, but is logged by the caller when relevant.
func (s *server) recordAudit(r *http.Request, action, targetType, targetID, result string, diff map[string]any) {
	p, ok := principalFrom(r.Context())
	if !ok || s.identity == nil {
		return
	}
	_ = s.identity.AppendAudit(r.Context(), p.User.OrganizationID, audit.Record{
		ActorID:    p.User.ID,
		ActorType:  "user",
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		RequestID:  requestIDFrom(r.Context()),
		Result:     result,
		Diff:       diff,
	})
}

// auditListResponse is the audit ledger payload. Summary covers the time
// range only and is sent on the first page so "load more" stays cheap.
type auditListResponse struct {
	Items      []audit.Record `json:"items"`
	NextCursor *string        `json:"next_cursor"`
	Summary    *audit.Summary `json:"summary,omitempty"`
}

func (s *server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter, err := parseAuditFilter(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	records, next, err := s.identity.ListAuditRecords(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		if errors.Is(err, audit.ErrInvalidCursor) {
			writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询审计失败")
		return
	}
	if records == nil {
		records = []audit.Record{}
	}
	resp := auditListResponse{Items: records}
	if next != "" {
		resp.NextCursor = &next
	}
	if filter.Cursor == "" {
		summary, err := s.identity.SummarizeAudit(r.Context(), p.User.OrganizationID, filter.Since, filter.Until)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "汇总审计失败")
			return
		}
		resp.Summary = &summary
	}
	writeJSON(w, http.StatusOK, resp)
}

func parseAuditFilter(r *http.Request) (audit.Filter, error) {
	q := r.URL.Query()
	filter := audit.Filter{
		Cursor:     q.Get("cursor"),
		Limit:      parseLimit(r),
		ActorID:    strings.TrimSpace(q.Get("actor_id")),
		Action:     strings.TrimSpace(q.Get("action")),
		TargetType: strings.TrimSpace(q.Get("target_type")),
		Outcome:    strings.TrimSpace(q.Get("outcome")),
	}
	switch filter.Outcome {
	case "", audit.OutcomeSuccess, audit.OutcomeRequested, audit.OutcomeUnavailable, audit.OutcomeFailed:
	default:
		return filter, errors.New("outcome 需要为 success、requested、unavailable 或 failed")
	}
	if raw := q.Get("since"); raw != "" {
		since, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return filter, errors.New("since 需要 RFC 3339 时间")
		}
		filter.Since = &since
	}
	if raw := q.Get("until"); raw != "" {
		until, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return filter, errors.New("until 需要 RFC 3339 时间")
		}
		filter.Until = &until
	}
	if filter.Since != nil && filter.Until != nil && !filter.Until.After(*filter.Since) {
		return filter, errors.New("until 必须晚于 since")
	}
	return filter, nil
}

// ---------------------------------------------------------------- ledger

// auditEventsResponse is the ledger listing envelope. chain_head lets the
// console show the current append cursor next to the page.
type auditEventsResponse struct {
	Items      []audit.Entry   `json:"items"`
	NextCursor *string         `json:"next_cursor"`
	ChainHead  audit.ChainHead `json:"chain_head"`
}

// ledgerOutcomes is the append-only ledger vocabulary accepted by filters.
var ledgerOutcomes = map[string]bool{
	audit.OutcomeRequested:    true,
	audit.OutcomeApproved:     true,
	audit.OutcomeDenied:       true,
	audit.OutcomeDispatched:   true,
	audit.OutcomeAcknowledged: true,
	audit.OutcomeExecuting:    true,
	audit.OutcomeSucceeded:    true,
	audit.OutcomePartial:      true,
	audit.OutcomeFailed:       true,
	audit.OutcomeUnsupported:  true,
	audit.OutcomeExpired:      true,
	audit.OutcomeRecovered:    true,
	audit.OutcomeVerified:     true,
}

func (s *server) handleListAuditEvents(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	if s.ledger == nil {
		writeError(w, r, http.StatusServiceUnavailable, "audit_ledger_unavailable", "审计账本暂不可用")
		return
	}
	filter, err := parseLedgerFilter(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	entries, next, err := s.ledger.ListAuditEvents(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		if errors.Is(err, audit.ErrInvalidCursor) {
			writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询审计账本失败")
		return
	}
	head, err := s.ledger.AuditChainHead(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取审计链头失败")
		return
	}
	if entries == nil {
		entries = []audit.Entry{}
	}
	resp := auditEventsResponse{Items: entries, ChainHead: head}
	if next != "" {
		resp.NextCursor = &next
	}
	writeJSON(w, http.StatusOK, resp)
}

func parseLedgerFilter(r *http.Request) (audit.ListFilter, error) {
	q := r.URL.Query()
	filter := audit.ListFilter{
		Cursor:     strings.TrimSpace(q.Get("cursor")),
		Limit:      parseLimit(r),
		Action:     strings.TrimSpace(q.Get("action")),
		TargetType: strings.TrimSpace(q.Get("target_type")),
		TargetID:   strings.TrimSpace(q.Get("target_id")),
		RequestID:  strings.TrimSpace(q.Get("request_id")),
		CommandID:  strings.TrimSpace(q.Get("command_id")),
		ApprovalID: strings.TrimSpace(q.Get("approval_id")),
		ChainID:    strings.TrimSpace(q.Get("chain_id")),
		Outcome:    strings.TrimSpace(q.Get("outcome")),
	}
	if filter.Outcome != "" && !ledgerOutcomes[filter.Outcome] {
		return filter, errors.New("outcome 需要为账本结果码")
	}
	since, err := parseLedgerTime(q.Get("since"), "since")
	if err != nil {
		return filter, err
	}
	until, err := parseLedgerTime(q.Get("until"), "until")
	if err != nil {
		return filter, err
	}
	if since != nil && until != nil && !until.After(*since) {
		return filter, errors.New("until 必须晚于 since")
	}
	filter.Since = since
	filter.Until = until
	return filter, nil
}

// auditVerifyResponse includes both the ledger Verification fields and the
// legacy OpenAPI verify fields (valid, chain_id, verified_at) so existing
// clients keep working.
type auditVerifyResponse struct {
	OK         bool      `json:"ok"`
	Valid      bool      `json:"valid"`
	Checked    int       `json:"checked"`
	FirstSeq   int64     `json:"first_seq"`
	LastSeq    int64     `json:"last_seq"`
	FailureSeq int64     `json:"failure_seq,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	ChainID    string    `json:"chain_id"`
	HeadSeq    int64     `json:"head_seq"`
	HeadHash   string    `json:"head_hash"`
	VerifiedAt time.Time `json:"verified_at"`
	Note       string    `json:"note"`
}

func (s *server) handleVerifyAudit(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	if s.ledger == nil {
		writeError(w, r, http.StatusServiceUnavailable, "audit_ledger_unavailable", "审计账本暂不可用")
		return
	}
	q := r.URL.Query()
	fromSeq, err := parseSeqParam(q.Get("from_seq"), "from_seq")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	toSeq, err := parseSeqParam(q.Get("to_seq"), "to_seq")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if fromSeq > 0 && toSeq > 0 && toSeq < fromSeq {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "to_seq 不能小于 from_seq")
		return
	}

	verification, err := s.ledger.VerifyAuditChain(r.Context(), p.User.OrganizationID, fromSeq, toSeq)
	if err != nil && verification.Reason == "" {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "校验审计链失败")
		return
	}
	head, err := s.ledger.AuditChainHead(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取审计链头失败")
		return
	}
	headSeq := head.NextSeq - 1
	if headSeq < 0 {
		headSeq = 0
	}
	writeJSON(w, http.StatusOK, auditVerifyResponse{
		OK:         verification.OK,
		Valid:      verification.OK,
		Checked:    verification.Checked,
		FirstSeq:   verification.FirstSeq,
		LastSeq:    verification.LastSeq,
		FailureSeq: verification.FailureSeq,
		Reason:     verification.Reason,
		ChainID:    "default",
		HeadSeq:    headSeq,
		HeadHash:   head.LastHash,
		VerifiedAt: time.Now().UTC(),
		Note:       "仅证明链内一致性；外部篡改发现依赖 WORM 或签名锚定。",
	})
}

// auditExportMaxRecords bounds a synchronous export. It keeps one request from
// holding a connection and memory for an unbounded ledger range.
const auditExportMaxRecords = 10000

type auditExportRequest struct {
	Format     string `json:"format"`
	ChainID    string `json:"chain_id"`
	FromSeq    int64  `json:"from_seq"`
	ToSeq      int64  `json:"to_seq"`
	Since      string `json:"since"`
	Until      string `json:"until"`
	Action     string `json:"action"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	RequestID  string `json:"request_id"`
	CommandID  string `json:"command_id"`
	ApprovalID string `json:"approval_id"`
	Outcome    string `json:"outcome"`
}

func (s *server) handleExportAudit(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	if s.ledger == nil {
		writeError(w, r, http.StatusServiceUnavailable, "audit_ledger_unavailable", "审计账本暂不可用")
		return
	}
	var req auditExportRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "导出参数无效")
		return
	}
	if req.Format != "" && req.Format != "jsonl" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "format 目前只支持 jsonl")
		return
	}
	if req.FromSeq < 0 || req.ToSeq < 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "seq 范围不能为负数")
		return
	}
	if req.Outcome != "" && !ledgerOutcomes[req.Outcome] {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "outcome 需要为账本结果码")
		return
	}
	if req.FromSeq > 0 && req.ToSeq > 0 && req.ToSeq < req.FromSeq {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "to_seq 不能小于 from_seq")
		return
	}
	since, err := parseLedgerTime(req.Since, "since")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	until, err := parseLedgerTime(req.Until, "until")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if since != nil && until != nil && !until.After(*since) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "until 必须晚于 since")
		return
	}

	filter := audit.ListFilter{
		Limit:      auditExportMaxRecords + 1,
		Action:     strings.TrimSpace(req.Action),
		TargetType: strings.TrimSpace(req.TargetType),
		TargetID:   strings.TrimSpace(req.TargetID),
		RequestID:  strings.TrimSpace(req.RequestID),
		CommandID:  strings.TrimSpace(req.CommandID),
		ApprovalID: strings.TrimSpace(req.ApprovalID),
		ChainID:    strings.TrimSpace(req.ChainID),
		Outcome:    strings.TrimSpace(req.Outcome),
		FromSeq:    req.FromSeq,
		ToSeq:      req.ToSeq,
		Since:      since,
		Until:      until,
	}
	entries, _, err := s.ledger.ListAuditEvents(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "导出审计账本失败")
		return
	}
	if len(entries) > auditExportMaxRecords {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{
			Code:    "export_too_large",
			Message: "导出范围超过单次上限，请缩小时间或动作范围",
			Details: map[string]any{"max_records": auditExportMaxRecords},
		})
		return
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, entry := range entries {
		if err := enc.Encode(entry); err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "生成审计导出失败")
			return
		}
	}
	digest := sha256.Sum256(buf.Bytes())
	digestHex := hex.EncodeToString(digest[:])

	job := audit.ExportJob{
		Status:         "completed",
		Format:         "jsonl",
		Filter:         exportFilterMap(req),
		RequestedBy:    p.User.ID,
		ArtifactPath:   "inline",
		ArtifactSHA256: digestHex,
		RecordCount:    int64(len(entries)),
	}
	if err := s.ledger.AppendAuditExportJob(r.Context(), p.User.OrganizationID, job); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "记录审计导出任务失败")
		return
	}

	filename := fmt.Sprintf("axivow-audit-%s.jsonl", time.Now().UTC().Format("20060102T150405Z"))
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Audit-Export-Count", strconv.Itoa(len(entries)))
	w.Header().Set("X-Audit-Export-SHA256", digestHex)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func exportFilterMap(req auditExportRequest) map[string]any {
	out := map[string]any{"format": "jsonl"}
	for key, value := range map[string]string{
		"chain_id":    req.ChainID,
		"since":       req.Since,
		"until":       req.Until,
		"action":      req.Action,
		"target_type": req.TargetType,
		"target_id":   req.TargetID,
		"request_id":  req.RequestID,
		"command_id":  req.CommandID,
		"approval_id": req.ApprovalID,
		"outcome":     req.Outcome,
	} {
		if strings.TrimSpace(value) != "" {
			out[key] = strings.TrimSpace(value)
		}
	}
	if req.FromSeq > 0 {
		out["from_seq"] = req.FromSeq
	}
	if req.ToSeq > 0 {
		out["to_seq"] = req.ToSeq
	}
	return out
}

func parseLedgerTime(raw, name string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s 需要 RFC 3339 时间", name)
	}
	return &parsed, nil
}

func parseSeqParam(raw, name string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("%s 需要非负整数", name)
	}
	return value, nil
}
