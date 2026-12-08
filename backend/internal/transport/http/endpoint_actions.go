package httptransport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// defaultUpgradeActionTTL mirrors agentgrpc.defaultCommandTTL when the server
// was assembled without an explicit agent.command_ttl.
const defaultUpgradeActionTTL = time.Hour

type revokeRequest struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

// handleRevokeEndpoint 撤销端点、清空其安装令牌并关闭现存流。不声称远程卸载成功。
func (s *server) handleRevokeEndpoint(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req revokeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.IdempotencyKey == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 idempotency_key")
		return
	}
	endpointID := r.PathValue("id")
	if err := s.inventory.SetEndpointStatus(r.Context(), p.User.OrganizationID, endpointID, inventory.EndpointRevoked); err != nil {
		if errors.Is(err, inventory.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "撤销失败")
		return
	}
	s.recordAudit(r, "endpoint.revoke", "endpoint", endpointID, "success", map[string]any{"reason": req.Reason})
	w.WriteHeader(http.StatusNoContent)
}

type upgradeJobRequest struct {
	ReleaseVersion string `json:"release_version"`
	RolloutID      string `json:"rollout_id"`
}

// handleCreateUpgradeJob 为单个端点建立升级任务（pending，非已成功）。
//
// 创建前执行与计划级预检等价的门禁：目标版本必须存在于 release index、该
// 端点 OS/架构有制品、目标版本不得低于端点当前版本（不降级），且端点版本
// 满足目标版本的 min_source_version。失败返回 400 + rollout issues；通过后
// 写入 ExpiresAt = now + agent.command_ttl，使过期 Worker 能清理长期未下发
// 的人工升级 action。端点侧仍会再次校验 offer 签名、摘要和版本，菜单入口
// 不是授权凭据。
func (s *server) handleCreateUpgradeJob(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req upgradeJobRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	req.ReleaseVersion = strings.TrimSpace(req.ReleaseVersion)
	if req.ReleaseVersion == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 release_version")
		return
	}
	endpointID := r.PathValue("id")
	endpoint, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		return
	}
	releases, err := inventory.LoadMergedReleases(s.agentReleasesDir, s.agentUploadsDir)
	if err != nil {
		s.logger.Error("读取发布索引失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "release_index_unavailable", "读取发布索引失败")
		return
	}
	if issues := evaluateEndpointUpgrade(endpoint, req.ReleaseVersion, releases); len(issues) > 0 {
		writeUpgradePreflightError(w, r, issues)
		return
	}
	ttl := s.agentCommandTTL
	if ttl <= 0 {
		ttl = defaultUpgradeActionTTL
	}
	expiresAt := time.Now().UTC().Add(ttl)
	key := "upgrade-" + endpointID + "-" + req.ReleaseVersion
	action, err := s.createUpgradeAction(r.Context(), p.User.OrganizationID, endpointID, req.ReleaseVersion, key, expiresAt)
	if err != nil {
		writeError(w, r, http.StatusConflict, "duplicate_action", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, action)
}

// createUpgradeAction creates the upgrade action under its version-scoped
// idempotency key. A duplicate submission is only acceptable when the existing
// attempt already reached a terminal state (failed, rolled back, expired,
// cancelled): such an attempt must not block a retry, so the retry gets a
// unique key. A still-running attempt returns a conflict describing its state.
func (s *server) createUpgradeAction(ctx context.Context, orgID, endpointID, version, key string, expiresAt time.Time) (runtime.Action, error) {
	action := runtime.Action{
		Type:           "upgrade",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Status:         runtime.ActionRequested,
		Reason:         version,
		IdempotencyKey: key,
		Parameters:     map[string]string{"release_version": version},
		ExpiresAt:      &expiresAt,
	}
	created, err := s.runtime.CreateAction(ctx, orgID, action)
	if err == nil {
		return created, nil
	}
	existing, lookupErr := s.runtime.ActionByIdempotencyKey(ctx, orgID, key)
	if lookupErr != nil {
		return runtime.Action{}, err
	}
	if !upgradeRetryableStatus(existing.Status) {
		return runtime.Action{}, fmt.Errorf("该端点已有进行中的升级任务（状态 %s），请等待其结束", existing.Status)
	}
	action.IdempotencyKey = fmt.Sprintf("%s-retry-%d", key, time.Now().UnixNano())
	return s.runtime.CreateAction(ctx, orgID, action)
}

// upgradeRetryableStatus reports whether an upgrade attempt is finished, so a
// new attempt may be created instead of colliding with its idempotency key.
func upgradeRetryableStatus(status runtime.ActionStatus) bool {
	switch runtime.CanonicalActionStatus(status) {
	case runtime.ActionSucceeded, runtime.ActionFailed, runtime.ActionRolledBack,
		runtime.ActionExpired, runtime.ActionCancelled, runtime.ActionUnsupported:
		return true
	default:
		return false
	}
}

// evaluateEndpointUpgrade 是无副作用的人工升级门禁，与 plans 的
// rollout.EvaluatePreflight 使用相同的版本比较和 release 查找逻辑。
func evaluateEndpointUpgrade(endpoint inventory.Endpoint, targetVersion string, releases []inventory.AgentRelease) []rollout.Issue {
	target := strings.TrimSpace(targetVersion)
	found := false
	for _, release := range releases {
		if release.Version == target {
			found = true
			break
		}
	}
	if !found {
		return []rollout.Issue{{
			Code:    rollout.IssueReleaseIndexInvalid,
			Message: fmt.Sprintf("发布索引中没有目标版本 %s", target),
		}}
	}
	if _, ok := inventory.FindRelease(releases, target, endpoint.OS, endpoint.Architecture); !ok {
		return []rollout.Issue{{
			Code: rollout.IssueArtifactMissing,
			Message: fmt.Sprintf("目标版本 %s 缺少 %s/%s 制品",
				target, endpoint.OS, endpoint.Architecture),
			EndpointIDs: []string{endpoint.ID},
		}}
	}
	current := strings.TrimSpace(endpoint.AgentVersion)
	if current != "" && rollout.CompareVersions(current, target) >= 0 {
		return []rollout.Issue{{
			Code: rollout.IssueAlreadyOnVersion,
			Message: fmt.Sprintf("端点版本 %s 已不低于目标版本 %s，普通升级不允许降级",
				current, target),
			EndpointIDs: []string{endpoint.ID},
		}}
	}
	minSource := inventory.MinSourceVersionFor(releases, target)
	if minSource != "" && (current == "" || rollout.CompareVersions(current, minSource) < 0) {
		return []rollout.Issue{{
			Code: rollout.IssueBelowMinSourceVersion,
			Message: fmt.Sprintf("端点版本 %q 低于目标版本 %s 要求的最低来源版本 %s",
				current, target, minSource),
			EndpointIDs: []string{endpoint.ID},
		}}
	}
	return nil
}

// writeUpgradePreflightError 返回与计划创建一致的 400 结构，控制台可直接
// 展示 details.issues 中的稳定错误码与原因。
func writeUpgradePreflightError(w http.ResponseWriter, r *http.Request, issues []rollout.Issue) {
	writeJSON(w, http.StatusBadRequest, errorBody{
		Code:      "upgrade_preflight_failed",
		Message:   "升级预检失败",
		RequestID: requestIDFrom(r.Context()),
		Details:   map[string]any{"issues": issues},
	})
}

type scanJobRequest struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

// handleCreateScanJob asks the endpoint Agent to run asset discovery now. The
// action is acknowledged by the Agent; results arrive as the next snapshot.
func (s *server) handleCreateScanJob(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req scanJobRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	endpointID := r.PathValue("id")
	if _, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		return
	}
	// A scan is intentionally repeatable, so generate a unique key when the
	// caller does not supply one.
	key := req.IdempotencyKey
	if key == "" {
		key = "scan-" + endpointID + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	action, err := s.runtime.CreateAction(r.Context(), p.User.OrganizationID, runtime.Action{
		Type:           "scan",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Status:         runtime.ActionRequested,
		Reason:         req.Reason,
		IdempotencyKey: key,
	})
	if err != nil {
		writeError(w, r, http.StatusConflict, "duplicate_action", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, action)
}

type uninstallJobRequest struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

// handleCreateUninstallJob 为端点建立卸载任务（pending，非已成功）。
func (s *server) handleCreateUninstallJob(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req uninstallJobRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.IdempotencyKey == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 idempotency_key")
		return
	}
	endpointID := r.PathValue("id")
	if _, err := s.inventory.GetEndpoint(r.Context(), p.User.OrganizationID, endpointID); err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "端点不存在")
		return
	}
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	result, err := s.actions.Create(r.Context(), authorizationPrincipal(p), runtime.ActionIntent{
		Type:           "uninstall",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Reason:         req.Reason,
		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result.Action)
}
