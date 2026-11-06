package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

// detectionRolloutStore is the optional persistence capability for runtime
// rollout experiments. Keeping it out of runtime.Store lets stores that do not
// implement experiments keep compiling; the handler returns 503 instead of
// pretending an experiment exists.
type detectionRolloutStore interface {
	ListDetectionRollouts(ctx context.Context, orgID, experimentID string) ([]detection.Rollout, error)
	UpsertDetectionRollout(ctx context.Context, orgID string, rollout detection.Rollout) (detection.Rollout, error)
}

// detectionQualityArmStore is the optional experiment-aware quality aggregate.
// The PostgreSQL adapter defines its query/result types; the handler only
// consumes them, so the SQL shape can evolve without widening runtime.Store.
type detectionQualityArmStore interface {
	DetectionQualityByArm(ctx context.Context, orgID string, query postgres.DetectionQualityQuery) ([]postgres.DetectionQualityGroup, error)
}

// detectionQualityReportStore keeps the legacy family/coverage view available
// for unfiltered requests.
type detectionQualityReportStore interface {
	DetectionQuality(ctx context.Context, orgID string, since time.Time) (detection.QualityReport, error)
}

const (
	rolloutMaxExperimentID = 200
	rolloutMaxScopeValue   = 500
	rolloutMaxPlanBytes    = 32 * 1024
	rolloutDefaultLimit    = 100
	rolloutMaxLimit        = 500
)

// handleListDetectionRollouts lists the organization's rollout experiments.
// Filters are applied in the handler after the org-scoped query so a malformed
// filter can never widen the organization boundary.
func (s *server) handleListDetectionRollouts(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(detectionRolloutStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "运行时灰度配置不可用")
		return
	}
	q := r.URL.Query()
	experimentID := strings.TrimSpace(q.Get("experiment_id"))
	if experimentID == "" {
		experimentID = strings.TrimSpace(q.Get("experiment"))
	}
	if len(experimentID) > rolloutMaxExperimentID {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "experiment_id 过长")
		return
	}
	arm := strings.TrimSpace(q.Get("arm"))
	if arm != "" && !detection.ValidArm(arm) {
		writeError(w, r, http.StatusBadRequest, "invalid_arm", "arm 必须是 control_no_alert、shadow、canary 或 primary")
		return
	}
	scopeKind := strings.TrimSpace(q.Get("scope_kind"))
	if scopeKind != "" && !detection.ValidScopeKind(scopeKind) {
		writeError(w, r, http.StatusBadRequest, "invalid_scope_kind", "scope_kind 无效")
		return
	}
	scopeValue := strings.TrimSpace(q.Get("scope_value"))
	enabled, hasEnabled, err := parseOptionalBool(q.Get("enabled"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "enabled 必须是布尔值")
		return
	}
	limit := parseRolloutLimit(q.Get("limit"))
	offset, err := parseRolloutOffset(q.Get("cursor"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
		return
	}

	items, err := store.ListDetectionRollouts(r.Context(), p.User.OrganizationID, experimentID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询运行时灰度配置失败")
		return
	}
	filtered := make([]detection.Rollout, 0, len(items))
	for _, item := range items {
		if arm != "" && string(item.Arm) != arm {
			continue
		}
		if scopeKind != "" && string(item.ScopeKind) != scopeKind {
			continue
		}
		if scopeValue != "" && item.ScopeValue != scopeValue {
			continue
		}
		if hasEnabled && item.Enabled != enabled {
			continue
		}
		filtered = append(filtered, item)
	}
	if offset > len(filtered) {
		offset = len(filtered)
	}
	end := offset + limit
	if end > len(filtered) {
		end = len(filtered)
	}
	next := ""
	if end < len(filtered) {
		next = strconv.Itoa(end)
	}
	writeList(w, filtered[offset:end], next)
}

type detectionRolloutCreateRequest struct {
	ExperimentID    string         `json:"experiment_id"`
	ScopeKind       string         `json:"scope_kind"`
	ScopeValue      string         `json:"scope_value"`
	Arm             string         `json:"arm"`
	BucketStart     *int           `json:"bucket_start"`
	BucketEnd       *int           `json:"bucket_end"`
	Percentage      *int           `json:"percentage"`
	OperatingPoint  string         `json:"operating_point"`
	PlanOverrides   map[string]any `json:"plan_overrides"`
	AlertProjection string         `json:"alert_projection"`
	Enabled         *bool          `json:"enabled"`
	EffectiveFrom   *time.Time     `json:"effective_from"`
	EffectiveTo     *time.Time     `json:"effective_to"`
}

// handleCreateDetectionRollout creates or updates one rollout. The unique key
// (organization, experiment_id, scope_kind, scope_value, arm) allows control/
// shadow/canary/primary to coexist in one scope; bucket_start/bucket_end must
// not overlap another arm in the same scope. Lowering an arm is the first
// rollback step.
func (s *server) handleCreateDetectionRollout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(detectionRolloutStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "运行时灰度配置不可用")
		return
	}
	var req detectionRolloutCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}

	experimentID := strings.TrimSpace(req.ExperimentID)
	if experimentID == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_experiment_id", "experiment_id 必填")
		return
	}
	if len(experimentID) > rolloutMaxExperimentID {
		writeError(w, r, http.StatusBadRequest, "invalid_experiment_id", "experiment_id 过长")
		return
	}
	scopeKind := strings.TrimSpace(req.ScopeKind)
	if !detection.ValidScopeKind(scopeKind) {
		writeError(w, r, http.StatusBadRequest, "invalid_scope_kind", "scope_kind 无效")
		return
	}
	arm := strings.TrimSpace(req.Arm)
	if !detection.ValidArm(arm) {
		writeError(w, r, http.StatusBadRequest, "invalid_arm", "arm 必须是 control_no_alert、shadow、canary 或 primary")
		return
	}
	projection := strings.TrimSpace(req.AlertProjection)
	if projection == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_alert_projection", "alert_projection 必填")
		return
	}
	if !detection.ValidAlertProjection(projection) {
		writeError(w, r, http.StatusBadRequest, "invalid_alert_projection", "alert_projection 必须是 off、count_only 或 on")
		return
	}
	percentage := 0
	if req.Percentage != nil {
		percentage = *req.Percentage
	}
	if percentage < 0 || percentage > 100 {
		writeError(w, r, http.StatusBadRequest, "invalid_percentage", "percentage 必须在 0 到 100 之间")
		return
	}
	if arm != string(detection.ArmCanary) && percentage != 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_percentage", "只有 canary arm 可以使用非零 percentage")
		return
	}
	bucketStart := 0
	if req.BucketStart != nil {
		bucketStart = *req.BucketStart
	}
	bucketEnd := 99
	if req.BucketEnd != nil {
		bucketEnd = *req.BucketEnd
	}
	if bucketStart < 0 || bucketStart > 99 || bucketEnd < 0 || bucketEnd > 99 || bucketStart > bucketEnd {
		writeError(w, r, http.StatusBadRequest, "invalid_bucket_range", "bucket_start/bucket_end 必须是 0-99 且 bucket_start <= bucket_end")
		return
	}
	scopeValue := strings.TrimSpace(req.ScopeValue)
	if len(scopeValue) > rolloutMaxScopeValue {
		writeError(w, r, http.StatusBadRequest, "invalid_scope_value", "scope_value 过长")
		return
	}
	normalizedValue, status, code, message := s.validateRolloutScope(r.Context(), p.User.OrganizationID, scopeKind, scopeValue)
	if status != 0 {
		writeError(w, r, status, code, message)
		return
	}
	// Canary 只能放量到有真实客户端证据的阻断能力。pending_review/static_only/
	// unsupported 都不算已验证，必须拒绝创建，而不是等到投递时才静默 withholding。
	if arm == string(detection.ArmCanary) {
		if status, code, message := s.validateCanaryProductCapability(r.Context(), p.User.OrganizationID, scopeKind, normalizedValue); status != 0 {
			writeError(w, r, status, code, message)
			return
		}
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	now := time.Now().UTC()
	effectiveFrom := now
	if req.EffectiveFrom != nil && !req.EffectiveFrom.IsZero() {
		effectiveFrom = req.EffectiveFrom.UTC()
	}
	if req.EffectiveTo != nil && !req.EffectiveTo.IsZero() && !req.EffectiveTo.After(effectiveFrom) {
		writeError(w, r, http.StatusBadRequest, "invalid_effective_window", "effective_to 必须晚于 effective_from")
		return
	}
	if enabled && req.EffectiveTo != nil && !req.EffectiveTo.IsZero() && !req.EffectiveTo.After(now) {
		writeError(w, r, http.StatusConflict, "rollout_window_ended", "生效窗口已结束，不能创建启用的灰度配置")
		return
	}
	overrides := req.PlanOverrides
	if overrides == nil {
		overrides = map[string]any{}
	}
	rawOverrides, err := json.Marshal(overrides)
	if err != nil || len(rawOverrides) > rolloutMaxPlanBytes {
		writeError(w, r, http.StatusBadRequest, "invalid_plan_overrides", "plan_overrides 必须是有效且不超过 32KiB 的 JSON 对象")
		return
	}

	rollout, err := store.UpsertDetectionRollout(r.Context(), p.User.OrganizationID, detection.Rollout{
		ExperimentID:    experimentID,
		ScopeKind:       detection.ScopeKind(scopeKind),
		ScopeValue:      normalizedValue,
		Arm:             detection.Arm(arm),
		BucketStart:     bucketStart,
		BucketEnd:       bucketEnd,
		Percentage:      percentage,
		OperatingPoint:  strings.TrimSpace(req.OperatingPoint),
		PlanOverrides:   overrides,
		AlertProjection: detection.AlertProjection(projection),
		Enabled:         enabled,
		EffectiveFrom:   effectiveFrom,
		EffectiveTo:     req.EffectiveTo,
		CreatedBy:       p.User.ID,
	})
	if err != nil {
		if errors.Is(err, detection.ErrRolloutBucketOverlap) {
			writeError(w, r, http.StatusConflict, "rollout_bucket_overlap", "分桶范围与同一实验/作用域的已有 arm 重叠")
			return
		}
		if errors.Is(err, detection.ErrRolloutAmbiguousBucket) {
			writeError(w, r, http.StatusConflict, "rollout_bucket_ambiguous", "同一分桶命中多个 arm，配置存在歧义")
			return
		}
		if isRolloutConflict(err) {
			writeError(w, r, http.StatusConflict, "rollout_conflict", "灰度配置与现有实验冲突")
			return
		}
		if strings.Contains(err.Error(), "rollout_") {
			writeError(w, r, http.StatusBadRequest, "invalid_rollout", "灰度配置校验失败")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存运行时灰度配置失败")
		return
	}
	s.recordAudit(r, "runtime.detection_rollout.upsert", "runtime_detection_rollout", rollout.ID, "success",
		map[string]any{
			"experiment_id":    rollout.ExperimentID,
			"scope_kind":       string(rollout.ScopeKind),
			"scope_value":      rollout.ScopeValue,
			"arm":              string(rollout.Arm),
			"percentage":       rollout.Percentage,
			"alert_projection": string(rollout.AlertProjection),
			"enabled":          rollout.Enabled,
		})
	writeJSON(w, http.StatusCreated, rollout)
}

// validateRolloutScope normalizes and checks a scope. Organization scope has no
// value; endpoint and device-group scopes must resolve inside the caller's
// organization, so another tenant's id is a 404 rather than a cross-tenant
// write. Agent product and surface are product-neutral labels and are not
// restricted to a registry.
func (s *server) validateRolloutScope(ctx context.Context, orgID, scopeKind, scopeValue string) (string, int, string, string) {
	switch detection.ScopeKind(scopeKind) {
	case detection.ScopeOrganization:
		return "", 0, "", ""
	case detection.ScopeSessionBucket:
		if scopeValue == "" {
			return "", http.StatusBadRequest, "invalid_scope_value", "session_bucket 需要 0-99 的分桶值"
		}
		bucket, err := strconv.Atoi(scopeValue)
		if err != nil || bucket < 0 || bucket > 99 {
			return "", http.StatusBadRequest, "invalid_scope_value", "session_bucket 必须是 0-99 的整数"
		}
		return strconv.Itoa(bucket), 0, "", ""
	}
	if scopeValue == "" {
		return "", http.StatusBadRequest, "invalid_scope_value", "该 scope_kind 需要 scope_value"
	}
	switch detection.ScopeKind(scopeKind) {
	case detection.ScopeEndpoint:
		if s.inventory != nil {
			if _, err := s.inventory.GetEndpoint(ctx, orgID, scopeValue); err != nil {
				if errors.Is(err, inventory.ErrNotFound) {
					return "", http.StatusNotFound, "not_found", "端点不存在"
				}
				return "", http.StatusInternalServerError, "internal_error", "校验端点失败"
			}
		}
	case detection.ScopeDeviceGroup:
		if s.inventory != nil {
			if _, err := s.inventory.GetEndpointGroup(ctx, orgID, scopeValue); err != nil {
				if errors.Is(err, inventory.ErrNotFound) {
					return "", http.StatusNotFound, "not_found", "设备组不存在"
				}
				return "", http.StatusInternalServerError, "internal_error", "校验设备组失败"
			}
		}
	}
	return scopeValue, 0, "", ""
}

const (
	rolloutCapabilityPageSize = 200
	rolloutCapabilityMaxPages = 50
)

// validateCanaryProductCapability enforces the product evidence gate for canary
// rollouts. A scope may enter canary only when at least one endpoint inside the
// scope reports a capability that is explicitly supported AND declares the
// block action. pending_review (adapter/static schema only), static_only
// (schema-only evidence) and unsupported (not installed/auth blocked) never
// qualify.
//
// Scope handling:
//   - agent_product: the named product must have a verified block capability;
//   - surface:        the verified block capability must be on that surface;
//   - endpoint:       only that endpoint's matrix is considered;
//   - device_group:   endpoints currently in the group;
//   - organization/session_bucket: any endpoint in the organization.
func (s *server) validateCanaryProductCapability(ctx context.Context, orgID, scopeKind, scopeValue string) (int, string, string) {
	if s.inventory == nil {
		return http.StatusConflict, "product_capability_unverified", "无法验证产品阻断能力：端点清单不可用，禁止进入 canary"
	}
	var endpoints []inventory.Endpoint
	switch detection.ScopeKind(scopeKind) {
	case detection.ScopeEndpoint:
		endpoint, err := s.inventory.GetEndpoint(ctx, orgID, scopeValue)
		if err != nil {
			if errors.Is(err, inventory.ErrNotFound) {
				return http.StatusNotFound, "not_found", "端点不存在"
			}
			return http.StatusInternalServerError, "internal_error", "校验端点能力失败"
		}
		endpoints = []inventory.Endpoint{endpoint}
	case detection.ScopeDeviceGroup:
		items, err := s.listRolloutScopeEndpoints(ctx, orgID, inventory.EndpointFilter{GroupID: scopeValue})
		if err != nil {
			return http.StatusInternalServerError, "internal_error", "校验设备组端点能力失败"
		}
		endpoints = items
	default:
		items, err := s.listRolloutScopeEndpoints(ctx, orgID, inventory.EndpointFilter{})
		if err != nil {
			return http.StatusInternalServerError, "internal_error", "校验组织端点能力失败"
		}
		endpoints = items
	}

	product := ""
	surface := ""
	switch detection.ScopeKind(scopeKind) {
	case detection.ScopeAgentProduct:
		product = strings.ToLower(strings.TrimSpace(scopeValue))
	case detection.ScopeSurface:
		surface = strings.ToLower(strings.TrimSpace(scopeValue))
	}
	for _, endpoint := range endpoints {
		for _, capability := range endpoint.Capabilities {
			if !isVerifiedBlockingCapability(capability) {
				continue
			}
			if product != "" && !strings.EqualFold(capability.AgentProduct, product) {
				continue
			}
			if surface != "" && !strings.EqualFold(capability.Surface, surface) {
				continue
			}
			return 0, "", ""
		}
	}
	target := "作用域内"
	if product != "" {
		target = fmt.Sprintf("产品 %q", product)
	} else if surface != "" {
		target = fmt.Sprintf("表面 %q", surface)
	}
	return http.StatusConflict, "product_capability_unverified",
		target + "没有 supported 的阻断能力，禁止进入 canary；pending_review/static_only/unsupported 都不视为已验证"
}

// listRolloutScopeEndpoints pages through the organization's endpoints with a
// bounded number of pages. The capability gate must not depend on an unbounded
// scan, and a truncated scan can only under-report evidence, never invent it.
func (s *server) listRolloutScopeEndpoints(ctx context.Context, orgID string, filter inventory.EndpointFilter) ([]inventory.Endpoint, error) {
	var out []inventory.Endpoint
	cursor := ""
	for page := 0; page < rolloutCapabilityMaxPages; page++ {
		items, next, err := s.inventory.ListEndpoints(ctx, orgID, cursor, rolloutCapabilityPageSize, filter)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
		if next == "" || next == cursor {
			return out, nil
		}
		cursor = next
	}
	return out, nil
}

// isVerifiedBlockingCapability is the single definition of "verified block"
// used by the canary gate: explicit supported state plus an explicit block
// action. A supported observe-only capability (for example OpenClaw's
// deny_observed bridge) does not qualify.
func isVerifiedBlockingCapability(capability inventory.Capability) bool {
	if !strings.EqualFold(strings.TrimSpace(capability.State), "supported") {
		return false
	}
	for _, action := range capability.Actions {
		if strings.EqualFold(strings.TrimSpace(action), "block") {
			return true
		}
	}
	return false
}

// handleDetectionQualityByArm aggregates detection quality per
// experiment/arm/product. A control group is verifiable because alerts are
// counted from runtime_alerts rather than inferred from findings.
func (s *server) handleDetectionQualityByArm(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(detectionQualityArmStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "语义检测质量数据不可用")
		return
	}
	q := r.URL.Query()
	days := 30
	if value, err := strconv.Atoi(q.Get("days")); err == nil && value > 0 && value <= 365 {
		days = value
	}
	arm := strings.TrimSpace(q.Get("arm"))
	if arm != "" && !detection.ValidArm(arm) {
		writeError(w, r, http.StatusBadRequest, "invalid_arm", "arm 必须是 control_no_alert、shadow、canary 或 primary")
		return
	}
	experimentID := strings.TrimSpace(q.Get("experiment"))
	if experimentID == "" {
		experimentID = strings.TrimSpace(q.Get("experiment_id"))
	}
	if len(experimentID) > rolloutMaxExperimentID {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "experiment 过长")
		return
	}
	product := strings.TrimSpace(q.Get("product"))
	if len(product) > 200 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "product 过长")
		return
	}
	now := time.Now().UTC()
	since := now.AddDate(0, 0, -days)
	groups, err := store.DetectionQualityByArm(r.Context(), p.User.OrganizationID, postgres.DetectionQualityQuery{
		Since: since, ExperimentID: experimentID, Arm: arm, AgentProduct: product,
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取检测质量数据失败")
		return
	}
	response := buildDetectionQualityResponse(now, since, days, arm, experimentID, product, groups)
	if arm == "" && experimentID == "" && product == "" {
		if reportStore, ok := s.runtime.(detectionQualityReportStore); ok {
			report, err := reportStore.DetectionQuality(r.Context(), p.User.OrganizationID, since)
			if err != nil {
				writeError(w, r, http.StatusInternalServerError, "internal_error", "读取检测质量数据失败")
				return
			}
			response.ByFamily = report.ByFamily
			response.ByCoverage = report.ByCoverage
			response.GeneratedAt = report.GeneratedAt
		}
	}
	writeJSON(w, http.StatusOK, response)
}

type detectionQualityFilters struct {
	Arm          string `json:"arm,omitempty"`
	ExperimentID string `json:"experiment_id,omitempty"`
	AgentProduct string `json:"agent_product,omitempty"`
}

// detectionQualityResponse keeps the legacy totals/by_family shape and adds
// per-experiment/arm/product groups. precision is triage-based; recall and
// false_positive_rate stay null because runtime findings carry no labeled
// ground truth, and the response says so instead of inventing a number.
type detectionQualityResponse struct {
	GeneratedAt         time.Time                  `json:"generated_at"`
	Since               time.Time                  `json:"since"`
	Days                int                        `json:"days"`
	Filters             detectionQualityFilters    `json:"filters"`
	Total               int                        `json:"total"`
	Positive            int                        `json:"positive"`
	Confirmed           int                        `json:"confirmed"`
	FalsePositive       int                        `json:"false_positive"`
	NeedsReview         int                        `json:"needs_review"`
	InsufficientContext int                        `json:"insufficient_context"`
	Conflict            int                        `json:"conflict"`
	Open                int                        `json:"open"`
	Alerts              int64                      `json:"alerts"`
	Groups              []detectionQualityArmGroup `json:"groups"`
	ByFamily            []detection.QualityBucket  `json:"by_family"`
	ByCoverage          []detection.QualityBucket  `json:"by_coverage"`
	MetricNotes         []string                   `json:"metric_notes"`
}

type detectionQualityArmGroup struct {
	ExperimentID        string   `json:"experiment_id"`
	Arm                 string   `json:"arm"`
	AgentProduct        string   `json:"agent_product,omitempty"`
	Findings            int      `json:"findings"`
	Positive            int      `json:"positive"`
	Confirmed           int      `json:"confirmed"`
	FalsePositive       int      `json:"false_positive"`
	NeedsReview         int      `json:"needs_review"`
	InsufficientContext int      `json:"insufficient_context"`
	Conflict            int      `json:"conflict"`
	Open                int      `json:"open"`
	Alerts              int64    `json:"alerts"`
	Precision           *float64 `json:"precision"`
	Recall              *float64 `json:"recall"`
	FalsePositiveRate   *float64 `json:"false_positive_rate"`
	Coverage            *float64 `json:"coverage"`
	AlertRate           *float64 `json:"alert_rate"`
	MetricGaps          []string `json:"metric_gaps,omitempty"`
}

func buildDetectionQualityResponse(now, since time.Time, days int, arm, experimentID, product string,
	groups []postgres.DetectionQualityGroup) detectionQualityResponse {
	response := detectionQualityResponse{
		GeneratedAt: now,
		Since:       since,
		Days:        days,
		Filters:     detectionQualityFilters{Arm: arm, ExperimentID: experimentID, AgentProduct: product},
		Groups:      make([]detectionQualityArmGroup, 0, len(groups)),
		ByFamily:    []detection.QualityBucket{},
		ByCoverage:  []detection.QualityBucket{},
		MetricNotes: []string{
			"precision = confirmed / (confirmed + false_positive)",
			"coverage = (findings - insufficient_context) / findings",
			"recall 与 false_positive_rate 需要标注样本，运行时数据未提供，返回 null",
		},
	}
	for _, group := range groups {
		item := detectionQualityArmGroup{
			ExperimentID:        group.ExperimentID,
			Arm:                 group.Arm,
			AgentProduct:        group.AgentProduct,
			Findings:            group.Findings,
			Positive:            group.Positive,
			Confirmed:           group.Confirmed,
			FalsePositive:       group.FalsePositive,
			NeedsReview:         group.NeedsReview,
			InsufficientContext: group.Insufficient,
			Conflict:            group.Conflict,
			Open:                group.Open,
			Alerts:              group.Alerts,
			Precision:           ratio(group.Confirmed, group.Confirmed+group.FalsePositive),
			Coverage:            ratio(group.Findings-group.Insufficient, group.Findings),
			AlertRate:           ratio64(group.Alerts, int64(group.Findings)),
		}
		item.MetricGaps = []string{
			"recall_requires_labeled_ground_truth",
			"false_positive_rate_requires_labeled_negatives",
		}
		response.Total += item.Findings
		response.Positive += item.Positive
		response.Confirmed += item.Confirmed
		response.FalsePositive += item.FalsePositive
		response.NeedsReview += item.NeedsReview
		response.InsufficientContext += item.InsufficientContext
		response.Conflict += item.Conflict
		response.Open += item.Open
		response.Alerts += item.Alerts
		response.Groups = append(response.Groups, item)
	}
	return response
}

func ratio(numerator, denominator int) *float64 {
	if denominator <= 0 {
		return nil
	}
	value := float64(numerator) / float64(denominator)
	return &value
}

func ratio64(numerator, denominator int64) *float64 {
	if denominator <= 0 {
		return nil
	}
	value := float64(numerator) / float64(denominator)
	return &value
}

func parseOptionalBool(raw string) (bool, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false, false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, false, err
	}
	return value, true, nil
}

func parseRolloutLimit(raw string) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 1 {
		return rolloutDefaultLimit
	}
	if value > rolloutMaxLimit {
		return rolloutMaxLimit
	}
	return value
}

func parseRolloutOffset(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 0, errors.New("invalid cursor")
	}
	return value, nil
}

func isRolloutConflict(err error) bool {
	message := err.Error()
	return strings.Contains(message, "23505") || strings.Contains(message, "duplicate key")
}
