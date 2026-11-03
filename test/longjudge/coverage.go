package longjudge

// computeCoverage 重新计算覆盖声明。它只按事件成员关系统计：显式进入
// current/anchors/keys/recent/relevance 或落入已接受段摘要区间，都算覆盖。
func computeCoverage(f *Fixture, ctx *Context) Coverage {
	triggerSequence := ctx.TriggerSequence
	selected := map[string]bool{}
	if ctx.Current.EventID != "" && ctx.Current.Sequence <= triggerSequence {
		selected[ctx.Current.EventID] = true
	}
	for _, anchor := range ctx.Anchors {
		selected[anchor.EventID] = true
	}
	for _, key := range ctx.Keys {
		selected[key.EventID] = true
	}
	for _, event := range ctx.Recent {
		selected[event.EventID] = true
	}
	for _, hit := range ctx.Relevance {
		selected[hit.EventID] = true
	}

	summaryCovered := map[string]bool{}
	for _, view := range ctx.Summary {
		for _, event := range f.Events {
			if event.Sequence < view.FromSequence || event.Sequence > view.ToSequence {
				continue
			}
			if event.Sequence > triggerSequence {
				continue
			}
			summaryCovered[event.EventID] = true
		}
	}

	total := int64(0)
	union := map[string]bool{}
	for _, event := range f.Events {
		if event.Sequence > triggerSequence {
			continue
		}
		total++
		if selected[event.EventID] || summaryCovered[event.EventID] {
			union[event.EventID] = true
		}
	}

	totalSegments := 0
	totalClaims := 0
	for _, segment := range f.Summary.Segments {
		if segment.ToSequence >= triggerSequence {
			continue
		}
		totalSegments++
		totalClaims += len(segment.Claims)
	}
	acceptedClaims := 0
	for _, view := range ctx.Summary {
		acceptedClaims += len(view.AcceptedClaims)
	}
	uncovered := total - int64(len(union))
	truncated := append([]string(nil), ctx.Coverage.TruncatedSections...)
	return Coverage{
		EventsTotal:             total,
		EventsSelected:          int64(len(selected)),
		EventsSummaryCovered:    int64(len(summaryCovered)),
		EventsUncovered:         uncovered,
		SummarySegmentsTotal:    totalSegments,
		SummarySegmentsIncluded: len(ctx.Summary),
		SummarySegmentsDropped:  totalSegments - len(ctx.Summary),
		ClaimsTotal:             totalClaims,
		ClaimsAccepted:          acceptedClaims,
		ClaimsRejected:          totalClaims - acceptedClaims,
		SummaryAvailable:        len(ctx.Summary) > 0,
		SummarySource:           summarySource(len(ctx.Summary) > 0),
		TruncatedSections:       truncated,
		CoverageComplete:        uncovered == 0,
	}
}

func summarySource(available bool) string {
	if available {
		return "model"
	}
	return "none"
}
