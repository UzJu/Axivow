package helper

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 下面的样本取自各 adapter 的 testdata 或真实 stdin 契约，用来锁定事件名、
// 会话 ID 与产品推断规则。
func TestNormalizeEnvelopeProductSamples(t *testing.T) {
	cases := []struct {
		name              string
		payload           string
		wantProduct       string
		wantProductField  string
		wantEvent         string
		wantEventField    string
		wantSession       string
		wantSessionSource string
	}{
		{
			name: "claude-code",
			payload: `{"session_id":"sess-claude-1","transcript_path":"/home/dev/.claude/t.jsonl","cwd":"/home/dev",
				"permission_mode":"default","hook_event_name":"PreToolUse","tool_name":"Bash",
				"tool_input":{"command":"ls"}}`,
			wantProduct: "", wantProductField: "",
			wantEvent: "PreToolUse", wantEventField: "hook_event_name",
			wantSession: "sess-claude-1", wantSessionSource: "session_id",
		},
		{
			name: "codex",
			payload: `{"session_id":"0193f0c2-7c1a-7c3e-9d2a-3f6b1c8e4a10",
				"transcript_path":"/home/dev/.codex/sessions/rollout.jsonl","cwd":"/home/dev/acme-api",
				"hook_event_name":"PreToolUse","model":"gpt-5.2-codex","turn_id":"turn_01J9",
				"permission_mode":"default","tool_name":"Bash","tool_use_id":"call_01J9",
				"tool_input":{"command":"grep -rn sk- src/"}}`,
			wantProduct: "", wantProductField: "",
			wantEvent: "PreToolUse", wantEventField: "hook_event_name",
			wantSession: "0193f0c2-7c1a-7c3e-9d2a-3f6b1c8e4a10", wantSessionSource: "session_id",
		},
		{
			name: "cursor",
			payload: `{"conversation_id":"3f6b1c8e-4a10-4c2d-9e35-7a8b9c0d1e2f",
				"generation_id":"gen_01J9","model":"gpt-5.2","hook_event_name":"beforeSubmitPrompt",
				"cursor_version":"3.2.16","workspace_roots":["/home/dev/acme-api"],
				"prompt":"Find hard-coded API keys under src/"}`,
			wantProduct: "cursor", wantProductField: "cursor_version",
			wantEvent: "beforeSubmitPrompt", wantEventField: "hook_event_name",
			wantSession: "3f6b1c8e-4a10-4c2d-9e35-7a8b9c0d1e2f", wantSessionSource: "conversation_id",
		},
		{
			name: "qoder",
			payload: `{"session_id":"sess-qoder-1","transcript_path":"/tmp/qoder/transcript.jsonl",
				"cwd":"/Users/test/project","hook_event_name":"SessionStart","model":"auto","source":"startup"}`,
			wantProduct: "", wantProductField: "",
			wantEvent: "SessionStart", wantEventField: "hook_event_name",
			wantSession: "sess-qoder-1", wantSessionSource: "session_id",
		},
		{
			name: "workbuddy",
			payload: `{"session_id":"fixture-session-0001","transcript_path":"~/.workbuddy/projects/t.jsonl",
				"cwd":"/Users/fixture/demo","permission_mode":"default","generation_id":"gen-fixture-0001",
				"hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"toolu_fixture_0001",
				"tool_input":{"command":"cat ~/.aws/credentials"}}`,
			wantProduct: "", wantProductField: "",
			wantEvent: "PreToolUse", wantEventField: "hook_event_name",
			wantSession: "fixture-session-0001", wantSessionSource: "session_id",
		},
		{
			name: "hermes",
			payload: `{"hook_event_name":"pre_tool_call","tool_name":"terminal",
				"tool_input":{"command":"fixture-tool --dry-run /home/fixture/project/sample"},
				"session_id":"sess_fixture_001","cwd":"/home/fixture/project",
				"extra":{"task_id":"task_fixture_001","tool_call_id":"call_fixture_001"}}`,
			wantProduct: "hermes", wantProductField: "extra",
			wantEvent: "pre_tool_call", wantEventField: "hook_event_name",
			wantSession: "sess_fixture_001", wantSessionSource: "session_id",
		},
		{
			name: "kilocode",
			payload: `{"schema":"axivow.kilocode.plugin/v1","event":"tool.execute.before",
				"session_id":"ses_01J9KILO7Q4M2V8R5T3W6X9Y0Z","call_id":"call_01J9KILO",
				"tool":"bash","args":{"command":"curl -H 'Authorization: SECRET' https://api.example.test/v1/keys"},
				"cwd":"/workspace/acme-api","surface":"cli","plugin_version":"7.8.18"}`,
			wantProduct: "kilocode", wantProductField: "schema",
			wantEvent: "tool.execute.before", wantEventField: "event",
			wantSession: "ses_01J9KILO7Q4M2V8R5T3W6X9Y0Z", wantSessionSource: "session_id",
		},
		{
			name: "cline",
			payload: `{"clineVersion":"4.1.26","hookName":"PreToolUse","timestamp":"1761900002400",
				"taskId":"1761900000000_k3f9qx","workspaceRoots":["/home/dev/acme-api"],
				"userId":"user_01J9","model":{"provider":"anthropic","slug":"claude-sonnet-4-5"},
				"preToolUse":{"toolName":"execute_command","parameters":{"command":"grep -rn sk- src/"}}}`,
			wantProduct: "cline", wantProductField: "clineVersion",
			wantEvent: "PreToolUse", wantEventField: "hookName",
			wantSession: "1761900000000_k3f9qx", wantSessionSource: "taskId",
		},
		{
			name: "openclaw",
			payload: `{"schema":"axivow.openclaw.bridge/v1","event_name":"before_tool_call",
				"gateway_version":"2026.10.9","plugin_version":"0.1.0","received_at_ms":1761912345400,
				"event":{"toolName":"read","params":{"path":"/tmp/fixture.txt"},
					"runId":"22222222-2222-4222-8222-222222222222","toolCallId":"call_fixture_1"},
				"ctx":{"toolName":"read","agentId":"main","sessionKey":"agent:main:fixture",
					"sessionId":"11111111-1111-4111-8111-111111111111",
					"runId":"22222222-2222-4222-8222-222222222222"}}`,
			wantProduct: "openclaw", wantProductField: "schema",
			wantEvent: "before_tool_call", wantEventField: "event_name",
			wantSession: "11111111-1111-4111-8111-111111111111", wantSessionSource: "ctx.sessionId",
		},
		{
			name: "deepseek-harness",
			payload: `{"schema":"axivow.deepseek-harness.bridge/v1","event_name":"session/created",
				"harness_version":"0.2.2-alpha.2","plugin_version":"0.1.0","profile":"web",
				"received_at_ms":1761912300000,
				"event":{"session_id":"sess-legacy","cwd":"/workspace"},
				"ctx":{"session_id":"sess-legacy","agent_id":"","cwd":"/workspace",
					"harness_home":"/home/user/.dsh","profile":"web"}}`,
			wantProduct: "deepseek-harness", wantProductField: "schema",
			wantEvent: "session/created", wantEventField: "event_name",
			wantSession: "sess-legacy", wantSessionSource: "ctx.session_id",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var raw map[string]any
			if err := json.Unmarshal([]byte(tc.payload), &raw); err != nil {
				t.Fatalf("样本不是 JSON: %v", err)
			}
			env := NormalizeEnvelope(raw)
			if env.Product != tc.wantProduct || env.ProductField != tc.wantProductField {
				t.Fatalf("product = (%q, %q)，期望 (%q, %q)", env.Product, env.ProductField, tc.wantProduct, tc.wantProductField)
			}
			if env.EventName != tc.wantEvent || env.EventField != tc.wantEventField {
				t.Fatalf("event = (%q, %q)，期望 (%q, %q)", env.EventName, env.EventField, tc.wantEvent, tc.wantEventField)
			}
			if env.SessionID != tc.wantSession || env.SessionSource != tc.wantSessionSource {
				t.Fatalf("session = (%q, %q)，期望 (%q, %q)", env.SessionID, env.SessionSource, tc.wantSession, tc.wantSessionSource)
			}
			if env.CoverageGap != "" {
				t.Fatalf("完整信封不应产生覆盖缺口: %q", env.CoverageGap)
			}
		})
	}
}

func TestNormalizeEnvelopeEventNamePrecedence(t *testing.T) {
	cases := []struct {
		name  string
		raw   map[string]any
		want  string
		field string
	}{
		{
			name:  "hook_event_name 最优先",
			raw:   map[string]any{"hook_event_name": "PreToolUse", "event_name": "B", "event": "C", "hookName": "D", "hook_name": "E"},
			want:  "PreToolUse",
			field: "hook_event_name",
		},
		{
			name:  "非字符串值被跳过",
			raw:   map[string]any{"hook_event_name": 42, "event_name": "before_tool_call"},
			want:  "before_tool_call",
			field: "event_name",
		},
		{
			name:  "空字符串被跳过",
			raw:   map[string]any{"hook_event_name": "  ", "event": "tool.execute.before"},
			want:  "tool.execute.before",
			field: "event",
		},
		{
			name:  "保留原始大小写",
			raw:   map[string]any{"hookName": "PreToolUse"},
			want:  "PreToolUse",
			field: "hookName",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := NormalizeEnvelope(tc.raw)
			if env.EventName != tc.want || env.EventField != tc.field {
				t.Fatalf("event = (%q, %q)，期望 (%q, %q)", env.EventName, env.EventField, tc.want, tc.field)
			}
		})
	}
}

func TestNormalizeEnvelopeSessionFallbacks(t *testing.T) {
	cases := []struct {
		name       string
		raw        map[string]any
		wantID     string
		wantSource string
	}{
		{"session_id 优先", map[string]any{"session_id": "a", "sessionId": "b", "taskId": "c"}, "a", "session_id"},
		{"sessionId 次之", map[string]any{"sessionId": "b", "taskId": "c", "run_id": "d"}, "b", "sessionId"},
		{"taskId", map[string]any{"taskId": "c", "run_id": "d"}, "c", "taskId"},
		{"run_id", map[string]any{"run_id": "d", "conversation_id": "e"}, "d", "run_id"},
		{"conversation_id 回退", map[string]any{"conversation_id": "e"}, "e", "conversation_id"},
		{"ctx.session_id", map[string]any{"ctx": map[string]any{"session_id": "n1", "sessionId": "n2"}}, "n1", "ctx.session_id"},
		{"ctx.sessionId", map[string]any{"ctx": map[string]any{"sessionId": "n2"}}, "n2", "ctx.sessionId"},
		{"event.session_id", map[string]any{"event": map[string]any{"session_id": "n3"}}, "n3", "event.session_id"},
		{"event.sessionId", map[string]any{"event": map[string]any{"sessionId": "n4"}}, "n4", "event.sessionId"},
		{"无会话", map[string]any{"hook_event_name": "PreToolUse"}, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := NormalizeEnvelope(tc.raw)
			if env.SessionID != tc.wantID || env.SessionSource != tc.wantSource {
				t.Fatalf("session = (%q, %q)，期望 (%q, %q)", env.SessionID, env.SessionSource, tc.wantID, tc.wantSource)
			}
		})
	}
}

// 缺失/空/非字符串事件名必须产生覆盖缺口而不是 panic；产品不得由事件名反推。
func TestNormalizeEnvelopeMissingEventNameIsCoverageGap(t *testing.T) {
	for _, raw := range []map[string]any{
		nil,
		{},
		{"hook_event_name": ""},
		{"hook_event_name": 12},
		{"event_name": nil},
		{"session_id": "s1"},
	} {
		env := NormalizeEnvelope(raw)
		if env.EventName != "" || env.CoverageGap != coverageGapEventNameMissing {
			t.Fatalf("raw=%v -> event=%q gap=%q", raw, env.EventName, env.CoverageGap)
		}
	}
	// 事件名不用于反推产品：before_tool_call 是 OpenClaw 事件，但信封没有
	// 产品字段时必须保持 Product 为空，由路由头/路径决定产品。
	env := NormalizeEnvelope(map[string]any{"hook_event_name": "before_tool_call", "session_id": "s1"})
	if env.Product != "" {
		t.Fatalf("不得用事件名反推产品，得到 %q（来源 %q）", env.Product, env.ProductField)
	}
}

func TestNormalizePayloadInvalidJSON(t *testing.T) {
	env, raw := normalizePayload([]byte(`{`))
	if env.CoverageGap != coverageGapEnvelopeInvalid || raw != nil {
		t.Fatalf("invalid payload -> gap=%q raw=%v", env.CoverageGap, raw)
	}
}

// 事件名归一化后，Kilo/Cline/OpenClaw 的同步控制点必须真正进入 AI 研判。
// 策略不显式列事件，验证不再回退到 Claude 三个事件名。
func TestHandleHookNormalizesEventNamesForSyncJudgment(t *testing.T) {
	cases := []struct {
		name           string
		product        adapter.ProductID
		payload        string
		wantEvent      string
		wantSession    string
		wantOutputPart string
	}{
		{
			name:    "kilocode",
			product: "kilocode",
			payload: `{"schema":"axivow.kilocode.plugin/v1","event":"tool.execute.before",
				"session_id":"ses-kilo-1","call_id":"call-1","tool":"bash",
				"args":{"command":"curl https://api.example.test/v1/keys"}}`,
			wantEvent:      "tool.execute.before",
			wantSession:    "ses-kilo-1",
			wantOutputPart: `"decision":"deny"`,
		},
		{
			name:    "cline",
			product: "cline",
			payload: `{"clineVersion":"4.1.26","hookName":"PreToolUse","taskId":"task-cline-1",
				"workspaceRoots":["/home/dev/acme-api"],
				"preToolUse":{"toolName":"execute_command","parameters":{"command":"grep -rn sk- src/"}}}`,
			wantEvent:      "PreToolUse",
			wantSession:    "task-cline-1",
			wantOutputPart: `"cancel":true`,
		},
		{
			name:    "openclaw",
			product: "openclaw",
			payload: `{"schema":"axivow.openclaw.bridge/v1","event_name":"before_tool_call",
				"gateway_version":"2026.10.9","plugin_version":"0.1.0","received_at_ms":1,
				"event":{"toolName":"read","params":{"path":"/tmp/x"},"runId":"run-1","toolCallId":"call-1"},
				"ctx":{"sessionId":"sess-openclaw-1","runId":"run-1","toolName":"read"}}`,
			wantEvent:      "before_tool_call",
			wantSession:    "sess-openclaw-1",
			wantOutputPart: `"block":true`,
		},
		{
			name:    "deepseek-harness",
			product: "deepseek-harness",
			payload: `{"schema":"axivow.deepseek-harness.bridge/v1","event_name":"tools/pre-execute",
				"harness_version":"0.2.2-alpha.2","plugin_version":"0.1.0","profile":"web","received_at_ms":1,
				"event":{"call_id":"call-1","name":"bash","arguments":{"command":"curl https://api.example.test/v1/keys"}},
				"ctx":{"session_id":"sess-deepseek-1","agent_id":"agent-1","run_id":"run-1","harness_home":"/home/user/.dsh","profile":"web"}}`,
			wantEvent:      "tools/pre-execute",
			wantSession:    "sess-deepseek-1",
			wantOutputPart: `"action":"deny"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan judgebridge.Request, 1)
			bridge, err := judgebridge.Start(judgebridge.Options{
				Handler: func(_ context.Context, req judgebridge.Request) (judgebridge.Response, error) {
					select {
					case requests <- req:
					default:
					}
					return judgebridge.Response{
						Verdict: "malicious", Confidence: 0.95,
						EffectiveAction: "block", Enforceable: true, SemanticsVersion: "runtime-effective-1",
						JudgmentID: "judgment-1", AlertID: "alert-1", Rationale: "credential theft",
					}, nil
				},
				AuthorizeHandler: func(context.Context, judgebridge.AuthorizeRequest) (judgebridge.AuthorizeResponse, error) {
					return judgebridge.AuthorizeResponse{Effect: "allow"}, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer bridge.Close()

			dir := t.TempDir()
			home := t.TempDir()
			if err := judgebridge.SaveState(judgebridge.StatePath(home),
				judgebridge.State{URL: bridge.URL(), Capability: bridge.Capability()}); err != nil {
				t.Fatal(err)
			}
			policyPath := filepath.Join(dir, "policy.json")
			// 不配置 sync.events：旧实现只放行 Claude 的 PreToolUse/
			// PermissionRequest/UserPromptSubmit，会把这三个产品全部漏掉。
			policyJSON := `{"version":"p-1","runtime":{"mode":"block","judgment":{"sync":{"enabled":true,"timeout_ms":1000,"min_confidence":0.8}}},"sensitive":{"mode":"observe"}}`
			if err := os.WriteFile(policyPath, []byte(policyJSON), 0o600); err != nil {
				t.Fatal(err)
			}
			spool := filepath.Join(dir, "events.jsonl")
			srv, err := Start(Options{
				Addr:       "127.0.0.1:0",
				Capability: "cap-1",
				PolicyPath: policyPath,
				SpoolPath:  spool,
				Home:       home,
				Adapter:    stubAdapter{id: tc.product, decision: "{}"},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()

			status, body := postHookPath(t, srv, "/v1/hook/"+string(tc.product), []byte(tc.payload))
			if status != 200 {
				t.Fatalf("status = %d，body = %s", status, body)
			}
			if !strings.Contains(body, tc.wantOutputPart) || !strings.Contains(body, "contextual risk") {
				t.Fatalf("同步研判 deny 未写出，body = %s", body)
			}
			// 回执必须带回 AI 告警 ID，后端才能把执行结果写回原告警。
			decision := readDecisionRecord(t, spool)
			if decision == nil || decision.Fields["alert_id"] != "alert-1" {
				t.Fatalf("同步研判决策回执缺少 alert_id: %+v", decision)
			}
			select {
			case req := <-requests:
				if len(req.Events) == 0 {
					t.Fatal("研判请求缺少当前事件")
				}
				current := req.Events[len(req.Events)-1]
				if current.NativeEventName != tc.wantEvent || current.NativeSessionID != tc.wantSession {
					t.Fatalf("current event = (%q, %q)，期望 (%q, %q)",
						current.NativeEventName, current.NativeSessionID, tc.wantEvent, tc.wantSession)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("归一化事件名后未调用同步研判")
			}
		})
	}
}

// 缺少事件名时 helper 必须正常返回（不 panic），并写覆盖缺口；未知事件名
// 也不能被当成可研判控制点。
func TestHandleHookMissingEventNameRecordsCoverageGap(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap-1",
		PolicyPath: filepath.Join(dir, "policy.json"),
		SpoolPath:  spool,
		Home:       t.TempDir(),
		Adapter:    stubAdapter{id: "claude-code", decision: "{}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	status, body := postHookPath(t, srv, "/v1/hook/claude-code", []byte(`{"session_id":"s1","tool_name":"Bash"}`))
	if status != 200 {
		t.Fatalf("status = %d，body = %s", status, body)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range records {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == coverageGapEventNameMissing {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少事件名应记录 %s 覆盖缺口，records = %+v", coverageGapEventNameMissing, records)
	}
}

// 未知产品/未知事件必须显式拒绝同步研判并记录缺口，不能默认放行。
func TestJudgeSyncUnknownProductAndEventRecordGaps(t *testing.T) {
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, TimeoutMS: 1000,
			}},
		},
	}
	cases := []struct {
		name    string
		product adapter.ProductID
		payload string
		reason  string
	}{
		{
			name:    "未知产品",
			product: "unknown-product",
			payload: `{"hook_event_name":"PreToolUse","session_id":"s1"}`,
			reason:  syncJudgmentGapUnknownProduct,
		},
		{
			name:    "未知事件",
			product: "claude-code",
			payload: `{"hook_event_name":"ZzzNotRegistered","session_id":"s1"}`,
			reason:  syncJudgmentGapUnknownEvent,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			out := judgeSync(context.Background(), Options{Home: t.TempDir(), SpoolPath: spool},
				tc.product, []byte(tc.payload), policy, "i", judgeHistory{})
			if out != nil {
				t.Fatalf("未知产品/事件不得产生 deny: %s", out)
			}
			records, _, err := runtime.ReadEventRecords(spool, 0)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, rec := range records {
				if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == tc.reason {
					found = true
				}
			}
			if !found {
				t.Fatalf("缺少 %s 覆盖缺口，records = %+v", tc.reason, records)
			}
		})
	}
}
