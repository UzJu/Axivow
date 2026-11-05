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

// sandboxTaskCancelStore is the optional capability used when the sandbox
// switch is turned off: queued non-manual tasks are withdrawn in the same
// request instead of waiting for the next sweep.
type sandboxTaskCancelStore interface {
	CancelAutoSandboxTasks(ctx context.Context, orgID, reason string) (int, error)
}

// skillAssessmentSettingsJSON is the wire shape. UpdatedAt is a pointer so an
// organization without a saved row omits updated_at instead of sending the
// zero timestamp of the YAML defaults. CancelledCount is PUT-only: it reports
// how many queued sandbox tasks were withdrawn with the switch change.
type skillAssessmentSettingsJSON struct {
	AutoEnabled        bool                `json:"auto_enabled"`
	SandboxEnabled     bool                `json:"sandbox_enabled"`
	SandboxTrigger     string              `json:"sandbox_trigger"`
	SandboxMinSeverity assessment.Severity `json:"sandbox_min_severity"`
	Source             string              `json:"source"`
	UpdatedAt          *time.Time          `json:"updated_at,omitempty"`
	CancelledCount     *int                `json:"cancelled_count,omitempty"`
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
			if s.logger != nil {
				s.logger.Warn("读取沙箱队列统计失败", "error", err)
			}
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
	// 关闭沙箱时同一请求内取消非手动排队任务，避免新提交的关闭状态要等到
	// 下一轮 Sweeper 才生效。取消失败不回滚已保存的设置（Sweeper 会重试）。
	cancelledCount := 0
	if before.SandboxEnabled && !saved.SandboxEnabled {
		if cancelStore, ok := s.assessments.(sandboxTaskCancelStore); ok {
			n, err := cancelStore.CancelAutoSandboxTasks(r.Context(), p.User.OrganizationID, "sandbox_disabled")
			if err != nil {
				if s.logger != nil {
					s.logger.Warn("取消排队沙箱任务失败", "org", p.User.OrganizationID, "error", err)
				}
			}
			cancelledCount = n
		}
	}
	s.recordAudit(r, "assessment.settings.update", "organization", p.User.OrganizationID, "success",
		map[string]any{
			"before": skillAssessmentSettingsAuditValues(before),
			"after":  skillAssessmentSettingsAuditValues(saved),
		})
	if cancelledCount > 0 {
		s.recordAudit(r, "assessment.sandbox.cancel", "organization", p.User.OrganizationID, "success",
			map[string]any{"reason": "sandbox_disabled", "cancelled_count": cancelledCount})
	}
	payload := newSkillAssessmentSettingsJSON(saved)
	payload.CancelledCount = &cancelledCount
	writeJSON(w, http.StatusOK, payload)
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
