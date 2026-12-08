package httptransport

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

// ModelTestStore persists the most recent reachability test per profile so the
// console can show the last known result across reloads. The deployment-level
// model catalog has no organization dimension, so neither does the store.
type ModelTestStore interface {
	SaveModelProfileTest(context.Context, modelprovider.TestRecord) error
	ListModelProfileTests(context.Context) ([]modelprovider.TestRecord, error)
	DeleteModelProfileTestsExcept(context.Context, []string) error
}

// modelTestItem is the API projection; stale is computed against the currently
// loaded catalog so a changed model, address or credential invalidates an old
// result without deleting its evidence.
type modelTestItem struct {
	modelprovider.TestRecord
	Stale bool `json:"stale"`
}

type modelProfileUsage struct {
	Scope   string `json:"scope"`
	Product string `json:"product,omitempty"`
}

// modelTestCancel identifies one in-flight test so a concurrent test for the
// same profile cannot remove the newer registration.
type modelTestCancel struct {
	token  *struct{}
	cancel context.CancelFunc
}

func (s *server) handleCancelModelTest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	status := "not_running"
	if value, ok := s.modelTestCancels.Load(id); ok {
		if entry, ok := value.(modelTestCancel); ok {
			entry.cancel()
			status = "canceled"
		}
	}
	s.recordAudit(r, "model.test.cancel", "model_profile", id, status, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

// currentModelService returns the live catalog. A configuration read failure is
// reported as unavailable rather than falling back to the startup snapshot.
func (s *server) currentModelService() (*modelprovider.Service, bool) {
	if s.modelManager != nil {
		service, err := s.modelManager.Current()
		if err != nil {
			return nil, false
		}
		return service, true
	}
	if s.models == nil {
		return nil, false
	}
	return s.models, true
}

func (s *server) handleListModelProfileTests(w http.ResponseWriter, r *http.Request) {
	items := make([]modelTestItem, 0)
	if s.modelTests != nil {
		records, err := s.modelTests.ListModelProfileTests(r.Context())
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "读取模型测试记录失败")
			return
		}
		service, available := s.currentModelService()
		for _, record := range records {
			stale := true
			if available {
				if fingerprint, ok := service.Fingerprint(record.ProfileID); ok {
					stale = fingerprint != record.Fingerprint
				}
			}
			items = append(items, modelTestItem{TestRecord: record, Stale: stale})
		}
	}
	writeList(w, items, "")
}

// recordModelTest persists a bounded outcome. It uses a detached context so a
// client disconnect after the upstream call does not lose the result, but a
// caller cancellation propagates before this helper is reached.
func (s *server) recordModelTest(ctx context.Context, service *modelprovider.Service, id, status string, latencyMS int64, result modelprovider.Result, errorCode, errorMessage string) {
	if s.modelTests == nil || service == nil {
		return
	}
	fingerprint, ok := service.Fingerprint(id)
	if !ok {
		return
	}
	record := modelprovider.TestRecord{
		ProfileID:    id,
		Status:       status,
		LatencyMS:    latencyMS,
		InputTokens:  result.InputTokens,
		OutputTokens: result.OutputTokens,
		ErrorCode:    errorCode,
		ErrorMessage: errorMessage,
		Fingerprint:  fingerprint,
		TestedAt:     time.Now().UTC(),
	}
	saved, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.modelTests.SaveModelProfileTest(saved, record); err != nil && s.logger != nil {
		s.logger.Warn("保存模型测试结果失败", "profile", id, "error", err)
	}
}

// classifyModelTestError maps internal and upstream failures to stable API
// codes plus a concrete, credential-free explanation for the console.
func classifyModelTestError(err error) (code string, status int, message string) {
	switch {
	case errors.Is(err, modelprovider.ErrNotConfigured):
		return "model_not_configured", http.StatusNotFound, "模型未配置或已被移除"
	case errors.Is(err, modelprovider.ErrBusy):
		return "model_busy", http.StatusTooManyRequests, "模型正在被其他测试或请求占用，请稍后重试"
	case errors.Is(err, modelprovider.ErrOutputTruncated):
		return "model_output_truncated", http.StatusBadGateway, "模型输出被截断；提高模型的输出上限后重试"
	case errors.Is(err, modelprovider.ErrInvalidOutput):
		return "model_invalid_output", http.StatusBadGateway, "模型返回内容不符合预期；检查模型 ID 是否支持对话补全"
	case errors.Is(err, context.DeadlineExceeded):
		return "model_timeout", http.StatusGatewayTimeout, "模型调用超时；检查网络或提高超时设置"
	}
	if upstream := modelprovider.UpstreamHTTPStatus(err); upstream != 0 {
		return classifyUpstreamStatus(upstream, modelprovider.UpstreamRestriction(err), modelprovider.UpstreamNonAPIResponse(err))
	}
	return "model_unavailable", http.StatusBadGateway, "模型不可用；检查网络、API 地址与模型 ID"
}

// classifyUpstreamStatus maps a provider HTTP status to a stable API code and
// an actionable message. restricted reports that the provider's error body
// names an access restriction (for example an IP allowlist on the API key),
// which is a different fix from an invalid credential. nonAPI reports that the
// response was a web page (HTML/WAF) rather than an API error document, which
// usually means the Base URL points at a console or marketing site.
func classifyUpstreamStatus(upstream int, restricted, nonAPI bool) (code string, status int, message string) {
	if nonAPI {
		return "model_endpoint_not_api", http.StatusBadGateway,
			fmt.Sprintf("请求地址返回了网页而不是 API 响应（HTTP %d）；Base URL 可能指向供应商官网或控制台，请改为供应商文档给出的 API 地址", upstream)
	}
	switch {
	case upstream == http.StatusUnauthorized:
		return "model_unauthorized", http.StatusBadGateway, "供应商拒绝了模型凭据（HTTP 401）；检查 API Key 是否有效或已过期"
	case upstream == http.StatusForbidden:
		if restricted {
			return "model_access_denied", http.StatusBadGateway, "供应商拒绝访问（HTTP 403，命中访问限制）；API Key 可能配置了 IP 白名单或来源限制，请在供应商控制台检查后重试"
		}
		return "model_access_denied", http.StatusBadGateway, "供应商拒绝访问（HTTP 403）；检查 API Key 的权限、IP 白名单与模型访问范围"
	case upstream == http.StatusTooManyRequests:
		return "model_rate_limited", http.StatusBadGateway, "供应商限流（HTTP 429）；稍后重试"
	case upstream >= 500:
		return "model_upstream_error", http.StatusBadGateway, fmt.Sprintf("供应商服务异常（HTTP %d）；稍后重试", upstream)
	case upstream >= 400:
		return "model_request_rejected", http.StatusBadGateway, fmt.Sprintf("供应商拒绝了请求（HTTP %d）；检查 API 地址与模型 ID", upstream)
	}
	return "", 0, ""
}

// modelProfileUsageMap resolves every platform setting that currently
// references a model profile. Deployment defaults are included when the
// organization has not saved its own settings.
func (s *server) modelProfileUsageMap(ctx context.Context, orgID string) (map[string][]modelProfileUsage, error) {
	usages := map[string][]modelProfileUsage{}
	add := func(id, scope, product string) {
		if id == "" {
			return
		}
		usages[id] = append(usages[id], modelProfileUsage{Scope: scope, Product: product})
	}
	add(s.autoModelProfile, "assessment_auto", "")
	store := s.judgmentSettings()
	if store == nil {
		return usages, nil
	}
	settings, err := store.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return nil, err
	}
	add(settings.ProfileID, "runtime_judgment", "")
	add(settings.SessionMemory.Summary.ProfileID, "session_memory_summary", "")
	add(settings.DetectionPlan.EmbeddingProfile, "detection_embedding", "")
	products := make([]string, 0, len(settings.DetectionProductPlans))
	for product := range settings.DetectionProductPlans {
		products = append(products, product)
	}
	sort.Strings(products)
	for _, product := range products {
		add(settings.DetectionProductPlans[product].EmbeddingProfile, "detection_embedding_product", product)
	}
	return usages, nil
}

func (s *server) handleModelProfileUsages(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	usages, err := s.modelProfileUsageMap(r.Context(), p.User.OrganizationID)
	if err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "model_references_unavailable", "模型引用不可读取")
		return
	}
	items := usages[r.PathValue("id")]
	if items == nil {
		items = []modelProfileUsage{}
	}
	writeList(w, items, "")
}

func removedModelProfileIDs(before, after []modelprovider.Profile) []string {
	keep := make(map[string]bool, len(after))
	for _, profile := range after {
		keep[profile.ID] = true
	}
	removed := make([]string, 0)
	for _, profile := range before {
		if !keep[profile.ID] {
			removed = append(removed, profile.ID)
		}
	}
	sort.Strings(removed)
	return removed
}

// guardModelProfileRemoval blocks deleting a profile that platform settings
// still reference. The settings endpoints validate references on save too; this
// guard closes the other direction (deleting a model under a saved reference).
func (s *server) guardModelProfileRemoval(ctx context.Context, orgID string, removed []string) (int, string, string) {
	if len(removed) == 0 {
		return 0, "", ""
	}
	usages, err := s.modelProfileUsageMap(ctx, orgID)
	if err != nil {
		return http.StatusServiceUnavailable, "model_references_unavailable", "无法校验模型引用，暂不能保存配置"
	}
	inUse := make([]string, 0, len(removed))
	for _, id := range removed {
		if len(usages[id]) > 0 {
			inUse = append(inUse, id)
		}
	}
	if len(inUse) == 0 {
		return 0, "", ""
	}
	return http.StatusConflict, "model_profile_in_use",
		"模型 " + strings.Join(inUse, "、") + " 仍被平台设置引用，请先解除引用后再删除"
}
