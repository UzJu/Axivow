package inventory

import (
	"testing"
	"time"
)

func approvalAt(hash, kind string, at time.Time) AssetHashApproval {
	return AssetHashApproval{
		AssetID: "asset-1", Hash: hash, HashKind: kind,
		Status: MCPHashApprovalApproved, ApprovedAt: &at, UpdatedAt: at,
	}
}

func TestClassifyMCPToolDefinitionStates(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)

	tests := []struct {
		name         string
		contentHash  string
		sourceHash   string
		approvals    []AssetHashApproval
		wantStatus   string
		wantHash     string
		wantHashKind string
	}{
		{
			name:         "content hash approved",
			contentHash:  "hash-a",
			sourceHash:   "src-a",
			approvals:    []AssetHashApproval{approvalAt("hash-a", MCPHashKindContent, now)},
			wantStatus:   MCPToolApprovalApproved,
			wantHash:     "hash-a",
			wantHashKind: MCPHashKindContent,
		},
		{
			name:         "source hash approved when content is unapproved",
			contentHash:  "hash-b",
			sourceHash:   "src-a",
			approvals:    []AssetHashApproval{approvalAt("src-a", MCPHashKindSource, now)},
			wantStatus:   MCPToolApprovalApproved,
			wantHash:     "src-a",
			wantHashKind: MCPHashKindSource,
		},
		{
			name:         "approved hash replaced by a new hash is drift",
			contentHash:  "hash-b",
			sourceHash:   "src-b",
			approvals:    []AssetHashApproval{approvalAt("hash-a", MCPHashKindContent, earlier)},
			wantStatus:   MCPToolApprovalDrift,
			wantHash:     "hash-a",
			wantHashKind: MCPHashKindContent,
		},
		{
			name:        "observed hash without approval",
			contentHash: "hash-a",
			sourceHash:  "src-a",
			approvals:   nil,
			wantStatus:  MCPToolApprovalUnapproved,
		},
		{
			name:        "revoked approval does not count",
			contentHash: "hash-a",
			sourceHash:  "src-a",
			approvals: []AssetHashApproval{{
				Hash: "hash-a", HashKind: MCPHashKindContent, Status: MCPHashApprovalRevoked,
			}},
			wantStatus: MCPToolApprovalUnapproved,
		},
		{
			name:       "no hash observed is unknown even with an approval",
			approvals:  []AssetHashApproval{approvalAt("hash-a", MCPHashKindContent, now)},
			wantStatus: MCPToolApprovalUnknown,
		},
		{
			name:         "latest approval names the replaced hash",
			contentHash:  "hash-c",
			sourceHash:   "src-c",
			approvals:    []AssetHashApproval{approvalAt("hash-a", MCPHashKindContent, earlier), approvalAt("hash-b", MCPHashKindContent, now)},
			wantStatus:   MCPToolApprovalDrift,
			wantHash:     "hash-b",
			wantHashKind: MCPHashKindContent,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, hash, kind := ClassifyMCPToolDefinition(tt.contentHash, tt.sourceHash, tt.approvals)
			if status != tt.wantStatus || hash != tt.wantHash || kind != tt.wantHashKind {
				t.Fatalf("Classify = (%q, %q, %q)，期望 (%q, %q, %q)",
					status, hash, kind, tt.wantStatus, tt.wantHash, tt.wantHashKind)
			}
		})
	}
}

func TestAssessMCPServerRiskHashApprovalStates(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		tool      MCPToolSummary
		wantRule  string
		wantLevel string
	}{
		{
			name: "unapproved hash",
			tool: MCPToolSummary{
				AssetID: "asset-tool", Tool: "get_issue", Scope: "model_visible",
				Hash: "hash-b", HashVersion: "mcp-tool-v1", ApprovalStatus: MCPToolApprovalUnapproved,
			},
			wantRule:  RuleMCPToolHashUnapproved,
			wantLevel: MCPSeverityMedium,
		},
		{
			name: "approved hash replaced (rug-pull)",
			tool: MCPToolSummary{
				AssetID: "asset-tool", Tool: "get_issue", Scope: "model_visible",
				Hash: "hash-b", HashVersion: "mcp-tool-v1",
				ApprovalStatus: MCPToolApprovalDrift, ApprovedHash: "hash-a", ApprovedHashKind: MCPHashKindContent,
			},
			wantRule:  RuleMCPToolHashDrift,
			wantLevel: MCPSeverityHigh,
		},
		{
			name: "unknown hash is not a pass",
			tool: MCPToolSummary{
				AssetID: "asset-tool", Tool: "get_issue", Scope: "model_visible",
				ApprovalStatus: MCPToolApprovalUnknown,
			},
			wantRule:  RuleMCPToolHashUnknown,
			wantLevel: MCPSeverityInfo,
		},
		{
			name: "approved hash has no finding",
			tool: MCPToolSummary{
				AssetID: "asset-tool", Tool: "get_issue", Scope: "model_visible",
				Hash: "hash-a", ApprovalStatus: MCPToolApprovalApproved, ApprovedHash: "hash-a",
			},
		},
		{
			name: "unevaluated approval state is skipped",
			tool: MCPToolSummary{
				AssetID: "asset-tool", Tool: "get_issue", Scope: "model_visible", Hash: "hash-a",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			risk := AssessMCPServerRisk(baseMCPServer(), []MCPToolSummary{tt.tool}, now)
			if tt.wantRule == "" {
				if len(risk.Findings) != 0 {
					t.Fatalf("findings = %v，期望无规则命中", findingRules(risk.Findings))
				}
				return
			}
			if !hasRule(risk.Findings, tt.wantRule) {
				t.Fatalf("findings = %v，期望包含 %s", findingRules(risk.Findings), tt.wantRule)
			}
			for _, finding := range risk.Findings {
				if finding.RuleID != tt.wantRule {
					continue
				}
				if finding.Severity != tt.wantLevel {
					t.Fatalf("severity = %q，期望 %q", finding.Severity, tt.wantLevel)
				}
				if finding.AssetID != tt.tool.AssetID || finding.Tool != tt.tool.Tool || finding.Scope != tt.tool.Scope {
					t.Fatalf("finding 归属 = %+v", finding)
				}
				if tt.wantRule == RuleMCPToolHashDrift {
					if finding.Evidence["approved_hash"] != tt.tool.ApprovedHash || finding.Evidence["hash"] != tt.tool.Hash {
						t.Fatalf("drift 证据 = %+v", finding.Evidence)
					}
				}
			}
			if risk.RiskLevel != tt.wantLevel {
				t.Fatalf("risk_level = %q，期望 %q", risk.RiskLevel, tt.wantLevel)
			}
		})
	}
}
