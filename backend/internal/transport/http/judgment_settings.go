package httptransport

import (
	"context"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

type judgmentSettingsStore interface {
	GetJudgmentSettings(context.Context, string) (judgment.Settings, error)
	SaveJudgmentSettings(context.Context, string, judgment.Settings) (judgment.Settings, error)
}

func (s *server) judgmentSettings() judgmentSettingsStore {
	if store, ok := s.runtime.(judgmentSettingsStore); ok {
		return store
	}
	return nil
}

func (s *server) handleGetJudgmentSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.judgmentSettings()
	if store == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判配置不可用")
		return
	}
	item, err := store.GetJudgmentSettings(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取研判配置失败")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *server) handleSaveJudgmentSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.judgmentSettings()
	if store == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判配置不可用")
		return
	}
	var item judgment.Settings
	if err := decodeJSON(w, r, &item); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	item.Events = normalizeJudgmentEvents(item.Events)
	if item.TimeoutMS < 100 || item.TimeoutMS > 180000 ||
		item.MinConfidence < 0 || item.MinConfidence > 1 ||
		item.RiskBlockThreshold < 0 || item.RiskBlockThreshold > 100 ||
		item.CanaryPercent < 0 || item.CanaryPercent > 100 ||
		(item.FailureMode != "observe" && item.FailureMode != "closed") {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "研判配置范围无效")
		return
	}
	saved, err := store.SaveJudgmentSettings(r.Context(), p.User.OrganizationID, item)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存研判配置失败")
		return
	}
	s.recordAudit(r, "runtime.judgment.settings.save", "runtime_judgment_settings", p.User.OrganizationID, "success", map[string]any{
		"enabled": saved.Enabled, "async_enabled": saved.AsyncEnabled,
		"timeout_ms": saved.TimeoutMS, "shadow": saved.Shadow,
	})
	writeJSON(w, http.StatusOK, saved)
}

func normalizeJudgmentEvents(events []string) []string {
	allowed := map[string]bool{
		"UserPromptSubmit": true, "PreToolUse": true, "PermissionRequest": true,
		"ConfigChange": true, "PostToolBatch": true,
		"preToolUse": true, "beforeSubmitPrompt": true, "beforeShellExecution": true,
		"beforeMCPExecution": true, "beforeReadFile": true, "beforeTabFileRead": true,
		"subagentStart": true, "tool.execute.before": true, "pre_tool_call": true,
		"TaskStart": true, "before_tool_call": true, "before_agent_run": true,
	}
	out := make([]string, 0, len(events))
	seen := map[string]bool{}
	for _, event := range events {
		event = strings.TrimSpace(event)
		if allowed[event] && !seen[event] {
			seen[event] = true
			out = append(out, event)
		}
	}
	return out
}
