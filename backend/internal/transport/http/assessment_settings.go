package httptransport

import (
	"context"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// skillAssessmentSettingsStore is the optional organization-scoped settings
// capability. It stays outside assessment.Store so read-only assessment stores
// keep compiling; callers report unavailable rather than faking defaults.
type skillAssessmentSettingsStore interface {
	GetSkillAssessmentSettings(ctx context.Context, orgID string) (assessment.SkillAssessmentSettings, error)
	SaveSkillAssessmentSettings(ctx context.Context, orgID string, item assessment.SkillAssessmentSettings, actorID string) (assessment.SkillAssessmentSettings, error)
}

// sandboxQueueStatsStore is an optional deployment-level queue metric used by
// the console to show Runner backlog. Stores without it simply omit "queue".
type sandboxQueueStatsStore interface {
	SandboxQueueStats(ctx context.Context) (assessment.SandboxQueueStats, error)
}

// skillAssessmentSettingsJSON is the wire shape. UpdatedAt is a pointer so an
// organization without a saved row omits updated_at instead of sending the
// zero timestamp of the YAML defaults.
type skillAssessmentSettingsJSON struct {
	AutoEnabled        bool                `json:"auto_enabled"`
	SandboxEnabled     bool                `json:"sandbox_enabled"`
	SandboxTrigger     string              `json:"sandbox_trigger"`
	SandboxMinSeverity assessment.Severity `json:"sandbox_min_severity"`
	Source             string              `json:"source"`
	UpdatedAt          *time.Time          `json:"updated_at,omitempty"`
}

func newSkillAssessmentSettingsJSON(item assessment.SkillAssessmentSettings) skillAssessmentSettingsJSON {
	payload := skillAssessmentSettingsJSON{
		AutoEnabled:        item.AutoEnabled,
		SandboxEnabled:     item.SandboxEnabled,
		SandboxTrigger:     item.SandboxTrigger,
		SandboxMinSeverity: item.SandboxMinSeverity,
		Source:             item.Source,
	}
	if !item.UpdatedAt.IsZero() {
		updated := item.UpdatedAt
		payload.UpdatedAt = &updated
	}
	return payload
}

func (s *server) skillAssessmentSettings() skillAssessmentSettingsStore {
	if store, ok := s.assessments.(skillAssessmentSettingsStore); ok {
		return store
	}
	return nil
}

// handleGetSkillAssessmentSettings returns the organization's effective
// settings plus Runner readiness. The console uses this envelope to render
// which values come from YAML defaults and whether the sandbox can be enabled.
func (s *server) handleGetSkillAssessmentSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.skillAssessmentSettings()
	if store == nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "评估设置暂不可用")
		return
	}
	item, err := store.GetSkillAssessmentSettings(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取评估设置失败")
		return
	}
	// Queue counts are deployment-wide: the Worker claims sandbox tasks
	// globally and this self-hosted product serves a single organization, so the
	// metric is deliberately not tenant-scoped. It is an auxiliary ops signal;
	// a stats query failure degrades to queue_error instead of blocking the
	// settings read/edit flow.
	sandbox := map[string]any{"configured": s.sandboxConfigured}
	if queueStore, ok := s.assessments.(sandboxQueueStatsStore); ok {
		stats, err := queueStore.SandboxQueueStats(r.Context())
		if err != nil {
			sandbox["queue_error"] = true
		} else {
			sandbox["queue"] = stats
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": newSkillAssessmentSettingsJSON(item),
		"sandbox":  sandbox,
	})
}

// handleSaveSkillAssessmentSettings persists organization overrides. Fields
// omitted from the body keep the current effective value; source and
// updated_at are server-owned and never taken from the client.
func (s *server) handleSaveSkillAssessmentSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.skillAssessmentSettings()
	if store == nil {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "评估设置暂不可用")
		return
	}
	before, err := store.GetSkillAssessmentSettings(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取评估设置失败")
		return
	}
	item := before
	if err := decodeJSON(w, r, &item); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	item.Source, item.UpdatedAt = "", time.Time{}
	if err := item.Validate(); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "评估设置取值无效")
		return
	}
	if item.SandboxEnabled && !s.sandboxConfigured {
		writeError(w, r, http.StatusConflict, "sandbox_unavailable", "沙箱 Runner 尚未配置")
		return
	}
	saved, err := store.SaveSkillAssessmentSettings(r.Context(), p.User.OrganizationID, item, p.User.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存评估设置失败")
		return
	}
	s.recordAudit(r, "assessment.settings.update", "organization", p.User.OrganizationID, "success",
		map[string]any{
			"before": skillAssessmentSettingsAuditValues(before),
			"after":  skillAssessmentSettingsAuditValues(saved),
		})
	writeJSON(w, http.StatusOK, newSkillAssessmentSettingsJSON(saved))
}

// skillAssessmentSettingsAuditValues is the audited projection: switches and
// their provenance only, never client-supplied source/updated_at.
func skillAssessmentSettingsAuditValues(item assessment.SkillAssessmentSettings) map[string]any {
	return map[string]any{
		"auto_enabled":         item.AutoEnabled,
		"sandbox_enabled":      item.SandboxEnabled,
		"sandbox_trigger":      item.SandboxTrigger,
		"sandbox_min_severity": string(item.SandboxMinSeverity),
		"source":               item.Source,
	}
}
