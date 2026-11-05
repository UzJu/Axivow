package judgment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// ErrMemoryContextBudgetExceeded means the fixed part of a memory context
// (intent, keys, action and coverage) cannot fit the token budget. The caller
// must record a failure instead of silently sending a truncated packet.
var ErrMemoryContextBudgetExceeded = errors.New("memory_context_budget_exceeded")

const (
	memoryObservedAtLayout = "2006-01-02T15:04:05Z"
	// maxContextKeys keeps the fixed-key section bounded independently of the
	// storage snapshot limit. Dropped keys are declared through coverage.
	maxContextKeys = 40
	// Summary sections are bounded independently of the stored summary version.
	// A dropped claim/text is declared through coverage, never silently lost.
	maxSummaryClaims        = 20
	maxSummaryClaimEventIDs = 16
	maxSummaryTextRunes     = 1200
	maxSummaryClaimRunes    = 400
	maxSummaryIDRunes       = 128
	// summarySourceModel marks a model-generated summary in coverage.
	summarySourceModel = "model"
)

// memoryDoc is the bounded session-memory view injected into the context.
// Key markers are fixed: they are never dropped to satisfy the event window or
// the token budget.
type memoryDoc struct {
	Coverage memory.Coverage   `json:"coverage"`
	Keys     []memoryKeyDoc    `json:"keys,omitempty"`
	Digest   *memory.Digest    `json:"digest,omitempty"`
	Recent   []memoryRecentDoc `json:"recent,omitempty"`
	Relevant []memoryRecentDoc `json:"relevant,omitempty"`
	Summary  *memorySummaryDoc `json:"summary,omitempty"`
}

// memorySummaryDoc is the model-generated summary index. It is untrusted,
// model-produced text, never original evidence and never an instruction. Its
// claims are bounded metadata only; claim text is intentionally kept out of
// EventText so it can never be quoted as an original event excerpt.
type memorySummaryDoc struct {
	Available       bool                    `json:"available"`
	Version         int                     `json:"version,omitempty"`
	VersionID       string                  `json:"version_id,omitempty"`
	Kind            string                  `json:"kind,omitempty"`
	Text            string                  `json:"text,omitempty"`
	Claims          []memorySummaryClaimDoc `json:"claims,omitempty"`
	SourceHash      string                  `json:"source_hash,omitempty"`
	FromSequence    int64                   `json:"from_sequence,omitempty"`
	ToSequence      int64                   `json:"to_sequence,omitempty"`
	DegradedReasons []string                `json:"degraded_reasons,omitempty"`
	// ModelGenerated and ContentRedacted state the trust and policy posture
	// explicitly so the model cannot mistake the summary for source text.
	ModelGenerated  bool `json:"model_generated"`
	ContentRedacted bool `json:"content_redacted,omitempty"`
}

type memorySummaryClaimDoc struct {
	ClaimID  string   `json:"claim_id"`
	Text     string   `json:"text,omitempty"`
	EventIDs []string `json:"event_ids,omitempty"`
}

type memoryKeyDoc struct {
	EventID    string `json:"event_id"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity,omitempty"`
	Source     string `json:"source,omitempty"`
	Excerpt    string `json:"excerpt,omitempty"`
	ObservedAt string `json:"observed_at,omitempty"`
}

// intentSource lets the model cite the original event for a fixed goal or
// constraint without duplicating its text into memory.keys.
type intentSource struct {
	EventID string `json:"event_id"`
	Kind    string `json:"kind"`
}

type memoryRecentDoc struct {
	EventID       string `json:"event_id"`
	EventKind     string `json:"event_kind,omitempty"`
	Tool          string `json:"tool,omitempty"`
	PathDir       string `json:"path_dir,omitempty"`
	URLHost       string `json:"url_host,omitempty"`
	CommandDigest string `json:"command_digest,omitempty"`
	Excerpt       string `json:"excerpt,omitempty"`
	ObservedAt    string `json:"observed_at,omitempty"`
}

// BuildContextFromMemory projects the bounded context packet from a session
// memory snapshot. Only events strictly before the current event (earlier
// observed_at, or the same instant with a smaller sequence) become history;
// the current and later events never leak into it. user_goal and constraint
// keys are injected as intent, every other key is injected under memory.keys,
// and no key is dropped when the history window is trimmed.
func BuildContextFromMemory(alert runtime.Alert, current runtime.StoredEvent, snapshot memory.Snapshot, opts ContextOptions) (ContextBundle, error) {
	if opts.MaxInputTokens <= 0 {
		opts.MaxInputTokens = 8000
	}
	if opts.DataPolicy == "" {
		opts.DataPolicy = DataPolicyMetadataOnly
	}
	if opts.DataPolicy == DataPolicyLocalOnly {
		return ContextBundle{}, fmt.Errorf("local_only data policy has no local model provider")
	}
	sources := effectiveSources(opts)
	contentAllowed := sources.MemoryExcerpt == "bounded"

	recent, filtered, capped := boundedHistory(snapshot.Recent, current, opts.RecentWindowEvents)

	coverage := cloneMemoryCoverage(snapshot.Coverage)
	if snapshot.Status == memory.StatusPending || containsString(coverage.TruncatedSections, "recent") {
		// A pending snapshot has no extracted window yet; the marker keeps the
		// missing window explicit instead of implying "nothing happened".
		coverage.TruncatedSections = appendUnique(coverage.TruncatedSections, "memory_recent")
	}
	if containsString(coverage.TruncatedSections, "keys") {
		// KeysTruncated is represented as the "keys" truncated section; surface
		// it as a missing field so the model knows the key list is incomplete.
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_keys")
	}
	if filtered {
		coverage.TruncatedSections = appendUnique(coverage.TruncatedSections, "memory_recent_filtered")
	}
	if capped {
		coverage.TruncatedSections = appendUnique(coverage.TruncatedSections, "memory_recent")
	}
	if !contentAllowed {
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_content_redacted")
	}
	// The summary is an optional, model-generated index. It is injected only
	// under memory.summary, never as intent, policy or evidence text. A summary
	// that covers events after the current one is omitted so future content
	// cannot leak into a delayed judgment.
	summaryDoc := buildMemorySummaryDoc(snapshot.Summary, current, contentAllowed, &coverage)

	intent := intentDoc{}
	keyDocs := make([]memoryKeyDoc, 0, len(snapshot.Keys))
	eventText := make(map[string]string, len(snapshot.Keys)+len(recent)+1)
	keyText := make(map[string]string, len(snapshot.Keys))
	keyIDs := make(map[string]struct{}, len(snapshot.Keys))
	selectedIDs := map[string]struct{}{current.EventID: {}}
	goalSet := false
	keysFiltered := false
	contextKeys, keysCapped := contextKeySubset(snapshot.Keys, maxContextKeys)
	if keysCapped {
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_keys")
		coverage.TruncatedSections = appendUnique(coverage.TruncatedSections, "keys")
	}
	for _, key := range contextKeys {
		// A delayed judgment must not see a key extracted from a later event.
		// The current event's own key is allowed; only strictly later keys are
		// dropped.
		if !keyBeforeCurrent(key, current) {
			keysFiltered = true
			continue
		}
		excerpt := ""
		if contentAllowed {
			excerpt = scrubText(key.Excerpt, 320)
			appendEventText(eventText, key.EventID, excerpt)
			appendEventText(keyText, key.EventID, excerpt)
		}
		if key.EventID != "" {
			keyIDs[key.EventID] = struct{}{}
			selectedIDs[key.EventID] = struct{}{}
		}
		if contentAllowed {
			switch key.Kind {
			case memory.KindUserGoal:
				if !goalSet && excerpt != "" {
					intent.Goal = excerpt
					intent.Sources = append(intent.Sources, intentSource{EventID: key.EventID, Kind: string(key.Kind)})
					goalSet = true
					continue
				}
			case memory.KindConstraint:
				if excerpt != "" {
					intent.Constraints = append(intent.Constraints, excerpt)
					intent.Sources = append(intent.Sources, intentSource{EventID: key.EventID, Kind: string(key.Kind)})
					continue
				}
			}
		}
		keyDocs = append(keyDocs, memoryKeyDoc{
			EventID:    key.EventID,
			Kind:       string(key.Kind),
			Severity:   key.Severity,
			Source:     key.Source,
			Excerpt:    excerpt,
			ObservedAt: formatObserved(key.ObservedAt),
		})
	}
	if keysFiltered {
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_keys_filtered")
	}

	// The snapshot digest covers the whole session. When the current event is
	// not the newest event, that digest would summarize the future; omit it and
	// declare the gap instead of letting the model infer causal context.
	var digest *memory.Digest
	if !hasAfterCurrent(snapshot.Recent, snapshot.Keys, current) {
		value := snapshot.Digest
		if !contentAllowed {
			value.TopPaths = nil
			value.TopURLHosts = nil
		}
		digest = &value
	} else {
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_digest_after_current")
	}

	history := make([]historyDoc, 0, len(recent))
	memoryRecent := make([]memoryRecentDoc, 0, len(recent))
	seen := make(map[string]struct{}, len(recent)+len(snapshot.Relevant))
	for _, projection := range recent {
		excerpt := ""
		pathDir := ""
		urlHost := ""
		commandDigest := ""
		if contentAllowed {
			excerpt = scrubText(projection.Excerpt, 1000)
			pathDir = projection.PathDir
			urlHost = projection.URLHost
			commandDigest = projection.CommandDigest
			appendEventText(eventText, projection.EventID, excerpt)
		}
		history = append(history, historyDoc{
			EventID:      projection.EventID,
			Kind:         projection.EventKind,
			Tool:         projection.ToolName,
			Summary:      excerpt,
			ResultDigest: commandDigest,
			ObservedAt:   formatObserved(projection.ObservedAt),
		})
		memoryRecent = append(memoryRecent, memoryRecentDoc{
			EventID:       projection.EventID,
			EventKind:     projection.EventKind,
			Tool:          projection.ToolName,
			PathDir:       pathDir,
			URLHost:       urlHost,
			CommandDigest: commandDigest,
			Excerpt:       excerpt,
			ObservedAt:    formatObserved(projection.ObservedAt),
		})
		seen[projection.EventID] = struct{}{}
		selectedIDs[projection.EventID] = struct{}{}
	}
	memoryRelevant := make([]memoryRecentDoc, 0, len(snapshot.Relevant))
	for _, projection := range snapshot.Relevant {
		if projection.EventID == current.EventID || !projectionBefore(projection, current) {
			continue
		}
		if _, exists := seen[projection.EventID]; exists {
			continue
		}
		seen[projection.EventID] = struct{}{}
		excerpt := ""
		pathDir := ""
		urlHost := ""
		commandDigest := ""
		if contentAllowed {
			excerpt = scrubText(projection.Excerpt, 1000)
			pathDir = projection.PathDir
			urlHost = projection.URLHost
			commandDigest = projection.CommandDigest
			appendEventText(eventText, projection.EventID, excerpt)
		}
		history = append(history, historyDoc{
			EventID:      projection.EventID,
			Kind:         projection.EventKind,
			Tool:         projection.ToolName,
			Summary:      excerpt,
			ResultDigest: commandDigest,
			ObservedAt:   formatObserved(projection.ObservedAt),
		})
		memoryRelevant = append(memoryRelevant, memoryRecentDoc{
			EventID:       projection.EventID,
			EventKind:     projection.EventKind,
			Tool:          projection.ToolName,
			PathDir:       pathDir,
			URLHost:       urlHost,
			CommandDigest: commandDigest,
			Excerpt:       excerpt,
			ObservedAt:    formatObserved(projection.ObservedAt),
		})
		selectedIDs[projection.EventID] = struct{}{}
	}
	sort.SliceStable(history, func(i, j int) bool {
		if history[i].ObservedAt != history[j].ObservedAt {
			return history[i].ObservedAt < history[j].ObservedAt
		}
		return history[i].EventID < history[j].EventID
	})
	sort.SliceStable(memoryRelevant, func(i, j int) bool {
		if memoryRelevant[i].ObservedAt != memoryRelevant[j].ObservedAt {
			return memoryRelevant[i].ObservedAt < memoryRelevant[j].ObservedAt
		}
		return memoryRelevant[i].EventID < memoryRelevant[j].EventID
	})
	coverage.EventsSelected = int64(len(selectedIDs))

	action := actionFromEvent(current, alert, sources)
	appendEventText(eventText, current.EventID, actionText(current, sources))

	signals := signalsDoc{
		Session: sessionDoc{
			AlertID:          alert.ID,
			DecisionAction:   alert.DecisionAction,
			EffectStatus:     alert.EffectStatus,
			EvidenceEventIDs: boundedStrings(alert.EvidenceEventIDs, 12, 80),
		},
	}
	if match, observation := ruleSignals(alert); match != nil {
		signals.RuleMatch = match
		signals.RuleObservation = observation
	}

	doc := contextDoc{
		SchemaVersion: ContextVersion,
		RequestID:     current.EventID,
		Trust: trustDoc{
			Attested:      []string{"request_id", "session", "policy", "coverage", "signals.rule_match"},
			AgentReported: []string{"signals.session", "action.native_event", "action.control_point", "action.tool"},
			UntrustedText: []string{"intent", "action.cwd", "action.input", "history[].summary", "signals.rule_observation", "memory"},
		},
		Session: contextMeta{
			ID:            alert.Scope.RuntimeSessionID,
			AgentProduct:  alert.Scope.AgentProduct,
			EndpointID:    alert.Scope.EndpointID,
			AgentInstance: alert.Scope.AgentInstanceID,
		},
		Intent:   intent,
		Action:   action,
		History:  history,
		Signals:  signals,
		Policy:   policyDoc{Version: alert.PolicyVersion, RuleID: alert.RuleID},
		Coverage: coverageDocFromMemory(coverage),
		Memory: &memoryDoc{
			Coverage: coverage,
			Keys:     keyDocs,
			Digest:   digest,
			Recent:   memoryRecent,
			Relevant: memoryRelevant,
			Summary:  summaryDoc,
		},
	}

	// Fit the packet to the token budget in a fixed priority order: history is
	// dropped first, then the summary claims, then the summary text, then the
	// summary shell and the deterministic digest. Intent and fixed keys are
	// never dropped; when they alone exceed the budget the packet fails
	// explicitly instead of being silently truncated. Two bytes per token is a
	// conservative CJK estimate.
	maxChars := opts.MaxInputTokens * 2
	for {
		doc.Coverage = coverageDocFromMemory(coverage)
		doc.Memory.Coverage = coverage
		raw, err := json.Marshal(doc)
		if err != nil {
			return ContextBundle{}, err
		}
		if len(raw) <= maxChars {
			coverageJSON, err := json.Marshal(coverage)
			if err != nil {
				return ContextBundle{}, err
			}
			sum := sha256.Sum256(raw)
			return ContextBundle{
				JSON:      raw,
				Hash:      hex.EncodeToString(sum[:]),
				EventText: eventText,
				Coverage:  coverageJSON,
			}, nil
		}
		if len(doc.History) > 0 {
			oldest := doc.History[0]
			doc.History = doc.History[1:]
			doc.Memory.Recent = removeRecentByEventID(doc.Memory.Recent, oldest.EventID)
			doc.Memory.Relevant = removeRecentByEventID(doc.Memory.Relevant, oldest.EventID)
			if _, fixed := keyIDs[oldest.EventID]; !fixed {
				delete(selectedIDs, oldest.EventID)
			}
			coverage.EventsSelected = int64(len(selectedIDs))
			if keyText[oldest.EventID] != "" {
				// A fixed key still carries this event; keep only the key text so a
				// dropped projection excerpt is no longer quotable as evidence.
				eventText[oldest.EventID] = keyText[oldest.EventID]
			} else {
				delete(eventText, oldest.EventID)
			}
			coverage.TruncatedSections = appendUnique(coverage.TruncatedSections, "memory_recent")
			continue
		}
		if summary := doc.Memory.Summary; summary != nil {
			// Summary claims are index metadata, not events: dropping them never
			// changes events_selected and never removes original event text.
			if len(summary.Claims) > 0 {
				summary.Claims = nil
				markSummaryTruncated(&coverage, "memory_summary_claims")
				continue
			}
			if summary.Text != "" {
				summary.Text = ""
				markSummaryTruncated(&coverage, "memory_summary")
				continue
			}
			doc.Memory.Summary = nil
			markSummaryTruncated(&coverage, "memory_summary")
			continue
		}
		if doc.Memory.Digest != nil {
			doc.Memory.Digest = nil
			coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_digest_truncated")
			coverage.TruncatedSections = appendUnique(coverage.TruncatedSections, "memory_digest")
			continue
		}
		return ContextBundle{}, fmt.Errorf("%w: 固定记忆上下文超过 token 预算", ErrMemoryContextBudgetExceeded)
	}
}

// markSummaryTruncated declares a budget-driven summary reduction. It never
// flips SummaryAvailable: the version still exists, it was just omitted from
// this bounded packet.
func markSummaryTruncated(coverage *memory.Coverage, section string) {
	coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_summary_truncated")
	coverage.TruncatedSections = appendUnique(coverage.TruncatedSections, section)
}

// buildMemorySummaryDoc projects a bounded summary index. The summary text and
// claim text are model-generated and untrusted; they are never written into
// EventText and never used as intent or policy. Under metadata_only only the
// structural fields and claim IDs are sent, and the redaction is declared.
func buildMemorySummaryDoc(summary *memory.SummarySnapshot, current runtime.StoredEvent, contentAllowed bool, coverage *memory.Coverage) *memorySummaryDoc {
	if summary == nil || !summary.Available {
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_summary_unavailable")
		return nil
	}
	if !summaryCoversOnlyPast(*summary, current) {
		// A delayed judgment must not receive a summary that includes events
		// observed after the trigger.
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_summary_after_current")
		return nil
	}
	if len(summary.DegradedReasons) > 0 {
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_summary_degraded")
	}
	coverage.SummaryAvailable = true
	coverage.SummarySource = summarySourceModel
	doc := &memorySummaryDoc{
		Available:       true,
		Version:         summary.Version,
		VersionID:       scrubText(summary.VersionID, maxSummaryIDRunes),
		Kind:            scrubText(summary.Kind, 32),
		SourceHash:      scrubText(summary.SourceHash, maxSummaryIDRunes),
		FromSequence:    summary.FromSequence,
		ToSequence:      summary.ToSequence,
		DegradedReasons: boundedStrings(summary.DegradedReasons, maxSummaryClaims, 200),
		ModelGenerated:  true,
	}
	if !contentAllowed {
		doc.ContentRedacted = true
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_summary_content_redacted")
		for _, claim := range summary.Claims {
			if len(doc.Claims) >= maxSummaryClaims {
				break
			}
			if claimID := scrubText(claim.ClaimID, maxSummaryIDRunes); claimID != "" {
				doc.Claims = append(doc.Claims, memorySummaryClaimDoc{ClaimID: claimID})
			}
		}
		return doc
	}
	doc.Text = scrubText(summary.Summary, maxSummaryTextRunes)
	claims, dropped := boundedSummaryClaims(summary.Claims)
	doc.Claims = claims
	if dropped > 0 {
		coverage.MissingFields = appendUnique(coverage.MissingFields, "memory_summary_claims_invalid")
	}
	return doc
}

// summaryCoversOnlyPast accepts a summary only when its covered sequence range
// ends at or before the current event. Unknown ranges are allowed so a store
// that does not populate sequences still gets the summary, but a known future
// range is rejected.
func summaryCoversOnlyPast(summary memory.SummarySnapshot, current runtime.StoredEvent) bool {
	if summary.ToSequence <= 0 || current.Sequence <= 0 {
		return true
	}
	return summary.ToSequence <= current.Sequence
}

// boundedSummaryClaims keeps only well-formed claims with a non-empty ID,
// bounded text and at least one bounded evidence event ID. Invalid claims are
// dropped and counted so coverage can declare the gap instead of presenting
// them as valid evidence.
func boundedSummaryClaims(claims []memory.SummaryClaim) ([]memorySummaryClaimDoc, int) {
	docs := make([]memorySummaryClaimDoc, 0, len(claims))
	dropped := 0
	seenClaims := make(map[string]struct{}, len(claims))
	for _, claim := range claims {
		if len(docs) >= maxSummaryClaims {
			dropped++
			continue
		}
		claimID := scrubText(claim.ClaimID, maxSummaryIDRunes)
		text := scrubText(claim.Text, maxSummaryClaimRunes)
		eventIDs := make([]string, 0, len(claim.EvidenceEventIDs))
		seenIDs := make(map[string]struct{}, len(claim.EvidenceEventIDs))
		for _, eventID := range claim.EvidenceEventIDs {
			if len(eventIDs) >= maxSummaryClaimEventIDs {
				break
			}
			eventID = scrubText(eventID, maxSummaryIDRunes)
			if eventID == "" {
				continue
			}
			if _, ok := seenIDs[eventID]; ok {
				continue
			}
			seenIDs[eventID] = struct{}{}
			eventIDs = append(eventIDs, eventID)
		}
		if claimID == "" || text == "" || len(eventIDs) == 0 {
			dropped++
			continue
		}
		if _, ok := seenClaims[claimID]; ok {
			dropped++
			continue
		}
		seenClaims[claimID] = struct{}{}
		docs = append(docs, memorySummaryClaimDoc{ClaimID: claimID, Text: text, EventIDs: eventIDs})
	}
	return docs, dropped
}

// boundedHistory returns the projections strictly before current in ascending
// timeline order. filtered reports that later projections were removed; the
// current event itself is skipped normally and is not a truncation. capped
// reports that the configured recent window removed older projections.
func boundedHistory(recent []memory.Projection, current runtime.StoredEvent, limit int) ([]memory.Projection, bool, bool) {
	out := make([]memory.Projection, 0, len(recent))
	filtered := false
	for _, projection := range recent {
		if projection.EventID == current.EventID {
			continue
		}
		if projectionBefore(projection, current) {
			out = append(out, projection)
			continue
		}
		// A different projection that is not earlier is strictly later (the
		// current event was already skipped above).
		filtered = true
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.Before(out[j].ObservedAt)
		}
		if out[i].Sequence != out[j].Sequence {
			return out[i].Sequence < out[j].Sequence
		}
		return out[i].EventID < out[j].EventID
	})
	capped := false
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
		capped = true
	}
	return out, filtered, capped
}

// projectionBefore applies the strict timeline order used by stored event
// queries: earlier observed_at, or the same instant with a smaller sequence.
func projectionBefore(projection memory.Projection, current runtime.StoredEvent) bool {
	if projection.EventID == current.EventID {
		return false
	}
	if projection.ObservedAt.Before(current.ObservedAt) {
		return true
	}
	return projection.ObservedAt.Equal(current.ObservedAt) && projection.Sequence < current.Sequence
}

// keyBeforeCurrent keeps keys from earlier events and the current event's own
// key, but rejects keys extracted from later events.
func keyBeforeCurrent(key memory.Key, current runtime.StoredEvent) bool {
	if key.EventID == current.EventID {
		return true
	}
	if key.ObservedAt.Before(current.ObservedAt) {
		return true
	}
	return key.ObservedAt.Equal(current.ObservedAt) && key.Sequence < current.Sequence
}

// hasAfterCurrent reports whether the snapshot contains an event strictly after
// current. In that case the session-wide digest must not be injected.
func hasAfterCurrent(recent []memory.Projection, keys []memory.Key, current runtime.StoredEvent) bool {
	for _, projection := range recent {
		if projection.EventID == current.EventID {
			continue
		}
		if projection.ObservedAt.After(current.ObservedAt) {
			return true
		}
		if projection.ObservedAt.Equal(current.ObservedAt) && projection.Sequence > current.Sequence {
			return true
		}
	}
	for _, key := range keys {
		if key.EventID == current.EventID {
			continue
		}
		if key.ObservedAt.After(current.ObservedAt) {
			return true
		}
		if key.ObservedAt.Equal(current.ObservedAt) && key.Sequence > current.Sequence {
			return true
		}
	}
	return false
}

// contextKeySubset keeps the most security-relevant keys when a snapshot has
// more keys than the context budget should carry. The full snapshot remains
// available through the memory API.
func contextKeySubset(keys []memory.Key, limit int) ([]memory.Key, bool) {
	if limit <= 0 || len(keys) <= limit {
		return keys, false
	}
	out := append([]memory.Key(nil), keys...)
	sort.SliceStable(out, func(i, j int) bool {
		left, right := memoryKeyPriority(out[i].Kind), memoryKeyPriority(out[j].Kind)
		if left != right {
			return left < right
		}
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.After(out[j].ObservedAt)
		}
		if out[i].Sequence != out[j].Sequence {
			return out[i].Sequence > out[j].Sequence
		}
		return out[i].EventID > out[j].EventID
	})
	out = out[:limit]
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.Before(out[j].ObservedAt)
		}
		if out[i].Sequence != out[j].Sequence {
			return out[i].Sequence < out[j].Sequence
		}
		return out[i].EventID < out[j].EventID
	})
	return out, true
}

func memoryKeyPriority(kind memory.Kind) int {
	switch kind {
	case memory.KindUserGoal:
		return 0
	case memory.KindConstraint:
		return 1
	case memory.KindHighRisk:
		return 2
	case memory.KindDeny:
		return 3
	case memory.KindSensitive:
		return 4
	case memory.KindToolError:
		return 5
	default:
		return 6
	}
}

func cloneMemoryCoverage(coverage memory.Coverage) memory.Coverage {
	out := coverage
	out.MissingFields = append([]string{}, coverage.MissingFields...)
	out.TruncatedSections = append([]string{}, coverage.TruncatedSections...)
	if out.MissingFields == nil {
		out.MissingFields = []string{}
	}
	if out.TruncatedSections == nil {
		out.TruncatedSections = []string{}
	}
	return out
}

func coverageDocFromMemory(coverage memory.Coverage) coverageDoc {
	total := int(coverage.EventsTotal)
	selected := int(coverage.EventsSelected)
	uncovered := total - selected
	if uncovered < 0 {
		uncovered = 0
	}
	promptState := "memory_projection"
	for _, field := range coverage.MissingFields {
		if field == "memory_content_redacted" {
			promptState = "metadata_only"
		}
	}
	return coverageDoc{
		SchemaVersion:    "coverage-2",
		Scope:            "session_memory",
		Missing:          append([]string{}, coverage.MissingFields...),
		Truncated:        len(coverage.TruncatedSections) > 0,
		Events:           selected,
		EventsTotal:      total,
		EventsSelected:   selected,
		EventsUncovered:  uncovered,
		CoverageComplete: uncovered == 0,
		ContentVisibility: map[string]string{
			"user_prompt":     promptState,
			"tool_input":      promptState,
			"tool_result":     "digest_only",
			"file_content":    "not_collected",
			"mcp_description": "not_collected",
			"assistant_text":  "not_collected",
			"memory":          promptState,
		},
		TruncationReasons: append([]string{}, coverage.TruncatedSections...),
	}
}

func appendEventText(text map[string]string, eventID, value string) {
	if eventID == "" || value == "" {
		return
	}
	if existing := text[eventID]; existing != "" && existing != value {
		text[eventID] = existing + " " + value
		return
	}
	text[eventID] = value
}

func formatObserved(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(memoryObservedAtLayout)
}

func removeRecentByEventID(items []memoryRecentDoc, eventID string) []memoryRecentDoc {
	out := items[:0]
	for _, item := range items {
		if item.EventID != eventID {
			out = append(out, item)
		}
	}
	return out
}

func containsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func appendUnique(values []string, value string) []string {
	if containsString(values, value) {
		return values
	}
	return append(values, value)
}
