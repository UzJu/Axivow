package httptransport

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// maxDetectionProductKeyLength bounds agent_product override keys. Product
// codes are short identifiers such as claude-code or deepseek-harness.
const maxDetectionProductKeyLength = 64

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
	// Older rows and stores return no overrides; serialize an empty object
	// instead of null so clients can index the map directly.
	if item.DetectionProductPlans == nil {
		item.DetectionProductPlans = map[string]detection.Plan{}
	}
	writeJSON(w, http.StatusOK, settingsResponse(item))
}

// settingsResponseBody 在保存的配置之外返回实际生效的正文来源：data_policy 是
// 上界，content_sources 只能收窄。控制台据此显示真实外发范围。
type settingsResponseBody struct {
	judgment.Settings
	EffectiveContentSources judgment.ContentSources `json:"effective_content_sources"`
	// Route is the server-derived behavior of the two customer switches. It
	// is read-only and cannot be used to widen publication or egress.
	Route judgment.ProtectionRoute `json:"route"`
}

func settingsResponse(item judgment.Settings) settingsResponseBody {
	return settingsResponseBody{
		Settings:                item,
		EffectiveContentSources: judgment.EffectiveContentSources(judgment.DataPolicy(item.DataPolicy), item.ContentSources),
		Route:                   item.Route(item.ProfileID != ""),
	}
}

// protectionSettingsBody is the only writable surface of the simplified
// runtime protection page. Pointers distinguish an omitted field from false;
// blocking_enabled is optional so older clients keep working unchanged.
type protectionSettingsBody struct {
	AsyncEnabled    *bool `json:"async_enabled"`
	ShadowEnabled   *bool `json:"shadow_enabled"`
	BlockingEnabled *bool `json:"blocking_enabled"`
	SettingsVersion int64 `json:"settings_version,omitempty"`
}

func (s *server) handleGetProtectionSettings(w http.ResponseWriter, r *http.Request) {
	s.handleGetJudgmentSettings(w, r)
}

func (s *server) handleSaveProtectionSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.judgmentSettings()
	if store == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判配置不可用")
		return
	}
	var body protectionSettingsBody
	if err := decodeJSON(w, r, &body); err != nil || body.AsyncEnabled == nil || body.ShadowEnabled == nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体必须包含 async_enabled 与 shadow_enabled")
		return
	}
	current, err := store.GetJudgmentSettings(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取研判配置失败")
		return
	}
	// A disabled async pipeline keeps the shadow preference for the next
	// enable; the caller may still write it, but it has no effect while off.
	saver, ok := any(store).(interface {
		SaveProtectionSettings(context.Context, string, bool, bool, *bool, int64) (judgment.Settings, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "简化防护配置不可用")
		return
	}
	saved, err := saver.SaveProtectionSettings(r.Context(), p.User.OrganizationID, *body.AsyncEnabled, *body.ShadowEnabled, body.BlockingEnabled, body.SettingsVersion)
	if errors.Is(err, judgment.ErrSettingsVersionConflict) {
		writeError(w, r, http.StatusConflict, "settings_version_conflict", "配置已被其他操作修改，请刷新后重试")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存防护配置失败")
		return
	}
	route := saved.Route(saved.ProfileID != "")
	diff := map[string]any{
		"async_enabled": saved.AsyncEnabled, "shadow_enabled": saved.ShadowEnabled,
		"settings_version": saved.SettingsVersion,
		"previous_async":   current.AsyncEnabled, "previous_shadow": current.ShadowEnabled,
		"previous_sync_enabled": current.Enabled, "blocking_state": route.BlockingState,
		"route": route.Mode,
	}
	if body.BlockingEnabled != nil {
		diff["blocking_requested"] = *body.BlockingEnabled
	}
	s.recordAudit(r, "runtime.protection.settings.save", "runtime_judgment_settings", p.User.OrganizationID, "success", diff)
	writeJSON(w, http.StatusOK, settingsResponse(saved))
}

func (s *server) handleSaveJudgmentSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.judgmentSettings()
	if store == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判配置不可用")
		return
	}
	item := judgment.DefaultSettings()
	// 0 disables the optimistic check so legacy clients that omit the field
	// keep working; clients that read GET settings_version send it back.
	item.SettingsVersion = 0
	if err := decodeJSON(w, r, &item); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	item.Events = normalizeJudgmentEvents(item.Events)
	item.ProfileID = strings.TrimSpace(item.ProfileID)
	item.SyncProfileID = strings.TrimSpace(item.SyncProfileID)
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
	productPlans, err := normalizeDetectionProductPlans(item.DetectionProductPlans)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "产品级检测计划无效："+err.Error())
		return
	}
	// Product overrides are complete snapshots: they are stored exactly as
	// submitted (after key normalization), never merged with the base plan.
	item.DetectionProductPlans = productPlans
	if item.TimeoutMS < 100 || item.TimeoutMS > 180000 ||
		item.MinConfidence < 0 || item.MinConfidence > 1 ||
		item.RiskBlockThreshold < 0 || item.RiskBlockThreshold > 100 ||
		item.CanaryPercent < 0 || item.CanaryPercent > 100 ||
		(item.FailureMode != "observe" && item.FailureMode != "closed") ||
		(item.DataPolicy != "metadata_only" && item.DataPolicy != "redacted_excerpt") ||
		(item.ContextProfile != "minimal" && item.ContextProfile != "balanced" && item.ContextProfile != "extended") ||
		item.MaxEvents < 1 || item.MaxEvents > 200 ||
		item.MaxInputTokens < 0 || item.MaxInputTokens > 1048576 ||
		item.SessionMemory.RecentWindowEvents < 1 || item.SessionMemory.RecentWindowEvents > 200 ||
		item.SessionMemory.RelevanceLimit < 1 || item.SessionMemory.RelevanceLimit > 100 ||
		item.SessionMemory.MaxInputTokens < 1000 || item.SessionMemory.MaxInputTokens > 32000 ||
		item.SessionMemory.Summary.SegmentEvents < 1 || item.SessionMemory.Summary.SegmentEvents > 200 ||
		item.SessionMemory.Summary.SegmentBytes < 4096 || item.SessionMemory.Summary.SegmentBytes > 262144 ||
		item.SessionMemory.Summary.MaxCallsPerSession < 1 || item.SessionMemory.Summary.MaxCallsPerSession > 500 ||
		item.SessionMemory.Summary.MaxInputTokens < 1000 || item.SessionMemory.Summary.MaxInputTokens > 32000 ||
		item.SessionMemory.Summary.IdleTimeoutSeconds < 60 || item.SessionMemory.Summary.IdleTimeoutSeconds > 86400 ||
		!detectionPlanInRange(item.DetectionPlan) {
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
	if status, code, message := s.requireJudgmentProfileReferences(item); status != 0 {
		writeError(w, r, status, code, message)
		return
	}
	saved, err := store.SaveJudgmentSettings(r.Context(), p.User.OrganizationID, item)
	if errors.Is(err, judgment.ErrSettingsVersionConflict) {
		writeError(w, r, http.StatusConflict, "settings_version_conflict", "配置已被其他操作修改，请刷新后重试")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存研判配置失败")
		return
	}
	s.recordAudit(r, "runtime.judgment.settings.save", "runtime_judgment_settings", p.User.OrganizationID, "success", map[string]any{
		"enabled": saved.Enabled, "async_enabled": saved.AsyncEnabled,
		"timeout_ms": saved.TimeoutMS, "shadow": saved.Shadow,
		"profile_id":              saved.ProfileID,
		"sync_profile_id":         saved.SyncProfileID,
		"session_memory_enabled":  saved.SessionMemory.Enabled,
		"summary_enabled":         saved.SessionMemory.Summary.Enabled,
		"context_profile":         saved.ContextProfile,
		"content_sources":         saved.ContentSources,
		"semantic_detection":      saved.SemanticDetectionEnabled,
		"detection_mode":          saved.DetectionPlan.Mode,
		"detection_product_count": len(saved.DetectionProductPlans),
	})
	writeJSON(w, http.StatusOK, settingsResponse(saved))
}

// detectionPlanInRange enforces the persisted plan bounds shared by the base
// plan and every product override. Mode is required because a stored override
// without a mode would silently fall back to the base plan.
func detectionPlanInRange(plan detection.Plan) bool {
	return (plan.Mode == "shadow" || plan.Mode == "primary") &&
		plan.MaxFindings >= 1 && plan.MaxFindings <= 16 &&
		plan.FastMaxFacts >= 1 && plan.FastMaxFacts <= 200 &&
		plan.DeepMaxFacts >= 1 && plan.DeepMaxFacts <= 500 &&
		plan.MinConfidence >= 0 && plan.MinConfidence <= 1 &&
		plan.MaxModelCallsPerTurn >= 1 && plan.MaxModelCallsPerTurn <= 3 &&
		plan.CounterfactualMaxFlows >= 0 && plan.CounterfactualMaxFlows <= 10 &&
		len(plan.EmbeddingProfile) <= 64 &&
		(plan.MaxTokensPerSession == 0 ||
			(plan.MaxTokensPerSession >= 1000 && plan.MaxTokensPerSession <= 10000000)) &&
		plan.SamplingPercent >= 0 && plan.SamplingPercent <= 100 &&
		plan.BenignConfidence >= 0 && plan.BenignConfidence <= 1
}

// normalizeDetectionProductPlans validates and canonicalizes per-product plan
// keys. Each plan is a complete snapshot and is returned unchanged; an empty
// input becomes an empty map so the response never emits null.
func normalizeDetectionProductPlans(plans map[string]detection.Plan) (map[string]detection.Plan, error) {
	out := make(map[string]detection.Plan, len(plans))
	for rawKey, plan := range plans {
		key := detection.NormalizeAgentProduct(rawKey)
		if key == "" {
			return nil, errors.New("产品代码不能为空")
		}
		if len(key) > maxDetectionProductKeyLength {
			return nil, fmt.Errorf("产品代码超过 %d 字符", maxDetectionProductKeyLength)
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("产品代码重复：%s", key)
		}
		if err := plan.Validate(); err != nil {
			return nil, fmt.Errorf("产品 %s：%w", key, err)
		}
		if !detectionPlanInRange(plan) {
			return nil, fmt.Errorf("产品 %s 的检测计划范围无效", key)
		}
		out[key] = plan
	}
	return out, nil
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
