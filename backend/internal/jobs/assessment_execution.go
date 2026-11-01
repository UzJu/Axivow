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

func (w *AssessmentWorker) evaluate(ctx context.Context, run assessment.Run) ([]assessment.Finding, assessment.RunState, map[string]any, error) {
	details := map[string]any{}
	assetID, hash, _, err := w.store.AssetVersionRef(ctx, run.OrganizationID, run.AssetVersionID)
	if err != nil {
		return nil, "", details, err
	}
	archive, err := w.store.SkillArchiveByHash(ctx, run.OrganizationID, hash)
	if errors.Is(err, assessment.ErrNotFound) {
		details["content"] = "not_uploaded"
		return nil, assessment.RunInconclusive, details, nil
	}
	if err != nil {
		return nil, "", details, err
	}
	var findings []assessment.Finding
	incomplete := false
	for _, detector := range run.Detectors {
		if progress, ok := w.store.(interface {
			UpdateAssessmentProgress(context.Context, assessment.Run, string, map[string]any) error
		}); ok {
			phase := map[string]string{"static": "static_running", "ai": "ai_running", "sandbox": "sandbox_running"}[detector]
			if phase != "" {
				if err := progress.UpdateAssessmentProgress(ctx, run, phase, details); err != nil {
					return nil, "", details, err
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
				incomplete = true
				continue
			}
			if err != nil {
				details["static_error"] = err.Error()
				return nil, "", details, err
			}
			findings = append(findings, found...)
			details["static_correlation"] = "completed"
			details["static"] = assessment.StaticDetectorVersion
		case "ai":
			if w.models == nil {
				details["ai"] = "not_configured"
				incomplete = true
				continue
			}
			models, err := w.models()
			if err != nil {
				details["ai"] = "not_configured"
				incomplete = true
				continue
			}
			view := models.View()
			if run.RequestConfig.ModelRevision == "" || run.RequestConfig.ModelProfile == "" || run.RequestConfig.ModelDigest == "" {
				details["ai"] = "model_not_bound_at_submission"
				incomplete = true
				continue
			}
			if run.RequestConfig.ModelRevision != view.Revision || run.RequestConfig.ModelDigest != view.ConfigurationHash {
				details["ai"] = "configuration_changed_recreate_assessment"
				incomplete = true
				continue
			}

			profile, resolveErr := models.ResolveProfile(run.RequestConfig.ModelProfile)
			if resolveErr != nil {
				details["ai"] = "model_unavailable"
				incomplete = true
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
				// 只记录有界错误摘要与上游状态码，便于区分限流/鉴权/网络问题；
				// 模型响应正文从不写入执行详情。
				var statusErr interface{ HTTPStatus() int }
				if errors.As(err, &statusErr) {
					details["ai_http_status"] = statusErr.HTTPStatus()
				}
				details["ai_error"] = truncateRunes(err.Error(), 200)
				incomplete = true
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
		case "sandbox":
			if w.sandbox == nil {
				details["sandbox"] = "not_configured"
				incomplete = true
				continue
			}
			observation, err := w.sandbox.Evaluate(ctx, run.ID, hash, archive)
			if err != nil {
				details["sandbox"] = "inconclusive"
				incomplete = true
				continue
			}
			details["sandbox"] = observation
			if observation.Status != "completed" {
				incomplete = true
			}
		default:
			details[detector] = "unsupported_detector"
			incomplete = true
		}
	}
	for i := range findings {
		findings[i].OrganizationID = run.OrganizationID
		findings[i].AssessmentRunID = run.ID
		findings[i].AssetID = assetID
		version := run.AssetVersionID
		findings[i].AssetVersionID = &version
	}
	state := assessment.RunCompleted
	if incomplete {
		state = assessment.RunInconclusive
	}
	return findings, state, details, nil
}

// truncateRunes 截断错误摘要，避免把超长上游错误写入执行详情。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
