package httptransport

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
)

// auditExportFilter validates a request body shared by the synchronous and
// asynchronous export endpoints. The caller decides the record limit.
func auditExportFilter(req auditExportRequest) (audit.ListFilter, error) {
	if req.Format != "" && req.Format != "jsonl" {
		return audit.ListFilter{}, errors.New("format 目前只支持 jsonl")
	}
	if req.FromSeq < 0 || req.ToSeq < 0 {
		return audit.ListFilter{}, errors.New("seq 范围不能为负数")
	}
	if req.Outcome != "" && !ledgerOutcomes[req.Outcome] {
		return audit.ListFilter{}, errors.New("outcome 需要为账本结果码")
	}
	if req.FromSeq > 0 && req.ToSeq > 0 && req.ToSeq < req.FromSeq {
		return audit.ListFilter{}, errors.New("to_seq 不能小于 from_seq")
	}
	since, err := parseLedgerTime(req.Since, "since")
	if err != nil {
		return audit.ListFilter{}, err
	}
	until, err := parseLedgerTime(req.Until, "until")
	if err != nil {
		return audit.ListFilter{}, err
	}
	if since != nil && until != nil && !until.After(*since) {
		return audit.ListFilter{}, errors.New("until 必须晚于 since")
	}
	return audit.ListFilter{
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
	}, nil
}

type auditExportJobResponse struct {
	ID             string         `json:"id"`
	Status         string         `json:"status"`
	Format         string         `json:"format"`
	Filter         map[string]any `json:"filter,omitempty"`
	RecordCount    int64          `json:"record_count"`
	ArtifactSHA256 string         `json:"artifact_sha256,omitempty"`
	Signature      string         `json:"signature,omitempty"`
	KeyID          string         `json:"key_id,omitempty"`
	Error          string         `json:"error,omitempty"`
	Attempts       int            `json:"attempts"`
	DownloadURL    string         `json:"download_url,omitempty"`
	SignatureURL   string         `json:"signature_url,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	StartedAt      *time.Time     `json:"started_at,omitempty"`
	CompletedAt    *time.Time     `json:"completed_at,omitempty"`
}

func exportJobJSON(job audit.ExportJob) auditExportJobResponse {
	resp := auditExportJobResponse{
		ID:             job.ID,
		Status:         job.Status,
		Format:         job.Format,
		Filter:         job.Filter,
		RecordCount:    job.RecordCount,
		ArtifactSHA256: job.ArtifactSHA256,
		Signature:      job.Signature,
		KeyID:          job.KeyID,
		Error:          job.Error,
		Attempts:       job.Attempts,
		CreatedAt:      job.CreatedAt,
		StartedAt:      job.StartedAt,
		CompletedAt:    job.CompletedAt,
	}
	if job.Status == audit.ExportJobCompleted && job.ArtifactPath != "" {
		base := "/api/v1/audit/export-jobs/" + job.ID + "/download"
		resp.DownloadURL = base
		if job.SignaturePath != "" {
			resp.SignatureURL = base + "?kind=signature"
		}
	}
	return resp
}

// auditAdminStore returns the extended ledger surface or writes a 503.
func (s *server) auditAdminStore(w http.ResponseWriter, r *http.Request) (audit.LedgerAdminStore, bool) {
	if s.ledger == nil {
		writeError(w, r, http.StatusServiceUnavailable, "audit_ledger_unavailable", "审计账本暂不可用")
		return nil, false
	}
	admin, ok := s.ledger.(audit.LedgerAdminStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "audit_ledger_unavailable", "审计账本暂不可用")
		return nil, false
	}
	return admin, true
}

// handleCreateAuditExportJob queues an asynchronous signed export. The
// synchronous /audit/export endpoint keeps its bounded inline behavior.
func (s *server) handleCreateAuditExportJob(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	if s.auditExportDir == "" {
		writeError(w, r, http.StatusServiceUnavailable, "audit_export_disabled", "异步审计导出未配置")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	var req auditExportRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "导出参数无效")
		return
	}
	if _, err := auditExportFilter(req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	job, err := admin.CreateAuditExportJob(r.Context(), p.User.OrganizationID, audit.ExportJob{
		Status:      audit.ExportJobPending,
		Format:      "jsonl",
		Filter:      exportFilterMap(req),
		RequestedBy: p.User.ID,
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建审计导出任务失败")
		return
	}
	writeJSON(w, http.StatusAccepted, exportJobJSON(job))
}

func (s *server) handleGetAuditExportJob(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	job, err := admin.GetAuditExportJob(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, audit.ErrExportJobNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "导出任务不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取导出任务失败")
		return
	}
	writeJSON(w, http.StatusOK, exportJobJSON(job))
}

func (s *server) handleDownloadAuditExportJob(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	admin, ok := s.auditAdminStore(w, r)
	if !ok {
		return
	}
	job, err := admin.GetAuditExportJob(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, audit.ErrExportJobNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "导出任务不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取导出任务失败")
		return
	}
	if job.Status != audit.ExportJobCompleted {
		writeError(w, r, http.StatusConflict, "export_not_ready", "导出任务尚未完成")
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	path := job.ArtifactPath
	filename := "axivow-audit-" + job.ID + ".jsonl"
	contentType := "application/x-ndjson; charset=utf-8"
	if kind == "signature" {
		path = job.SignaturePath
		filename = "axivow-audit-" + job.ID + ".jsonl.sig"
		contentType = "text/plain; charset=utf-8"
	} else if kind != "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "kind 只能是 signature")
		return
	}
	if path == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "导出产物不存在")
		return
	}
	// Artifact paths come from the database; never serve a path outside the
	// configured export directory even if the row were tampered with.
	if s.auditExportDir == "" {
		writeError(w, r, http.StatusServiceUnavailable, "audit_export_disabled", "异步审计导出未配置")
		return
	}
	if !pathWithinDir(s.auditExportDir, path) {
		writeError(w, r, http.StatusForbidden, "forbidden", "导出产物路径无效")
		return
	}
	file, err := os.Open(path)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "导出产物不存在")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.IsDir() {
		writeError(w, r, http.StatusNotFound, "not_found", "导出产物不存在")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if kind != "signature" && job.ArtifactSHA256 != "" {
		w.Header().Set("X-Audit-Export-SHA256", job.ArtifactSHA256)
	}
	if job.KeyID != "" {
		w.Header().Set("X-Audit-Export-Key-ID", job.KeyID)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, file)
}

// pathWithinDir reports whether path resolves inside dir. Symlinks are
// resolved when both paths exist so a link inside the export directory cannot
// escape it.
func pathWithinDir(dir, path string) bool {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	absoluteDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	relative, err := filepath.Rel(absoluteDir, absolutePath)
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
