package productversion

import (
	"context"
	"regexp"
	"time"
)

// Observation is evidence from one native session/run on the endpoint.
// An empty Version means no accepted runtime version was observed for that row.
type Observation struct {
	Product          string       `json:"agent_product"`
	Surface          string       `json:"surface"`
	SessionID        string       `json:"session_id"`
	RunID            string       `json:"run_id,omitempty"`
	AgentInstanceID  string       `json:"agent_instance_id"`
	Version          string       `json:"product_version,omitempty"`
	Source           string       `json:"version_source,omitempty"`
	ProtocolVersion  string       `json:"protocol_version,omitempty"`
	LaunchInstanceID string       `json:"launch_instance_id,omitempty"`
	LaunchPath       string       `json:"launch_path,omitempty"`
	LaunchSource     string       `json:"launch_source,omitempty"`
	LaunchObservedAt *time.Time   `json:"launch_observed_at,omitempty"`
	LaunchClaim      *LaunchClaim `json:"-"`
	LaunchConflict   bool         `json:"launch_conflict,omitempty"`
	Truncated        bool         `json:"truncated,omitempty"`
	ObservedAt       time.Time    `json:"observed_at"`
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
		(o.Product != "cursor" || o.Source != "cursor-hook") && (o.Product != "cline" || o.Source != "cline-hook") &&
		(o.Product != "deepseek-harness" || o.Source != "dsh-runtime-manifest") &&
		(o.Product != "antigravity" || o.Source != "antigravity-hook" && o.Source != "antigravity-runtime-executable") {
		o.Source, o.Version = "", ""
	}
}

// LaunchClaim stays internal until the release manifest corroborates the digest.
type LaunchClaim struct {
	Path, Source, Release, Digest string
	Size                          int64
	ObservedAt                    time.Time
}

func (o *Observation) VerifyLaunch(os string, verify func(string, string, int64) bool) {
	claim := o.LaunchClaim
	if claim == nil || o.LaunchConflict || o.Product != "claude-code" || verify == nil ||
		(os != "linux" || claim.Source != "claude-linux-proc-exe") && (os != "darwin" || claim.Source != "claude-macos-proc-image") {
		return
	}
	if o.Version != "" && o.Version != claim.Release {
		o.LaunchConflict = true
		return
	}
	if verify(claim.Release, claim.Digest, claim.Size) {
		o.LaunchPath, o.LaunchSource, o.LaunchObservedAt = claim.Path, claim.Source, &claim.ObservedAt
	}
}
