package inventory

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// MCP risk rule identifiers. Every finding names its rule so the console can
// explain the baseline instead of presenting an opaque score. The rules only
// read observed catalogue fields (transport, command/endpoint, approval,
// identity hashes, tool names); they do not scan tool code or descriptions.
const (
	RuleMCPServerUnapproved      = "mcp.server.unapproved"
	RuleMCPServerRemoteTransport = "mcp.server.remote_transport"
	RuleMCPServerUnpinnedRunner  = "mcp.server.unpinned_runner"
	RuleMCPToolDefinitionDrift   = "mcp.tool.definition_drift"
	RuleMCPToolDefinitionChanged = "mcp.tool.definition_changed"
	RuleMCPToolRiskyCapability   = "mcp.tool.risky_capability"
	RuleMCPToolHashUnapproved    = "mcp.tool.hash_unapproved"
	RuleMCPToolHashDrift         = "mcp.tool.hash_drift"
	RuleMCPToolHashUnknown       = "mcp.tool.hash_unknown"
	RuleMCPInventoryCoverageGap  = "mcp.inventory.coverage_gap"
)

// Finding severities.
const (
	MCPSeverityHigh   = "high"
	MCPSeverityMedium = "medium"
	MCPSeverityLow    = "low"
	MCPSeverityInfo   = "info"
)

// MCPRiskNone is the overall level when no rule matched. It must never be
// rendered as "safe": the console also shows tool_inventory and limitations.
const MCPRiskNone = "none"

// Tool inventory observation states.
const (
	MCPToolInventoryObserved    = "observed"
	MCPToolInventoryNotObserved = "not_observed"
)

// MCPFinding is one deterministic or heuristic rule hit. Evidence carries the
// observed field values that triggered the rule; it never contains inferred
// or synthesized facts.
type MCPFinding struct {
	RuleID   string `json:"rule_id"`
	Title    string `json:"title"`
	Severity string `json:"severity"`
	// AssetID is the asset the finding is attributable to: the MCP server for
	// server-scoped rules, the MCP tool for tool-scoped rules. It is the
	// storage key, not a risk conclusion.
	AssetID string `json:"asset_id,omitempty"`
	// Tool and Scope are set for tool-scoped rules.
	Tool        string            `json:"tool,omitempty"`
	Scope       string            `json:"scope,omitempty"`
	Evidence    map[string]string `json:"evidence"`
	Rationale   string            `json:"rationale"`
	Limitations string            `json:"limitations"`
}

// MCPServerRisk is the configuration/catalogue risk assessment for one MCP
// Server. RiskLevel is derived only from Findings; Limitations records checks
// that could not run because evidence was missing.
type MCPServerRisk struct {
	AssetID       string    `json:"asset_id"`
	Name          string    `json:"name"`
	Transport     string    `json:"transport"`
	Target        string    `json:"target"`
	EndpointCount int64     `json:"endpoint_count"`
	ProductCount  int64     `json:"product_count"`
	Products      []string  `json:"products"`
	CoverageCount int64     `json:"coverage_count"`
	Observed      bool      `json:"observed"`
	Approved      bool      `json:"approved"`
	UpdatedAt     time.Time `json:"updated_at"`

	ToolInventory string        `json:"tool_inventory"`
	ToolCount     int           `json:"tool_count"`
	Tools         []MCPRiskTool `json:"tools,omitempty"`
	RiskLevel     string        `json:"risk_level"`
	FindingCount  int           `json:"finding_count"`
	Findings      []MCPFinding  `json:"findings"`
	Limitations   []string      `json:"limitations"`
	AssessedAt    time.Time     `json:"assessed_at"`
}

// MCPRiskTool is a tool from the catalogue used to assess this server.
type MCPRiskTool struct {
	AssetID       string `json:"asset_id"`
	Name          string `json:"name"`
	Scope         string `json:"scope"`
	EndpointCount int64  `json:"endpoint_count"`
}

// MCPServerRiskStore is the reporting port for MCP risk assessments. It stays
// separate from MCPServerStore so existing fakes do not grow reporting
// concerns.
type MCPServerRiskStore interface {
	ListMCPServerRisks(ctx context.Context, orgID string, filter MCPServerFilter, limit, offset int) ([]MCPServerRisk, int64, error)
	GetMCPServerRisk(ctx context.Context, orgID, assetID string) (MCPServerRisk, error)
}

var mcpRemoteTransports = map[string]struct{}{
	"sse":             {},
	"http":            {},
	"streamable-http": {},
	"streamablehttp":  {},
}

// mcpRiskyCapabilityTokens maps tool-name tokens to the severity they imply.
// The mapping is deliberately a name heuristic: a hit is a review prompt, not
// a confirmed vulnerability.
var mcpRiskyCapabilityTokens = map[string]string{
	"exec":        MCPSeverityHigh,
	"execute":     MCPSeverityHigh,
	"shell":       MCPSeverityHigh,
	"command":     MCPSeverityHigh,
	"cmd":         MCPSeverityHigh,
	"spawn":       MCPSeverityHigh,
	"credential":  MCPSeverityHigh,
	"credentials": MCPSeverityHigh,
	"secret":      MCPSeverityHigh,
	"secrets":     MCPSeverityHigh,
	"token":       MCPSeverityHigh,
	"tokens":      MCPSeverityHigh,
	"admin":       MCPSeverityHigh,
	"sql":         MCPSeverityHigh,
	"run":         MCPSeverityMedium,
	"delete":      MCPSeverityMedium,
	"remove":      MCPSeverityMedium,
	"write":       MCPSeverityMedium,
	"upload":      MCPSeverityMedium,
	"download":    MCPSeverityMedium,
}

var mcpSeverityRank = map[string]int{
	MCPSeverityInfo:   1,
	MCPSeverityLow:    2,
	MCPSeverityMedium: 3,
	MCPSeverityHigh:   4,
}

// AssessMCPServerRisk evaluates one MCP Server against the observed
// configuration and tool catalogue. tools must contain only the summaries
// reported for this server. The function is pure and deterministic.
func AssessMCPServerRisk(server MCPServerSummary, tools []MCPToolSummary, now time.Time) MCPServerRisk {
	risk := MCPServerRisk{
		AssetID:       server.AssetID,
		Name:          server.Name,
		Transport:     server.Transport,
		Target:        server.Target,
		EndpointCount: server.EndpointCount,
		ProductCount:  server.ProductCount,
		Products:      server.Products,
		CoverageCount: server.CoverageCount,
		Observed:      server.Observed,
		Approved:      server.Approved,
		UpdatedAt:     server.UpdatedAt,
		ToolInventory: MCPToolInventoryObserved,
		ToolCount:     len(tools),
		Findings:      []MCPFinding{},
		Limitations:   []string{},
		AssessedAt:    now.UTC(),
	}
	if risk.Products == nil {
		risk.Products = []string{}
	}
	if len(tools) == 0 && !server.ToolInventoryListed {
		risk.ToolInventory = MCPToolInventoryNotObserved
		if server.ToolInventoryIssue != "" {
			risk.Limitations = append(risk.Limitations, server.ToolInventoryIssue)
		} else {
			risk.Limitations = append(risk.Limitations, "尚未收到该 MCP Server 的工具清单，工具规则待扫描后执行。")
		}
	} else if server.ToolInventoryIssue != "" {
		risk.Limitations = append(risk.Limitations, "最近一次清单读取遇到问题："+server.ToolInventoryIssue)
	}

	findings := make([]MCPFinding, 0)
	add := func(f MCPFinding) { findings = append(findings, f) }

	if !server.Approved {
		add(MCPFinding{
			RuleID:   RuleMCPServerUnapproved,
			Title:    "MCP Server 未批准",
			Severity: MCPSeverityMedium,
			AssetID:  server.AssetID,
			Evidence: map[string]string{"approved": "false"},
			Rationale: "资产审批状态为未批准；未批准不等于隔离，Server 仍可能被端点上的 AI 产品使用。" +
				"该规则只反映平台审批登记，不代表已发现可利用漏洞。",
			Limitations: "审批状态由人工维护；本规则不检查该 Server 实际被哪些会话调用、也不评估调用数据。",
		})
	}

	transport := normalizeMCPTransport(server.Transport)
	if transport == "" || transport == "unknown" {
		risk.Limitations = append(risk.Limitations,
			"配置证据不足以确定传输方式（transport），远程传输规则无法判定。")
	} else if _, remote := mcpRemoteTransports[transport]; remote {
		evidence := map[string]string{"transport": server.Transport}
		if declared := normalizeMCPTransport(server.Configuration.Transport); server.Configuration.Endpoint != "" && (declared == "" || declared == "unknown") {
			evidence = map[string]string{"endpoint": server.Configuration.Endpoint}
		}
		add(MCPFinding{
			RuleID:      RuleMCPServerRemoteTransport,
			Title:       "MCP Server 使用远程传输",
			Severity:    MCPSeverityMedium,
			AssetID:     server.AssetID,
			Evidence:    evidence,
			Rationale:   "配置声明了远程传输方式，或提供了 HTTP(S) 服务地址。",
			Limitations: "TLS、鉴权、来源限制、网络可达性和服务端实现均未经验证。",
		})
	}

	command := server.Configuration.Command
	if command == "" && server.Configuration.Endpoint == "" {
		command = server.Target
	}
	if strings.TrimSpace(server.Target) == "" {
		risk.Limitations = append(risk.Limitations,
			"未记录启动命令或地址（target）：无法判断 npx/uvx/bunx 是否固定版本，mcp.server.unpinned_runner 为 unknown。")
	} else if runner, spec, pinned := inspectRunner(command, server.Configuration.Args); runner != "" {
		if spec == "" {
			risk.Limitations = append(risk.Limitations,
				"已识别运行器 "+runner+"，启动参数中缺少可判定的包版本证据，版本固定状态未知。")
		} else if !pinned {
			add(MCPFinding{
				RuleID:      RuleMCPServerUnpinnedRunner,
				Title:       "MCP Server 启动包未固定版本",
				Severity:    MCPSeverityMedium,
				AssetID:     server.AssetID,
				Evidence:    map[string]string{"target": server.Target, "runner": runner, "package_spec": spec},
				Rationale:   "启动配置指定的包没有精确版本，同一配置可能随上游发布解析为不同版本。",
				Limitations: "依据已观测的启动参数；依赖树、锁文件和已安装版本未经核对。",
			})
		}
	}

	truncatedTools, deferredTools := 0, 0
	for _, tool := range tools {
		if tool.Truncated {
			truncatedTools++
		}
		if tool.Deferred {
			deferredTools++
		}

		if tool.Drift || len(tool.HashVariants) > 1 {
			evidence := map[string]string{
				"hash":           tool.Hash,
				"hash_variants":  strconv.Itoa(len(tool.HashVariants)),
				"endpoint_count": strconv.FormatInt(tool.EndpointCount, 10),
			}
			add(MCPFinding{
				RuleID:   RuleMCPToolDefinitionDrift,
				Title:    "工具定义在不同终端不一致",
				Severity: MCPSeverityHigh,
				AssetID:  tool.AssetID,
				Tool:     tool.Tool,
				Scope:    tool.Scope,
				Evidence: evidence,
				Rationale: "同一 Server/Tool/Scope 在多个终端观测到不同定义哈希，说明端点看到的工具定义不一致；" +
					"至少一台终端的定义可能被本地修改或被替换。",
				Limitations: "哈希只证明定义不同，不能说明差异内容、是否为恶意修改或哪一台终端正确；" +
					"工具描述原文未落库，无法比对字段级差异。",
			})
		}

		if tool.Changed && tool.PreviousHash != "" && tool.PreviousHash != tool.Hash {
			evidence := map[string]string{
				"hash":          tool.Hash,
				"previous_hash": tool.PreviousHash,
			}
			if tool.ChangedAt != nil {
				evidence["changed_at"] = tool.ChangedAt.UTC().Format(time.RFC3339)
			}
			add(MCPFinding{
				RuleID:   RuleMCPToolDefinitionChanged,
				Title:    "工具定义发生过变更",
				Severity: MCPSeverityMedium,
				AssetID:  tool.AssetID,
				Tool:     tool.Tool,
				Scope:    tool.Scope,
				Evidence: evidence,
				Rationale: "该工具的当前定义哈希与历史版本不同，定义在观测周期内发生了变化，需要复核变更来源；" +
					"变更本身不是漏洞结论。",
				Limitations: "只比较哈希，不读取工具描述原文；无法判断变更是正常的版本升级还是本地篡改。",
			})
		}

		if tokens := riskyToolTokens(tool.Tool); len(tokens) > 0 {
			severity := MCPSeverityMedium
			for _, token := range tokens {
				if mcpSeverityRank[mcpRiskyCapabilityTokens[token]] > mcpSeverityRank[severity] {
					severity = mcpRiskyCapabilityTokens[token]
				}
			}
			add(MCPFinding{
				RuleID:   RuleMCPToolRiskyCapability,
				Title:    "工具名提示高风险能力",
				Severity: severity,
				AssetID:  tool.AssetID,
				Tool:     tool.Tool,
				Scope:    tool.Scope,
				Evidence: map[string]string{
					"tool":           tool.Tool,
					"matched_tokens": strings.Join(tokens, ","),
				},
				Rationale: "工具名称包含执行、删除、上传、凭据、管理或 SQL 等能力词；" +
					"这是名称启发式，用于提示复核，不是已确认漏洞。",
				Limitations: "仅匹配工具名分词后的能力词，可能漏报（命名不含能力词）或误报（名称与实际能力不符）；" +
					"未读取工具描述、输入 Schema、实现代码或实际调用行为。",
			})
		}

		// Hash-level approval is a separate axis from cross-endpoint definition
		// drift: it compares the observed definition against the hash a human
		// approved for this asset.
		addApprovalFinding(tool, add)
	}

	if server.CoverageCount > 0 || truncatedTools > 0 || deferredTools > 0 {
		add(MCPFinding{
			RuleID:   RuleMCPInventoryCoverageGap,
			Title:    "工具清单采集不完整",
			Severity: MCPSeverityInfo,
			AssetID:  server.AssetID,
			Evidence: map[string]string{
				"coverage_count":  strconv.FormatInt(server.CoverageCount, 10),
				"truncated_tools": strconv.Itoa(truncatedTools),
				"deferred_tools":  strconv.Itoa(deferredTools),
			},
			Rationale: "存在未被采信、被截断或延迟采集的工具观测；缺少完整清单意味着部分工具规则无法覆盖。" +
				"这是证据缺口，不是安全通过。",
			Limitations: "覆盖缺口只说明采集不完整；缺口中的工具内容未参与评估，不能推断其安全性。",
		})
	}

	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := mcpSeverityRank[findings[i].Severity], mcpSeverityRank[findings[j].Severity]
		if ri != rj {
			return ri > rj
		}
		if findings[i].RuleID != findings[j].RuleID {
			return findings[i].RuleID < findings[j].RuleID
		}
		if findings[i].Tool != findings[j].Tool {
			return findings[i].Tool < findings[j].Tool
		}
		return findings[i].Scope < findings[j].Scope
	})

	risk.Findings = findings
	risk.FindingCount = len(findings)
	risk.RiskLevel = MCPRiskNone
	for _, finding := range findings {
		if mcpSeverityRank[finding.Severity] > mcpSeverityRank[risk.RiskLevel] {
			risk.RiskLevel = finding.Severity
		}
	}
	return risk
}

// addApprovalFinding maps the hash-level approval state of one tool onto the
// existing MCPFinding shape. An empty status means the reporting port did not
// evaluate approvals and is skipped rather than silently treated as approved.
func addApprovalFinding(tool MCPToolSummary, add func(MCPFinding)) {
	switch tool.ApprovalStatus {
	case MCPToolApprovalUnapproved:
		evidence := map[string]string{
			"hash":            tool.Hash,
			"approval_status": tool.ApprovalStatus,
		}
		if tool.HashVersion != "" {
			evidence["hash_version"] = tool.HashVersion
		}
		add(MCPFinding{
			RuleID:      RuleMCPToolHashUnapproved,
			Title:       "工具定义哈希未审批",
			Severity:    MCPSeverityMedium,
			AssetID:     tool.AssetID,
			Tool:        tool.Tool,
			Scope:       tool.Scope,
			Evidence:    evidence,
			Rationale:   "该工具当前定义哈希没有对应的有效审批；端点加载的是平台尚未核对的工具定义。",
			Limitations: "审批只绑定定义哈希，不证明工具实现安全；审批状态由人工维护，未审批不等于已被阻断。",
		})
	case MCPToolApprovalDrift:
		evidence := map[string]string{
			"hash":            tool.Hash,
			"approved_hash":   tool.ApprovedHash,
			"approval_status": tool.ApprovalStatus,
		}
		if tool.ApprovedHashKind != "" {
			evidence["approved_hash_kind"] = tool.ApprovedHashKind
		}
		if tool.HashVersion != "" {
			evidence["hash_version"] = tool.HashVersion
		}
		add(MCPFinding{
			RuleID:   RuleMCPToolHashDrift,
			Title:    "工具定义在审批后被替换",
			Severity: MCPSeverityHigh,
			AssetID:  tool.AssetID,
			Tool:     tool.Tool,
			Scope:    tool.Scope,
			Evidence: evidence,
			Rationale: "该资产先前批准的定义哈希与当前观测哈希不同；工具定义在审批后被替换（rug-pull 模式），" +
				"需要重新核对并审批当前定义。",
			Limitations: "只比较哈希，不读取工具描述或输入 Schema 原文；无法判断差异内容、替换来源或是否为恶意修改。",
		})
	case MCPToolApprovalUnknown:
		evidence := map[string]string{"approval_status": tool.ApprovalStatus}
		if tool.HashVersion != "" {
			evidence["hash_version"] = tool.HashVersion
		}
		add(MCPFinding{
			RuleID:      RuleMCPToolHashUnknown,
			Title:       "工具定义哈希未观测",
			Severity:    MCPSeverityInfo,
			AssetID:     tool.AssetID,
			Tool:        tool.Tool,
			Scope:       tool.Scope,
			Evidence:    evidence,
			Rationale:   "没有可用于审批比对的工具定义哈希，审批状态未知；未观测不能视为安全通过。",
			Limitations: "缺少哈希可能来自版本未上报或采集缺口；该工具未进入按哈希审批核对。",
		})
	}
}

// riskyToolTokens splits a tool name into lowercase tokens across separators
// and camelCase boundaries, then keeps the tokens mapped to capability words.
func riskyToolTokens(name string) []string {
	runes := []rune(name)
	seen := make(map[string]struct{})
	var tokens []string
	current := make([]rune, 0, 8)
	flush := func() {
		if len(current) == 0 {
			return
		}
		token := strings.ToLower(string(current))
		current = current[:0]
		if _, risky := mcpRiskyCapabilityTokens[token]; !risky {
			return
		}
		if _, duplicate := seen[token]; duplicate {
			return
		}
		seen[token] = struct{}{}
		tokens = append(tokens, token)
	}
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if unicode.IsUpper(r) && len(current) > 0 {
			previous := current[len(current)-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(previous) || unicode.IsDigit(previous) || (unicode.IsUpper(previous) && nextLower) {
				flush()
			}
		}
		current = append(current, r)
	}
	flush()
	sort.Strings(tokens)
	return tokens
}
