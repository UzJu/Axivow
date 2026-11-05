package jobs

import (
	"context"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

type ModelSnapshot func() (*modelprovider.Service, error)
type AssessmentCompletionStore interface {
	CompleteAssessment(context.Context, assessment.Run, []assessment.Finding, assessment.RunState, map[string]any) error
}

func (w *AssessmentWorker) WithModels(snapshot ModelSnapshot) *AssessmentWorker {
	w.models = snapshot
	return w
}

// evaluate 执行快速阶段（static/AI）。它从不调用沙箱 Runner：请求沙箱时只登记
// 阶段状态并返回待创建的 SandboxTaskSpec，由调用方与 findings 同事务入队。
func (w *AssessmentWorker) evaluate(ctx context.Context, run assessment.Run) ([]assessment.Finding, assessment.RunState, map[string]any, *assessment.SandboxTaskSpec, error) {
	details := map[string]any{}
	stageStates := map[string]string{}
	assetID, hash, _, err := w.store.AssetVersionRef(ctx, run.OrganizationID, run.AssetVersionID)
	if err != nil {
		return nil, "", details, nil, err
	}
	archive, err := w.store.SkillArchiveByHash(ctx, run.OrganizationID, hash)
	if errors.Is(err, assessment.ErrNotFound) {
		details["content"] = "not_uploaded"
		details["stage_states"] = stageStates
		return nil, assessment.RunInconclusive, details, nil, nil
	}
	if err != nil {
		return nil, "", details, nil, err
	}
	var findings []assessment.Finding
	sandboxRequested := false
	for _, detector := range run.Detectors {
		details["stage_states"] = stageStates
		if progress, ok := w.store.(interface {
			UpdateAssessmentProgress(context.Context, assessment.Run, string, map[string]any) error
		}); ok {
			phase := map[string]string{"static": "static_running", "ai": "ai_running"}[detector]
			if phase != "" {
				if err := progress.UpdateAssessmentProgress(ctx, run, phase, details); err != nil {
					return nil, "", details, nil, err
				}
			}
		}
		switch detector {
		case "static":
			// 静态扫描与跨文件引用关联复用同一次解压，避免对大归档二次展开；
			// 关联结果与逐文件 findings 已按规则/位置去重合并。
			found, err := assessment.ScanAndCorrelate(hash, archive)
			if errors.Is(err, assessment.ErrUnsupportedContent) {
				details["static"] = "unsupported_content"
				stageStates["static"] = "unsupported"
				continue
			}
			if err != nil {
				details["static_error"] = err.Error()
				return nil, "", details, nil, err
			}
			findings = append(findings, found...)
			details["static_correlation"] = "completed"
			details["static"] = assessment.StaticDetectorVersion
			stageStates["static"] = "completed"
		case "ai":
			if w.models == nil {
				details["ai"] = "not_configured"
				stageStates["ai"] = "not_configured"
				continue
			}
			models, err := w.models()
			if err != nil {
				details["ai"] = "not_configured"
				stageStates["ai"] = "not_configured"
				continue
			}
			view := models.View()
			if run.RequestConfig.ModelRevision == "" || run.RequestConfig.ModelProfile == "" || run.RequestConfig.ModelDigest == "" {
				details["ai"] = "model_not_bound_at_submission"
				stageStates["ai"] = "config_changed"
				continue
			}
			if run.RequestConfig.ModelRevision != view.Revision || run.RequestConfig.ModelDigest != view.ConfigurationHash {
				details["ai"] = "configuration_changed_recreate_assessment"
				stageStates["ai"] = "config_changed"
				continue
			}

			profile, resolveErr := models.ResolveProfile(run.RequestConfig.ModelProfile)
			if resolveErr != nil {
				details["ai"] = "model_unavailable"
				stageStates["ai"] = "unavailable"
				continue
			}
			semantic, err := assessment.AnalyzeSkill(ctx, models, profile.ID, hash, archive)
			if err != nil {
				reason := "inconclusive"
				switch {
				case errors.Is(err, modelprovider.ErrOutputTruncated):
					reason = "model_output_truncated"
				case errors.Is(err, modelprovider.ErrInvalidOutput):
					reason = "invalid_model_output"
				case errors.Is(err, modelprovider.ErrBudgetExceeded):
					reason = "model_budget_exceeded"
				case errors.Is(err, modelprovider.ErrUnavailable):
					reason = "model_provider_unavailable"
				case errors.Is(err, context.DeadlineExceeded):
					reason = "model_timeout"
				case errors.Is(err, assessment.ErrSemanticIncomplete):
					reason = "evidence_incomplete"
				}
				details["ai"] = reason
				switch {
				case errors.Is(err, modelprovider.ErrUnavailable):
					stageStates["ai"] = "unavailable"
				case errors.Is(err, context.DeadlineExceeded):
					stageStates["ai"] = "timeout"
				case errors.Is(err, assessment.ErrSemanticIncomplete):
					stageStates["ai"] = "inconclusive"
				default:
					stageStates["ai"] = "failed"
				}
				// 只记录有界错误摘要与上游状态码，便于区分限流/鉴权/网络问题；
				// 模型响应正文从不写入执行详情。
				var statusErr interface{ HTTPStatus() int }
				if errors.As(err, &statusErr) {
					details["ai_http_status"] = statusErr.HTTPStatus()
				}
				details["ai_error"] = truncateRunes(err.Error(), 200)
				continue
			}
			findings = append(findings, semantic.Findings...)
			// rejected_evidence 记录因文件/行/引文无法在原文中精确验证而被丢弃的
			// 模型条目；阶段仍可完成，控制台据此提示“部分证据未采纳”。
			details["ai"] = map[string]any{
				"state":             "completed",
				"profile":           profile.ID,
				"model":             profile.Model,
				"config_revision":   view.Revision,
				"detector_version":  assessment.SemanticDetectorVersion,
				"prompt_revision":   assessment.SemanticPromptVersion,
				"chunks":            semantic.Chunks,
				"calls":             semantic.Calls,
				"input_tokens":      semantic.InputTokens,
				"output_tokens":     semantic.OutputTokens,
				"rejected_evidence": semantic.RejectedEvidence,
			}
			stageStates["ai"] = "completed"
		case "sandbox":
			// 快速阶段不执行沙箱：只登记阶段并创建任务，执行交给沙箱 Worker。
			sandboxRequested = true
			stageStates["sandbox"] = "pending"
			details["sandbox"] = map[string]any{"state": "pending"}
		default:
			details[detector] = "unsupported_detector"
			stageStates[detector] = "unsupported"
		}
	}
	for i := range findings {
		findings[i].OrganizationID = run.OrganizationID
		findings[i].AssessmentRunID = run.ID
		findings[i].AssetID = assetID
		version := run.AssetVersionID
		findings[i].AssetVersionID = &version
	}
	details["stage_states"] = stageStates
	if sandboxRequested {
		return findings, assessment.RunSandboxPending, details, &assessment.SandboxTaskSpec{
			OrganizationID:  run.OrganizationID,
			AssessmentRunID: run.ID,
			ContentHash:     hash,
			PolicyRevision:  run.RequestConfig.SandboxPolicyRevision,
			TriggerMode:     "all",
			Origin:          run.Origin,
			Priority:        0,
		}, nil
	}
	return findings, fastStageState(stageStates), details, nil, nil
}

// fastStageState 按 spec 4.5 聚合快速阶段：只有实际完成的检测器计入
// completed，not_triggered 不参与完整性判定；没有 completed 时为 inconclusive，
// 存在未完成阶段时为 partial。沙箱阶段由快速阶段单独置为 sandbox_pending。
func fastStageState(stageStates map[string]string) assessment.RunState {
	completed := 0
	incomplete := false
	for stage, state := range stageStates {
		if stage == "sandbox" {
			continue
		}
		switch state {
		case "completed":
			completed++
		case "not_triggered":
			// 按策略不执行，不构成覆盖缺口。
		default:
			incomplete = true
		}
	}
	if completed == 0 {
		return assessment.RunInconclusive
	}
	if incomplete {
		return assessment.RunPartial
	}
	return assessment.RunCompleted
}

// truncateRunes 截断错误摘要，避免把超长上游错误写入执行详情。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
