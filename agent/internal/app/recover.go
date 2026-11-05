package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// 恢复命令只清理可验证的本地软状态，然后如实报告范围。Agent 无法重启被
// 终止的用户进程，因此这类恢复永远是 PARTIAL，不会宣称完整恢复。
const (
	recoveryScopeSoftState = "soft_state"
	judgmentRiskCacheName  = "judgment-risk.json"
	recoveryEvidenceType   = "local_recovery"
)

// recoverHomes is a seam so tests never touch real user homes.
var recoverHomes = func(a *App) []string { return a.discoveryHomes() }

// handleRecoverAction executes CONTROL_ACTION_RECOVER as a real, bounded local
// operation: it removes the helper's soft risk cache (judgment-risk.json) and
// records what was actually cleared. It never reports RECOVERED, because the
// Agent cannot restart processes the Kill Switch terminated and cannot verify
// the user's workflow resumed. The command journal is deliberately left intact
// so a duplicate command still replays its original result.
func (a *App) handleRecoverAction(cmd *agentv1.ControlCommand, result *agentv1.ActionResult) *agentv1.ActionResult {
	params := cmd.GetParameters().GetFields()
	originalActionID := strings.TrimSpace(params["original_action_id"].GetStringValue())
	if originalActionID == "" {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "恢复命令缺少 original_action_id，无法确定恢复目标"
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	}

	details := map[string]string{
		"recovery_scope":     recoveryScopeSoftState,
		"original_action_id": originalActionID,
		"verified":           "false",
	}
	if value := strings.TrimSpace(params["original_target_type"].GetStringValue()); value != "" {
		details["original_target_type"] = value
	}
	if value := strings.TrimSpace(params["original_target_id"].GetStringValue()); value != "" {
		details["original_target_id"] = value
	}

	cleared := 0
	failed := 0
	for _, home := range recoverHomes(a) {
		home = strings.TrimSpace(home)
		if home == "" {
			continue
		}
		path := filepath.Join(home, ".axivow", judgmentRiskCacheName)
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			failed++
			a.warnRecovery("读取本地软风险缓存失败", home, path, err)
			continue
		case !info.Mode().IsRegular():
			failed++
			a.warnRecovery("本地软风险缓存不是普通文件，未清理", home, path, nil)
			continue
		}
		if err := os.Remove(path); err != nil {
			failed++
			a.warnRecovery("清理本地软风险缓存失败", home, path, err)
			continue
		}
		cleared++
	}

	details["risk_cache_cleared"] = strconv.Itoa(cleared)
	if failed > 0 {
		details["risk_cache_failed"] = strconv.Itoa(failed)
	}

	result.Evidence = &agentv1.ActionEvidence{
		EvidenceType:       recoveryEvidenceType,
		ObservedAtUnixNano: time.Now().UnixNano(),
		SubjectType:        "endpoint",
		SubjectId:          a.endpointID,
		Details:            stringDetails(details),
		Verified:           false,
	}

	// No locatable soft state and no cleanup failure: report UNSUPPORTED rather
	// than pretending the recovery succeeded.
	if cleared == 0 && failed == 0 {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.Reason = "未发现可恢复的本地软状态（judgment-risk.json 不存在）"
		result.UnsupportedReason = "该端点没有可清理的本地软风险缓存；被终止的用户进程无法由 Agent 重启"
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_NOT_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	}

	result.Status = agentv1.ActionStatus_ACTION_STATUS_PARTIAL
	result.Partial = true
	result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
	result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_PARTIAL
	switch {
	case cleared > 0 && failed > 0:
		result.Reason = fmt.Sprintf("已清理 %d 个本地软风险缓存，%d 个路径清理失败；被终止进程需用户重启，未宣称完整恢复", cleared, failed)
	case failed > 0:
		result.Reason = fmt.Sprintf("%d 个本地软风险缓存清理失败；被终止进程需用户重启，未宣称完整恢复", failed)
	default:
		result.Reason = fmt.Sprintf("已清理 %d 个本地软风险缓存；Agent 无法重启被终止的用户进程，需用户重启，未宣称完整恢复", cleared)
	}
	return result
}

// warnRecovery logs cleanup failures without putting user home paths into the
// action evidence sent to the Control Plane.
func (a *App) warnRecovery(message, home, path string, err error) {
	if a.logger == nil {
		return
	}
	attrs := []any{"home", home, "path", path}
	if err != nil {
		attrs = append(attrs, "error", err)
	}
	a.logger.Warn(message, attrs...)
}
