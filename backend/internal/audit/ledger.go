package audit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Source identifies where an audit ledger entry was produced.
const (
	SourceHTTP      = "http"
	SourceAgentGRPC = "agent_grpc"
	SourceWorker    = "worker"
	SourceSystem    = "system"
)

// Ledger outcomes. requested and failed are shared with the presentation
// outcomes in query.go; the remaining values describe the action lifecycle.
// A dispatched action is not a success, and only verified/acknowledged
// evidence may be presented as confirmed.
const (
	OutcomeApproved     = "approved"
	OutcomeDenied       = "denied"
	OutcomeDispatched   = "dispatched"
	OutcomeAcknowledged = "acknowledged"
	OutcomeExecuting    = "executing"
	OutcomeSucceeded    = "succeeded"
	OutcomePartial      = "partial"
	OutcomeUnsupported  = "unsupported"
	OutcomeExpired      = "expired"
	OutcomeRecovered    = "recovered"
	OutcomeVerified     = "verified"
)

// Entry is one append-only audit ledger row. Field names map one-to-one to the
// audit_events columns. OrgID is never part of the canonical form or the hash.
//
// The hash chain detects modification of ledger rows; it does not prevent a
// database superuser from rewriting the whole chain. Only an external anchor
// (signature/checkpoint stored outside the database) can make tampering
// externally provable.
type Entry struct {
	ID               string         `json:"id"`
	OrgID            string         `json:"-"`
	Seq              int64          `json:"seq"`
	OccurredAt       time.Time      `json:"occurred_at"`
	RecordedAt       time.Time      `json:"recorded_at"`
	Source           string         `json:"source"`
	ActorType        string         `json:"actor_type"`
	ActorID          string         `json:"actor_id"`
	ActorSnapshot    map[string]any `json:"actor_snapshot"`
	OnBehalfOf       string         `json:"on_behalf_of"`
	Action           string         `json:"action"`
	ActionVersion    string         `json:"action_version"`
	TargetType       string         `json:"target_type"`
	TargetID         string         `json:"target_id"`
	TargetSnapshot   map[string]any `json:"target_snapshot"`
	Outcome          string         `json:"outcome"`
	ReasonCode       string         `json:"reason_code"`
	Reason           string         `json:"reason"`
	RequestID        string         `json:"request_id"`
	TraceID          string         `json:"trace_id"`
	CommandID        string         `json:"command_id"`
	ApprovalID       string         `json:"approval_id"`
	Payload          map[string]any `json:"payload"`
	RedactionVersion string         `json:"redaction_version"`
	PrevHash         string         `json:"prev_hash"`
	Hash             string         `json:"hash"`
	Signature        string         `json:"signature"`
	KeyID            string         `json:"key_id"`
	ChainID          string         `json:"chain_id"`
}

// ChainHead is the per-organization append cursor. NextSeq is the sequence
// number the next append will take; LastHash is the hash of the newest entry
// ("" before the first append).
type ChainHead struct {
	OrgID     string    `json:"-"`
	NextSeq   int64     `json:"next_seq"`
	LastHash  string    `json:"last_hash"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Verification reasons reported for the first failing entry.
const (
	VerifyReasonSeqGap             = "seq_gap"
	VerifyReasonPrevHashMismatch   = "prev_hash_mismatch"
	VerifyReasonHashMismatch       = "hash_mismatch"
	VerifyReasonCanonicalInvalid   = "canonical_invalid"
	VerifyReasonMissingPredecessor = "missing_predecessor"
)

// Checkpoint verification reasons. A checkpoint proves that the signed hash
// existed at a point in time; it does not make the database tamper-proof.
const (
	VerifyReasonCheckpointMissing     = "checkpoint_missing"
	VerifyReasonCheckpointSignature   = "checkpoint_signature_invalid"
	VerifyReasonCheckpointKeyMismatch = "checkpoint_key_mismatch"
	VerifyReasonCheckpointPruned      = "checkpoint_pruned"
	VerifyReasonVerifierUnavailable   = "verifier_unavailable"
)

// Verification is the result of checking one contiguous snapshot of a chain.
// Checked counts entries whose chain hash matched; FailureIndex is the 1-based
// position of the first failing entry inside the input slice.
type Verification struct {
	OK           bool   `json:"ok"`
	Checked      int    `json:"checked"`
	FirstSeq     int64  `json:"first_seq"`
	LastSeq      int64  `json:"last_seq"`
	FailureIndex int    `json:"failure_index,omitempty"`
	FailureSeq   int64  `json:"failure_seq,omitempty"`
	Reason       string `json:"reason,omitempty"`
	// PrunedThrough is the highest seq removed by retention pruning. The
	// retained chain starts after it; verification treats the prune boundary
	// hash as the expected predecessor instead of reporting a missing seq.
	PrunedThrough int64 `json:"pruned_through,omitempty"`
}

// Checkpoint anchors a signed (seq, hash) pair for one organization. It is
// stored outside the append-only row stream so retention pruning cannot remove
// the evidence that the chain existed.
type Checkpoint struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"-"`
	Seq       int64     `json:"seq"`
	Hash      string    `json:"hash"`
	Signature string    `json:"signature"`
	KeyID     string    `json:"key_id"`
	CreatedAt time.Time `json:"created_at"`
	// Signed reports whether a signature/key_id is present. It is derived, not
	// stored, so an unsigned checkpoint is never presented as signed.
	Signed bool `json:"signed"`
}

// CheckpointVerification is the result of verifying one checkpoint: the
// signature over (org, seq, hash), and whether the stored entry at seq still
// recomputes to the checkpoint hash.
type CheckpointVerification struct {
	OK               bool   `json:"ok"`
	Seq              int64  `json:"seq"`
	CheckpointHash   string `json:"checkpoint_hash"`
	ChainHash        string `json:"chain_hash"`
	SignatureValid   bool   `json:"signature_valid"`
	HashMatch        bool   `json:"hash_match"`
	KeyID            string `json:"key_id,omitempty"`
	Reason           string `json:"reason,omitempty"`
	PrunedThrough    int64  `json:"pruned_through,omitempty"`
	VerifiedAtUnixMs int64  `json:"verified_at_unix_ms"`
}

// Legal hold scopes. A hold blocks retention deletion for the matching
// organization rows until it is released. "range" uses FromSeq/ToSeq.
const (
	LegalHoldScopeGlobal = "global"
	LegalHoldScopeAction = "action"
	LegalHoldScopeTarget = "target"
	LegalHoldScopeRange  = "range"
)

// LegalHold blocks audit retention for matching rows. ReleasedAt nil means the
// hold is active. Scope fields are matched against audit_events:
//   - global: every row in the organization
//   - action: action equal to Action or under the Action dot-prefix
//   - target: TargetID equal, and TargetType equal when non-empty
//   - range: Seq within [FromSeq, ToSeq]; zero bounds are open
type LegalHold struct {
	ID         string     `json:"id"`
	OrgID      string     `json:"-"`
	Scope      string     `json:"scope"`
	Action     string     `json:"action,omitempty"`
	TargetType string     `json:"target_type,omitempty"`
	TargetID   string     `json:"target_id,omitempty"`
	FromSeq    int64      `json:"from_seq,omitempty"`
	ToSeq      int64      `json:"to_seq,omitempty"`
	Reason     string     `json:"reason"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ReleasedAt *time.Time `json:"released_at,omitempty"`
	ReleasedBy string     `json:"released_by,omitempty"`
	Active     bool       `json:"active"`
}

// canonicalEntry is the hashed projection of Entry, in fixed field order.
// Integrity outputs (prev_hash, hash, signature, key_id) and OrgID are
// excluded: prev_hash is hashed as the prefix by ChainHash, and signature
// covers the resulting hash rather than being covered by it.
type canonicalEntry struct {
	ID               string         `json:"id"`
	Seq              int64          `json:"seq"`
	OccurredAt       string         `json:"occurred_at"`
	RecordedAt       string         `json:"recorded_at"`
	Source           string         `json:"source"`
	ActorType        string         `json:"actor_type"`
	ActorID          string         `json:"actor_id"`
	ActorSnapshot    map[string]any `json:"actor_snapshot"`
	OnBehalfOf       string         `json:"on_behalf_of"`
	Action           string         `json:"action"`
	ActionVersion    string         `json:"action_version"`
	TargetType       string         `json:"target_type"`
	TargetID         string         `json:"target_id"`
	TargetSnapshot   map[string]any `json:"target_snapshot"`
	Outcome          string         `json:"outcome"`
	ReasonCode       string         `json:"reason_code"`
	Reason           string         `json:"reason"`
	RequestID        string         `json:"request_id"`
	TraceID          string         `json:"trace_id"`
	CommandID        string         `json:"command_id"`
	ApprovalID       string         `json:"approval_id"`
	Payload          map[string]any `json:"payload"`
	RedactionVersion string         `json:"redaction_version"`
	ChainID          string         `json:"chain_id"`
}

// ledgerTime renders a timestamp deterministically. PostgreSQL timestamptz
// stores microseconds, so the canonical form truncates to microseconds and
// normalizes to UTC; hashing a freshly built entry and the same row read back
// from the database therefore produce the same bytes.
func ledgerTime(t time.Time) string {
	return t.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// CanonicalJSON returns the deterministic byte form of e that the chain hash
// covers. Field order is fixed by canonicalEntry, HTML escaping is disabled so
// payload text hashes exactly as written, there is no trailing newline, and
// nested maps are key-sorted by encoding/json. Nil snapshots/payloads
// canonicalize as empty objects, matching the storage default.
func CanonicalJSON(e Entry) ([]byte, error) {
	projection := canonicalEntry{
		ID:               e.ID,
		Seq:              e.Seq,
		OccurredAt:       ledgerTime(e.OccurredAt),
		RecordedAt:       ledgerTime(e.RecordedAt),
		Source:           e.Source,
		ActorType:        e.ActorType,
		ActorID:          e.ActorID,
		ActorSnapshot:    nonNilMap(e.ActorSnapshot),
		OnBehalfOf:       e.OnBehalfOf,
		Action:           e.Action,
		ActionVersion:    e.ActionVersion,
		TargetType:       e.TargetType,
		TargetID:         e.TargetID,
		TargetSnapshot:   nonNilMap(e.TargetSnapshot),
		Outcome:          e.Outcome,
		ReasonCode:       e.ReasonCode,
		Reason:           e.Reason,
		RequestID:        e.RequestID,
		TraceID:          e.TraceID,
		CommandID:        e.CommandID,
		ApprovalID:       e.ApprovalID,
		Payload:          nonNilMap(e.Payload),
		RedactionVersion: e.RedactionVersion,
		ChainID:          e.ChainID,
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(projection); err != nil {
		return nil, fmt.Errorf("audit: canonicalize entry: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// ChainHash computes SHA-256(prevHash + "\n" + CanonicalJSON(e)) and returns it
// as lowercase hex together with the canonical bytes that were hashed.
func ChainHash(prevHash string, e Entry) (hash string, canonical []byte, err error) {
	canonical, err = CanonicalJSON(e)
	if err != nil {
		return "", nil, err
	}
	h := sha256.New()
	h.Write([]byte(prevHash))
	h.Write([]byte("\n"))
	h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil)), canonical, nil
}

// PruneResult describes one retention prune for an organization. Pruning is
// restricted to a contiguous seq prefix so the retained chain keeps a single
// verifiable predecessor (PrevHash) even though the deleted rows are gone.
type PruneResult struct {
	OrgID         string `json:"-"`
	PrunedThrough int64  `json:"pruned_through"`
	DeletedCount  int64  `json:"deleted_count"`
	PreviousSeq   int64  `json:"previous_pruned_through"`
	BoundaryHash  string `json:"boundary_hash"`
	CheckpointSeq int64  `json:"checkpoint_seq"`
	// Skipped is set when a global legal hold (deployment or organization row)
	// prevents deletion. DeletedCount is zero in that case.
	Skipped bool   `json:"skipped,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// VerifyEntries checks that entries form a contiguous chain segment: seq
// strictly increases by one, each prev_hash equals the previous entry's hash,
// and every stored hash matches a recomputation. expectedFirstPrev is the hash
// of the entry immediately before the segment ("" when the segment starts at
// the chain origin). An empty segment verifies successfully.
//
// A failure is reported in Verification, not as a panic. The error return is
// reserved for entries whose content cannot be canonicalized at all (for
// example a payload containing NaN); callers must treat that as a verification
// failure too.
func VerifyEntries(entries []Entry, expectedFirstPrev string) (Verification, error) {
	verification := Verification{OK: true}
	if len(entries) == 0 {
		return verification, nil
	}
	verification.FirstSeq = entries[0].Seq
	verification.LastSeq = entries[len(entries)-1].Seq

	prev := expectedFirstPrev
	for i, e := range entries {
		fail := func(reason string) Verification {
			verification.OK = false
			verification.Checked = i
			verification.FailureIndex = i + 1
			verification.FailureSeq = e.Seq
			verification.Reason = reason
			return verification
		}
		if i > 0 && e.Seq != entries[i-1].Seq+1 {
			return fail(VerifyReasonSeqGap), nil
		}
		if e.PrevHash != prev {
			return fail(VerifyReasonPrevHashMismatch), nil
		}
		hash, _, err := ChainHash(prev, e)
		if err != nil {
			verification.OK = false
			verification.Checked = i
			verification.FailureIndex = i + 1
			verification.FailureSeq = e.Seq
			verification.Reason = VerifyReasonCanonicalInvalid
			return verification, fmt.Errorf("audit: canonicalize entry seq %d: %w", e.Seq, err)
		}
		if !strings.EqualFold(hash, e.Hash) {
			return fail(VerifyReasonHashMismatch), nil
		}
		prev = e.Hash
	}
	verification.Checked = len(entries)
	verification.LastSeq = entries[len(entries)-1].Seq
	return verification, nil
}
