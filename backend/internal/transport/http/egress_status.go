package httptransport

import (
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// handleEgressSummary returns the organization-wide model endpoint egress
// status. Counts are evidence-based: an expected block is only "blocked" when
// a layer reported applied or partial.
func (s *server) handleEgressSummary(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.modelEgress == nil {
		writeJSON(w, http.StatusOK, inventory.ModelEgressSummary{
			ByLayer: []inventory.ModelEgressLayerSummary{},
		})
		return
	}
	summary, err := s.modelEgress.SummarizeModelEgress(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "汇总模型访问控制状态失败")
		return
	}
	if summary.ByLayer == nil {
		summary.ByLayer = []inventory.ModelEgressLayerSummary{}
	}
	writeJSON(w, http.StatusOK, summary)
}
