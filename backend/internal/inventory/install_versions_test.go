package inventory

import (
	"testing"
	"time"
)

func TestInstallationObservationsKeepLocationsAndReportConflicts(t *testing.T) {
	at := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	makeRow := func(path, version string) EndpointAsset {
		return EndpointAsset{AssetType: AssetTypeAgent, AgentProduct: "claude-code", SourcePath: path, ObservedAt: at.Add(time.Second), Metadata: map[string]any{
			"surface": "cli", "canonical_install_path": path, "product_version": version, "identity_source": "claude-signed-pe", "version_source": "claude-npm-manifest", "install_observed_at": at.Format(time.RFC3339),
		}}
	}
	one, two := makeRow("D:/one/claude.exe", "2.1.328"), makeRow("D:/two/claude.exe", "2.1.329")
	profile := EndpointAsset{AssetType: AssetTypeAgent, AgentProduct: "deepseek-harness", Metadata: map[string]any{"install_evidence": false, "product_version": "9.9.9"}}
	rows := InstallationObservations([]EndpointAsset{one, two, profile}, true)
	if len(rows) != 2 || rows[0].Version != "2.1.328" || rows[1].Version != "2.1.329" || rows[0].ID == rows[1].ID || !rows[1].Canonical || rows[1].VersionSource != "claude-npm-manifest" || !rows[1].ObservedAt.Equal(at) || rows[1].TimeSource != "endpoint" {
		t.Fatalf("rows=%+v", rows)
	}
	conflict := makeRow(`d:\ONE\claude.exe`, "2.1.330")
	rows = InstallationObservations([]EndpointAsset{one, two, profile, conflict}, true)
	if len(rows) != 2 || !rows[0].Conflict || rows[0].Version != "" || rows[0].VersionSource != "" || rows[1].Version != "2.1.329" {
		t.Fatalf("conflict=%+v", rows)
	}
}

func TestInstallationObservationsUseClearlyMarkedLegacyTimeAndSource(t *testing.T) {
	at := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	rows := InstallationObservations([]EndpointAsset{
		{AssetType: AssetTypeAgent, AgentProduct: "codex", SourcePath: "/usr/bin/codex", ObservedAt: at, Metadata: map[string]any{"product_version": "0.174.0"}},
		{AssetType: AssetTypeAgent, AgentProduct: "codex", SourcePath: "/usr/local/bin/codex"},
	}, false)
	if len(rows) != 2 || rows[0].Version != "0.174.0" || rows[0].VersionSource != "legacy-adapter-install-report" || rows[0].Canonical || !rows[0].ObservedAt.Equal(at) || rows[0].TimeSource != "backend" || rows[1].Version != "" || rows[1].ObservedAt != nil {
		t.Fatalf("legacy=%+v", rows)
	}
}
