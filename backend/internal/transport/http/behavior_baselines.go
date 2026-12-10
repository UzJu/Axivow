package httptransport

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/runtime/behavior"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// handleListBehaviorBaselines 返回跨会话行为基线的 signal 视图。基线只含
// 计数、分位与有界标签，不返回事件正文、完整路径或命令原文。
func (s *server) handleListBehaviorBaselines(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		ListBehaviorBaselines(context.Context, string, behavior.Filter) ([]behavior.Baseline, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "behavior_unavailable", "行为基线数据不可用")
		return
	}
	query := r.URL.Query()
	endpointID := strings.TrimSpace(query.Get("endpoint_id"))
	if endpointID != "" && !uuidPattern.MatchString(endpointID) {
		writeError(w, r, http.StatusBadRequest, "invalid_endpoint_id", "endpoint_id 必须是 UUID")
		return
	}
	agentProduct := strings.TrimSpace(query.Get("agent_product"))
	if utf8.RuneCountInString(agentProduct) > 128 {
		writeError(w, r, http.StatusBadRequest, "invalid_agent_product", "agent_product 过长")
		return
	}
	role := strings.TrimSpace(query.Get("role"))
	if utf8.RuneCountInString(role) > 64 {
		writeError(w, r, http.StatusBadRequest, "invalid_role", "role 过长")
		return
	}
	limit := 100
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			writeError(w, r, http.StatusBadRequest, "invalid_limit", "limit 需要在 1 到 200 之间")
			return
		}
		limit = parsed
	}
	items, err := store.ListBehaviorBaselines(r.Context(), p.User.OrganizationID, behavior.Filter{
		EndpointID:   endpointID,
		AgentProduct: agentProduct,
		Role:         role,
		Limit:        limit,
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取行为基线失败")
		return
	}
	views := make([]behaviorBaselineView, 0, len(items))
	for _, baseline := range items {
		views = append(views, behaviorBaselineView{
			EndpointID:     baseline.EndpointID,
			AgentProduct:   baseline.AgentProduct,
			Role:           baseline.Role,
			Trained:        baseline.Trained(),
			SampleSessions: baseline.SampleSessions,
			WindowStart:    baseline.WindowStart,
			WindowEnd:      baseline.WindowEnd,
			UpdatedAt:      baseline.UpdatedAt,
			Fast:           baseline.Fast.View(),
			Slow:           baseline.Slow.View(),
			Signal:         baselineSignal(baseline),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": views})
}

type behaviorBaselineView struct {
	EndpointID     string              `json:"endpoint_id"`
	AgentProduct   string              `json:"agent_product"`
	Role           string              `json:"role"`
	Trained        bool                `json:"trained"`
	SampleSessions int                 `json:"sample_sessions"`
	WindowStart    time.Time           `json:"window_start"`
	WindowEnd      time.Time           `json:"window_end"`
	UpdatedAt      time.Time           `json:"updated_at"`
	Fast           behavior.WindowView `json:"fast"`
	Slow           behavior.WindowView `json:"slow"`
	Signal         behavior.Signal     `json:"signal"`
}

func baselineSignal(baseline behavior.Baseline) behavior.Signal {
	features := behavior.Features{}
	if baseline.Latest != nil {
		features = *baseline.Latest
	}
	return behavior.ComputeSignal(features, baseline)
}
