package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/update"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// checkOfferPolicy 执行依赖本机运行版本的 offer 策略校验，必须在签名校验
// 通过之后、任何下载之前调用：最低来源版本与降级拒绝。失败返回带稳定
// 错误码的 OfferError，明细只进日志。
//
// min_source_version 的语义按设计文档字面执行：只要 offer 携带了该字段就
// 校验（包括 rollback offer）；控制面在回滚计划中应下发空值或不高于端点
// 当前版本的约束。
func checkOfferPolicy(offer *agentv1.UpgradeOffer, currentVersion string) error {
	if min := strings.TrimSpace(offer.GetMinSourceVersion()); min != "" {
		if update.CompareVersion(currentVersion, min) < 0 {
			return &update.OfferError{
				Code:   update.ReasonBelowMinSourceVersion,
				Detail: fmt.Sprintf("当前版本 %s 低于 offer 要求的最低来源版本 %s", currentVersion, min),
			}
		}
	}
	if !offer.GetRollback() && update.CompareVersion(offer.GetVersion(), currentVersion) <= 0 {
		return &update.OfferError{
			Code:   update.ReasonDowngradeRejected,
			Detail: fmt.Sprintf("目标版本 %s 不高于当前 %s 且 offer 不是回滚计划，拒绝降级", offer.GetVersion(), currentVersion),
		}
	}
	return nil
}

// reasonForUpgradeError 把升级失败映射为共享错误码；未归类的错误（下载
// HTTP 失败、自检/替换异常等）保留描述性原因，不冒充五个稳定错误码。
func reasonForUpgradeError(err error) string {
	var oe *update.OfferError
	if errors.As(err, &oe) {
		return oe.Code
	}
	var se *update.StageError
	if errors.As(err, &se) {
		switch se.Stage {
		case update.StageVerifyOffer:
			return update.ReasonSignatureInvalid
		case update.StageVerifyVersion:
			return update.ReasonDowngradeRejected
		case update.StageVerifyDigest:
			return update.ReasonArtifactDigestMismatch
		}
	}
	return err.Error()
}
