package httptransport

import (
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// findingTraceResponse 是 GET /findings/{id}/trace 的返回结构。节点只包含
// 类型、文件、行、列、标签与严重度，不包含完整源码。
type findingTraceResponse struct {
	FindingID   string                 `json:"finding_id"`
	ContentHash string                 `json:"content_hash"`
	Origin      string                 `json:"origin,omitempty"`
	Truncated   bool                   `json:"truncated"`
	Nodes       []assessment.TraceNode `json:"nodes"`
	Edges       []assessment.TraceEdge `json:"edges"`
}

func (s *server) handleGetFindingTrace(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	trace, err := s.assessments.GetFindingTrace(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, assessment.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "发现不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询数据流失败")
		return
	}
	// 无 trace 的 finding 返回空图，而不是错误。
	if trace.Nodes == nil {
		trace.Nodes = []assessment.TraceNode{}
	}
	if trace.Edges == nil {
		trace.Edges = []assessment.TraceEdge{}
	}
	writeJSON(w, http.StatusOK, findingTraceResponse{
		FindingID:   r.PathValue("id"),
		ContentHash: trace.ContentHash,
		Origin:      trace.Origin,
		Truncated:   trace.Truncated,
		Nodes:       trace.Nodes,
		Edges:       trace.Edges,
	})
}
