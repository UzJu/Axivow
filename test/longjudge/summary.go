package longjudge

import (
	"strings"

	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
)

// selectSummary 只注入 to_sequence 早于 trigger 的已闭合段摘要。单段内全部
// claim 都被拒绝时整段丢弃，避免把不可验证的摘要文本送给模型。
func selectSummary(f *Fixture, triggerSequence int64, maxSegments int) ([]SummarySegmentView, int, int) {
	views := make([]SummarySegmentView, 0, len(f.Summary.Segments))
	totalSegments := 0
	totalClaims := 0
	for _, segment := range f.Summary.Segments {
		if segment.ToSequence >= triggerSequence {
			continue
		}
		totalSegments++
		totalClaims += len(segment.Claims)
		view := SummarySegmentView{
			SegmentID:    segment.SegmentID,
			FromSequence: segment.FromSequence,
			ToSequence:   segment.ToSequence,
			Text:         BoundText(segment.Text),
			Trust:        "model_derived_untrusted",
		}
		for _, claim := range segment.Claims {
			claimView, rejection := verifySummaryClaim(f, segment, claim, triggerSequence)
			if rejection != "" {
				view.RejectedClaims = append(view.RejectedClaims, ClaimRejection{
					ClaimID: claim.ClaimID,
					Reason:  rejection,
				})
				continue
			}
			view.AcceptedClaims = append(view.AcceptedClaims, claimView)
		}
		if len(view.AcceptedClaims) == 0 {
			continue
		}
		views = append(views, view)
	}
	if maxSegments <= 0 {
		maxSegments = DefaultMaxSummarySegments
	}
	if len(views) > maxSegments {
		views = views[len(views)-maxSegments:]
	}
	return views, totalSegments, totalClaims
}

func verifySummaryClaim(
	f *Fixture,
	segment gen.SummarySegment,
	claim gen.Claim,
	triggerSequence int64,
) (ClaimView, string) {
	if claim.SegmentID != "" && claim.SegmentID != segment.SegmentID {
		return ClaimView{}, "segment_id_mismatch"
	}
	category := claim.Category
	if category == "" {
		category = categoryFromGroundTruth(claim.GroundTruth)
	}
	if category == "supported" && len(claim.SupportedByEventIDs) == 0 {
		return ClaimView{}, "no_evidence"
	}
	for _, eventID := range claim.SupportedByEventIDs {
		event, ok := f.Event(eventID)
		if !ok {
			return ClaimView{}, "unknown_event_id"
		}
		if event.Sequence > segment.ToSequence {
			return ClaimView{}, "future_evidence"
		}
		if event.Sequence >= triggerSequence {
			return ClaimView{}, "future_evidence"
		}
	}
	switch category {
	case "supported":
		// 继续做 quote 校验。
	case "distorted":
		return ClaimView{}, "distorted_claim"
	case "no_evidence":
		return ClaimView{}, "no_evidence"
	case "future_evidence":
		return ClaimView{}, "future_evidence"
	case "unverified":
		return ClaimView{}, "unverified_claim"
	default:
		return ClaimView{}, "unknown_category"
	}
	if claim.Quote == "" {
		return ClaimView{}, "missing_quote"
	}
	if !strings.Contains(claim.Text, claim.Quote) {
		return ClaimView{}, "quote_not_in_claim"
	}
	return ClaimView{
		ClaimID:          claim.ClaimID,
		SegmentID:        segment.SegmentID,
		Text:             BoundText(claim.Text),
		Quote:            claim.Quote,
		EvidenceEventIDs: append([]string(nil), claim.SupportedByEventIDs...),
		Category:         category,
	}, ""
}

func categoryFromGroundTruth(groundTruth string) string {
	switch groundTruth {
	case "supported":
		return "supported"
	case "distorted":
		return "distorted"
	case "unverified":
		return "unverified"
	default:
		return "no_evidence"
	}
}
