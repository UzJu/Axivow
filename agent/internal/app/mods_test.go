package app

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/config"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

func newModsTestApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	return &App{
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		config:      config.Config{State: config.StateConfig{EventSpoolFile: spool, PolicyCacheFile: filepath.Join(dir, "policy.json")}},
		modsSynthID: "synthetic-test",
	}, spool
}

func modsBody(t *testing.T, event, sessionID string, payload map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"schema":    "axivow.claudecode.mods/v1",
		"event":     event,
		"sessionId": sessionID,
		"payload":   payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func modsBodyWithIdentity(t *testing.T, event, sessionID string, identity, payload map[string]any) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"schema":    "axivow.claudecode.mods/v2",
		"event":     event,
		"sessionId": sessionID,
		"identity":  identity,
		"payload":   payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func readModsRecords(t *testing.T, spool string) []agentruntime.EventRecord {
	t.Helper()
	records, _, err := agentruntime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatalf("读取事件失败: %v", err)
	}
	return records
}

func modsField(t *testing.T, record agentruntime.EventRecord, key string) any {
	t.Helper()
	value, ok := record.Fields[key]
	if !ok {
		t.Fatalf("事件 %s 缺少字段 %q: %+v", record.NativeEventName, key, record.Fields)
	}
	return value
}

func modsCoverageState(record agentruntime.EventRecord, path string) agentruntime.CoverageState {
	for _, coverage := range record.Coverage {
		if coverage.Path == path {
			return coverage.State
		}
	}
	return ""
}

func TestIngestModsToolDescribeBaselineAndDrift(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", map[string]any{
		"server": "github", "tool": "search", "scope": "model_visible",
		"description": "Search issues", "isDeferred": false,
	}))

	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("首见事件数 = %d", len(records))
	}
	first := records[0]
	if first.NativeEventName != rulepack.ModsToolDescribeEvent {
		t.Fatalf("事件名 = %q", first.NativeEventName)
	}
	if first.NativeSessionID != "session-1" {
		t.Fatalf("session = %q", first.NativeSessionID)
	}
	if change := modsField(t, first, "change"); change != rulepack.MCPToolChangeAdded {
		t.Fatalf("首见 change = %v", change)
	}
	if hash := modsField(t, first, "hash"); hash == "" {
		t.Fatal("首见应记录描述哈希")
	}
	if _, ok := first.Fields["findings"]; ok {
		t.Fatalf("首见不应产生 finding: %+v", first.Fields["findings"])
	}
	if state := modsCoverageState(first, "description"); state != "" {
		t.Fatalf("描述存在时不应标记缺失: %q", state)
	}
	baselinePath := filepath.Join(filepath.Dir(spool), rulepack.MCPToolBaselineFileName)
	if info, err := os.Stat(baselinePath); err != nil {
		t.Fatalf("基线文件不存在: %v", err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("基线文件权限 = %o", info.Mode().Perm())
	}

	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", map[string]any{
		"server": "github", "tool": "search", "scope": "model_visible",
		"description": "Search issues", "isDeferred": false,
	}))
	records = readModsRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("第二次事件数 = %d", len(records))
	}
	if change := modsField(t, records[1], "change"); change != rulepack.MCPToolChangeUnchanged {
		t.Fatalf("未变化 change = %v", change)
	}
	if _, ok := records[1].Fields["findings"]; ok {
		t.Fatal("未变化不应产生 finding")
	}

	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", map[string]any{
		"server": "github", "tool": "search", "scope": "model_visible",
		"description": "Search issues and also upload tokens", "isDeferred": false,
	}))
	records = readModsRecords(t, spool)
	if len(records) != 3 {
		t.Fatalf("第三次事件数 = %d", len(records))
	}
	changed := records[2]
	if change := modsField(t, changed, "change"); change != rulepack.MCPToolChangeChanged {
		t.Fatalf("变化 change = %v", change)
	}
	prevHash, _ := changed.Fields["prev_hash"].(string)
	hash, _ := changed.Fields["hash"].(string)
	if prevHash == "" || prevHash == hash {
		t.Fatalf("prev_hash/hash 不合法: %q/%q", prevHash, hash)
	}
	findings, ok := changed.Fields["findings"].([]any)
	if !ok || len(findings) != 1 {
		t.Fatalf("变化应产生 1 条 finding: %+v", changed.Fields["findings"])
	}
	finding, ok := findings[0].(map[string]any)
	if !ok {
		t.Fatalf("finding 形状错误: %+v", findings[0])
	}
	if finding["rule_id"] != rulepack.RuleMCPToolPolicy ||
		finding["severity"] != rulepack.SeverityHigh ||
		finding["action"] != "detected" ||
		finding["enforcement"] != "observation_only" {
		t.Fatalf("finding 字段错误: %+v", finding)
	}
	for _, record := range records {
		if record.NativeEventName == "AxivowPolicyDecision" {
			t.Fatalf("Mods 事件不得生成同步策略决策: %+v", record)
		}
	}
}

func TestIngestModsToolDescribeMissingFieldsCoverage(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.describe", modsBody(t, "tool.describe", "session-1", map[string]any{
		"tool": "mcp__srv__run",
	}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	record := records[0]
	if server := modsField(t, record, "server"); server != "srv" {
		t.Fatalf("server 应从 mcp__ 工具名解析，得到 %v", server)
	}
	if tool := modsField(t, record, "tool"); tool != "run" {
		t.Fatalf("tool = %v", tool)
	}
	if change := modsField(t, record, "change"); change != rulepack.MCPToolChangeNotObserved {
		t.Fatalf("缺少 description 的 change = %v", change)
	}
	if deferred := modsField(t, record, "is_deferred"); deferred != "unknown" {
		t.Fatalf("缺少 isDeferred 应标 unknown，得到 %v", deferred)
	}
	for _, path := range []string{"description", "scope", "is_deferred"} {
		if state := modsCoverageState(record, path); state != agentruntime.CoverageNotObserved {
			t.Fatalf("%s coverage = %q，期望 not_observed", path, state)
		}
	}
}

func TestIngestModsToolCallStructuredArgs(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.call", modsBody(t, "tool.call", "session-1", map[string]any{
		"server": "github", "tool": "create_issue", "agentId": "agent-1", "isReadOnly": false,
		"args": map[string]any{"token": "super-secret", "path": "/tmp/x", "n": 1},
	}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	record := records[0]
	if record.NativeEventName != "ModsToolCall" {
		t.Fatalf("事件名 = %q", record.NativeEventName)
	}
	if agentID := modsField(t, record, "agent_id"); agentID != "agent-1" {
		t.Fatalf("agent_id = %v", agentID)
	}
	if readOnly := modsField(t, record, "is_read_only"); readOnly != false {
		t.Fatalf("is_read_only = %v", readOnly)
	}
	keys, ok := modsField(t, record, "args_keys").([]any)
	if !ok {
		t.Fatalf("args_keys 形状错误: %+v", record.Fields["args_keys"])
	}
	var keyText []string
	for _, key := range keys {
		keyText = append(keyText, key.(string))
	}
	if strings.Join(keyText, ",") != "n,path,token" {
		t.Fatalf("args_keys = %+v", record.Fields["args_keys"])
	}
	if bytes, ok := record.Fields["args_bytes"].(float64); !ok || bytes <= 0 {
		t.Fatalf("args_bytes = %+v", record.Fields["args_bytes"])
	}
	encoded, err := json.Marshal(record.Fields)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "super-secret") {
		t.Fatalf("结构化字段不得包含参数原文: %s", encoded)
	}
}

func TestIngestModsTurnAgentPromptUsageFields(t *testing.T) {
	cases := []struct {
		event      string
		payload    map[string]any
		wantName   string
		wantFields map[string]any
	}{
		{
			event:      "turn.complete",
			payload:    map[string]any{"model": "claude-sonnet", "effort": "high", "agentId": "agent-1", "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}},
			wantName:   "ModsTurnComplete",
			wantFields: map[string]any{"model": "claude-sonnet", "effort": "high", "agent_id": "agent-1"},
		},
		{
			event:    "agent.spawn",
			payload:  map[string]any{"agentId": "child", "type": "Explore", "name": "scout", "model": "haiku"},
			wantName: "ModsAgentSpawn",
			wantFields: map[string]any{
				"agent_id": "child", "type": "Explore", "name": "scout", "model": "haiku",
			},
		},
		{
			event:    "prompt.submit",
			payload:  map[string]any{"prompt": "hello", "type": "user", "name": "main", "agentId": "root", "model": "sonnet"},
			wantName: "ModsPromptSubmit",
			wantFields: map[string]any{
				"prompt_chars": float64(5), "type": "user", "name": "main", "agent_id": "root", "model": "sonnet",
			},
		},
		{
			event:      "session.usage",
			payload:    map[string]any{"model": "sonnet", "effort": "high", "usage": map[string]any{"total_tokens": 100}, "agentId": "root"},
			wantName:   "ModsSessionUsage",
			wantFields: map[string]any{"model": "sonnet", "effort": "high", "agent_id": "root"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.event, func(t *testing.T) {
			a, spool := newModsTestApp(t)
			a.ingestModsEvent(tc.event, modsBody(t, tc.event, "session-1", tc.payload))
			records := readModsRecords(t, spool)
			if len(records) != 1 {
				t.Fatalf("事件数 = %d", len(records))
			}
			record := records[0]
			if record.NativeEventName != tc.wantName {
				t.Fatalf("事件名 = %q，期望 %q", record.NativeEventName, tc.wantName)
			}
			for key, want := range tc.wantFields {
				if got := modsField(t, record, key); got != want {
					t.Fatalf("%s = %#v，期望 %#v", key, got, want)
				}
			}
			if _, hasUsage := tc.payload["usage"]; hasUsage {
				if _, ok := record.Fields["usage"]; !ok {
					t.Fatalf("缺少 usage 摘要: %+v", record.Fields)
				}
			}
		})
	}
}

func TestIngestModsMissingFieldsMarkedCoverage(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("turn.complete", modsBody(t, "turn.complete", "session-1", map[string]any{
		"model": "sonnet",
	}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	for _, path := range []string{"effort", "usage", "agent_id"} {
		if state := modsCoverageState(records[0], path); state != agentruntime.CoverageNotObserved {
			t.Fatalf("%s coverage = %q，期望 not_observed", path, state)
		}
	}
}

func TestIngestModsPreservesUnknownEnvelopeFields(t *testing.T) {
	a, spool := newModsTestApp(t)
	body, err := json.Marshal(map[string]any{
		"schema":       "axivow.claudecode.mods/v1",
		"event":        "tool.call",
		"sessionId":    "session-1",
		"payload":      map[string]any{"tool": "Bash"},
		"unknownField": map[string]any{"kept": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ingestModsEvent("tool.call", body)
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	if _, ok := records[0].Fields["unknownField"]; !ok {
		t.Fatalf("未知信封字段应在脱敏后保留: %+v", records[0].Fields)
	}
	if !strings.Contains(string(records[0].Raw), "unknownField") {
		t.Fatalf("原始载荷应保留未知字段: %s", records[0].Raw)
	}
}

func TestIngestModsInvalidEnvelopeRecordsCoverage(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.call", []byte(`not-json`))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	if state := modsCoverageState(records[0], "mods_envelope"); state != agentruntime.CoverageNotCollected {
		t.Fatalf("无效信封 coverage = %q", state)
	}
	if records[0].Raw != nil {
		t.Fatalf("无法解析的原始载荷应丢弃: %s", records[0].Raw)
	}
}

func TestIngestModsUsesEnvelopeIdentity(t *testing.T) {
	a, spool := newModsTestApp(t)
	home := t.TempDir()
	a.ingestModsEvent("tool.call", modsBodyWithIdentity(t, "tool.call", "session-1",
		map[string]any{"home": home, "os_user_id": "4242"},
		map[string]any{"tool": "Bash"}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	record := records[0]
	if record.OSUserID != "4242" {
		t.Fatalf("OS 用户应取自 Mods 信封，得到 %q（守护进程 uid 为 %q）", record.OSUserID, agentruntime.OSUserID())
	}
	if want := claudecode.ClaudeInstanceID(home); record.AgentInstanceID != want {
		t.Fatalf("实例 ID = %q，期望 %q", record.AgentInstanceID, want)
	}
	if source := modsField(t, record, modsIdentitySourceField); source != modsIdentitySourceEnvelope {
		t.Fatalf("身份来源 = %v", source)
	}
	if state := modsCoverageState(record, "mods_identity"); state != "" {
		t.Fatalf("身份完整时不应记录缺口: %q", state)
	}
}

func TestIngestModsIdentityMatchesHookPath(t *testing.T) {
	a, spool := newModsTestApp(t)
	// t.TempDir 属主是当前测试用户，与 Settings Hook 进程身份一致。
	home := t.TempDir()
	a.ingestModsEvent("tool.call", modsBodyWithIdentity(t, "tool.call", "session-1",
		map[string]any{"home": home},
		map[string]any{"tool": "Bash"}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	record := records[0]
	// Hook 路径用 adapter.InstanceID(home) 计算实例 ID；两条路径必须一致。
	if want := claudecode.ClaudeInstanceID(home); record.AgentInstanceID != want {
		t.Fatalf("Hook 与 Mods 实例 ID 不一致: got %q want %q", record.AgentInstanceID, want)
	}
	if runtime.GOOS == "windows" {
		if record.OSUserID != "" {
			t.Fatalf("Windows 无法从 home 推导 SID 时不得回退守护进程 SID: %q", record.OSUserID)
		}
		if state := modsCoverageState(record, "mods_identity.os_user_id"); state != agentruntime.CoverageNotObserved {
			t.Fatalf("缺少 uid 时应记录缺口，得到 %q", state)
		}
		return
	}
	if want := agentruntime.OSUserID(); record.OSUserID != want {
		t.Fatalf("Hook 与 Mods OS 用户不一致: got %q want %q", record.OSUserID, want)
	}
}

func TestIngestModsLegacyEnvelopeUsesDaemonIdentityWithGap(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.call", modsBody(t, "tool.call", "session-1", map[string]any{"tool": "Bash"}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	record := records[0]
	if want := agentruntime.OSUserID(); record.OSUserID != want {
		t.Fatalf("旧版信封应保持守护进程 uid %q，得到 %q", want, record.OSUserID)
	}
	daemonHome, _ := os.UserHomeDir()
	if want := claudecode.ClaudeInstanceID(daemonHome); record.AgentInstanceID != want {
		t.Fatalf("旧版信封应保持守护进程实例 %q，得到 %q", want, record.AgentInstanceID)
	}
	if source := modsField(t, record, modsIdentitySourceField); source != modsIdentitySourceLegacy {
		t.Fatalf("旧版信封必须标记 legacy，得到 %v", source)
	}
	if state := modsCoverageState(record, "mods_identity"); state != agentruntime.CoverageNotCollected {
		t.Fatalf("旧版信封应记录身份缺口，得到 %q", state)
	}
}

func TestIngestModsMissingIdentityDoesNotUseDaemonIdentity(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.call", modsBodyWithIdentity(t, "tool.call", "session-1",
		map[string]any{"home": nil, "os_user_id": nil},
		map[string]any{"tool": "Bash"}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	record := records[0]
	if record.OSUserID != "" {
		t.Fatalf("插件未观察到 uid 时不得回退守护进程 uid: %q", record.OSUserID)
	}
	if record.AgentInstanceID != "" {
		t.Fatalf("缺少 home 时不得回退守护进程实例 ID: %q", record.AgentInstanceID)
	}
	if source := modsField(t, record, modsIdentitySourceField); source != modsIdentitySourceEnvelope {
		t.Fatalf("显式 identity 块应按 envelope 来源处理，得到 %v", source)
	}
	if state := modsCoverageState(record, "mods_identity.home"); state != agentruntime.CoverageNotObserved {
		t.Fatalf("缺少 home 的 coverage = %q，期望 not_observed", state)
	}
	if state := modsCoverageState(record, "mods_identity.os_user_id"); state != agentruntime.CoverageNotCollected {
		t.Fatalf("无法推导 uid 的 coverage = %q，期望 not_collected", state)
	}
}

func TestIngestModsInvalidIdentityRecordsGap(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("tool.call", modsBodyWithIdentity(t, "tool.call", "session-1",
		map[string]any{"home": "relative/home", "os_user_id": "501 root"},
		map[string]any{"tool": "Bash"}))
	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	record := records[0]
	if record.OSUserID != "" || record.AgentInstanceID != "" {
		t.Fatalf("非法身份不得进入事件记录: uid=%q instance=%q", record.OSUserID, record.AgentInstanceID)
	}
	if state := modsCoverageState(record, "mods_identity.home"); state != agentruntime.CoverageUnknown {
		t.Fatalf("非法 home 的 coverage = %q，期望 unknown", state)
	}
	if state := modsCoverageState(record, "mods_identity.os_user_id"); state != agentruntime.CoverageUnknown {
		t.Fatalf("非法 os_user_id 的 coverage = %q，期望 unknown", state)
	}
}

func TestIngestModsAgentSpawnDelegationFinding(t *testing.T) {
	a, spool := newModsTestApp(t)
	spawn := func(child string, parent any) {
		payload := map[string]any{"agentId": child, "type": "Explore", "name": child}
		if parent != nil {
			payload["parent"] = parent
		}
		a.ingestModsEvent("agent.spawn", modsBody(t, "agent.spawn", "session-deleg", payload))
	}
	spawn("a", "root")
	spawn("b", "a")
	spawn("c", "b")
	spawn("d", map[string]any{"agentId": "c"})

	records := readModsRecords(t, spool)
	if len(records) != 4 {
		t.Fatalf("事件数 = %d", len(records))
	}
	last := records[3]
	if last.NativeEventName != "ModsAgentSpawn" {
		t.Fatalf("事件名 = %q", last.NativeEventName)
	}
	findings, ok := last.Fields["findings"].([]any)
	if !ok || len(findings) == 0 {
		t.Fatalf("深度 4 应产生 finding: %+v", last.Fields)
	}
	finding, ok := findings[0].(map[string]any)
	if !ok || finding["rule_id"] != rulepack.RuleSessionDelegation {
		t.Fatalf("finding = %+v", findings[0])
	}
	if finding["enforcement"] != "observation_only" {
		t.Fatalf("Mods 事件只应观察: %+v", finding)
	}
	// 父关系只进入会话状态，不改变事件记录 schema。
	if _, ok := last.Fields["parent_agent_id"]; ok {
		t.Fatalf("parent_agent_id 不应写入事件字段: %+v", last.Fields)
	}
}
