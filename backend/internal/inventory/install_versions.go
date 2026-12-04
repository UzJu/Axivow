package inventory

import (
	"sort"
	"strings"
	"time"
)

// InstallationEvidence projects each location without changing the default asset API.
type InstallationEvidence struct {
	ID             string     `json:"id"`
	Product        string     `json:"agent_product"`
	Location       string     `json:"location"`
	Canonical      bool       `json:"canonical"`
	Surface        string     `json:"surface"`
	IdentitySource string     `json:"identity_source"`
	Version        string     `json:"product_version,omitempty"`
	VersionSource  string     `json:"version_source,omitempty"`
	ObservedAt     *time.Time `json:"observed_at,omitempty"`
	TimeSource     string     `json:"time_source,omitempty"`
	Conflict       bool       `json:"conflict,omitempty"`
}

func InstallationObservations(assets []EndpointAsset, windows bool) []InstallationEvidence {
	result := []InstallationEvidence{}
	positions := make(map[[3]string]int)
	for _, a := range assets {
		if a.AssetType != AssetTypeAgent || a.AgentProduct == "" || a.AgentProduct == "local" || a.Metadata["install_evidence"] == false {
			continue
		}
		field := func(key string) string { s, _ := a.Metadata[key].(string); return strings.TrimSpace(s) }
		row := InstallationEvidence{Product: a.AgentProduct, Surface: field("surface"), Location: field("canonical_install_path"), IdentitySource: field("identity_source"), Version: field("product_version"), VersionSource: field("version_source")}
		row.Canonical = row.Location != ""
		row.Conflict, _ = a.Metadata["install_version_conflict"].(bool)
		if row.Conflict {
			row.Version = ""
		}
		if !row.Canonical {
			row.Location = a.SourcePath
		}
		if row.IdentitySource == "" {
			row.IdentitySource = "adapter-install-discovery"
		}
		if row.Version != "" && row.VersionSource == "" {
			row.VersionSource = "legacy-adapter-install-report"
		}
		if row.Version == "" {
			row.VersionSource = ""
		}
		if at, err := time.Parse(time.RFC3339Nano, field("install_observed_at")); err == nil {
			utc := at.UTC()
			row.ObservedAt = &utc
			row.TimeSource = "endpoint"
		} else if !a.ObservedAt.IsZero() {
			utc := a.ObservedAt.UTC()
			row.ObservedAt = &utc
			row.TimeSource = "backend"
		}
		keyPath := row.Location
		if windows {
			keyPath = strings.ToLower(strings.ReplaceAll(keyPath, `\`, "/"))
		}
		if keyPath == "" {
			keyPath = a.AssetID + "\x00" + a.SourceScope + "\x00" + a.SourceKey
		}
		key := [3]string{row.Product, row.Surface, keyPath}
		row.ID = strings.Join(key[:], "\x1f")
		if at, found := positions[key]; found {
			prior := &result[at]
			conflict := prior.Conflict || row.Conflict || (prior.Version != "" && row.Version != "" && prior.Version != row.Version)
			if prior.ObservedAt == nil || (row.ObservedAt != nil && row.ObservedAt.After(*prior.ObservedAt)) {
				*prior = row
			}
			if conflict {
				prior.Version, prior.VersionSource, prior.Conflict = "", "", true
			}
			continue
		}
		positions[key] = len(result)
		result = append(result, row)
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.Product != b.Product {
			return a.Product < b.Product
		}
		if a.Location != b.Location {
			return a.Location < b.Location
		}
		return a.Surface < b.Surface
	})
	return result
}
