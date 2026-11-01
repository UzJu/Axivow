package httptransport

import (
	"context"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

type availableAssessmentModel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
}
type assessmentReadiness struct {
	Models         []availableAssessmentModel `json:"models"`
	DefaultProfile string                     `json:"default_profile,omitempty"`

	Static         bool   `json:"static"`
	AI             bool   `json:"ai"`
	AIReason       string `json:"ai_reason,omitempty"`
	ModelName      string `json:"model_name,omitempty"`
	ProviderName   string `json:"provider_name,omitempty"`
	ConfigRevision string `json:"config_revision,omitempty"`
	Sandbox        bool   `json:"sandbox"`
}

func (s *server) readiness() assessmentReadiness {
	result := assessmentReadiness{Static: true, Sandbox: s.sandboxConfigured, Models: []availableAssessmentModel{}}
	models := s.models
	if s.modelManager != nil {
		var err error
		models, err = s.modelManager.Current()
		if err != nil {
			result.AIReason = "configuration_unavailable"
			return result
		}
	}
	view := models.View()
	if len(view.Profiles) == 0 {
		result.AIReason = "no_models"
		return result
	}
	result.DefaultProfile = view.DefaultProfile
	for _, profile := range view.Profiles {
		name := profile.Name
		if name == "" {
			name = profile.Model
		}
		result.Models = append(result.Models, availableAssessmentModel{profile.ID, name, profile.Provider})
	}
	if view.DefaultProfile == "" {
		result.AIReason = "default_model_missing"
		return result
	}
	profile, err := models.ResolveProfile("")
	if err != nil {
		result.AIReason = "model_unavailable"
		return result
	}
	result.AI = true
	result.ModelName = profile.Name
	if result.ModelName == "" {
		result.ModelName = profile.Model
	}
	result.ConfigRevision = view.Revision
	for _, p := range view.Providers {
		if p.ID == profile.Provider {
			result.ProviderName = p.Name
			if result.ProviderName == "" {
				result.ProviderName = p.ID
			}
		}
	}
	return result
}
func (s *server) handleAssessmentReadiness(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.readiness())
}
func (s *server) handleAssetAssessments(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	store, ok := s.assessments.(interface {
		ListAssetAssessmentRuns(context.Context, string, string) ([]assessment.Run, error)
	})
	if !ok {
		writeError(w, r, 503, "unavailable", "检测历史暂不可用")
		return
	}
	runs, err := store.ListAssetAssessmentRuns(r.Context(), principal.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		writeError(w, r, 500, "internal_error", "无法加载检测历史")
		return
	}
	if runs == nil {
		runs = []assessment.Run{}
	}
	writeList(w, runs, "")
}
