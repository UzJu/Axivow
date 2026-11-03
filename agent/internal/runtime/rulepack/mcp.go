package rulepack

import (
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// ModsToolDescribeEvent 是 Mods tool.describe 的规范化事件名。该事件不经过
// adapter 同步决策，规则命中只作为检测/告警证据记录。
const ModsToolDescribeEvent = "ModsToolDescribe"

// mcpToolPrefix 是 Claude Code MCP 工具名的前缀。不同客户端可能改变前缀大小写
// （例如 MCP__server__tool），因此解析按大小写不敏感处理；server/tool 本身保留
// 原始大小写，allowlist 匹配同样大小写不敏感，避免大小写变体绕过。
const mcpToolPrefix = "mcp__"

// parseMCPToolName 解析 Claude Code 的 MCP 工具名 mcp__<server>__<tool>。
// server 与 tool 都必须非空；无法识别时返回 ok=false，规则不做判定。
func parseMCPToolName(tool string) (server, name string, ok bool) {
	tool = strings.TrimSpace(tool)
	if server, name, ok := SplitMCPToolName(tool); ok {
		return server, name, true
	}
	if !strings.HasPrefix(strings.ToLower(tool), mcpToolPrefix) {
		return "", "", false
	}
	// SplitMCPToolName 只接受小写前缀，这里补上小写前缀重试，同时保留
	// server/tool 的原始大小写用于证据展示。
	return SplitMCPToolName(mcpToolPrefix + tool[len(mcpToolPrefix):])
}

// looksLikeMCPToolName 判断工具名是否呈 MCP 形态。解析失败的 MCP 形态名称不能
// 静默跳过 allowlist 判定，必须记录覆盖缺口；普通工具名（如 Bash、Read）不在此列。
func looksLikeMCPToolName(tool string) bool {
	tool = strings.TrimSpace(tool)
	return strings.HasPrefix(strings.ToLower(tool), mcpToolPrefix) || strings.Contains(tool, "__")
}

// detectMCPToolPolicy 判断 MCP 工具调用是否在 allowlist 内，并消费 Mods
// tool.describe 的描述漂移结果。allowlist 全空时只观察，不产生可阻断判定；
// 未识别的 MCP 工具名记录覆盖缺口。
func detectMCPToolPolicy(in detectInput) detection {
	if in.facts.event.NativeEventName == ModsToolDescribeEvent {
		return detectMCPToolDescribe(in)
	}
	server, name, ok := parseMCPToolName(in.facts.tool)
	if !ok {
		if looksLikeMCPToolName(in.facts.tool) {
			in.facts.addCoverage("tool_name", runtime.CoverageNotCollected, "MCP 工具名无法解析为 mcp__server__tool，未做 allowlist 判定")
		}
		return detection{}
	}
	if len(in.params.allowedServers) == 0 && len(in.params.allowedTools) == 0 {
		return detection{
			hit:           true,
			informational: true,
			reason:        "no MCP allowlist configured",
			evidence:      []string{"mcp server=" + server + " tool=" + name},
		}
	}
	var violations []string
	if len(in.params.allowedServers) > 0 && !matchesAllowlist(in.params.allowedServers, server) {
		violations = append(violations, "server "+server+" is not in allowedServers")
	}
	if len(in.params.allowedTools) > 0 && !matchesAllowlist(in.params.allowedTools, name) {
		violations = append(violations, "tool "+name+" is not in allowedTools")
	}
	if len(violations) == 0 {
		return detection{}
	}
	return detection{
		hit:      true,
		reason:   "MCP tool call is outside the configured allowlist",
		evidence: violations,
	}
}

// detectMCPToolDescribe 消费 App 在端点基线比较后写入的 change 字段：
//   - added：首见，只建立基线，不产生 finding；
//   - unchanged：描述未变化；
//   - changed：产生高严重度 finding（规则默认 observe，只作为检测证据）；
//   - 缺失/not_observed：记录覆盖缺口，不把未检查当成未变化。
func detectMCPToolDescribe(in detectInput) detection {
	change, _ := stringValue(in.facts.event.Fields, "change")
	change = strings.TrimSpace(change)
	switch change {
	case MCPToolChangeAdded, MCPToolChangeUnchanged:
		return detection{}
	case MCPToolChangeChanged:
		server := strings.TrimSpace(stringField(in.facts.event.Fields, "server"))
		tool := strings.TrimSpace(stringField(in.facts.event.Fields, "tool"))
		scope := strings.TrimSpace(stringField(in.facts.event.Fields, "scope"))
		hash := strings.TrimSpace(stringField(in.facts.event.Fields, "hash"))
		prevHash := strings.TrimSpace(stringField(in.facts.event.Fields, "prev_hash"))
		evidence := []string{
			"server=" + displayUnknown(server),
			"tool=" + displayUnknown(tool),
			"scope=" + displayUnknown(scope),
		}
		if prevHash != "" {
			evidence = append(evidence, "prev_hash="+prevHash)
		}
		if hash != "" {
			evidence = append(evidence, "hash="+hash)
		}
		if hashVersion := strings.TrimSpace(stringField(in.facts.event.Fields, "hash_version")); hashVersion != "" {
			evidence = append(evidence, "hash_version="+hashVersion)
		}
		return detection{
			hit:      true,
			reason:   "MCP tool description changed from the endpoint baseline",
			evidence: evidence,
		}
	default:
		in.facts.addCoverage("change", runtime.CoverageNotObserved, "tool.describe 缺少基线比较结果，未做描述漂移判定")
		return detection{}
	}
}

func displayUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}
