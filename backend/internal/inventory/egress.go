package inventory

import (
	"context"
	"encoding/json"
	"time"
)

// ModelEgressRecord is one model address's last reported egress state on one
// endpoint. It is stored separately from asset observations: assets use
// inventory-snapshot semantics that remove rows absent from a complete scan,
// while egress state is a continuously updated status.
type ModelEgressRecord struct {
	EndpointID      string          `json:"endpoint_id"`
	AgentProduct    string          `json:"agent_product"`
	AddressKey      string          `json:"address_key"`
	Host            string          `json:"host"`
	Port            int             `json:"port"`
	PolicyVersion   string          `json:"policy_version"`
	PolicyRevision  string          `json:"policy_revision"`
	PolicySource    string          `json:"policy_source"`
	DeliveryState   string          `json:"delivery_state"`
	Expectation     string          `json:"expectation"`
	EffectiveAction string          `json:"effective_action"`
	Enforcement     json.RawMessage `json:"enforcement"`
	Observed        json.RawMessage `json:"observed"`
	Drift           []string        `json:"drift"`
	SnapshotSeq     int64           `json:"snapshot_seq"`
	ObservedAt      time.Time       `json:"observed_at"`
}

// ModelEgressStore persists and reads model endpoint egress state.
type ModelEgressStore interface {
	// UpsertModelEgress stores rows for one organization. Rows older than the
	// stored state are ignored: freshness follows observed_at, with
	// snapshot_seq only breaking ties at the same timestamp (the agent resets
	// snapshot_seq when it restarts, so it cannot order reports across runs).
	UpsertModelEgress(ctx context.Context, orgID string, rows []ModelEgressRecord) error
	// ListModelEgressByKeys returns the latest state for the given canonical
	// address keys across every endpoint in the organization.
	ListModelEgressByKeys(ctx context.Context, orgID string, keys []string) ([]ModelEgressRecord, error)
	// PageModelEgressByAuthority pages one host:port authority's latest state
	// per terminal and returns whole-authority aggregates. A terminal is
	// (endpoint_id, agent_product); one terminal can report several URL paths,
	// but only its newest row is counted or returned.
	PageModelEgressByAuthority(ctx context.Context, orgID, host string, port, offset, limit int) ([]ModelEgressRecord, ModelEgressAuthorityAggregate, error)
	// SummarizeModelEgress counts rows by expected action and enforcement
	// evidence, plus per-layer state counts.
	SummarizeModelEgress(ctx context.Context, orgID string) (ModelEgressSummary, error)
}

// ModelEgressLayerSummary counts one layer's states.
type ModelEgressLayerSummary struct {
	Layer       string `json:"layer"`
	Applied     int64  `json:"applied"`
	Partial     int64  `json:"partial"`
	Failed      int64  `json:"failed"`
	Unsupported int64  `json:"unsupported"`
}

// ModelEgressDeliveryCounts counts distinct terminals by delivery state.
type ModelEgressDeliveryCounts struct {
	Delivered     int `json:"delivered"`
	Withheld      int `json:"withheld"`
	NotApplicable int `json:"not_applicable"`
	Unknown       int `json:"unknown"`
}

// ModelEgressExecutionCounts counts distinct terminals by observed execution
// evidence. NoEvidence includes withheld terminals and rows without an
// expectation; it is not a security verdict.
type ModelEgressExecutionCounts struct {
	Blocked    int `json:"blocked"`
	Unenforced int `json:"unenforced"`
	Observe    int `json:"observe"`
	Allowed    int `json:"allowed"`
	NoEvidence int `json:"no_evidence"`
}

// ModelEgressVersionCount is one terminal policy version and its terminal
// count.
type ModelEgressVersionCount struct {
	Version string `json:"version"`
	Count   int    `json:"count"`
}

// ModelEgressAuthorityAggregate is whole-authority evidence across all pages.
type ModelEgressAuthorityAggregate struct {
	// EndpointCount counts distinct terminals; RowCount counts raw egress rows
	// (one per terminal and canonical URL path).
	EndpointCount  int                        `json:"endpoint_count"`
	RowCount       int                        `json:"row_count"`
	Delivery       ModelEgressDeliveryCounts  `json:"delivery"`
	Execution      ModelEgressExecutionCounts `json:"execution"`
	PolicyVersions []ModelEgressVersionCount  `json:"policy_versions"`
}

// ModelEgressSummary is the organization-wide egress status overview.
type ModelEgressSummary struct {
	// Blocked counts rows that expect a block and have an applied or partial
	// layer. Unenforced counts the rest: expected block with no evidence.
	Blocked     int64                     `json:"blocked"`
	Allowed     int64                     `json:"allowed"`
	ObserveOnly int64                     `json:"observe_only"`
	Unenforced  int64                     `json:"unenforced"`
	Withheld    int64                     `json:"withheld"`
	ByLayer     []ModelEgressLayerSummary `json:"by_layer"`
}

// NormalizeModelAddress produces the canonical address key used to join asset
// observations with egress state. It mirrors the agent's normalizeEndpoint:
// lowercase scheme and host, trailing dot removed, explicit or default port,
// optional path, and no userinfo, query or fragment. An unparsable address
// yields "" and the caller must treat the row as having no address evidence.
func NormalizeModelAddress(raw string) string {
	return normalizeModelAddress(raw)
}
