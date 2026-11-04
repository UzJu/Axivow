package detection

import (
	"sort"
	"strings"
)

// BaselineProfile is a per-session behavioral profile derived from facts. It
// is a signal only; it never produces a finding or an alert by itself.
type BaselineProfile struct {
	Trained         bool           `json:"trained"`
	ToolCounts      map[string]int `json:"tool_counts,omitempty"`
	HostCounts      map[string]int `json:"host_counts,omitempty"`
	CredentialReads int            `json:"credential_reads"`
	OutboundEvents  int            `json:"outbound_events"`
	Delegations     int            `json:"delegations"`
	NovelTool       bool           `json:"novel_tool"`
	NovelHost       bool           `json:"novel_host"`
	AnomalyScore    float64        `json:"anomaly_score"`
	Reasons         []string       `json:"reasons,omitempty"`
}

// ComputeBaseline compares the current fact against the prior session profile.
// Cold start is explicit (`trained=false`) and never treated as clean.
func ComputeBaseline(facts []Fact, currentFactID string) BaselineProfile {
	profile := BaselineProfile{
		ToolCounts: map[string]int{}, HostCounts: map[string]int{},
	}
	seenTools := map[string]bool{}
	seenHosts := map[string]bool{}
	var current Fact
	priorFacts := 0
	for _, fact := range facts {
		if fact.ID == currentFactID {
			current = fact
			continue
		}
		priorFacts++
		if fact.Tool.Name != "" {
			profile.ToolCounts[fact.Tool.Name]++
			seenTools[fact.Tool.Name] = true
		}
		for _, host := range fact.Network.Hosts {
			profile.HostCounts[host]++
			seenHosts[host] = true
		}
		if fact.Kind == FactMemory {
			profile.CredentialReads++
		}
		if isSensitiveSource(fact) {
			profile.CredentialReads++
		}
		if fact.Kind == FactNetwork && fact.Network.Direction == "egress" {
			profile.OutboundEvents++
		}
		if fact.Kind == FactSubagent {
			profile.Delegations++
		}
	}
	profile.Trained = priorFacts >= 5
	if current.ID == "" {
		return profile
	}
	if current.Tool.Name != "" && !seenTools[current.Tool.Name] {
		profile.NovelTool = true
		profile.Reasons = append(profile.Reasons, "first_use_of_tool")
	}
	for _, host := range current.Network.Hosts {
		if !seenHosts[host] {
			profile.NovelHost = true
			profile.Reasons = append(profile.Reasons, "first_contact_of_host")
		}
	}
	if isSensitiveSource(current) {
		profile.Reasons = append(profile.Reasons, "credential_or_secret_source")
	}
	if isRiskySink(current) {
		profile.Reasons = append(profile.Reasons, "outbound_capable_action")
	}
	score := 0.0
	if profile.NovelTool {
		score += 0.2
	}
	if profile.NovelHost {
		score += 0.25
	}
	if isSensitiveSource(current) {
		score += 0.25
	}
	if isRiskySink(current) {
		score += 0.2
	}
	if !profile.Trained {
		profile.Reasons = append(profile.Reasons, "baseline_untrained")
		score = 0
	}
	if score > 1 {
		score = 1
	}
	profile.AnomalyScore = score
	sort.Strings(profile.Reasons)
	return profile
}

// BaselineSignalText is the bounded human-readable baseline summary sent to
// the analyzer. It is a signal, never evidence.
func BaselineSignalText(profile BaselineProfile) string {
	if !profile.Trained {
		return "baseline_untrained"
	}
	parts := []string{}
	if profile.NovelTool {
		parts = append(parts, "novel_tool")
	}
	if profile.NovelHost {
		parts = append(parts, "novel_host")
	}
	if profile.CredentialReads > 0 {
		parts = append(parts, "credential_source_seen")
	}
	if profile.OutboundEvents > 0 {
		parts = append(parts, "outbound_seen")
	}
	return strings.Join(parts, ",")
}
