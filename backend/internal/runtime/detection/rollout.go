package detection

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Rollout resolution errors. They are sentinels so the transport layer can map
// an ambiguous or overlapping configuration to an explicit 409 instead of
// silently picking one row.
var (
	// ErrRolloutBucketOverlap reports two rows in the same experiment/scope
	// whose bucket ranges intersect.
	ErrRolloutBucketOverlap = errors.New("rollout_bucket_overlap")
	// ErrRolloutAmbiguousBucket reports more than one row at the winning scope
	// priority covering the same session bucket.
	ErrRolloutAmbiguousBucket = errors.New("rollout_ambiguous_bucket")
	// ErrRolloutSessionBucketInvalid reports a resolver call without a valid
	// 0-99 stable bucket. Callers must fail toward the default primary behavior.
	ErrRolloutSessionBucketInvalid = errors.New("rollout_session_bucket_invalid")
)

// Runtime detection rollouts assign a stable experiment arm to a session.
//
// Arm semantics (plan 4.5):
//
//	control_no_alert: findings are recorded, never alert, never enforce.
//	shadow:           findings are recorded; the decision marks would_block but
//	                  never alerts or enforces.
//	canary:           findings alert; enforcement applies only when the stable
//	                  bucket falls below percentage.
//	primary:          full alerting and enforcement (current behavior).
//
// The bucket MUST be derived from the stable session key, never from an event
// ID: the same session has to stay in the same arm for the whole experiment, so
// that control/shadow/canary results are comparable.
//
// P4.2 integration point: the judgment path should resolve the organization's
// effective rollout (storage.ResolveEffectiveRollout / GetEffectiveRollout),
// call ResolveArm with the native session ID, persist decision.ExperimentID and
// decision.Arm on the Judgment and suppress alert emission when
// !decision.WouldAlert or decision.AlertProjection == off. Until that wiring
// exists in the judgment/alert path, ResolveArm is a pure decision function;
// callers must not claim alerts or blocks were changed by it.

// Arm is one runtime detection rollout arm.
type Arm string

const (
	ArmControlNoAlert Arm = "control_no_alert"
	ArmShadow         Arm = "shadow"
	ArmCanary         Arm = "canary"
	ArmPrimary        Arm = "primary"
)

// AlertProjection controls how an experiment projects alerts.
//
//	off:        no alert projection.
//	count_only: recorded for experiment metrics only, never surfaced as an
//	            actionable alert.
//	on:         normal alert projection.
type AlertProjection string

const (
	AlertProjectionOff       AlertProjection = "off"
	AlertProjectionCountOnly AlertProjection = "count_only"
	AlertProjectionOn        AlertProjection = "on"
)

// ScopeKind is the rollout scope at which an arm applies.
type ScopeKind string

const (
	ScopeOrganization  ScopeKind = "organization"
	ScopeAgentProduct  ScopeKind = "agent_product"
	ScopeSurface       ScopeKind = "surface"
	ScopeEndpoint      ScopeKind = "endpoint"
	ScopeDeviceGroup   ScopeKind = "device_group"
	ScopeSessionBucket ScopeKind = "session_bucket"
)

// ScopeKinds lists scope kinds from highest to lowest precedence. Resolution
// follows this order: organization > agent_product > surface > endpoint >
// device_group > session_bucket.
var ScopeKinds = []ScopeKind{
	ScopeOrganization, ScopeAgentProduct, ScopeSurface,
	ScopeEndpoint, ScopeDeviceGroup, ScopeSessionBucket,
}

// ValidArm reports whether value is a known arm.
func ValidArm(value string) bool {
	switch Arm(value) {
	case ArmControlNoAlert, ArmShadow, ArmCanary, ArmPrimary:
		return true
	}
	return false
}

// ValidAlertProjection reports whether value is a known alert projection.
func ValidAlertProjection(value string) bool {
	switch AlertProjection(value) {
	case AlertProjectionOff, AlertProjectionCountOnly, AlertProjectionOn:
		return true
	}
	return false
}

// ValidScopeKind reports whether value is a known rollout scope kind.
func ValidScopeKind(value string) bool {
	_, ok := ScopePriority(ScopeKind(value))
	return ok
}

// ScopePriority returns the precedence rank (0 is highest) for a scope kind.
func ScopePriority(kind ScopeKind) (int, bool) {
	for index, candidate := range ScopeKinds {
		if candidate == kind {
			return index, true
		}
	}
	return -1, false
}

// Rollout is one runtime detection rollout configuration row.
//
// BucketStart/BucketEnd is the inclusive 0-99 session bucket range assigned to
// this arm. Rows in the same experiment and scope must not overlap: each
// session bucket maps to at most one arm per scope. Control/shadow/canary/
// primary coexist by splitting the bucket space; canary keeps its separate
// Percentage enforcement semantics within its range.
type Rollout struct {
	ID              string          `json:"id,omitempty"`
	OrganizationID  string          `json:"organization_id,omitempty"`
	ExperimentID    string          `json:"experiment_id"`
	ScopeKind       ScopeKind       `json:"scope_kind"`
	ScopeValue      string          `json:"scope_value"`
	Arm             Arm             `json:"arm"`
	BucketStart     int             `json:"bucket_start"`
	BucketEnd       int             `json:"bucket_end"`
	Percentage      int             `json:"percentage"`
	OperatingPoint  string          `json:"operating_point,omitempty"`
	PlanOverrides   map[string]any  `json:"plan_overrides,omitempty"`
	AlertProjection AlertProjection `json:"alert_projection"`
	Enabled         bool            `json:"enabled"`
	EffectiveFrom   time.Time       `json:"effective_from"`
	EffectiveTo     *time.Time      `json:"effective_to,omitempty"`
	CreatedBy       string          `json:"created_by,omitempty"`
	CreatedAt       time.Time       `json:"created_at,omitempty"`
}

// Validate checks the fields the database constraints also enforce. It runs
// before persistence so an invalid rollout never reaches PostgreSQL.
func (r Rollout) Validate() error {
	experimentID := strings.TrimSpace(r.ExperimentID)
	if experimentID == "" {
		return fmt.Errorf("rollout_invalid_experiment_id")
	}
	if len(experimentID) > 200 {
		return fmt.Errorf("rollout_experiment_id_too_long")
	}
	if !ValidScopeKind(string(r.ScopeKind)) {
		return fmt.Errorf("rollout_invalid_scope_kind: %q", r.ScopeKind)
	}
	if r.ScopeKind != ScopeOrganization && strings.TrimSpace(r.ScopeValue) == "" {
		return fmt.Errorf("rollout_scope_value_required")
	}
	if !ValidArm(string(r.Arm)) {
		return fmt.Errorf("rollout_invalid_arm: %q", r.Arm)
	}
	if r.Percentage < 0 || r.Percentage > 100 {
		return fmt.Errorf("rollout_invalid_percentage: %d", r.Percentage)
	}
	if r.BucketStart < 0 || r.BucketStart > 99 || r.BucketEnd < 0 || r.BucketEnd > 99 {
		return fmt.Errorf("rollout_invalid_bucket_range: [%d,%d]", r.BucketStart, r.BucketEnd)
	}
	if r.BucketStart > r.BucketEnd {
		return fmt.Errorf("rollout_invalid_bucket_range: [%d,%d]", r.BucketStart, r.BucketEnd)
	}
	// canary execution uses the global bucket threshold. If the arm's bucket
	// range starts at or above that threshold, no session in this arm can ever
	// execute; reject the configuration instead of silently deploying a no-op.
	if r.Arm == ArmCanary && r.Percentage > 0 && r.Percentage <= r.BucketStart {
		return fmt.Errorf("rollout_canary_percentage_never_executes: percentage=%d bucket=[%d,%d]",
			r.Percentage, r.BucketStart, r.BucketEnd)
	}
	if r.AlertProjection != "" && !ValidAlertProjection(string(r.AlertProjection)) {
		return fmt.Errorf("rollout_invalid_alert_projection: %q", r.AlertProjection)
	}
	if r.EffectiveTo != nil && !r.EffectiveTo.IsZero() && !r.EffectiveFrom.IsZero() &&
		!r.EffectiveTo.After(r.EffectiveFrom) {
		return fmt.Errorf("rollout_invalid_effective_window")
	}
	return nil
}

// EffectiveAt reports whether the rollout is enabled and now falls inside its
// effective window. A zero effective_from means "immediately effective".
func (r Rollout) EffectiveAt(now time.Time) bool {
	if !r.Enabled {
		return false
	}
	if !r.EffectiveFrom.IsZero() && now.Before(r.EffectiveFrom) {
		return false
	}
	if r.EffectiveTo != nil && !r.EffectiveTo.IsZero() && !now.Before(*r.EffectiveTo) {
		return false
	}
	return true
}

// CoversBucket reports whether the stable 0-99 bucket falls inside this
// rollout's inclusive range.
func (r Rollout) CoversBucket(bucket int) bool {
	return bucket >= r.BucketStart && bucket <= r.BucketEnd
}

// BucketRangesOverlap reports whether two inclusive 0-99 bucket ranges share at
// least one bucket.
func BucketRangesOverlap(aStart, aEnd, bStart, bEnd int) bool {
	return aStart <= bEnd && bStart <= aEnd
}

// SelectBucketRollout picks the rollout with the highest scope priority whose
// bucket range contains bucket. Candidates are expected to be effective at the
// resolution instant. A bucket covered by more than one row at the winning
// priority is ambiguous and returns ErrRolloutAmbiguousBucket instead of
// silently picking one; rows at lower scope priorities are intentionally
// shadowed by the higher tier.
func SelectBucketRollout(candidates []Rollout, bucket int) (Rollout, bool, error) {
	bestPriority := len(ScopeKinds) + 1
	best := make([]Rollout, 0, 1)
	for _, candidate := range candidates {
		if !candidate.CoversBucket(bucket) {
			continue
		}
		priority, ok := ScopePriority(candidate.ScopeKind)
		if !ok {
			priority = len(ScopeKinds) + 1
		}
		switch {
		case priority < bestPriority:
			bestPriority = priority
			best = []Rollout{candidate}
		case priority == bestPriority:
			best = append(best, candidate)
		}
	}
	switch len(best) {
	case 0:
		return Rollout{}, false, nil
	case 1:
		return best[0], true, nil
	default:
		ids := make([]string, 0, len(best))
		for _, item := range best {
			ids = append(ids, fmt.Sprintf("%s:%s[%d,%d]", item.Arm, item.ID, item.BucketStart, item.BucketEnd))
		}
		return Rollout{}, false, fmt.Errorf("%w: bucket=%d scope_priority=%d rows=%s",
			ErrRolloutAmbiguousBucket, bucket, bestPriority, strings.Join(ids, ","))
	}
}

// RolloutScope is the session/endpoint context used to resolve the most
// specific rollout for one experiment. It mirrors the storage resolver inputs
// so the judgment layer can select an experiment without importing the
// PostgreSQL package. Empty fields never match a scoped row; organization-level
// rollouts match regardless.
type RolloutScope struct {
	AgentProduct  string
	Surface       string
	EndpointID    string
	DeviceGroup   string
	SessionBucket string
}

// SelectExperimentRollout picks the first experiment, in the caller-provided
// order (newest effective_from DESC, then experiment_id ASC), that has an
// effective rollout for the session. It returns ok=false when no experiment
// applies, which callers must treat as the current primary behavior. resolve
// must be deterministic for one experiment id; an error aborts the selection
// so a transient storage failure cannot silently change the arm.
func SelectExperimentRollout(experimentIDs []string, resolve func(experimentID string) (Rollout, bool, error)) (Rollout, string, bool, error) {
	for _, experimentID := range experimentIDs {
		experimentID = strings.TrimSpace(experimentID)
		if experimentID == "" {
			continue
		}
		rollout, ok, err := resolve(experimentID)
		if err != nil {
			return Rollout{}, "", false, err
		}
		if ok {
			return rollout, experimentID, true, nil
		}
	}
	return Rollout{}, "", false, nil
}

// ResolveInput is one arm resolution request. Rollout may be nil when the
// organization has no effective rollout for the experiment.
type ResolveInput struct {
	OrganizationID  string
	NativeSessionID string
	ExperimentID    string
	Rollout         *Rollout
	Now             time.Time
}

// Decision sources. "default" means no experiment applies and current
// behavior (primary) is preserved.
const (
	DecisionSourceDefault = "default"
	DecisionSourceRollout = "rollout"
)

// RolloutDecision is the resolved effect of a rollout for one session.
//
// WouldAlert is the arm-level permission to raise an alert; AlertProjection is
// the configured projection gate. A real alert requires both WouldAlert and an
// AlertProjection other than off. WouldBlock means "enforce if this arm were
// active"; for shadow it is a would_block marker only.
type RolloutDecision struct {
	Arm             Arm             `json:"arm"`
	WouldAlert      bool            `json:"would_alert"`
	WouldBlock      bool            `json:"would_block"`
	AlertProjection AlertProjection `json:"alert_projection"`
	ExperimentID    string          `json:"experiment_id,omitempty"`
	Source          string          `json:"source"`
	Bucket          int             `json:"bucket"`
	Percentage      int             `json:"percentage"`
}

// StableBucket derives the 0-99 experiment bucket for a session:
// sha256(orgID + "\x00" + nativeSessionID + "\x00" + experimentID), first 8
// bytes as a big-endian uint64, modulo 100. Event IDs are deliberately not an
// input: a session must not switch arms between events.
func StableBucket(orgID, nativeSessionID, experimentID string) int {
	sum := sha256.Sum256([]byte(orgID + "\x00" + nativeSessionID + "\x00" + experimentID))
	value := binary.BigEndian.Uint64(sum[:8])
	return int(value % 100)
}

// ResolveArm resolves the effective arm and its effects for one session.
//
// No rollout, a disabled rollout or one outside its effective window keeps the
// current behavior: primary with Source="default". control_no_alert never
// alerts or blocks; shadow marks WouldBlock but never alerts or blocks; canary
// alerts and blocks only when the stable bucket is below percentage (0 means
// never, 100 means always); primary always alerts and blocks. Only canary uses
// the bucket.
func ResolveArm(input ResolveInput) RolloutDecision {
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	decision := RolloutDecision{
		Arm:             ArmPrimary,
		WouldAlert:      true,
		WouldBlock:      true,
		AlertProjection: AlertProjectionOn,
		Source:          DecisionSourceDefault,
	}
	rollout := input.Rollout
	if rollout == nil || !rollout.EffectiveAt(now) {
		return decision
	}
	experimentID := strings.TrimSpace(rollout.ExperimentID)
	if trimmed := strings.TrimSpace(input.ExperimentID); trimmed != "" {
		experimentID = trimmed
	}
	decision.ExperimentID = experimentID
	decision.Source = DecisionSourceRollout
	decision.Percentage = clampPercentage(rollout.Percentage)
	decision.Bucket = StableBucket(input.OrganizationID, input.NativeSessionID, experimentID)
	projection := rollout.AlertProjection
	if projection == "" {
		projection = AlertProjectionOn
	}
	switch rollout.Arm {
	case ArmControlNoAlert:
		decision.Arm = ArmControlNoAlert
		decision.WouldAlert = false
		decision.WouldBlock = false
		// A control arm must never project an alert, whatever was configured.
		decision.AlertProjection = AlertProjectionOff
	case ArmShadow:
		decision.Arm = ArmShadow
		decision.WouldAlert = false
		decision.WouldBlock = true
		// Shadow may be counted for comparison but never emits a real alert;
		// an "on" projection is downgraded to count_only.
		if projection == AlertProjectionOn {
			projection = AlertProjectionCountOnly
		}
		decision.AlertProjection = projection
	case ArmCanary:
		decision.Arm = ArmCanary
		decision.WouldAlert = true
		decision.WouldBlock = decision.Bucket < decision.Percentage
		decision.AlertProjection = projection
	case ArmPrimary:
		decision.Arm = ArmPrimary
		decision.WouldAlert = true
		decision.WouldBlock = true
		decision.AlertProjection = projection
	default:
		// The database constraint rejects unknown arms. If one still appears,
		// do not silently suppress detection: fall back to primary semantics.
		decision.Arm = ArmPrimary
	}
	return decision
}

func clampPercentage(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}
