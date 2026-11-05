package httptransport

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

const (
	gateDefaultDays = 30
	gateMaxDays     = 365
)

// detectionRolloutExperimentStore is the optional capability used to prove
// that an experiment exists before reporting quality. Without it a typo or a
// rollout UUID in the path would look like "no data yet" instead of 404.
type detectionRolloutExperimentStore interface {
	ListDetectionRollouts(ctx context.Context, orgID, experimentID string) ([]detection.Rollout, error)
}

// handleDetectionRolloutGate evaluates whether a canary/shadow arm may
// continue to scale. It only reads the experiment-quality aggregate and a pure
// policy function; it never changes the rollout or takes an alert/block action.
// A missing experiment is 404 experiment_not_found; an existing experiment
// without findings is 200 with insufficient_data.
func (s *server) handleDetectionRolloutGate(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(detectionQualityArmStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "语义检测质量数据不可用")
		return
	}
	rolloutStore, ok := s.runtime.(detectionRolloutExperimentStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "运行时灰度配置不可用")
		return
	}
	experimentID := strings.TrimSpace(r.PathValue("experiment"))
	if experimentID == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_experiment", "experiment 必填")
		return
	}
	if len(experimentID) > rolloutMaxExperimentID {
		writeError(w, r, http.StatusBadRequest, "invalid_experiment", "experiment 过长")
		return
	}
	q := r.URL.Query()
	days := gateDefaultDays
	if raw := strings.TrimSpace(q.Get("days")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > gateMaxDays {
			writeError(w, r, http.StatusBadRequest, "invalid_days", "days 必须是 1 到 365 的整数")
			return
		}
		days = value
	}
	policy := detection.RolloutGatePolicy{}
	if raw := strings.TrimSpace(q.Get("min_precision")); raw != "" {
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil || value <= 0 || value > 1 {
			writeError(w, r, http.StatusBadRequest, "invalid_min_precision", "min_precision 必须在 (0, 1] 之间")
			return
		}
		policy.MinPrecision = value
	}

	now := time.Now().UTC()
	since := now.AddDate(0, 0, -days)
	rollouts, err := rolloutStore.ListDetectionRollouts(r.Context(), p.User.OrganizationID, experimentID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询运行时灰度配置失败")
		return
	}
	if len(rollouts) == 0 {
		writeError(w, r, http.StatusNotFound, "experiment_not_found", "实验不存在")
		return
	}
	groups, err := store.DetectionQualityByArm(r.Context(), p.User.OrganizationID, postgres.DetectionQualityQuery{
		Since:        since,
		ExperimentID: experimentID,
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取检测质量数据失败")
		return
	}
	quality := make([]detection.RolloutGateArmQuality, 0, len(groups))
	for _, group := range groups {
		quality = append(quality, detection.RolloutGateArmQuality{
			Arm:           group.Arm,
			Findings:      group.Findings,
			Confirmed:     group.Confirmed,
			FalsePositive: group.FalsePositive,
			Alerts:        group.Alerts,
			// The current quality aggregate does not expose a detector error
			// count; report it as unknown instead of claiming zero.
			ErrorsKnown: false,
		})
	}
	evaluation := detection.EvaluateRolloutGate(quality, policy)
	writeJSON(w, http.StatusOK, detection.RolloutGateReport{
		ExperimentID:     experimentID,
		GeneratedAt:      now,
		Since:            since,
		Days:             days,
		Policy:           evaluation.Policy,
		Arms:             evaluation.Arms,
		CanPromoteAny:    evaluation.CanPromoteAny,
		InsufficientData: evaluation.InsufficientData,
		Reasons:          evaluation.Reasons,
		MetricGaps:       evaluation.MetricGaps,
		MetricNotes:      detection.RolloutGateMetricNotes(),
	})
}
