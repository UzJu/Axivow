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
	return VerifiedInstallationObservations(assets, windows, nil)
}

func VerifiedInstallationObservations(assets []EndpointAsset, windows bool, verifyNative func(version, digest string, size int64) bool) []InstallationEvidence {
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
		if row.IdentitySource == "unverified-claude-native-layout" {
			row.Product, row.Version, row.VersionSource = "unknown", "", ""
			version := field("claude_native_release_hint")
			if a.AgentProduct == "claude-code" && row.Canonical && !row.Conflict && row.TimeSource == "endpoint" &&
				verifyNative != nil && verifyNative(version, field("claude_native_sha256"), nativeFileSize(a.Metadata["claude_native_size"])) {
				row.Product, row.Version = a.AgentProduct, version
				row.IdentitySource, row.VersionSource = "claude-signed-release-manifest", "claude-signed-release-manifest"
			}
		}
		keyPath := row.Location
		if windows {
			keyPath = strings.ToLower(strings.ReplaceAll(keyPath, `\`, "/"))
		}
		if keyPath == "" {
			keyPath = a.AssetID + "\x00" + a.SourceScope + "\x00" + a.SourceKey
		}
		key := [3]string{a.AgentProduct, row.Surface, keyPath}
		row.ID = strings.Join(key[:], "\x1f")
		if at, found := positions[key]; found {
			prior := &result[at]
			conflict := prior.Conflict || row.Conflict || (prior.Version != "" && row.Version != "" && prior.Version != row.Version)
			if prior.Product == "unknown" && row.Product != "unknown" ||
				(prior.Product == row.Product && (prior.ObservedAt == nil || row.ObservedAt != nil && row.ObservedAt.After(*prior.ObservedAt))) {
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

// gRPC Struct and PostgreSQL JSON numbers are decoded as float64.
func nativeFileSize(value any) int64 {
	size, _ := value.(float64)
	if size <= 0 || size > 1<<30 || size != float64(int64(size)) {
		return 0
	}
	return int64(size)
}
