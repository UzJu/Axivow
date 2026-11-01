package httptransport

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/assessment/astscan"
)

const (
	astDefaultDepth  = 3
	astParseTimeout  = 3 * time.Second
	astMaxFocusLine  = 10_000_000
	astMaxFileLength = 512
)

type skillASTViewResponse struct {
	ContentHash string             `json:"content_hash"`
	File        string             `json:"file"`
	Language    string             `json:"language"`
	Truncated   bool               `json:"truncated"`
	FocusNodeID string             `json:"focus_node_id"`
	Nodes       []astscan.ViewNode `json:"nodes"`
	Edges       []astscan.ViewEdge `json:"edges"`
}

func (s *server) handleSkillASTView(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	file := strings.TrimSpace(query.Get("file"))
	if !validArchiveFilePath(file) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "file 参数无效")
		return
	}
	focusLine := 0
	if raw := strings.TrimSpace(query.Get("focus_line")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || value > astMaxFocusLine {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "focus_line 参数无效")
			return
		}
		focusLine = value
	}
	depth := astDefaultDepth
	if raw := strings.TrimSpace(query.Get("depth")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > astscan.MaxViewDepth {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "depth 必须在 1 到 8 之间")
			return
		}
		depth = value
	}

	task, files, ok := s.skillRunFiles(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), astParseTimeout)
	defer cancel()
	view, err := assessment.BuildASTView(ctx, files, file, focusLine, depth)
	if err != nil {
		switch {
		case errors.Is(err, assessment.ErrASTFileNotFound):
			writeError(w, r, http.StatusNotFound, "file_not_found", "文件不在 Skill 归档内")
		case errors.Is(err, astscan.ErrViewUnsupported):
			writeError(w, r, http.StatusUnprocessableEntity, "unsupported_language", "仅支持 Python、JavaScript、TypeScript/TSX 文件")
		case errors.Is(err, astscan.ErrViewParse):
			writeError(w, r, http.StatusUnprocessableEntity, "parse_failed", "文件无法完成语法解析")
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			writeError(w, r, http.StatusGatewayTimeout, "parse_timeout", "语法解析超时")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "构建 AST 子图失败")
		}
		return
	}
	writeJSON(w, http.StatusOK, skillASTViewResponse{
		ContentHash: task.ContentHash,
		File:        file,
		Language:    view.Language,
		Truncated:   view.Truncated,
		FocusNodeID: view.FocusNodeID,
		Nodes:       view.Nodes,
		Edges:       view.Edges,
	})
}

// validArchiveFilePath 只接受归档内规范相对路径，拒绝绝对路径、盘符与穿越段。
func validArchiveFilePath(name string) bool {
	if name == "" || len(name) > astMaxFileLength {
		return false
	}
	if strings.ContainsAny(name, "\\\x00:") || path.IsAbs(name) {
		return false
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return path.Clean(name) == name
}
