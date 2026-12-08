package rollout

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func release(version, osName, arch, minSource string) inventory.AgentRelease {
	return inventory.AgentRelease{Version: version, OS: osName, Arch: arch, MinSourceVersion: minSource}
}

func issueCodes(result PreflightResult) map[IssueCode]bool {
	out := map[IssueCode]bool{}
	for _, issue := range result.Issues {
		out[issue.Code] = true
	}
	return out
}

func TestEvaluatePreflightReportsMissingArtifactPerPlatform(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-darwin", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-win", OS: "windows", Architecture: "amd64", AgentVersion: "0.4.6"},
		},
	})
	if !issueCodes(result)[IssueArtifactMissing] {
		t.Fatalf("缺少 artifact_missing: %+v", result.Issues)
	}
	for _, issue := range result.Issues {
		if issue.Code == IssueArtifactMissing {
			if len(issue.EndpointIDs) != 1 || issue.EndpointIDs[0] != "ep-win" {
				t.Fatalf("artifact_missing 端点 = %v，期望 [ep-win]", issue.EndpointIDs)
			}
		}
	}
}

func TestEvaluatePreflightChecksMinSourceVersion(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "0.4.6")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-ok", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-old", OS: "darwin", Architecture: "arm64", AgentVersion: "0.3.0"},
			{ID: "ep-unknown", OS: "darwin", Architecture: "arm64", AgentVersion: ""},
		},
	})
	if !issueCodes(result)[IssueBelowMinSourceVersion] {
		t.Fatalf("缺少 below_min_source_version: %+v", result.Issues)
	}
	for _, issue := range result.Issues {
		if issue.Code == IssueBelowMinSourceVersion {
			got := map[string]bool{}
			for _, id := range issue.EndpointIDs {
				got[id] = true
			}
			if !got["ep-old"] || !got["ep-unknown"] || got["ep-ok"] {
				t.Fatalf("below_min_source_version 端点 = %v", issue.EndpointIDs)
			}
		}
	}
}

func TestEvaluatePreflightRejectsAlreadyOnOrNewerVersion(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-same", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0"},
			{ID: "ep-newer", OS: "darwin", Architecture: "arm64", AgentVersion: "0.6.0"},
			{ID: "ep-older", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		},
	})
	if !issueCodes(result)[IssueAlreadyOnVersion] {
		t.Fatalf("缺少 already_on_version: %+v", result.Issues)
	}
	for _, issue := range result.Issues {
		if issue.Code == IssueAlreadyOnVersion {
			got := map[string]bool{}
			for _, id := range issue.EndpointIDs {
				got[id] = true
			}
			if !got["ep-same"] || !got["ep-newer"] || got["ep-older"] {
				t.Fatalf("already_on_version 端点 = %v", issue.EndpointIDs)
			}
		}
	}
}

func TestEvaluatePreflightReportsConflictingRollout(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-busy", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		},
		ActiveTargets: map[string]string{"ep-busy": "rollout-1"},
	})
	if !issueCodes(result)[IssueConflictingRollout] {
		t.Fatalf("缺少 conflicting_rollout: %+v", result.Issues)
	}
}

func TestEvaluatePreflightRequiresRollbackArtifacts(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion:   "0.5.0",
		RollbackVersion: "0.4.6",
		Releases:        []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.5"},
		},
	})
	if !issueCodes(result)[IssueRollbackVersionMissing] {
		t.Fatalf("缺少 rollback_version_missing: %+v", result.Issues)
	}
}

func TestEvaluatePreflightReportsInvalidIndexWhenTargetVersionMissing(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases:      []inventory.AgentRelease{release("0.4.6", "darwin", "arm64", "")},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		},
	})
	if !issueCodes(result)[IssueReleaseIndexInvalid] {
		t.Fatalf("缺少 release_index_invalid: %+v", result.Issues)
	}
}

func TestEvaluatePreflightPreviewCounts(t *testing.T) {
	result := EvaluatePreflight(PreflightInput{
		TargetVersion: "0.5.0",
		Releases: []inventory.AgentRelease{
			release("0.5.0", "darwin", "arm64", ""),
			release("0.5.0", "linux", "amd64", ""),
		},
		Endpoints: []inventory.Endpoint{
			{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-2", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			{ID: "ep-3", OS: "linux", Architecture: "amd64", AgentVersion: "0.4.5"},
		},
	})
	if len(result.Issues) != 0 {
		t.Fatalf("不应有 issue: %+v", result.Issues)
	}
	if result.Summary.TotalEndpoints != 3 {
		t.Fatalf("TotalEndpoints = %d，期望 3", result.Summary.TotalEndpoints)
	}
	if result.Summary.ByOSArch["darwin/arm64"] != 2 || result.Summary.ByOSArch["linux/amd64"] != 1 {
		t.Fatalf("ByOSArch = %+v", result.Summary.ByOSArch)
	}
	if result.Summary.ByFromVersion["0.4.6"] != 2 || result.Summary.ByFromVersion["0.4.5"] != 1 {
		t.Fatalf("ByFromVersion = %+v", result.Summary.ByFromVersion)
	}
}
