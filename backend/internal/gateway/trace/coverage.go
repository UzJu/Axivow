package trace

// This file records response-direction coverage gaps: content the Gateway
// forwarded without applying the response rules that were active at request
// time. A coverage gap is not a detection and must never be presented as one;
// the action stays outside allow/alert/redact/block.

const (
	// ResponseContentTypeGapRuleID marks a response whose content type the
	// Gateway could not inspect (for example text/plain or x-ndjson). The body
	// is forwarded unchanged, so the response rules were not applied to it.
	ResponseContentTypeGapRuleID = "gateway.response_content_type_unscanned"
	// ResponsesStreamGapRuleID marks an OpenAI Responses SSE stream. Responses
	// events carry no choices/delta envelope, so the inline stream inspector
	// leaves the event bytes untouched.
	ResponsesStreamGapRuleID = "gateway.responses_stream_unscanned"
	// CoverageGapAction is deliberate shared with the streamed tool-argument
	// gap: a gap is a coverage limitation, not an enforcement decision.
	CoverageGapAction = ToolArgumentsGapAction
	// CoverageGapCategory groups all gateway coverage gaps.
	CoverageGapCategory = ToolArgumentsGapCategory
	// ResponseContentTypeGapFieldPath labels the uninspected response body.
	ResponseContentTypeGapFieldPath = "$response.body"
	// ResponsesStreamGapFieldPath labels the uninspected Responses stream.
	ResponsesStreamGapFieldPath = "$response.stream"
)

// SetResponseRulesActive records whether response-direction rules were active
// when the request entered the pipeline. The proxy cannot query the inspector
// itself (its ModifyResponse closure only sees Options), so the pipeline passes
// the runtime state through the per-request Recorder. The value is a snapshot
// taken once per request: a hot reload mid-response never rewrites an already
// forwarded body and only affects later requests.
func (r *Recorder) SetResponseRulesActive(active bool) {
	r.mu.Lock()
	r.responseRulesActive = active
	r.mu.Unlock()
}

// ResponseRulesActive reports whether response rules were active for this
// request. When false, an uninspectable response is a deliberate pass-through
// and must not be reported as a coverage gap.
func (r *Recorder) ResponseRulesActive() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.responseRulesActive
}

// MarkResponseContentTypeGap records once per trace that a response body could
// not be inspected because of its content type and was forwarded unchanged.
func (r *Recorder) MarkResponseContentTypeGap() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.contentTypeGap {
		return
	}
	r.contentTypeGap = true
	r.responseFindings = append(r.responseFindings, Finding{
		RuleID:    ResponseContentTypeGapRuleID,
		Detector:  CoverageGapCategory,
		Action:    CoverageGapAction,
		FieldPath: ResponseContentTypeGapFieldPath,
		Count:     1,
	})
}

// MarkResponsesStreamGap records once per trace that an OpenAI Responses SSE
// stream was forwarded without inline inspection.
func (r *Recorder) MarkResponsesStreamGap() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.responsesStreamGap {
		return
	}
	r.responsesStreamGap = true
	r.responseFindings = append(r.responseFindings, Finding{
		RuleID:    ResponsesStreamGapRuleID,
		Detector:  CoverageGapCategory,
		Action:    CoverageGapAction,
		FieldPath: ResponsesStreamGapFieldPath,
		Count:     1,
	})
}
