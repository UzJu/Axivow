// Synthetic end-to-end tests for the Kilo Code hook path: plugin envelope →
// loopback helper → product adapter → DLP/decision → spool.
//
// These tests prove the in-process wiring and the decision/spool contract with
// synthetic fixtures. They are NOT real Kilo CLI/VS Code acceptance: the
// controller runs the real-machine acceptance on the VM separately.
package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/helper"
	agentintegration "github.com/UzJu/Axivow/agent/internal/integration"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	kiloE2ECapability = "kilo-e2e-cap"
	kiloE2EProduct    = adapter.ProductID("kilocode")

	eventCoverageGapName    = "AxivowCoverageGap"
	eventPolicyDecisionName = "AxivowPolicyDecision"
)

// kiloEnv is one running helper plus the temp policy/spool/home paths it uses.
type kiloEnv struct {
	srv        *helper.Server
	policyPath string
	spoolPath  string
	home       string
}

func newKiloEnv(t *testing.T) *kiloEnv {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("Kilo Windows 插件路径未验证；真实 Kilo 测试需在专用 Windows VM 上进行")
	}
	dir := t.TempDir()
	env := &kiloEnv{
		policyPath: filepath.Join(dir, "policy.json"),
		spoolPath:  filepath.Join(dir, "events.jsonl"),
		home:       filepath.Join(dir, "home"),
	}
	if err := os.MkdirAll(env.home, 0o700); err != nil {
		t.Fatalf("创建测试 home: %v", err)
	}
	srv, err := helper.Start(helper.Options{
		Addr:       "127.0.0.1:0",
		Capability: kiloE2ECapability,
		PolicyPath: env.policyPath,
		SpoolPath:  env.spoolPath,
		Home:       env.home,
		Adapters: map[adapter.ProductID]agentintegration.Adapter{
			kiloE2EProduct: agentintegration.NewKiloCode(),
		},
	})
	if err != nil {
		t.Fatalf("启动 helper: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	env.srv = srv
	return env
}

func (e *kiloEnv) writePolicy(t *testing.T, policy agentruntime.Policy) {
	t.Helper()
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatalf("编码策略: %v", err)
	}
	if err := os.WriteFile(e.policyPath, data, 0o600); err != nil {
		t.Fatalf("写入策略: %v", err)
	}
}

// post sends one fixture to /v1/hook/kilocode, matching the plugin's post path.
func (e *kiloEnv) post(t *testing.T, fixture string) (int, string) {
	t.Helper()
	body := mustReadKiloFixture(t, fixture)
	req, err := http.NewRequest(http.MethodPost, e.srv.URL()+"/v1/hook/kilocode", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("构造请求: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-axivow-capability", kiloE2ECapability)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", fixture, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应: %v", err)
	}
	return resp.StatusCode, string(data)
}

func (e *kiloEnv) records(t *testing.T) []agentruntime.EventRecord {
	t.Helper()
	records, _, err := agentruntime.ReadEventRecords(e.spoolPath, 0)
	if err != nil {
		t.Fatalf("读取 spool: %v", err)
	}
	return records
}

func mustReadKiloFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(kiloFixtureDir(t), name))
	if err != nil {
		t.Fatalf("读取夹具 %s: %v", name, err)
	}
	return data
}

// kiloFixtureDir resolves the adapter fixtures relative to the repository root
// so the test does not depend on the current working directory layout.
func kiloFixtureDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := goruntime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试源文件")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	return filepath.Join(repoRoot, "agent", "internal", "adapter", "kilocode", "testdata", "events")
}

func decodeKiloDecision(t *testing.T, body string) map[string]any {
	t.Helper()
	if strings.TrimSpace(body) == "" {
		t.Fatal("期望决策 JSON，响应为空")
	}
	var decision map[string]any
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&decision); err != nil {
		t.Fatalf("解析决策 JSON: %v（响应 %q）", err, body)
	}
	return decision
}

func findRecordByName(records []agentruntime.EventRecord, name string) (agentruntime.EventRecord, bool) {
	for _, record := range records {
		if record.NativeEventName == name {
			return record, true
		}
	}
	return agentruntime.EventRecord{}, false
}

func findCoverageGap(t *testing.T, records []agentruntime.EventRecord, reason string) agentruntime.EventRecord {
	t.Helper()
	for _, record := range records {
		if record.NativeEventName == eventCoverageGapName && record.Fields["reason"] == reason {
			return record
		}
	}
	t.Fatalf("spool 中没有 reason=%s 的覆盖缺口: %+v", reason, records)
	return agentruntime.EventRecord{}
}

func findPolicyDecision(t *testing.T, records []agentruntime.EventRecord, ruleID string) agentruntime.EventRecord {
	t.Helper()
	for _, record := range records {
		if record.NativeEventName != eventPolicyDecisionName {
			continue
		}
		if record.Fields["rule_id"] == ruleID {
			return record
		}
	}
	t.Fatalf("spool 中没有 rule_id=%s 的策略决定: %+v", ruleID, records)
	return agentruntime.EventRecord{}
}

// kiloTokenDetector covers the synthetic sk-test-FAKE-* values so the DLP path
// is exercised without relying on the builtin credential patterns.
func kiloTokenDetector() []agentruntime.DetectorSpec {
	return []agentruntime.DetectorSpec{{
		Category: "test.kilotoken",
		Name:     "Kilo 测试 token",
		Pattern:  `sk-test-FAKE-[A-Z]+-[0-9]+`,
	}}
}

// kiloSecretDetector covers the AXIVOW-TEST-SECRET-* value used by the tool
// fixtures.
func kiloSecretDetector() []agentruntime.DetectorSpec {
	return []agentruntime.DetectorSpec{{
		Category: "test.kilosecret",
		Name:     "Kilo 测试 secret",
		Pattern:  `AXIVOW-TEST-SECRET-[A-Z]+`,
	}}
}

func kiloObservePolicy() agentruntime.Policy {
	detectors := append(kiloTokenDetector(), kiloSecretDetector()...)
	return agentruntime.Policy{
		Version:   "kilo-e2e-observe",
		Mode:      agentruntime.ModeObserve,
		Products:  []string{"kilocode"},
		Detectors: detectors,
	}
}

func kiloDenyPolicy() agentruntime.Policy {
	return agentruntime.Policy{
		Version:   "kilo-e2e-deny",
		Mode:      agentruntime.ModeBlock,
		Products:  []string{"kilocode"},
		Detectors: kiloSecretDetector(),
		Rules: []agentruntime.Rule{{
			ID:       "kilo-e2e-deny",
			Priority: 100,
			Event:    "tool.execute.before",
			Field:    "tool_input",
			Detector: "test.kilosecret",
			Action:   agentruntime.ActionDeny,
		}},
	}
}

func kiloRedactAfterPolicy() agentruntime.Policy {
	return agentruntime.Policy{
		Version:   "kilo-e2e-redact-after",
		Mode:      agentruntime.ModeBlock,
		Products:  []string{"kilocode"},
		Detectors: kiloSecretDetector(),
		Rules: []agentruntime.Rule{{
			ID:          "kilo-e2e-redact",
			Priority:    100,
			Event:       "tool.execute.after",
			Field:       "tool_response",
			Detector:    "test.kilosecret",
			Action:      agentruntime.ActionRedact,
			Replacement: "[REDACTED]",
		}},
	}
}

// kiloRedactChatPolicy targets a non-redactable event: chat.message is observed
// only, so the helper must not return a rewrite payload. The custom token
// detector is included so the rule can match the synthetic prompt token.
func kiloRedactChatPolicy() agentruntime.Policy {
	return agentruntime.Policy{
		Version:   "kilo-e2e-redact-chat",
		Mode:      agentruntime.ModeBlock,
		Products:  []string{"kilocode"},
		Detectors: kiloTokenDetector(),
		Rules: []agentruntime.Rule{{
			ID:          "kilo-e2e-chat",
			Priority:    100,
			Event:       "chat.message",
			Field:       "prompt",
			Detector:    "test.kilotoken",
			Action:      agentruntime.ActionRedact,
			Replacement: "[REDACTED]",
		}},
	}
}

func TestKiloHookEndToEndAllowWritesSpool(t *testing.T) {
	env := newKiloEnv(t)
	env.writePolicy(t, kiloObservePolicy())

	status, body := env.post(t, "tool_before.json")
	if status != http.StatusOK {
		t.Fatalf("status = %d，响应 %s", status, body)
	}
	decision := decodeKiloDecision(t, body)
	if decision["decision"] != "allow" {
		t.Fatalf("decision = %v", decision)
	}
	if decision["args"] != nil || decision["output"] != nil {
		t.Fatalf("allow 决策的 args/output 必须为 null: %v", decision)
	}

	records := env.records(t)
	if _, ok := findRecordByName(records, "tool.execute.before"); !ok {
		t.Fatalf("spool 缺少 tool.execute.before: %+v", records)
	}
	spool, err := os.ReadFile(env.spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(spool), "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("spool 泄漏 secret: %s", spool)
	}
}

func TestKiloHookEndToEndDenyPolicy(t *testing.T) {
	env := newKiloEnv(t)
	env.writePolicy(t, kiloDenyPolicy())

	status, body := env.post(t, "tool_before.json")
	if status != http.StatusOK {
		t.Fatalf("status = %d，响应 %s", status, body)
	}
	decision := decodeKiloDecision(t, body)
	if decision["decision"] != "deny" {
		t.Fatalf("decision = %v", decision)
	}
	if decision["rule_id"] != "kilo-e2e-deny" {
		t.Fatalf("rule_id = %v", decision["rule_id"])
	}
	if reason, _ := decision["reason"].(string); strings.Contains(reason, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("reason 不得包含命中 secret: %q", reason)
	}

	policyDecision := findPolicyDecision(t, env.records(t), "kilo-e2e-deny")
	if policyDecision.Fields["action"] != "denied" {
		t.Fatalf("action = %v", policyDecision.Fields["action"])
	}
	if policyDecision.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("execution_status = %v，Kilo 不得声称 enforced", policyDecision.Fields["execution_status"])
	}
	spool, err := os.ReadFile(env.spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(spool), "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("spool 泄漏 secret: %s", spool)
	}
}

func TestKiloHookEndToEndRedactOnlyForRedactableEvents(t *testing.T) {
	env := newKiloEnv(t)

	env.writePolicy(t, kiloRedactAfterPolicy())
	status, body := env.post(t, "tool_after.json")
	if status != http.StatusOK {
		t.Fatalf("status = %d，响应 %s", status, body)
	}
	decision := decodeKiloDecision(t, body)
	if decision["decision"] != "redact" {
		t.Fatalf("decision = %v", decision)
	}
	output, ok := decision["output"].(map[string]any)
	if !ok {
		t.Fatalf("redact 决策必须返回完整 output: %v", decision["output"])
	}
	text, _ := output["output"].(string)
	if !strings.Contains(text, "[REDACTED]") {
		t.Fatalf("output 未应用替换: %v", output)
	}
	for _, leaked := range []string{"AXIVOW-TEST-SECRET-ALPHA", "hunter2-example"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("响应泄漏 %s: %s", leaked, body)
		}
	}
	if execStatus := findPolicyDecision(t, env.records(t), "kilo-e2e-redact").Fields["execution_status"]; execStatus != "emitted_redact" {
		t.Fatalf("execution_status = %v", execStatus)
	}

	// chat.message 不可改写：策略即使命中 redact，也只能记录 would_redact，
	// 响应不得包含改写载荷。
	env.writePolicy(t, kiloRedactChatPolicy())
	status, body = env.post(t, "chat_message.json")
	if status != http.StatusOK {
		t.Fatalf("chat.message status = %d，响应 %s", status, body)
	}
	if strings.TrimSpace(body) != "" {
		t.Fatalf("不可改写事件不得返回决策载荷: %q", body)
	}
	policyDecision := findPolicyDecision(t, env.records(t), "kilo-e2e-chat")
	if policyDecision.Fields["action"] != "would_redact" || policyDecision.Fields["execution_status"] != "not_applied" {
		t.Fatalf("未执行的改写不得标记已生效: %v", policyDecision.Fields)
	}
}

func TestKiloHookEndToEndMalformedWritesCoverageGap(t *testing.T) {
	env := newKiloEnv(t)
	env.writePolicy(t, kiloObservePolicy())

	status, body := env.post(t, "malformed.json")
	if status != http.StatusOK {
		t.Fatalf("malformed status = %d，响应 %s", status, body)
	}
	if strings.TrimSpace(body) != "" {
		t.Fatalf("非法 JSON 不得产生决策: %q", body)
	}
	findCoverageGap(t, env.records(t), "unparseable_hook_input")
}

// TestKiloHookOversizeRejectedBeforeAdapter pins the real transport boundary:
// helper and CLI both reject inputs larger than 1 MiB before the adapter runs,
// so the production path produces 413 / non-zero exit and no spool record. The
// adapter-direct oversize coverage gap is covered by the adapter unit tests;
// the plugin also rejects payloads above 240 KiB (Task 6+7).
func TestKiloHookOversizeRejectedBeforeAdapter(t *testing.T) {
	env := newKiloEnv(t)
	env.writePolicy(t, kiloObservePolicy())

	before := len(env.records(t))
	status, body := env.post(t, "oversize.json")
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize status = %d，期望 413", status)
	}
	if strings.TrimSpace(body) != "" {
		t.Fatalf("超限输入不得产生决策: %q", body)
	}
	if after := len(env.records(t)); after != before {
		t.Fatalf("helper 应在读取阶段拒绝超限请求，spool 记录数 before=%d after=%d", before, after)
	}
}

func TestKiloSpoolHasNoSensitiveBodies(t *testing.T) {
	env := newKiloEnv(t)
	env.writePolicy(t, kiloObservePolicy())
	for _, fixture := range []string{
		"chat_message.json",
		"event_session_error.json",
		"event_permission_asked.json",
		"event_command_executed.json",
	} {
		if status, body := env.post(t, fixture); status != http.StatusOK {
			t.Fatalf("%s status = %d，响应 %s", fixture, status, body)
		}
	}

	records := env.records(t)
	chat, ok := findRecordByName(records, "chat.message")
	if !ok {
		t.Fatal("spool 缺少 chat.message")
	}
	if _, ok := chat.Fields["attachments"]; !ok {
		t.Fatal("附件摘要未记录，敏感内容断言无效")
	}
	permission, ok := findRecordByName(records, "event.permission.asked")
	if !ok {
		t.Fatal("spool 缺少 event.permission.asked")
	}
	if _, ok := permission.Fields["permission_patterns"]; !ok {
		t.Fatal("permission_patterns 未记录，敏感内容断言无效")
	}

	data, err := os.ReadFile(env.spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{
		// 附件正文 / data URL / 文件名
		"data:image/png",
		"QUJDREVGR0hJSktMTU5PUA==",
		"screenshot.png",
		// 会话正文、provider key、错误响应体、MCP input、命令原文
		"sk-test-FAKE-CHAT-000000000000",
		"sk-test-FAKE-ERROR-000000000000",
		"sk-test-FAKE-MCP-000000000000",
		"sk-test-FAKE-CMD-000000000000",
		"mcpInput",
		`"commands"`,
		"authorization",
	} {
		if strings.Contains(string(data), marker) {
			t.Fatalf("spool 泄漏 %q: %s", marker, data)
		}
	}
}
