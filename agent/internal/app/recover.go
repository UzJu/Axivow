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
	originalTargetType := strings.TrimSpace(params["original_target_type"].GetStringValue())
	originalTargetID := strings.TrimSpace(params["original_target_id"].GetStringValue())
	if originalTargetType != "" {
		details["original_target_type"] = originalTargetType
	}
	if originalTargetID != "" {
		details["original_target_id"] = originalTargetID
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

	// Kill Switch 的持久阻断必须随恢复命令真实清除，否则恢复只改了控制面
	// 数据库、下一次同步 Hook 仍会被 persistent_block 拒绝。
	blocksCleared := 0
	blockFailed := 0
	blockState := "absent"
	store, storeErr := a.persistentBlockStore()
	switch {
	case errors.Is(storeErr, errBlockStateUnconfigured):
		blockState = "unconfigured"
	case storeErr != nil:
		blockFailed++
		blockState = "failed"
		a.warnRecovery("持久阻断状态不可用", "", "", storeErr)
	default:
		count, err := store.Clear(blockTargetMatch{
			SourceActionID: originalActionID,
			TargetType:     originalTargetType,
			TargetID:       originalTargetID,
		})
		if err != nil {
			blockFailed++
			blockState = "failed"
			a.warnRecovery("清除持久阻断状态失败", "", blockStateFileName, err)
		} else if count > 0 {
			blocksCleared = count
			blockState = "cleared"
		}
	}

	details["risk_cache_cleared"] = strconv.Itoa(cleared)
	if failed > 0 {
		details["risk_cache_failed"] = strconv.Itoa(failed)
	}
	details["persistent_blocks_cleared"] = strconv.Itoa(blocksCleared)
	details["persistent_block_state"] = blockState
	if blockFailed > 0 {
		details["persistent_block_failed"] = strconv.Itoa(blockFailed)
	}

	result.Evidence = &agentv1.ActionEvidence{
		EvidenceType:       recoveryEvidenceType,
		ObservedAtUnixNano: time.Now().UnixNano(),
		SubjectType:        "endpoint",
		SubjectId:          a.currentEndpointID(),
		Details:            stringDetails(details),
		Verified:           false,
	}

	// No locatable state and no cleanup failure: report UNSUPPORTED rather than
	// pretending the recovery succeeded.
	if cleared == 0 && failed == 0 && blocksCleared == 0 && blockFailed == 0 {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.Reason = "未发现可恢复的本地状态（judgment-risk.json 与持久阻断均不存在）"
		result.UnsupportedReason = "该端点没有可清理的本地软风险缓存或持久阻断；被终止的用户进程无法由 Agent 重启"
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_NOT_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	}

	result.Status = agentv1.ActionStatus_ACTION_STATUS_PARTIAL
	result.Partial = true
	result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
	result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_PARTIAL
	failures := failed + blockFailed
	switch {
	case blocksCleared > 0 && cleared > 0 && failures > 0:
		result.Reason = fmt.Sprintf("已清理 %d 个本地软风险缓存并清除 %d 条持久阻断，%d 个路径失败；被终止进程需用户重启，未宣称完整恢复", cleared, blocksCleared, failures)
	case blocksCleared > 0 && cleared > 0:
		result.Reason = fmt.Sprintf("已清理 %d 个本地软风险缓存并清除 %d 条持久阻断；Agent 无法重启被终止的用户进程，需用户重启，未宣称完整恢复", cleared, blocksCleared)
	case blocksCleared > 0 && failures > 0:
		result.Reason = fmt.Sprintf("已清除 %d 条持久阻断，另有 %d 个路径清理失败；被终止进程需用户重启，未宣称完整恢复", blocksCleared, failures)
	case blocksCleared > 0:
		result.Reason = fmt.Sprintf("已清除 %d 条持久阻断；Agent 无法重启被终止的用户进程，需用户重启，未宣称完整恢复", blocksCleared)
	case failures > 0:
		result.Reason = fmt.Sprintf("%d 个本地状态清理失败；被终止进程需用户重启，未宣称完整恢复", failures)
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
