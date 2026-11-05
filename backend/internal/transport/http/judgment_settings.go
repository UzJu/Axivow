package httptransport

import (
	"context"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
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
	item := judgment.DefaultSettings()
	if err := decodeJSON(w, r, &item); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	item.Events = normalizeJudgmentEvents(item.Events)
	item.ProfileID = strings.TrimSpace(item.ProfileID)
	item.SessionMemory.Summary.ProfileID = strings.TrimSpace(item.SessionMemory.Summary.ProfileID)
	if item.DataPolicy == "" {
		item.DataPolicy = "redacted_excerpt"
	}
	if item.ContextProfile == "" {
		item.ContextProfile = "balanced"
	}
	if item.ContentSources == (judgment.ContentSources{}) {
		item.ContentSources = judgment.DefaultContentSources()
	}
	if item.MaxEvents == 0 {
		item.MaxEvents = 40
	}
	if item.MaxInputTokens == 0 {
		item.MaxInputTokens = 8000
	}
	if item.SessionMemory.RecentWindowEvents == 0 {
		item.SessionMemory.RecentWindowEvents = 20
	}
	if item.SessionMemory.RelevanceLimit == 0 {
		item.SessionMemory.RelevanceLimit = 20
	}
	if item.SessionMemory.MaxInputTokens == 0 {
		item.SessionMemory.MaxInputTokens = 12000
	}
	if item.SessionMemory.Summary.SegmentEvents == 0 {
		item.SessionMemory.Summary.SegmentEvents = 50
	}
	if item.SessionMemory.Summary.SegmentBytes == 0 {
		item.SessionMemory.Summary.SegmentBytes = 65536
	}
	if item.SessionMemory.Summary.MaxCallsPerSession == 0 {
		item.SessionMemory.Summary.MaxCallsPerSession = 40
	}
	if item.SessionMemory.Summary.MaxInputTokens == 0 {
		item.SessionMemory.Summary.MaxInputTokens = 12000
	}
	if item.SessionMemory.Summary.IdleTimeoutSeconds == 0 {
		item.SessionMemory.Summary.IdleTimeoutSeconds = 1800
	}
	if item.FailureMode == "" {
		item.FailureMode = "observe"
	}
	if item.DetectionPlan.Mode == "" {
		item.DetectionPlan = detection.DefaultPlan()
	}
	if item.DetectionPlan.CounterfactualMaxFlows == 0 {
		item.DetectionPlan.CounterfactualMaxFlows = detection.DefaultPlan().CounterfactualMaxFlows
	}
	if item.DetectionPlan.MaxModelCallsPerTurn == 0 {
		item.DetectionPlan.MaxModelCallsPerTurn = detection.DefaultPlan().MaxModelCallsPerTurn
	}
	if item.TimeoutMS < 100 || item.TimeoutMS > 180000 ||
		item.MinConfidence < 0 || item.MinConfidence > 1 ||
		item.RiskBlockThreshold < 0 || item.RiskBlockThreshold > 100 ||
		item.CanaryPercent < 0 || item.CanaryPercent > 100 ||
		(item.FailureMode != "observe" && item.FailureMode != "closed") ||
		(item.DataPolicy != "metadata_only" && item.DataPolicy != "redacted_excerpt") ||
		(item.ContextProfile != "minimal" && item.ContextProfile != "balanced" && item.ContextProfile != "extended") ||
		item.MaxEvents < 1 || item.MaxEvents > 200 ||
		item.MaxInputTokens < 1000 || item.MaxInputTokens > 32000 ||
		item.SessionMemory.RecentWindowEvents < 1 || item.SessionMemory.RecentWindowEvents > 200 ||
		item.SessionMemory.RelevanceLimit < 1 || item.SessionMemory.RelevanceLimit > 100 ||
		item.SessionMemory.MaxInputTokens < 1000 || item.SessionMemory.MaxInputTokens > 32000 ||
		item.SessionMemory.Summary.SegmentEvents < 1 || item.SessionMemory.Summary.SegmentEvents > 200 ||
		item.SessionMemory.Summary.SegmentBytes < 4096 || item.SessionMemory.Summary.SegmentBytes > 262144 ||
		item.SessionMemory.Summary.MaxCallsPerSession < 1 || item.SessionMemory.Summary.MaxCallsPerSession > 500 ||
		item.SessionMemory.Summary.MaxInputTokens < 1000 || item.SessionMemory.Summary.MaxInputTokens > 32000 ||
		item.SessionMemory.Summary.IdleTimeoutSeconds < 60 || item.SessionMemory.Summary.IdleTimeoutSeconds > 86400 ||
		(item.DetectionPlan.Mode != "shadow" && item.DetectionPlan.Mode != "primary") ||
		item.DetectionPlan.MaxFindings < 1 || item.DetectionPlan.MaxFindings > 16 ||
		item.DetectionPlan.FastMaxFacts < 1 || item.DetectionPlan.FastMaxFacts > 200 ||
		item.DetectionPlan.DeepMaxFacts < 1 || item.DetectionPlan.DeepMaxFacts > 500 ||
		item.DetectionPlan.MinConfidence < 0 || item.DetectionPlan.MinConfidence > 1 ||
		item.DetectionPlan.MaxModelCallsPerTurn < 1 || item.DetectionPlan.MaxModelCallsPerTurn > 3 ||
		item.DetectionPlan.CounterfactualMaxFlows < 0 || item.DetectionPlan.CounterfactualMaxFlows > 10 ||
		len(item.DetectionPlan.EmbeddingProfile) > 64 ||
		item.DetectionPlan.MaxTokensPerSession < 1000 || item.DetectionPlan.MaxTokensPerSession > 10000000 ||
		item.DetectionPlan.SamplingPercent < 0 || item.DetectionPlan.SamplingPercent > 100 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "研判配置范围无效")
		return
	}
	validSource := func(value string) bool {
		return value == "off" || value == "keys_only" || value == "digest" || value == "bounded" || value == "claims_only"
	}
	if !validSource(item.ContentSources.UserPrompt) ||
		!validSource(item.ContentSources.ToolInput) ||
		!validSource(item.ContentSources.ToolResult) ||
		!validSource(item.ContentSources.MemoryExcerpt) ||
		!validSource(item.ContentSources.MemorySummary) ||
		!validSource(item.ContentSources.RuleObservation) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "内容来源配置无效")
		return
	}
	if item.SessionMemory.Summary.Enabled && !item.SessionMemory.Enabled {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "启用语义摘要前必须先启用会话记忆")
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
		"session_memory_enabled": saved.SessionMemory.Enabled,
		"summary_enabled":        saved.SessionMemory.Summary.Enabled,
		"context_profile":        saved.ContextProfile,
		"content_sources":        saved.ContentSources,
		"semantic_detection":     saved.SemanticDetectionEnabled,
		"detection_mode":         saved.DetectionPlan.Mode,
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
