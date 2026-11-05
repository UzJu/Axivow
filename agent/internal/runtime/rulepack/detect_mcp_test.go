package rulepack

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestParseMCPToolNameCaseInsensitivePrefix 验证 mcp__ 前缀大小写不敏感，
// 同时保持 server/tool 非空与分隔符要求。
func TestParseMCPToolNameCaseInsensitivePrefix(t *testing.T) {
	cases := []struct {
		tool       string
		wantServer string
		wantName   string
		wantOK     bool
	}{
		{"mcp__filesystem__read_file", "filesystem", "read_file", true},
		{"MCP__filesystem__read_file", "filesystem", "read_file", true},
		{"Mcp__filesystem__read_file", "filesystem", "read_file", true},
		{" MCP__filesystem__read_file ", "filesystem", "read_file", true},
		{"filesystem__read_file", "", "", false},
		{"mcp__filesystem_read_file", "", "", false},
		{"mcp__filesystem__", "", "", false},
		{"mcp__filesystem", "", "", false},
		{"mcp__", "", "", false},
		{"Bash", "", "", false},
		{"", "", "", false},
	}
	for _, tc := range cases {
		server, name, ok := parseMCPToolName(tc.tool)
		if ok != tc.wantOK || server != tc.wantServer || name != tc.wantName {
			t.Fatalf("parseMCPToolName(%q) = %q/%q/%v，期望 %q/%q/%v",
				tc.tool, server, name, ok, tc.wantServer, tc.wantName, tc.wantOK)
		}
	}
}

// TestLookLikeMCPToolName 验证只有 MCP 形态的名称会触发覆盖缺口，普通工具名
// （Bash、todo_write 等）不会被误报。
func TestLookLikeMCPToolName(t *testing.T) {
	for _, tool := range []string{"mcp__filesystem__read_file", "MCP__filesystem__read_file", "mcp__serveronly", "filesystem__read_file"} {
		if !looksLikeMCPToolName(tool) {
			t.Fatalf("%q 应被识别为 MCP 形态", tool)
		}
	}
	for _, tool := range []string{"Bash", "Read", "todo_write", "notebook_edit", "", "mcp"} {
		if looksLikeMCPToolName(tool) {
			t.Fatalf("%q 不应被识别为 MCP 形态", tool)
		}
	}
}

// TestMCPToolPolicyUppercasePrefixAppliesAllowlist 验证大写前缀解析后仍执行
// allowlist 判定：允许的调用不产生 finding，越权的调用产生 finding。
func TestMCPToolPolicyUppercasePrefixAppliesAllowlist(t *testing.T) {
	override := overrideWithParams(RuleMCPToolPolicy, map[string]any{
		"allowedServers": []any{"filesystem"},
		"allowedTools":   []any{"read_file"},
	}, "")

	allowed := evalWith(t, preTool("MCP__filesystem__read_file", map[string]any{}), Options{}, override)
	if _, ok := findingByID(allowed, RuleMCPToolPolicy); ok {
		t.Fatalf("大写前缀的允许调用不应产生 finding: %+v", allowed.Findings)
	}

	denied := evalWith(t, preTool("MCP__filesystem__write_file", map[string]any{}), Options{}, override)
	finding, ok := findingByID(denied, RuleMCPToolPolicy)
	if !ok {
		t.Fatal("大写前缀的越权调用应产生 finding")
	}
	if finding.Mode != runtime.ModeObserve {
		t.Fatalf("finding mode = %q，期望默认 observe", finding.Mode)
	}
}

// TestMCPToolPolicyCaseVariantsCannotBypassAllowlist 验证 allowlist 匹配与
// server/tool 的大小写保持一致：大小写变体命中同一 allowlist 条目，不会被
// 当成不同 server/tool 绕过，也不会因大小写不同而漏判。
func TestMCPToolPolicyCaseVariantsCannotBypassAllowlist(t *testing.T) {
	override := overrideWithParams(RuleMCPToolPolicy, map[string]any{
		"allowedServers": []any{"FileSystem"},
		"allowedTools":   []any{"Read_File"},
	}, "")

	for _, tool := range []string{
		"mcp__filesystem__read_file",
		"MCP__FILESYSTEM__READ_FILE",
		"mcp__FileSystem__Read_File",
	} {
		result := evalWith(t, preTool(tool, map[string]any{}), Options{}, override)
		if _, ok := findingByID(result, RuleMCPToolPolicy); ok {
			t.Fatalf("%q 命中大小写不同的 allowlist，不应产生 finding", tool)
		}
	}

	// 大小写不同不能把未授权工具伪装成 allowlist 条目。
	for _, tool := range []string{"mcp__filesystem__delete_repo", "MCP__FILESYSTEM__DELETE_REPO"} {
		result := evalWith(t, preTool(tool, map[string]any{}), Options{}, override)
		if _, ok := findingByID(result, RuleMCPToolPolicy); !ok {
			t.Fatalf("%q 不在 allowlist 内，应产生 finding", tool)
		}
	}
}

// TestMCPToolPolicyMalformedNamesRecordCoverage 验证缺前缀、分隔符错误与畸形
// MCP 名称不会被静默跳过，而是记录 tool_name 覆盖缺口；普通工具不产生缺口。
func TestMCPToolPolicyMalformedNamesRecordCoverage(t *testing.T) {
	for _, tool := range []string{
		"MCP__filesystem_read_file",
		"filesystem__read_file",
		"mcp__filesystem__",
		"mcp__",
		"mcp__serveronly",
	} {
		result := evalWith(t, preTool(tool, map[string]any{}), Options{})
		if _, ok := findingByID(result, RuleMCPToolPolicy); ok {
			t.Fatalf("%q 无法解析，不应产生 finding", tool)
		}
		found := false
		for _, coverage := range result.Coverage {
			if coverage.Path == "tool_name" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%q 缺少 tool_name 覆盖缺口: %+v", tool, result.Coverage)
		}
	}

	normal := evalWith(t, preTool("Bash", map[string]any{}), Options{})
	for _, coverage := range normal.Coverage {
		if coverage.Path == "tool_name" {
			t.Fatalf("普通工具不应产生 tool_name 覆盖缺口: %+v", normal.Coverage)
		}
	}
}

// TestMCPToolPolicyEmptyAllowlistUppercaseObservesOnly 验证空 allowlist 时即使
// mode=block，大写前缀的 MCP 调用也只观察，不产生阻断。
func TestMCPToolPolicyEmptyAllowlistUppercaseObservesOnly(t *testing.T) {
	result := evalWith(t, preTool("MCP__filesystem__read_file", map[string]any{}),
		Options{}, runtime.BuiltinRuleOverride{ID: RuleMCPToolPolicy, Mode: "block"})
	finding, ok := findingByID(result, RuleMCPToolPolicy)
	if !ok {
		t.Fatal("空 allowlist 应产生信息性观察记录")
	}
	if finding.Reason != "no MCP allowlist configured" {
		t.Fatalf("reason = %q", finding.Reason)
	}
	if finding.Action != "" || finding.WouldAction != "" {
		t.Fatalf("空 allowlist 不得产生阻断意图: %+v", finding)
	}
	if result.Decision.Action == runtime.ActionDeny || result.Decision.WouldAction == runtime.ActionDeny {
		t.Fatalf("空 allowlist 即使 mode=block 也不得 block: %+v", result.Decision)
	}
}
