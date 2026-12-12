package inventory

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ErrInvalidHashApproval reports an approval request whose hash kind or hash is
// malformed. HTTP callers map it to 400 instead of a database error.
var ErrInvalidHashApproval = errors.New("inventory: invalid hash approval")

// Hash kinds accepted by asset_hash_approvals. Approvals bind one exact hash;
// approving a content hash does not approve a later source hash.
const (
	MCPHashKindContent = "content"
	MCPHashKindSource  = "source"
)

// Approval statuses stored in asset_hash_approvals.
const (
	MCPHashApprovalApproved = "approved"
	MCPHashApprovalRevoked  = "revoked"
)

// Drift statuses for one runtime tool definition. unknown means no definition
// hash was observed, so the approval state cannot be decided; it must never be
// presented as a safe/approved result.
const (
	MCPToolApprovalApproved   = "approved"
	MCPToolApprovalUnapproved = "unapproved"
	MCPToolApprovalDrift      = "drift"
	MCPToolApprovalUnknown    = "unknown"
)

// MaxMCPApprovalNoteLength bounds the operator note stored with an approval.
const MaxMCPApprovalNoteLength = 1024

// AssetHashApproval is one hash approval for an asset. The approval is bound to
// (asset, hash_kind, hash): a new hash on the same asset needs a new approval.
type AssetHashApproval struct {
	AssetID    string     `json:"asset_id"`
	HashKind   string     `json:"hash_kind"`
	Hash       string     `json:"hash"`
	Status     string     `json:"status"`
	ApprovedBy string     `json:"approved_by"`
	ApprovedAt *time.Time `json:"approved_at"`
	Note       string     `json:"note"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// RuntimeToolDefinition is one (asset, server, tool, scope) row derived from
// the newest MCP tool observation. Only hashes and bounded metadata are stored;
// the tool description and input schema text never leave the endpoint.
type RuntimeToolDefinition struct {
	AssetID          string    `json:"asset_id"`
	Server           string    `json:"server"`
	Tool             string    `json:"tool"`
	Scope            string    `json:"scope"`
	ContentHash      string    `json:"content_hash"`
	SourceHash       string    `json:"source_hash"`
	DescriptionHash  string    `json:"description_hash"`
	SchemaHash       string    `json:"schema_hash"`
	FirstSeenAt      time.Time `json:"first_seen_at"`
	LastSeenAt       time.Time `json:"last_seen_at"`
	ApprovedHash     string    `json:"approved_hash"`
	ApprovedHashKind string    `json:"approved_hash_kind"`
	DriftStatus      string    `json:"drift_status"`
}

// RuntimeToolFilter narrows the runtime tool definition catalogue. Server,
// Tool, Scope and Status are exact matches; Status is one of the
// MCPToolApproval* values.
type RuntimeToolFilter struct {
	Server string
	Tool   string
	Scope  string
	Status string
}

// RuntimeToolStore persists hash approvals and the runtime tool definition
// snapshot. It is separate from AssetStore so existing stores and fakes do not
// grow supply-chain concerns.
type RuntimeToolStore interface {
	// RefreshRuntimeToolDefinitions re-derives the current definition rows from
	// endpoint observations and recalculates approval/drift status. It is
	// idempotent and only writes hashes and bounded metadata.
	RefreshRuntimeToolDefinitions(ctx context.Context, orgID string) (int64, error)
	ListRuntimeToolDefinitions(ctx context.Context, orgID string, filter RuntimeToolFilter, limit, offset int) ([]RuntimeToolDefinition, int64, error)
	ApproveAssetHash(ctx context.Context, orgID, assetID, hashKind, hash, note, actorID string) (AssetHashApproval, error)
	RevokeAssetHash(ctx context.Context, orgID, assetID, hashKind, hash, actorID string) (AssetHashApproval, error)
}

// ValidMCPHashKind reports whether kind can be approved.
func ValidMCPHashKind(kind string) bool {
	switch kind {
	case MCPHashKindContent, MCPHashKindSource:
		return true
	default:
		return false
	}
}

// ValidMCPToolApprovalStatus reports whether status is a known drift status.
func ValidMCPToolApprovalStatus(status string) bool {
	switch status {
	case MCPToolApprovalApproved, MCPToolApprovalUnapproved, MCPToolApprovalDrift, MCPToolApprovalUnknown:
		return true
	default:
		return false
	}
}

// ClassifyMCPToolDefinition compares the currently observed definition hashes
// against the approved hashes of the same asset. It is pure and deterministic.
//
// The result is one of:
//   - unknown: neither content nor source hash was observed; approval state
//     cannot be decided and must not be treated as a pass.
//   - unapproved: a hash was observed but the asset has no active approval.
//   - approved: the current content or source hash matches an active approval.
//   - drift: an earlier hash is still approved but the current definition is a
//     different hash (the rug-pull case); the previously approved hash is
//     returned so evidence can name both sides.
func ClassifyMCPToolDefinition(contentHash, sourceHash string, approvals []AssetHashApproval) (status, approvedHash, approvedHashKind string) {
	contentHash = strings.TrimSpace(contentHash)
	sourceHash = strings.TrimSpace(sourceHash)
	if contentHash == "" && sourceHash == "" {
		return MCPToolApprovalUnknown, "", ""
	}
	active := make([]AssetHashApproval, 0, len(approvals))
	for _, approval := range approvals {
		if approval.Status != "" && approval.Status != MCPHashApprovalApproved {
			continue
		}
		if strings.TrimSpace(approval.Hash) == "" {
			continue
		}
		active = append(active, approval)
	}
	if len(active) == 0 {
		return MCPToolApprovalUnapproved, "", ""
	}
	// Content hash is the stronger identity: prefer it when both hashes match.
	if contentHash != "" {
		if match, ok := latestMatchingApproval(active, MCPHashKindContent, contentHash); ok {
			return MCPToolApprovalApproved, match.Hash, match.HashKind
		}
	}
	if sourceHash != "" {
		if match, ok := latestMatchingApproval(active, MCPHashKindSource, sourceHash); ok {
			return MCPToolApprovalApproved, match.Hash, match.HashKind
		}
	}
	latest := latestApproval(active)
	return MCPToolApprovalDrift, latest.Hash, latest.HashKind
}

func latestMatchingApproval(approvals []AssetHashApproval, kind, hash string) (AssetHashApproval, bool) {
	var best AssetHashApproval
	found := false
	for _, approval := range approvals {
		if approval.HashKind != kind || strings.TrimSpace(approval.Hash) != hash {
			continue
		}
		if !found || approvalNewer(approval, best) {
			best = approval
			found = true
		}
	}
	return best, found
}

func latestApproval(approvals []AssetHashApproval) AssetHashApproval {
	best := approvals[0]
	for _, approval := range approvals[1:] {
		if approvalNewer(approval, best) {
			best = approval
		}
	}
	return best
}

// approvalNewer orders approvals by approval time, then by hash so ties stay
// deterministic regardless of query order.
func approvalNewer(a, b AssetHashApproval) bool {
	at, bt := approvalTime(a), approvalTime(b)
	if !at.Equal(bt) {
		return at.After(bt)
	}
	if a.HashKind != b.HashKind {
		return a.HashKind < b.HashKind
	}
	return a.Hash < b.Hash
}

func approvalTime(a AssetHashApproval) time.Time {
	if a.ApprovedAt != nil {
		return a.ApprovedAt.UTC()
	}
	return a.UpdatedAt.UTC()
}
