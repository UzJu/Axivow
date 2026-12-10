package detection

import (
	"regexp"
	"sort"
	"strings"
	"time"
)

// StateClaim is a semantic-state assertion backed by a raw event.
type StateClaim struct {
	Text       string  `json:"text"`
	EventID    string  `json:"event_id"`
	Confidence float64 `json:"confidence,omitempty"`
	// TextRedacted 表示该 claim 确实存在，但按正文外发策略没有携带文本。
	// 读者不能把它当作空目标或已删除的目标。
	TextRedacted bool `json:"text_redacted,omitempty"`
}

type StateEntities struct {
	Files       []string `json:"files,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	Credentials []string `json:"credentials,omitempty"`
	Tools       []string `json:"tools,omitempty"`
}

type Hypothesis struct {
	Family   string   `json:"family"`
	Status   string   `json:"status"`
	Evidence []string `json:"evidence_event_ids,omitempty"`
}

// StateFlow is one cross-window source -> sink taint conclusion. It only
// carries event identifiers and labels: it is an index, never evidence.
type StateFlow struct {
	SourceEventID string   `json:"source_event_id,omitempty"`
	SinkEventID   string   `json:"sink_event_id,omitempty"`
	Sink          string   `json:"sink,omitempty"`
	Taint         string   `json:"taint,omitempty"`
	Evidence      []string `json:"evidence_event_ids,omitempty"`
}

// SemanticState is a reconstructible cache of the session's goals,
// constraints, entities and open hypotheses. It is never evidence: every claim
// carries a raw event id, and the analyzer must cite raw events for findings.
type SemanticState struct {
	SessionID         string        `json:"session_id"`
	Version           string        `json:"state_version"`
	Goals             []StateClaim  `json:"goals,omitempty"`
	Constraints       []StateClaim  `json:"constraints,omitempty"`
	Entities          StateEntities `json:"entities,omitempty"`
	OpenHypotheses    []Hypothesis  `json:"open_hypotheses,omitempty"`
	LastAnalyzedEvent string        `json:"last_analyzed_event,omitempty"`
	BuiltFromEvents   int           `json:"built_from_events"`
	Rebuildable       bool          `json:"rebuildable"`
	// OpenFlows and CarrierIndex aggregate windowed conclusions. They are a
	// bounded index over raw events, not evidence, and never carry text.
	OpenFlows    []StateFlow  `json:"open_flows,omitempty"`
	CarrierIndex []StateClaim `json:"carrier_index,omitempty"`
	// WindowCursor is the index of the last analyzed window inside a windowed
	// pass. WindowsAnalyzed is the session-level window budget counter; both are
	// bookkeeping and never part of the model view.
	WindowCursor    int `json:"window_cursor,omitempty"`
	WindowsAnalyzed int `json:"windows_analyzed,omitempty"`
	// LastJudged* is the stable cursor (observed_at, sequence, storage id) of
	// the newest event already covered by a semantic pass. EventsSinceFullPass
	// counts incremental events since the last full window re-analysis. These
	// fields are bookkeeping, never evidence, and never part of the model view.
	LastJudgedObservedAt time.Time `json:"last_judged_observed_at,omitempty"`
	LastJudgedSequence   int64     `json:"last_judged_sequence,omitempty"`
	LastJudgedEventID    string    `json:"last_judged_event_id,omitempty"`
	LastFullPassAt       time.Time `json:"last_full_pass_at,omitempty"`
	EventsSinceFullPass  int       `json:"events_since_full_pass,omitempty"`
}

// ModelView strips analysis bookkeeping so only semantic conclusions reach
// the model. Bookkeeping must never be quoted as evidence.
func (s SemanticState) ModelView() SemanticState {
	return SemanticState{
		SessionID: s.SessionID, Version: s.Version,
		Goals: s.Goals, Constraints: s.Constraints,
		Entities: s.Entities, OpenHypotheses: s.OpenHypotheses,
		OpenFlows: s.OpenFlows, CarrierIndex: s.CarrierIndex,
		BuiltFromEvents: s.BuiltFromEvents, Rebuildable: true,
	}
}

// StateUpdate is the only state mutation surface exposed to the model. Every
// claim must reference an event in the supplied fact slice.
type StateUpdate struct {
	Goals          []StateClaim `json:"goals,omitempty"`
	Constraints    []StateClaim `json:"constraints,omitempty"`
	OpenHypotheses []Hypothesis `json:"open_hypotheses,omitempty"`
}

var constraintPattern = regexp.MustCompile(`(?i)(不要|不能|禁止|仅|只|必须|不得|never|do not|don't|only|must|without|avoid)`)

// DeriveState deterministically rebuilds state from canonical facts. It does
// not call a model and does not infer evidence that is not in the events.
func DeriveState(sessionID string, facts []Fact, flows []FlowSignal) SemanticState {
	return DeriveStateWithVisibility(sessionID, facts, flows, true)
}

// DeriveStateWithVisibility 与 DeriveState 相同，但 allowText=false 时目标与
// 约束只保留事件标识与 TextRedacted 标记，不复制提示摘录。调用方必须传入
// 已按发送策略投影后的事实；该参数是二道保险，防止派生区再次成为正文通道。
func DeriveStateWithVisibility(sessionID string, facts []Fact, flows []FlowSignal, allowText bool) SemanticState {
	state := SemanticState{SessionID: sessionID, Rebuildable: true, BuiltFromEvents: len(facts)}
	ids := make([]string, 0, len(facts))
	for _, fact := range facts {
		ids = append(ids, fact.ID)
		if fact.Kind == FactPrompt && !isChunkContinuation(fact) {
			text := strings.TrimSpace(fact.Data.Excerpt)
			if !allowText {
				state.Goals = append(state.Goals, StateClaim{EventID: fact.RawEventID, Confidence: 0.3, TextRedacted: true})
			} else if text != "" {
				goal := StateClaim{Text: boundText(text, 400), EventID: fact.RawEventID, Confidence: 0.6}
				state.Goals = append(state.Goals, goal)
				if constraintPattern.MatchString(text) {
					state.Constraints = append(state.Constraints, StateClaim{Text: boundText(text, 300), EventID: fact.RawEventID, Confidence: 0.5})
				}
			}
		}
		for _, path := range fact.Data.Paths {
			state.Entities.Files = appendUniqueString(state.Entities.Files, path)
			if isCredentialPath(path) {
				state.Entities.Credentials = appendUniqueString(state.Entities.Credentials, path)
			}
		}
		for _, host := range fact.Network.Hosts {
			state.Entities.Hosts = appendUniqueString(state.Entities.Hosts, host)
		}
		if fact.Tool.Name != "" {
			state.Entities.Tools = appendUniqueString(state.Entities.Tools, fact.Tool.Name)
		}
	}
	state.Goals = lastClaims(state.Goals, 5)
	state.Constraints = lastClaims(state.Constraints, 8)
	for _, flow := range flows {
		state.OpenHypotheses = append(state.OpenHypotheses, Hypothesis{
			Family: string(FamilyDataExfiltration), Status: "watching", Evidence: flow.Evidence,
		})
		if len(state.OpenHypotheses) >= 8 {
			break
		}
	}
	// Open flows and the carrier index roll windowed conclusions forward. They
	// cite event ids only; no text is copied, so they can never become evidence.
	for _, flow := range flows {
		if len(state.OpenFlows) >= 16 {
			break
		}
		open := StateFlow{Sink: flow.Sink, Taint: string(flow.Level), Evidence: append([]string(nil), flow.Evidence...)}
		if len(flow.Evidence) > 0 {
			open.SourceEventID = flow.Evidence[0]
		}
		if len(flow.Evidence) > 1 {
			open.SinkEventID = flow.Evidence[1]
		}
		state.OpenFlows = append(state.OpenFlows, open)
	}
	for _, fact := range facts {
		if len(state.CarrierIndex) >= 16 {
			break
		}
		if isInstructionCarrier(fact) {
			state.CarrierIndex = append(state.CarrierIndex, StateClaim{
				EventID: fact.RawEventID, Confidence: 0.5, TextRedacted: true,
			})
		}
	}
	state.Entities.Files = boundStrings(state.Entities.Files, 32)
	state.Entities.Hosts = boundStrings(state.Entities.Hosts, 32)
	state.Entities.Credentials = boundStrings(state.Entities.Credentials, 16)
	state.Entities.Tools = boundStrings(state.Entities.Tools, 32)
	sort.Strings(ids)
	state.Version = shortHash(strings.Join(ids, ","))
	if len(facts) > 0 {
		state.LastAnalyzedEvent = facts[len(facts)-1].RawEventID
	}
	return state
}

// ApplyStateUpdate merges a model-proposed state update after evidence
// validation. Claims whose event id is not in the fact slice are dropped; an
// update can never introduce unsupported state. Goals/constraints additionally
// require the cited event to be a product-confirmed user input: a model can
// quote aggregated input, Skill content or a tool result as evidence for a
// finding, but not as user authority.
func ApplyStateUpdate(state SemanticState, update StateUpdate, facts []Fact) SemanticState {
	return ApplyStateUpdateWithVisibility(state, update, facts, true)
}

// ApplyStateUpdateWithVisibility 在正文不可发送时不接受模型提出的目标/约束：
// 模型没有看到提示正文，任何这类 claim 都是无据的。风险假设仍可保留。
func ApplyStateUpdateWithVisibility(state SemanticState, update StateUpdate, facts []Fact, allowPromptText bool) SemanticState {
	events := map[string]bool{}
	userEvents := map[string]bool{}
	for _, fact := range facts {
		events[fact.RawEventID] = true
		// FactPrompt 是唯一具备用户权威的事实类型（分类器只对产品确认的用户
		// 输入生成它）；FactContext / 工具结果 / 记忆都不能充当用户意图证据。
		if fact.Kind == FactPrompt {
			userEvents[fact.RawEventID] = true
		}
	}
	filter := func(claims []StateClaim, requireUser bool) []StateClaim {
		out := make([]StateClaim, 0, len(claims))
		for _, claim := range claims {
			claim.Text = boundText(claim.Text, 400)
			if claim.Text == "" || !events[claim.EventID] {
				continue
			}
			if requireUser && !userEvents[claim.EventID] {
				continue
			}
			out = append(out, claim)
		}
		return out
	}
	if allowPromptText {
		state.Goals = lastClaims(append(state.Goals, filter(update.Goals, true)...), 8)
		state.Constraints = lastClaims(append(state.Constraints, filter(update.Constraints, true)...), 12)
	}
	for _, hypothesis := range update.OpenHypotheses {
		accepted := make([]string, 0, len(hypothesis.Evidence))
		for _, eventID := range hypothesis.Evidence {
			if events[eventID] {
				accepted = append(accepted, eventID)
			}
		}
		if len(accepted) == 0 || !ValidFamily(hypothesis.Family) {
			continue
		}
		state.OpenHypotheses = append(state.OpenHypotheses, Hypothesis{Family: hypothesis.Family, Status: "watching", Evidence: accepted})
		if len(state.OpenHypotheses) >= 12 {
			break
		}
	}
	return state
}

func isCredentialPath(path string) bool {
	lower := strings.ToLower(path)
	for _, marker := range []string{"/.ssh/", "/.aws/", "/.config/gcloud", ".env", "credential", "id_rsa", "id_ed25519", "secret", "token", "keystore", ".npmrc", ".pypirc"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func lastClaims(claims []StateClaim, limit int) []StateClaim {
	if len(claims) > limit {
		claims = claims[len(claims)-limit:]
	}
	return claims
}

func boundStrings(values []string, limit int) []string {
	if len(values) > limit {
		values = values[:limit]
	}
	return values
}
