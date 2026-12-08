package inventory

import (
	"strings"
	"testing"
	"time"
)

func baseMCPServer() MCPServerSummary {
	return MCPServerSummary{
		AssetID:       "asset-1",
		Name:          "github",
		Transport:     "stdio",
		Target:        "npx @modelcontextprotocol/server-github@1.2.3",
		EndpointCount: 2,
		ProductCount:  1,
		Products:      []string{"claude-code"},
		Observed:      true,
		Approved:      true,
		UpdatedAt:     time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC),
	}
}

func findingRules(findings []MCPFinding) []string {
	out := make([]string, 0, len(findings))
	for _, finding := range findings {
		out = append(out, finding.RuleID)
	}
	return out
}

func hasRule(findings []MCPFinding, ruleID string) bool {
	for _, finding := range findings {
		if finding.RuleID == ruleID {
			return true
		}
	}
	return false
}

func TestAssessMCPServerRiskCleanObservationHasNoFindings(t *testing.T) {
	now := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	risk := AssessMCPServerRisk(baseMCPServer(), []MCPToolSummary{{
		Server: "github", Tool: "get_issue", Scope: "model_visible", Hash: "hash-a",
	}}, now)

	if len(risk.Findings) != 0 {
		t.Fatalf("findings = %v，期望无规则命中", findingRules(risk.Findings))
	}
	if risk.RiskLevel != MCPRiskNone {
		t.Fatalf("risk_level = %q，期望 %q", risk.RiskLevel, MCPRiskNone)
	}
	if risk.ToolInventory != MCPToolInventoryObserved || risk.ToolCount != 1 {
		t.Fatalf("工具清单状态 = %q/%d", risk.ToolInventory, risk.ToolCount)
	}
	if !risk.AssessedAt.Equal(now) {
		t.Fatalf("assessed_at = %v，期望 %v", risk.AssessedAt, now)
	}
}

func TestAssessMCPServerRiskServerRules(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*MCPServerSummary)
		wantRule  string
		wantLevel string
	}{
		{
			name:      "unapproved server",
			mutate:    func(server *MCPServerSummary) { server.Approved = false },
			wantRule:  RuleMCPServerUnapproved,
			wantLevel: MCPSeverityMedium,
		},
		{
			name:      "sse transport",
			mutate:    func(server *MCPServerSummary) { server.Transport = "SSE" },
			wantRule:  RuleMCPServerRemoteTransport,
			wantLevel: MCPSeverityMedium,
		},
		{
			name:      "streamable-http transport separator variant",
			mutate:    func(server *MCPServerSummary) { server.Transport = "streamable_http" },
			wantRule:  RuleMCPServerRemoteTransport,
			wantLevel: MCPSeverityMedium,
		},
		{
			name: "unpinned npx target",
			mutate: func(server *MCPServerSummary) {
				server.Target = "npx -y @modelcontextprotocol/server-github"
			},
			wantRule:  RuleMCPServerUnpinnedRunner,
			wantLevel: MCPSeverityMedium,
		},
		{
			name: "unpinned runner path with windows extension",
			mutate: func(server *MCPServerSummary) {
				server.Target = `C:\ProgramData\nodejs\npx.cmd some-mcp-server`
			},
			wantRule:  RuleMCPServerUnpinnedRunner,
			wantLevel: MCPSeverityMedium,
		},
		{
			name: "unpinned uvx target",
			mutate: func(server *MCPServerSummary) {
				server.Target = "uvx mcp-server-fetch"
			},
			wantRule:  RuleMCPServerUnpinnedRunner,
			wantLevel: MCPSeverityMedium,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := baseMCPServer()
			tc.mutate(&server)
			risk := AssessMCPServerRisk(server, []MCPToolSummary{}, time.Now())
			if !hasRule(risk.Findings, tc.wantRule) {
				t.Fatalf("findings = %v，期望命中 %s", findingRules(risk.Findings), tc.wantRule)
			}
			if risk.RiskLevel != tc.wantLevel {
				t.Fatalf("risk_level = %q，期望 %q", risk.RiskLevel, tc.wantLevel)
			}
		})
	}
}

func TestAssessMCPServerRiskPinnedRunnersAreNotFlagged(t *testing.T) {
	for _, target := range []string{
		"npx @modelcontextprotocol/server-github@1.2.3",
		"npx --package=some-mcp-server@0.9.0 some-mcp-server",
		"npx -p some-mcp-server@0.9.0 some-mcp-server",
		"uvx some-mcp-server==1.2.3",
		"uvx --from some-mcp-server==1.2.3 some-mcp-server",
		"bunx @scope/pkg@2.0.0",
		"/usr/local/bin/npx pkg@1.0.0",
	} {
		t.Run(target, func(t *testing.T) {
			server := baseMCPServer()
			server.Target = target
			risk := AssessMCPServerRisk(server, []MCPToolSummary{}, time.Now())
			if hasRule(risk.Findings, RuleMCPServerUnpinnedRunner) {
				t.Fatalf("固定版本的 target 不应命中 unpinned_runner：%s", target)
			}
		})
	}
}

func TestAssessMCPServerRiskMissingEvidenceIsUnknown(t *testing.T) {
	server := baseMCPServer()
	server.Transport = ""
	server.Target = ""
	risk := AssessMCPServerRisk(server, []MCPToolSummary{}, time.Now())

	if hasRule(risk.Findings, RuleMCPServerRemoteTransport) || hasRule(risk.Findings, RuleMCPServerUnpinnedRunner) {
		t.Fatalf("缺少 transport/target 时不应猜测规则命中：%v", findingRules(risk.Findings))
	}
	joined := strings.Join(risk.Limitations, "\n")
	if !strings.Contains(joined, "transport") || !strings.Contains(joined, "target") {
		t.Fatalf("limitations 应标注 unknown 证据：%v", risk.Limitations)
	}
	if risk.ToolInventory != MCPToolInventoryNotObserved {
		t.Fatalf("tool_inventory = %q，期望 not_observed", risk.ToolInventory)
	}
}

func TestAssessMCPServerRiskToolRules(t *testing.T) {
	tools := []MCPToolSummary{
		{
			Server: "github", Tool: "create_issue", Scope: "model_visible",
			Hash: "hash-b", PreviousHash: "hash-a", Changed: true,
			HashVariants: []MCPToolHashVariant{
				{Hash: "hash-b", EndpointCount: 1},
				{Hash: "hash-c", EndpointCount: 1},
			},
			Drift:         true,
			EndpointCount: 2,
		},
		{
			Server: "github", Tool: "runCommand", Scope: "model_visible",
			Hash: "hash-d", EndpointCount: 1,
		},
	}
	risk := AssessMCPServerRisk(baseMCPServer(), tools, time.Now())

	for _, rule := range []string{RuleMCPToolDefinitionDrift, RuleMCPToolDefinitionChanged, RuleMCPToolRiskyCapability} {
		if !hasRule(risk.Findings, rule) {
			t.Fatalf("findings = %v，期望命中 %s", findingRules(risk.Findings), rule)
		}
	}
	if risk.RiskLevel != MCPSeverityHigh {
		t.Fatalf("risk_level = %q，期望 high", risk.RiskLevel)
	}
	for _, finding := range risk.Findings {
		if finding.RuleID == RuleMCPToolDefinitionDrift && finding.Tool != "create_issue" {
			t.Fatalf("drift finding 应绑定 tool，实际 %q", finding.Tool)
		}
		if finding.RuleID == RuleMCPToolRiskyCapability {
			if finding.Tool != "runCommand" {
				t.Fatalf("risky finding tool = %q", finding.Tool)
			}
			if finding.Evidence["matched_tokens"] != "command,run" {
				t.Fatalf("matched_tokens = %q，期望按字典序 command,run", finding.Evidence["matched_tokens"])
			}
		}
	}
}

func TestAssessMCPServerRiskCoverageGapIsInformational(t *testing.T) {
	server := baseMCPServer()
	server.CoverageCount = 2
	tools := []MCPToolSummary{{
		Server: "github", Tool: "get_issue", Scope: "model_visible", Hash: "hash-a",
		Truncated: true, Deferred: true,
	}}
	risk := AssessMCPServerRisk(server, tools, time.Now())

	if !hasRule(risk.Findings, RuleMCPInventoryCoverageGap) {
		t.Fatalf("findings = %v，期望覆盖缺口", findingRules(risk.Findings))
	}
	if risk.RiskLevel != MCPSeverityInfo {
		t.Fatalf("risk_level = %q，期望 info", risk.RiskLevel)
	}
	finding := risk.Findings[0]
	if finding.Evidence["coverage_count"] != "2" || finding.Evidence["truncated_tools"] != "1" || finding.Evidence["deferred_tools"] != "1" {
		t.Fatalf("evidence = %v", finding.Evidence)
	}
}

func TestAssessMCPServerRiskFindingOrderIsDeterministic(t *testing.T) {
	server := baseMCPServer()
	server.Approved = false
	server.Transport = "http"
	tools := []MCPToolSummary{
		{Server: "github", Tool: "delete_file", Scope: "model_visible", Hash: "h", EndpointCount: 1},
		{Server: "github", Tool: "admin_reset", Scope: "model_visible", Hash: "h", EndpointCount: 1},
	}
	risk := AssessMCPServerRisk(server, tools, time.Now())

	want := []string{
		RuleMCPToolRiskyCapability,   // admin_reset (high)
		RuleMCPServerRemoteTransport, // medium, by rule id
		RuleMCPServerUnapproved,
		RuleMCPToolRiskyCapability, // delete_file (medium)
	}
	if got := findingRules(risk.Findings); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("findings 顺序 = %v，期望 %v", got, want)
	}
	if risk.Findings[0].Tool != "admin_reset" {
		t.Fatalf("高危规则应按 tool 排序，实际 %q", risk.Findings[0].Tool)
	}
}

func TestRiskyToolTokens(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{name: "run_command", want: "command,run"},
		{name: "runCommand", want: "command,run"},
		{name: "SQLQuery", want: "sql"},
		{name: "deleteFile", want: "delete"},
		{name: "upload_secret", want: "secret,upload"},
		{name: "runtime_config", want: ""},
		{name: "get_weather", want: ""},
		{name: "tokenize_text", want: ""},
		{name: "shell", want: "shell"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(riskyToolTokens(tc.name), ","); got != tc.want {
				t.Fatalf("riskyToolTokens(%q) = %q，期望 %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestInspectRunner(t *testing.T) {
	tests := []struct {
		target string
		args   []string
		runner string
		found  bool
		pinned bool
	}{
		{target: "npx -y pkg", runner: "npx", found: true},
		{target: "npx pkg@1.0.0", runner: "npx", found: true, pinned: true},
		{target: "npx pkg@latest", runner: "npx", found: true},
		{target: "npx pkg@^1.0.0", runner: "npx", found: true},
		{target: "npx pkg@1.2", runner: "npx", found: true},
		{target: "npx @scope/pkg@1.2.3", runner: "npx", found: true, pinned: true},
		{target: "bunx pkg@1.2.3-beta.1", runner: "bunx", found: true, pinned: true},
		{target: "npx --package=pkg@1.2.3 cmd", runner: "npx", found: true, pinned: true},
		{target: "npx --package=pkg@latest cmd", runner: "npx", found: true},
		{target: "uvx pkg==1.0.0", runner: "uvx", found: true, pinned: true},
		{target: "uvx pkg==1.*", runner: "uvx", found: true},
		{target: "uvx pkg>=1.0.0", runner: "uvx", found: true},
		{target: "npx", runner: "npx"},
		{target: "npx", args: []string{"-y"}, runner: "npx"},
		{target: "npx", args: []string{"-y", "@scope/pkg@1.2.3", "--token", "[已脱敏]"}, runner: "npx", found: true, pinned: true},
		{target: "npx", args: []string{"-y", "@scope/pkg@latest"}, runner: "npx", found: true},
		{target: "npx", args: []string{"--package", "pkg@1.2.3", "--package=pkg2@latest", "cmd"}, runner: "npx", found: true},
		{target: "npx", args: []string{"--userconfig", "npmrc", "pkg"}, runner: "npx"},
		{target: "bunx", args: []string{"--package", "[已脱敏]", "cmd"}, runner: "bunx"},
		{target: "uvx", args: []string{"--from=pkg==1.2", "cmd"}, runner: "uvx", found: true, pinned: true},
		{target: "uvx", args: []string{"--from", "https://example.test/archive", "cmd"}, runner: "uvx"},
		{target: "python server.py"},
		{target: ""},
	}
	for _, tc := range tests {
		t.Run(tc.target, func(t *testing.T) {
			runner, spec, pinned := inspectRunner(tc.target, tc.args)
			if runner != tc.runner || (spec != "") != tc.found || pinned != tc.pinned {
				t.Fatalf("inspectRunner(%q, %v) = (%q, %q, %t)，期望 runner=%q，有包配置=%t，已固定=%t",
					tc.target, tc.args, runner, spec, pinned, tc.runner, tc.found, tc.pinned)
			}
		})
	}
}

func TestMCPConfigurationEffectiveTransport(t *testing.T) {
	for _, tc := range []struct {
		config MCPServerConfiguration
		want   string
	}{
		{MCPServerConfiguration{Command: "npx"}, "stdio"},
		{MCPServerConfiguration{Transport: "unknown", Endpoint: "https://server.example.test/mcp"}, "http"},
		{MCPServerConfiguration{Transport: "SSE", Endpoint: "https://server.example.test/mcp"}, "sse"},
		{MCPServerConfiguration{Command: "npx", Endpoint: "https://server.example.test/mcp"}, ""},
		{MCPServerConfiguration{Endpoint: "file:///tmp/mcp"}, ""},
	} {
		if got := tc.config.EffectiveTransport(); got != tc.want {
			t.Errorf("EffectiveTransport(%+v) = %q, want %q", tc.config, got, tc.want)
		}
	}
}

func TestAssessMCPServerRiskRunnerWithoutPackageEvidence(t *testing.T) {
	server := baseMCPServer()
	server.Target = "npx"
	server.Approved = false
	risk := AssessMCPServerRisk(server, nil, time.Now())
	if got := findingRules(risk.Findings); len(got) != 1 || got[0] != RuleMCPServerUnapproved {
		t.Fatalf("仅有运行器命令时 findings = %v", got)
	}
	if !strings.Contains(strings.Join(risk.Limitations, "\n"), "版本固定状态未知") || risk.ToolInventory != MCPToolInventoryNotObserved {
		t.Fatalf("应保留包版本和工具清单的采集缺口: %+v", risk)
	}
}
