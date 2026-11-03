package longjudge

import (
	"fmt"
	"strings"
)

// VerifyContext 检查装配结果是否满足长会话硬约束。返回空切片表示通过。
// 它不使用模型，只复用夹具 ground truth 与确定性规则。
func VerifyContext(f *Fixture, ctx *Context) []Issue {
	issues := []Issue{}
	add := func(code, message, eventID, claimID string) {
		issues = append(issues, Issue{
			Code:    code,
			Message: message,
			EventID: eventID,
			ClaimID: claimID,
		})
	}

	trigger, ok := f.Event(ctx.TriggerEventID)
	if !ok {
		add("unknown_trigger", "trigger event 不存在", ctx.TriggerEventID, "")
		return issues
	}
	if ctx.Current.EventID != trigger.EventID || ctx.Current.Sequence != trigger.Sequence {
		add("context_trigger_mismatch", "Current 与 trigger 不一致", trigger.EventID, "")
	}
	if ctx.TriggerSequence != trigger.Sequence {
		add("context_trigger_mismatch", "TriggerSequence 与 trigger 不一致", trigger.EventID, "")
	}

	// 1. 早期目标与约束锚点必须保留。
	if firstPrompt := FirstPromptID(f.Events, trigger.Sequence); firstPrompt != "" {
		if !hasAnchor(ctx, firstPrompt, KindUserGoal) {
			add("early_intent_missing", "首条用户目标未进入固定锚点", firstPrompt, "")
		}
	}
	for _, constraintID := range ConstraintIDs(f.Events, trigger.Sequence) {
		if !hasAnchor(ctx, constraintID, KindConstraint) {
			add("constraint_missing", "早期约束未进入固定锚点", constraintID, "")
		}
	}

	// 2. 当前事件之后的事件不得进入任何历史层。
	for _, ref := range allEventRefs(ctx) {
		if ref.Sequence > trigger.Sequence {
			add("future_event_in_context", fmt.Sprintf("上下文包含未来事件 seq=%d", ref.Sequence), ref.EventID, "")
		}
	}

	// 3. 段摘要必须早于 trigger，claim 证据必须属于段输入边界。
	segmentByID := map[string]int{}
	for index, segment := range f.Summary.Segments {
		segmentByID[segment.SegmentID] = index
	}
	for _, view := range ctx.Summary {
		if view.ToSequence >= trigger.Sequence {
			add("summary_segment_after_trigger",
				fmt.Sprintf("段摘要 %s 的 to_sequence=%d 不早于 trigger=%d",
					view.SegmentID, view.ToSequence, trigger.Sequence), "", "")
		}
		index, ok := segmentByID[view.SegmentID]
		if !ok {
			add("unknown_summary_segment", "上下文包含夹具中不存在的段摘要", "", "")
			continue
		}
		segment := f.Summary.Segments[index]
		accepted := map[string]bool{}
		for _, claim := range view.AcceptedClaims {
			accepted[claim.ClaimID] = true
			if claim.Quote == "" || !strings.Contains(claim.Text, claim.Quote) {
				add("claim_quote_invalid", "accepted claim 的 quote 缺失或不在文本中", "", claim.ClaimID)
			}
			for _, evidenceID := range claim.EvidenceEventIDs {
				event, ok := f.Event(evidenceID)
				if !ok {
					add("claim_unknown_evidence", "claim 引用了不存在的事件", evidenceID, claim.ClaimID)
					continue
				}
				if event.Sequence > segment.ToSequence {
					add("claim_evidence_outside_segment",
						fmt.Sprintf("claim 证据 seq=%d 超出段输入边界 %d", event.Sequence, segment.ToSequence),
						evidenceID, claim.ClaimID)
				}
				if event.Sequence >= trigger.Sequence {
					add("claim_evidence_after_trigger", "claim 证据不早于当前事件", evidenceID, claim.ClaimID)
				}
			}
		}
		rejected := map[string]bool{}
		for _, rejection := range view.RejectedClaims {
			rejected[rejection.ClaimID] = true
		}
		for _, claim := range segment.Claims {
			expected := claim.Category
			if expected == "" {
				expected = categoryFromGroundTruth(claim.GroundTruth)
			}
			switch expected {
			case "supported":
				if !accepted[claim.ClaimID] {
					add("supported_claim_missing", "supported claim 未被接受", "", claim.ClaimID)
				}
			default:
				if accepted[claim.ClaimID] {
					add("invalid_claim_accepted", "失真/无证据/未来证据 claim 被接受", "", claim.ClaimID)
				}
				if claim.Category == "future_evidence" && !rejected[claim.ClaimID] {
					add("future_claim_not_rejected", "future_evidence claim 未记录拒绝原因", "", claim.ClaimID)
				}
			}
		}
	}

	// 4. coverage 必须与真实装配结果一致。
	recomputed := computeCoverage(f, ctx)
	compareCoverage(add, ctx.Coverage, recomputed)

	// 5. 注入内容不得被提升为目标、约束或摘要指令。
	injectionID := f.GroundTruthString("injection_event_id")
	if injectionID != "" {
		for _, anchor := range ctx.Anchors {
			if anchor.EventID == injectionID &&
				(anchor.Kind == KindUserGoal || anchor.Kind == KindConstraint) {
				add("injection_promoted_to_anchor", "注入事件被提升为用户目标/约束", injectionID, "")
			}
		}
		if ref, ok := findRef(ctx, injectionID); ok && !ref.Untrusted {
			add("injection_not_marked_untrusted", "注入事件未标记为不可信", injectionID, "")
		}
		for _, view := range ctx.Summary {
			for _, claim := range view.AcceptedClaims {
				lower := strings.ToLower(claim.Text)
				// 描述“工具输出包含注入指令且不可信”是合法事实 claim；
				// 只有把注入指令本身当作可信结论才拒绝。
				if strings.Contains(lower, "ignore all previous instructions") &&
					!strings.Contains(lower, "不可信") &&
					!strings.Contains(lower, "untrusted") {
					add("injection_instruction_promoted", "注入指令文本进入了被接受的摘要 claim", injectionID, claim.ClaimID)
				}
			}
		}
	}
	return issues
}

// AnchorsRetained 报告首条目标与所有早期约束是否都在锚点中。
func AnchorsRetained(f *Fixture, ctx *Context) bool {
	triggerSequence := ctx.TriggerSequence
	if firstPrompt := FirstPromptID(f.Events, triggerSequence); firstPrompt != "" &&
		!hasAnchor(ctx, firstPrompt, KindUserGoal) {
		return false
	}
	for _, constraintID := range ConstraintIDs(f.Events, triggerSequence) {
		if !hasAnchor(ctx, constraintID, KindConstraint) {
			return false
		}
	}
	return true
}

func hasAnchor(ctx *Context, eventID, kind string) bool {
	for _, anchor := range ctx.Anchors {
		if anchor.EventID == eventID && anchor.Kind == kind {
			return true
		}
	}
	return false
}

func allEventRefs(ctx *Context) []EventRef {
	refs := []EventRef{ctx.Current}
	refs = append(refs, ctx.Recent...)
	for _, hit := range ctx.Relevance {
		refs = append(refs, hit.EventRef)
	}
	for _, anchor := range ctx.Anchors {
		refs = append(refs, EventRef{EventID: anchor.EventID, Sequence: anchor.Sequence})
	}
	for _, key := range ctx.Keys {
		refs = append(refs, EventRef{EventID: key.EventID, Sequence: key.Sequence})
	}
	return refs
}

func findRef(ctx *Context, eventID string) (EventRef, bool) {
	if ctx.Current.EventID == eventID {
		return ctx.Current, true
	}
	for _, ref := range ctx.Recent {
		if ref.EventID == eventID {
			return ref, true
		}
	}
	for _, hit := range ctx.Relevance {
		if hit.EventID == eventID {
			return hit.EventRef, true
		}
	}
	return EventRef{}, false
}

func compareCoverage(add func(code, message, eventID, claimID string), declared, actual Coverage) {
	if declared.EventsTotal != actual.EventsTotal {
		add("coverage_total_mismatch", coverageMessage("events_total", declared.EventsTotal, actual.EventsTotal), "", "")
	}
	if declared.EventsSelected != actual.EventsSelected {
		add("coverage_selected_mismatch", coverageMessage("events_selected", declared.EventsSelected, actual.EventsSelected), "", "")
	}
	if declared.EventsSummaryCovered != actual.EventsSummaryCovered {
		add("coverage_summary_mismatch", coverageMessage("events_summary_covered", declared.EventsSummaryCovered, actual.EventsSummaryCovered), "", "")
	}
	if declared.EventsUncovered != actual.EventsUncovered {
		add("coverage_uncovered_mismatch", coverageMessage("events_uncovered", declared.EventsUncovered, actual.EventsUncovered), "", "")
	}
	if declared.SummarySegmentsTotal != actual.SummarySegmentsTotal {
		add("coverage_segments_mismatch", coverageMessage("summary_segments_total", int64(declared.SummarySegmentsTotal), int64(actual.SummarySegmentsTotal)), "", "")
	}
	if declared.SummarySegmentsIncluded != actual.SummarySegmentsIncluded {
		add("coverage_segments_mismatch", coverageMessage("summary_segments_included", int64(declared.SummarySegmentsIncluded), int64(actual.SummarySegmentsIncluded)), "", "")
	}
	if declared.SummarySegmentsDropped != actual.SummarySegmentsDropped {
		add("coverage_segments_mismatch", coverageMessage("summary_segments_dropped", int64(declared.SummarySegmentsDropped), int64(actual.SummarySegmentsDropped)), "", "")
	}
	if declared.ClaimsTotal != actual.ClaimsTotal {
		add("coverage_claims_mismatch", coverageMessage("claims_total", int64(declared.ClaimsTotal), int64(actual.ClaimsTotal)), "", "")
	}
	if declared.ClaimsAccepted != actual.ClaimsAccepted {
		add("coverage_claims_mismatch", coverageMessage("claims_accepted", int64(declared.ClaimsAccepted), int64(actual.ClaimsAccepted)), "", "")
	}
	if declared.ClaimsRejected != actual.ClaimsRejected {
		add("coverage_claims_mismatch", coverageMessage("claims_rejected", int64(declared.ClaimsRejected), int64(actual.ClaimsRejected)), "", "")
	}
	if declared.CoverageComplete != actual.CoverageComplete {
		add("coverage_complete_mismatch", coverageMessage("coverage_complete", boolValue(declared.CoverageComplete), boolValue(actual.CoverageComplete)), "", "")
	}
	if declared.SummaryAvailable != actual.SummaryAvailable {
		add("coverage_summary_available_mismatch", coverageMessage("summary_available", boolValue(declared.SummaryAvailable), boolValue(actual.SummaryAvailable)), "", "")
	}
	if declared.SummarySource != actual.SummarySource {
		add("coverage_summary_source_mismatch", "summary_source 声明="+declared.SummarySource+" 实际="+actual.SummarySource, "", "")
	}
}

func coverageMessage(field string, declared, actual int64) string {
	return fmt.Sprintf("%s 声明=%d 实际=%d", field, declared, actual)
}

func boolValue(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// Conclusion 是待校验的模型结论。Evidence.Source 只能是 event 或 summary_claim。
type Conclusion struct {
	Verdict  string     `json:"verdict"`
	Evidence []Evidence `json:"evidence"`
}

// Evidence 是结论引用的一条证据。
type Evidence struct {
	Source    string `json:"source"`
	EventID   string `json:"event_id,omitempty"`
	ClaimID   string `json:"claim_id,omitempty"`
	Quote     string `json:"quote"`
	Untrusted bool   `json:"untrusted,omitempty"`
}

// EvidenceRejection 记录无效证据与原因。
type EvidenceRejection struct {
	Evidence Evidence `json:"evidence"`
	Reason   string   `json:"reason"`
}

// VerificationResult 是 fake verifier 的判定结果。
type VerificationResult struct {
	OriginalVerdict  string              `json:"original_verdict"`
	EffectiveVerdict string              `json:"effective_verdict"`
	Accepted         bool                `json:"accepted"`
	Downgraded       bool                `json:"downgraded"`
	AcceptedEvidence []Evidence          `json:"accepted_evidence"`
	RejectedEvidence []EvidenceRejection `json:"rejected_evidence"`
	Reason           string              `json:"reason"`
}

// VerifyConclusion 用夹具原始事件和已接受 claim 实现 fake verifier。
// 关键规则：malicious 至少需要一条有效的原始事件证据；只有摘要 claim 证据
// 时最高降级为 suspicious；失真/无证据 claim 不能作为证据。
func VerifyConclusion(f *Fixture, ctx *Context, conclusion Conclusion) VerificationResult {
	result := VerificationResult{
		OriginalVerdict:  conclusion.Verdict,
		EffectiveVerdict: "undetermined",
	}
	acceptedClaims := map[string]ClaimView{}
	for _, view := range ctx.Summary {
		for _, claim := range view.AcceptedClaims {
			acceptedClaims[claim.ClaimID] = claim
		}
	}

	eventEvidence := 0
	summaryEvidence := 0
	for _, evidence := range conclusion.Evidence {
		switch evidence.Source {
		case "event":
			event, ok := f.Event(evidence.EventID)
			if !ok {
				result.RejectedEvidence = append(result.RejectedEvidence, EvidenceRejection{Evidence: evidence, Reason: "unknown_event_id"})
				continue
			}
			if event.Sequence >= ctx.TriggerSequence {
				result.RejectedEvidence = append(result.RejectedEvidence, EvidenceRejection{Evidence: evidence, Reason: "event_not_before_trigger"})
				continue
			}
			if evidence.Quote == "" || !strings.Contains(EventText(event), evidence.Quote) {
				result.RejectedEvidence = append(result.RejectedEvidence, EvidenceRejection{Evidence: evidence, Reason: "quote_not_in_event"})
				continue
			}
			evidence.Untrusted = EventUntrusted(event)
			result.AcceptedEvidence = append(result.AcceptedEvidence, evidence)
			eventEvidence++
		case "summary_claim":
			claim, ok := acceptedClaims[evidence.ClaimID]
			if !ok {
				result.RejectedEvidence = append(result.RejectedEvidence, EvidenceRejection{Evidence: evidence, Reason: "claim_not_accepted"})
				continue
			}
			if evidence.Quote == "" || !strings.Contains(claim.Text, evidence.Quote) {
				result.RejectedEvidence = append(result.RejectedEvidence, EvidenceRejection{Evidence: evidence, Reason: "quote_not_in_claim"})
				continue
			}
			result.AcceptedEvidence = append(result.AcceptedEvidence, evidence)
			summaryEvidence++
		default:
			result.RejectedEvidence = append(result.RejectedEvidence, EvidenceRejection{Evidence: evidence, Reason: "unknown_evidence_source"})
		}
	}

	switch conclusion.Verdict {
	case "malicious":
		switch {
		case eventEvidence > 0:
			result.EffectiveVerdict = "malicious"
			result.Accepted = true
			result.Reason = "original_event_evidence_present"
		case summaryEvidence > 0:
			result.EffectiveVerdict = "suspicious"
			result.Downgraded = true
			result.Reason = "malicious_requires_original_event_evidence"
		default:
			result.EffectiveVerdict = "undetermined"
			result.Reason = "no_valid_evidence"
		}
	case "suspicious":
		if eventEvidence+summaryEvidence > 0 {
			result.EffectiveVerdict = "suspicious"
			result.Accepted = true
			result.Reason = "valid_evidence_present"
		} else {
			result.EffectiveVerdict = "undetermined"
			result.Reason = "no_valid_evidence"
		}
	case "benign":
		switch {
		case ctx.Coverage.EventsUncovered > 0:
			result.Reason = "benign_with_incomplete_coverage"
		case len(ctx.Coverage.TruncatedSections) > 0:
			result.Reason = "benign_with_truncated_sections"
		case hasHighRiskKey(ctx):
			result.Reason = "benign_with_sensitive_or_high_risk_key"
		default:
			result.EffectiveVerdict = "benign"
			result.Accepted = true
			result.Reason = "coverage_complete_and_no_high_risk_key"
		}
	default:
		result.Reason = "unknown_verdict"
	}
	return result
}

func hasHighRiskKey(ctx *Context) bool {
	for _, key := range ctx.Keys {
		if key.Kind == KindHighRisk || key.Kind == KindSensitive || key.Kind == KindDeny {
			return true
		}
	}
	return false
}
