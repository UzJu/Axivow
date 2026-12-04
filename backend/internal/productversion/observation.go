package productversion

import (
	"context"
	"regexp"
	"time"
)

// Observation is evidence from one native session/run on the endpoint.
// An empty Version means no accepted runtime version was observed for that row.
type Observation struct {
	Product          string     `json:"agent_product"`
	Surface          string     `json:"surface"`
	SessionID        string     `json:"session_id"`
	RunID            string     `json:"run_id,omitempty"`
	AgentInstanceID  string     `json:"agent_instance_id"`
	Version          string     `json:"product_version,omitempty"`
	Source           string     `json:"version_source,omitempty"`
	ProtocolVersion  string     `json:"protocol_version,omitempty"`
	LaunchInstanceID string     `json:"launch_instance_id,omitempty"`
	LaunchPath       string     `json:"launch_path,omitempty"`
	LaunchSource     string     `json:"launch_source,omitempty"`
	LaunchObservedAt *time.Time `json:"launch_observed_at,omitempty"`
	LaunchConflict   bool       `json:"launch_conflict,omitempty"`
	Truncated        bool       `json:"truncated,omitempty"`
	ObservedAt       time.Time  `json:"observed_at"`
}

type Store interface {
	EndpointProductVersions(ctx context.Context, orgID, endpointID string, since time.Time) ([]Observation, error)
}

// Page counts distinct observations in the requested time window, before pagination.
type Page struct {
	Rows     []Observation
	Total    int64
	Products []string
}

type PagedStore interface {
	EndpointProductVersionsPage(ctx context.Context, orgID, endpointID string, since, until time.Time, limit int, offset int64) (Page, error)
}

var versionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}([-+][0-9A-Za-z.+-]+)?$`)

func versionText(value string) bool {
	return len(value) <= 80 && versionPattern.MatchString(value)
}

// Accept the provenance written by each adapter, including its product boundary.
func (o *Observation) Validate() {
	if !versionText(o.Version) || (o.Product != "claude-code" || o.Source != "claude-hook-tool-transcript") &&
		(o.Product != "codex" || o.Source != "codex-session-meta") &&
		(o.Product != "cursor" || o.Source != "cursor-hook") && (o.Product != "cline" || o.Source != "cline-hook") {
		o.Source, o.Version = "", ""
	}
}
