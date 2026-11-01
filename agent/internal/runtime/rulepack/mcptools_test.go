package rulepack

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestNormalizeMCPToolDescription(t *testing.T) {
	composed, composedTruncated := NormalizeMCPToolDescription("café")
	decomposed, decomposedTruncated := NormalizeMCPToolDescription("café")
	if composedTruncated || decomposedTruncated {
		t.Fatal("短描述不应截断")
	}
	if composed != decomposed {
		t.Fatalf("NFC 规范化不一致: %q != %q", composed, decomposed)
	}
	crlf, _ := NormalizeMCPToolDescription("line1\r\nline2\rline3")
	if crlf != "line1\nline2\nline3" {
		t.Fatalf("换行规范化 = %q", crlf)
	}
	spaced, _ := NormalizeMCPToolDescription("a  b")
	tight, _ := NormalizeMCPToolDescription("a b")
	if spaced == tight {
		t.Fatal("内部空白不得压缩")
	}
	hashA, _, _ := HashMCPToolDescription("café")
	hashB, _, _ := HashMCPToolDescription("café")
	if hashA != hashB {
		t.Fatalf("等价 Unicode 描述应得到相同哈希: %s != %s", hashA, hashB)
	}
	emptyHash, emptyTruncated, emptyBytes := HashMCPToolDescription("")
	if emptyTruncated || emptyBytes != 0 || len(emptyHash) != 64 {
		t.Fatalf("空描述应可哈希: %q/%v/%d", emptyHash, emptyTruncated, emptyBytes)
	}
}

func TestNormalizeMCPToolDescriptionTruncatesSafely(t *testing.T) {
	long := strings.Repeat("a", MCPToolDescriptionMaxBytes+64)
	normalized, truncated := NormalizeMCPToolDescription(long)
	if !truncated {
		t.Fatal("超长描述应标记 truncated")
	}
	if len(normalized) != MCPToolDescriptionMaxBytes {
		t.Fatalf("截断长度 = %d，期望 %d", len(normalized), MCPToolDescriptionMaxBytes)
	}
	hash, hashTruncated, size := HashMCPToolDescription(long)
	if !hashTruncated || size != MCPToolDescriptionMaxBytes || len(hash) != 64 {
		t.Fatalf("哈希结果不符: truncated=%v size=%d hash=%q", hashTruncated, size, hash)
	}

	multibyte := strings.Repeat("é", MCPToolDescriptionMaxBytes)
	cut, truncated := NormalizeMCPToolDescription(multibyte)
	if !truncated {
		t.Fatal("超长多字节描述应标记 truncated")
	}
	if len(cut) > MCPToolDescriptionMaxBytes {
		t.Fatalf("截断超过上限: %d", len(cut))
	}
	if !utf8.ValidString(cut) {
		t.Fatal("截断必须落在 UTF-8 字符边界")
	}
}

func TestMCPToolBaselineFirstSeenChangeAndUnchanged(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	key := MCPToolKey{Server: "github", Tool: "search", Scope: "model_visible"}

	first, err := NewMCPToolBaseline(dir).Observe(key, "hash-1", false, 10, nil, now)
	if err != nil {
		t.Fatalf("首见观测失败: %v", err)
	}
	if first.Change != MCPToolChangeAdded || !first.FirstSeen || first.Observations != 1 {
		t.Fatalf("首见结果 = %+v", first)
	}
	path := filepath.Join(dir, MCPToolBaselineFileName)
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("基线文件不存在: %v", err)
	} else if goruntime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("基线文件权限 = %o，期望 0600", info.Mode().Perm())
	}
	if matches, err := filepath.Glob(filepath.Join(dir, ".mcp-tools-*")); err != nil {
		t.Fatal(err)
	} else if len(matches) != 0 {
		t.Fatalf("原子写入残留临时文件: %v", matches)
	}

	same, err := NewMCPToolBaseline(dir).Observe(key, "hash-1", false, 10, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("未变化观测失败: %v", err)
	}
	if same.Change != MCPToolChangeUnchanged || same.PrevHash != "" {
		t.Fatalf("未变化结果 = %+v", same)
	}

	changed, err := NewMCPToolBaseline(dir).Observe(key, "hash-2", false, 20, nil, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("变化观测失败: %v", err)
	}
	if changed.Change != MCPToolChangeChanged || changed.PrevHash != "hash-1" {
		t.Fatalf("变化结果 = %+v", changed)
	}

	otherScope, err := NewMCPToolBaseline(dir).Observe(MCPToolKey{
		Server: "github", Tool: "search", Scope: "other",
	}, "hash-3", false, 5, nil, now)
	if err != nil {
		t.Fatalf("不同 scope 观测失败: %v", err)
	}
	if otherScope.Change != MCPToolChangeAdded {
		t.Fatalf("不同 scope 应单独建基线，得到 %+v", otherScope)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"version": "`+MCPToolHashVersion+`"`) {
		t.Fatalf("基线文件缺少哈希版本: %s", data)
	}
}

func TestMCPToolBaselineRejectsIncompleteKey(t *testing.T) {
	_, err := NewMCPToolBaseline(t.TempDir()).Observe(MCPToolKey{Server: "github"}, "hash", false, 1, nil, time.Now())
	if err == nil {
		t.Fatal("不完整键应失败")
	}
}

func TestSplitMCPToolName(t *testing.T) {
	server, tool, ok := SplitMCPToolName("mcp__github__search_issues")
	if !ok || server != "github" || tool != "search_issues" {
		t.Fatalf("解析结果 = %q/%q/%v", server, tool, ok)
	}
	for _, invalid := range []string{"Bash", "mcp__github", "mcp____tool", "mcp__server__"} {
		if _, _, ok := SplitMCPToolName(invalid); ok {
			t.Fatalf("%q 不应解析为 MCP 工具名", invalid)
		}
	}
}

func TestMCPToolDescribeRule(t *testing.T) {
	describe := func(change string) adapter.RuntimeEvent {
		fields := map[string]any{
			"server": "github", "tool": "search", "scope": "model_visible",
			"hash": "hash-2", "prev_hash": "hash-1", "hash_version": MCPToolHashVersion,
		}
		if change != "" {
			fields["change"] = change
		}
		return adapter.RuntimeEvent{
			Product:         "claude-code",
			NativeEventName: ModsToolDescribeEvent,
			Fields:          fields,
		}
	}
	changed := Evaluate(describe(MCPToolChangeChanged), nil)
	finding, ok := findingByID(changed, RuleMCPToolPolicy)
	if !ok {
		t.Fatalf("changed 应产生 finding: %+v", changed)
	}
	if finding.Severity != SeverityHigh || finding.Mode != runtime.ModeObserve {
		t.Fatalf("finding 严重级别/模式 = %q/%q", finding.Severity, finding.Mode)
	}
	if finding.ControlPoint != ModsToolDescribeEvent {
		t.Fatalf("control point = %q", finding.ControlPoint)
	}

	for _, change := range []string{MCPToolChangeAdded, MCPToolChangeUnchanged} {
		result := Evaluate(describe(change), nil)
		if _, ok := findingByID(result, RuleMCPToolPolicy); ok {
			t.Fatalf("%s 不应产生 finding", change)
		}
	}

	missing := Evaluate(describe(""), nil)
	found := false
	for _, coverage := range missing.Coverage {
		if coverage.Path == "change" && coverage.State == runtime.CoverageNotObserved {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少 change 应记录 coverage: %+v", missing.Coverage)
	}

	disabled := false
	disabledResult := Evaluate(describe(MCPToolChangeChanged), []runtime.BuiltinRuleOverride{{
		ID: RuleMCPToolPolicy, Enabled: &disabled,
	}})
	if _, ok := findingByID(disabledResult, RuleMCPToolPolicy); ok {
		t.Fatal("禁用规则后不应产生 finding")
	}
}
