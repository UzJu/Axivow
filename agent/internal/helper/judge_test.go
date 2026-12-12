package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// writeHelperSessionRiskCache writes the daemon-owned cache next to a policy
// cache path and returns that policy path. A non-positive age marks a stale
// file; a nil sessions map writes a malformed cache.
func writeHelperSessionRiskCache(t *testing.T, dir string, age time.Duration, sessions map[string]int) string {
	t.Helper()
	if sessions == nil {
		if err := os.WriteFile(filepath.Join(dir, "session-risk.json"), []byte(`{"sessions":`), 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, "policy-cache.json")
	}
	entries := map[string]any{}
	for id, score := range sessions {
		entries[id] = map[string]any{"risk_score": score, "verdict": "malicious"}
	}
	data, err := json.Marshal(map[string]any{
		"updated_at": time.Now().Add(-age).UTC().Format(time.RFC3339),
		"sessions":   entries,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session-risk.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "policy-cache.json")
}

func riskBlockPolicy(threshold float64, shadow bool) runtime.PolicyBundle {
	return runtime.PolicyBundle{
		Version: "p-risk",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
				RiskBlockThreshold: threshold, Shadow: shadow,
			}},
		},
	}
}

// 后端会话风险缓存命中时，必须在调用同步模型之前返回品牌化 deny。
func TestJudgeSyncSessionRiskCacheBlocksBeforeModel(t *testing.T) {
	var calls atomic.Int32
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			calls.Add(1)
			return judgebridge.Response{Verdict: "benign", Confidence: 0.9}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	policyPath := writeHelperSessionRiskCache(t, dir, 0, map[string]int{"s-risk": 90})
	out, _ := sessionRiskBlock(Options{Home: home, PolicyPath: policyPath, SpoolPath: filepath.Join(dir, "events.jsonl")},
		"claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`),
		riskBlockPolicy(70, false), "i")
	if !strings.Contains(string(out), "Axivow Security blocked") ||
		!strings.Contains(string(out), "session risk score exceeds threshold") {
		t.Fatalf("expected branded session-risk deny, got %q", string(out))
	}
	if calls.Load() != 0 {
		t.Fatal("命中会话风险缓存后不得调用同步模型")
	}
}

// 低于阈值时不拦截，同步研判仍按原流程执行。
func TestJudgeSyncSessionRiskCacheBelowThresholdStillJudges(t *testing.T) {
	called := make(chan struct{}, 1)
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			called <- struct{}{}
			return judgebridge.Response{Verdict: "benign", Confidence: 0.9}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	policyPath := writeHelperSessionRiskCache(t, dir, 0, map[string]int{"s-risk": 40})
	if out, _ := sessionRiskBlock(Options{Home: home, PolicyPath: policyPath, SpoolPath: filepath.Join(dir, "events.jsonl")},
		"claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`),
		riskBlockPolicy(70, false), "i"); out != nil {
		t.Fatalf("低于阈值不得拦截: %q", string(out))
	}
	_ = judgeSync(context.Background(), Options{Home: home, PolicyPath: policyPath, SpoolPath: filepath.Join(dir, "events.jsonl")},
		"claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`),
		riskBlockPolicy(70, false), "i", judgeHistory{})
	select {
	case <-called:
	default:
		t.Fatal("低于阈值时同步研判仍应执行")
	}
}

// 缓存缺失/损坏/过期时不得拦截，但必须记录 session_risk_unavailable 覆盖缺口。
func TestJudgeSyncSessionRiskCacheUnavailableRecordsGap(t *testing.T) {
	cases := map[string]func(t *testing.T, dir string) string{
		"missing": func(t *testing.T, dir string) string {
			return filepath.Join(dir, "policy-cache.json")
		},
		"corrupt": func(t *testing.T, dir string) string {
			return writeHelperSessionRiskCache(t, dir, 0, nil)
		},
		"stale": func(t *testing.T, dir string) string {
			return writeHelperSessionRiskCache(t, dir, time.Hour, map[string]int{"s-risk": 90})
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			policyPath := setup(t, dir)
			spool := filepath.Join(dir, "events.jsonl")
			out, _ := sessionRiskBlock(Options{Home: t.TempDir(), PolicyPath: policyPath, SpoolPath: spool},
				"claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`),
				riskBlockPolicy(70, false), "i")
			if out != nil {
				t.Fatalf("缓存不可用时不得拦截: %q", string(out))
			}
			data, err := os.ReadFile(spool)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "AxivowCoverageGap") || !strings.Contains(string(data), sessionRiskGapReason) {
				t.Fatalf("应记录会话风险覆盖缺口，spool = %s", data)
			}
		})
	}
}

// 缓存有效但当前会话没有条目属于“未发现风险”，不是覆盖缺口。
func TestJudgeSyncSessionRiskCacheAbsentSessionDoesNotGap(t *testing.T) {
	dir := t.TempDir()
	policyPath := writeHelperSessionRiskCache(t, dir, 0, map[string]int{"s-other": 90})
	spool := filepath.Join(dir, "events.jsonl")
	out, _ := sessionRiskBlock(Options{Home: t.TempDir(), PolicyPath: policyPath, SpoolPath: spool},
		"claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash"}`),
		riskBlockPolicy(70, false), "i")
	if out != nil {
		t.Fatalf("其他会话的风险不得影响当前会话: %q", string(out))
	}
	if _, err := os.Stat(spool); err == nil {
		data, _ := os.ReadFile(spool)
		if strings.Contains(string(data), sessionRiskGapReason) {
			t.Fatalf("有效缓存缺少当前会话不应记录缺口: %s", data)
		}
	}
}

// threshold<=0 时不启用风险拦截，也不记录缺口。
func TestJudgeSyncSessionRiskCacheDisabledByThreshold(t *testing.T) {
	dir := t.TempDir()
	policyPath := writeHelperSessionRiskCache(t, dir, 0, map[string]int{"s-risk": 100})
	spool := filepath.Join(dir, "events.jsonl")
	out, _ := sessionRiskBlock(Options{Home: t.TempDir(), PolicyPath: policyPath, SpoolPath: spool},
		"claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`),
		riskBlockPolicy(0, false), "i")
	if out != nil {
		t.Fatalf("threshold<=0 不得拦截: %q", string(out))
	}
	if data, err := os.ReadFile(spool); err == nil && strings.Contains(string(data), sessionRiskGapReason) {
		t.Fatalf("未启用风险拦截时不应记录缺口: %s", data)
	}
}

// 规则实际 deny 时，即使会话风险缓存命中，规则输出仍是最终结果。
func TestHandleHookRuleDenyBeatsSessionRiskCache(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.json")
	policyJSON := `{"version":"p-1","runtime":{"mode":"block","judgment":{"sync":{"enabled":true,"events":["PreToolUse"],"timeout_ms":1000,"risk_block_threshold":70}}},"sensitive":{"mode":"observe"}}`
	if err := os.WriteFile(policyPath, []byte(policyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	writeHelperSessionRiskCache(t, dir, 0, map[string]int{"s1": 99})

	ruleDeny := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"rule says no"}}`
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap-1",
		PolicyPath: policyPath,
		SpoolPath:  filepath.Join(dir, "events.jsonl"),
		Home:       t.TempDir(),
		Adapter:    stubAdapter{id: "claude-code", decision: ruleDeny},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	status, body := postHookPath(t, srv, "/v1/hook/claude-code", payload)
	if status != 200 {
		t.Fatalf("status = %d，body = %s", status, body)
	}
	if body != ruleDeny {
		t.Fatalf("规则 deny 必须保持为最终输出，got %s", body)
	}
}

func TestJudgeSyncWritesBrandedDeny(t *testing.T) {
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			return judgebridge.Response{
				Verdict: "malicious", Confidence: 0.99, RiskScore: 95,
				Rationale: "read credentials then upload",
				AlertID:   "alert-ctx-1",
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	statePath := judgebridge.StatePath(home)
	if err := judgebridge.SaveState(statePath, judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000, MinConfidence: 0.8,
			}},
		},
	}
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out := judgeSync(context.Background(), Options{Home: home, SpoolPath: spool}, "claude-code", payload, policy, "instance-1", judgeHistory{})
	if len(out) == 0 || !strings.Contains(string(out), "Axivow Security blocked") {
		t.Fatalf("expected branded deny, got %q", string(out))
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatalf("ReadEventRecords: %v", err)
	}
	var decision *runtime.EventRecord
	for i := range records {
		if records[i].NativeEventName == "AxivowPolicyDecision" {
			decision = &records[i]
		}
	}
	if decision == nil {
		t.Fatal("contextual block must append a policy-decision event")
	}
	if decision.Fields["alert_id"] != "alert-ctx-1" ||
		decision.Fields["action"] != "denied" ||
		decision.Fields["execution_status"] != "enforced" {
		t.Fatalf("decision event = %+v", decision.Fields)
	}
}

func TestJudgeSyncIgnoresDisabledPolicy(t *testing.T) {
	policy := runtime.PolicyBundle{Runtime: runtime.Policy{Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{Enabled: false}}}}
	out := judgeSync(context.Background(), Options{Home: t.TempDir()}, "claude-code", []byte(`{"hook_event_name":"PreToolUse"}`), policy, "i", judgeHistory{})
	if len(out) != 0 {
		t.Fatalf("disabled sync must not deny: %q", string(out))
	}
}

func TestJudgeSyncBlocksNextActionBySessionRisk(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".axivow")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "judgment-risk.json"), []byte(`{"scores":{"s-risk":90}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
				RiskBlockThreshold: 70,
			}},
		},
	}
	out := judgeSync(context.Background(), Options{Home: home}, "claude-code",
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`), policy, "i", judgeHistory{})
	if !strings.Contains(string(out), "Axivow Security blocked") || !strings.Contains(string(out), "session risk") {
		t.Fatalf("expected session-risk deny, got %q", string(out))
	}
}

func TestJudgeSyncSkipsNonSynchronousEvent(t *testing.T) {
	policy := runtime.PolicyBundle{
		Runtime: runtime.Policy{
			Mode: runtime.ModeObserve,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PostToolUse"}, TimeoutMS: 1000,
			}},
		},
	}
	out := judgeSync(context.Background(), Options{Home: t.TempDir()}, "claude-code",
		[]byte(`{"hook_event_name":"PostToolUse"}`), policy, "i", judgeHistory{})
	if out != nil {
		t.Fatalf("PostToolUse 不是同步控制点，不应调用同步研判: %s", out)
	}
}

// 规则实际 deny/block 时，即使模型判定为恶意也不能覆盖规则输出。
func TestRuleDenyIsNeverOverriddenByJudge(t *testing.T) {
	ruleDeny := []byte(`{"systemMessage":"rule","hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"rule"}}`)
	judgeDeny := []byte(`{"systemMessage":"model","hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"model"}}`)
	if got := mergeHookOutput(ruleDeny, judgeDeny); string(got) != string(ruleDeny) {
		t.Fatalf("规则 deny 必须优先，got %s", got)
	}
	// redact/modify 同样属于已执行的规则结果，模型不得降级或替换。
	ruleRedact := []byte(`{"permission":"allow","updated_input":{"command":"echo [已脱敏:credential]"}}`)
	if got := mergeHookOutput(ruleRedact, judgeDeny); string(got) != string(ruleRedact) {
		t.Fatalf("规则 redact 必须优先，got %s", got)
	}
}

// 规则只输出 allow/observe/would_block/空时，模型 malicious 可升级为 deny。
func TestRuleAllowIsEscalatedByJudge(t *testing.T) {
	judgeDeny := []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny"}}`)
	for name, ruleOutput := range map[string][]byte{
		"empty":   nil,
		"no-op":   []byte("{}"),
		"allow":   []byte(`{"schema":"axivow.kilocode.decision/v1","decision":"allow","reason":"","rule_id":"","args":null,"output":null}`),
		"observe": []byte(`{"decision":"allow","reason":"observe"}`),
	} {
		t.Run(name, func(t *testing.T) {
			if got := mergeHookOutput(ruleOutput, judgeDeny); string(got) != string(judgeDeny) {
				t.Fatalf("模型 deny 应升级规则输出 %q，got %s", ruleOutput, got)
			}
		})
	}
}

func TestRuleOutputHeldClassification(t *testing.T) {
	held := map[string]string{
		"claude deny":     `{"hookSpecificOutput":{"permissionDecision":"deny"}}`,
		"claude redact":   `{"hookSpecificOutput":{"permissionDecision":"allow","updatedInput":{"command":"x"}}}`,
		"prompt block":    `{"decision":"block","reason":"x"}`,
		"permission deny": `{"hookSpecificOutput":{"decision":{"behavior":"deny"}}}`,
		"cursor deny":     `{"permission":"deny","user_message":"x"}`,
		"cursor redact":   `{"permission":"allow","updated_input":{"command":"x"}}`,
		"cursor prompt":   `{"continue":false,"user_message":"x"}`,
		"kilocode deny":   `{"decision":"deny","reason":"x"}`,
		"kilocode redact": `{"decision":"redact","args":{"command":"x"}}`,
		"hermes block":    `{"action":"block","message":"x"}`,
		"hermes modify":   `{"action":"modify","args":{"command":"x"}}`,
		"cline cancel":    `{"cancel":true,"errorMessage":"x"}`,
		"openclaw block":  `{"block":true,"blockReason":"x"}`,
		"openclaw params": `{"params":{"command":"x"}}`,
	}
	for name, output := range held {
		if !deterministicOutputHeld([]byte(output)) {
			t.Fatalf("%s 应视为规则已生效: %s", name, output)
		}
	}
	for name, output := range map[string]string{
		"empty":          "",
		"workbuddy noop": "{}",
		"kilocode allow": `{"schema":"axivow.kilocode.decision/v1","decision":"allow","args":null,"output":null}`,
	} {
		if deterministicOutputHeld([]byte(output)) {
			t.Fatalf("%s 不应视为规则已生效: %s", name, output)
		}
	}
	// 无法解析的输出不能证明可以替换，保守保留规则结果。
	if !deterministicOutputHeld([]byte("not json")) {
		t.Fatal("无法解析的规则输出应保守视为已生效")
	}
}

// 请求必须包含当前事件和该会话最近的本地历史，且只包含当前会话；原始载荷不发送。
func TestJudgeSyncRequestCarriesSessionHistory(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	base := time.Now().Add(-time.Hour).UTC()
	appendRecord := func(rec runtime.EventRecord) {
		t.Helper()
		if err := runtime.AppendEventRecord(spool, rec); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 45; i++ {
		appendRecord(runtime.EventRecord{
			EventID:         fmt.Sprintf("h-%02d", i),
			NativeEventName: "PreToolUse",
			AgentProduct:    "claude-code",
			NativeSessionID: "s1",
			Fields:          map[string]any{"tool_name": "Read", "index": i},
			Raw:             json.RawMessage(`{"credential":"sk-secret-value"}`),
			ObservedAt:      base.Add(time.Duration(i) * time.Second),
		})
	}
	appendRecord(runtime.EventRecord{
		EventID: "other-session", NativeEventName: "PreToolUse",
		AgentProduct: "claude-code", NativeSessionID: "s2",
		Fields: map[string]any{"tool_name": "Bash"}, ObservedAt: base.Add(2 * time.Hour),
	})
	appendRecord(runtime.EventRecord{
		EventID: "other-product", NativeEventName: "PreToolUse",
		AgentProduct: "codex", NativeSessionID: "s1",
		Fields: map[string]any{"tool_name": "Bash"}, ObservedAt: base.Add(3 * time.Hour),
	})
	info, err := os.Stat(spool)
	if err != nil {
		t.Fatal(err)
	}

	var captured judgebridge.Request
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(_ context.Context, req judgebridge.Request) (judgebridge.Response, error) {
			captured = req
			return judgebridge.Response{Verdict: "benign", Confidence: 0.9}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeObserve,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
			}},
		},
	}
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	_ = judgeSync(context.Background(), Options{Home: home, SpoolPath: spool}, "claude-code", payload, policy, "inst-1", judgeHistory{EndOffset: info.Size()})

	if len(captured.Events) != defaultJudgeHistoryEvents+1 {
		t.Fatalf("events = %d，期望 %d（40 条历史 + 当前事件）", len(captured.Events), defaultJudgeHistoryEvents+1)
	}
	for i, ev := range captured.Events[:len(captured.Events)-1] {
		if ev.NativeSessionID != "s1" || ev.AgentProduct != "claude-code" {
			t.Fatalf("历史事件 %d 混入其他会话/产品: %+v", i, ev)
		}
	}
	// 最新的 40 条历史：h-05 .. h-44，最后一条历史紧接着当前事件。
	if first := captured.Events[0]; first.EventID != "h-05" {
		t.Fatalf("最旧历史 = %s，期望 h-05", first.EventID)
	}
	if newest := captured.Events[len(captured.Events)-2]; newest.EventID != "h-44" {
		t.Fatalf("最新历史 = %s，期望 h-44", newest.EventID)
	}
	current := captured.Events[len(captured.Events)-1]
	if current.EventID != hashPayload(payload) || current.NativeSessionID != "s1" {
		t.Fatalf("当前事件必须在最后且使用请求 ID: %+v", current)
	}
	wire, err := json.Marshal(captured)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), "sk-secret-value") {
		t.Fatalf("研判请求不得携带历史事件的原始载荷/凭证: %s", wire)
	}
}

// 同步研判的当前事件必须使用 adapter 写入 spool 的 observation 事件 ID；
// 载荷哈希只能作为幂等 request_id，不能当作事件证据 ID，否则后端告警的
// evidence_event_ids 会引用一个不存在的事件。
func TestJudgeSyncUsesObservationEventID(t *testing.T) {
	var captured judgebridge.Request
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(_ context.Context, req judgebridge.Request) (judgebridge.Response, error) {
			captured = req
			return judgebridge.Response{Verdict: "benign", Confidence: 0.9}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
			}},
		},
	}
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	out := judgeSyncWithBudget(context.Background(),
		Options{Home: home, SpoolPath: filepath.Join(t.TempDir(), "events.jsonl")},
		"claude-code", payload, policy, "inst-1", judgeHistory{},
		Budget{ClientMS: 2000, WaitMS: 2000, JudgeMS: 2000, ObserveMS: 500}, "observation-event-1")
	if len(out) != 0 {
		t.Fatalf("benign 研判不得产生决策: %s", string(out))
	}
	if captured.CurrentEventID != "observation-event-1" {
		t.Fatalf("current_event_id = %q，期望 observation-event-1", captured.CurrentEventID)
	}
	last := captured.Events[len(captured.Events)-1]
	if last.EventID != "observation-event-1" {
		t.Fatalf("当前事件 ID = %q，期望 observation-event-1", last.EventID)
	}
	if captured.RequestID == "observation-event-1" || captured.RequestID == "" {
		t.Fatalf("request_id 应保持独立的幂等哈希，got %q", captured.RequestID)
	}
}

// 历史读取失败只记录覆盖缺口，不能把“没读到历史”当成安全；研判仍在当前事件上执行。
func TestJudgeSyncHistoryReadFailureRecordsGapAndStillJudges(t *testing.T) {
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			return judgebridge.Response{Verdict: "malicious", Confidence: 0.99, RiskScore: 90, Rationale: "exfil"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
			}},
		},
	}
	out := judgeSync(context.Background(), Options{Home: home, SpoolPath: spool}, "claude-code",
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash"}`),
		policy, "inst-1", judgeHistory{Err: errors.New("spool unreadable")})
	if !strings.Contains(string(out), "Axivow Security blocked") {
		t.Fatalf("历史读取失败不应阻止当前事件的研判: %q", string(out))
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "AxivowCoverageGap") || !strings.Contains(string(data), judgeHistoryGapReason) {
		t.Fatalf("应记录历史读取覆盖缺口，spool = %s", data)
	}
}

// 历史读取失败 + 研判不可用 + failure_mode=closed 时按失败关闭处理。
func TestJudgeSyncHistoryReadFailureHonoursFailClosed(t *testing.T) {
	home := t.TempDir() // 没有 judge-bridge.json，研判不可用
	policy := runtime.PolicyBundle{
		Runtime: runtime.Policy{
			Mode:   runtime.ModeBlock,
			Status: runtime.PolicyStatusActive,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
				FailureMode: runtime.FailureModeClosed,
			}},
		},
	}
	out := judgeSync(context.Background(), Options{
		Home:       home,
		SpoolPath:  filepath.Join(t.TempDir(), "events.jsonl"),
		FailClosed: map[adapter.ProductID]bool{"claude-code": true},
	}, "claude-code",
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s1"}`), policy, "inst-1",
		judgeHistory{Err: errors.New("spool unreadable")})
	if !strings.Contains(string(out), "Axivow Security blocked") {
		t.Fatalf("fail closed 时应拒绝，got %q", string(out))
	}
}

// shadow 只记录研判风险，不实际阻断，并继续更新会话风险供下一步阈值使用。
func TestJudgeSyncShadowDoesNotDenyAndUpdatesRisk(t *testing.T) {
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			return judgebridge.Response{Verdict: "malicious", Confidence: 0.99, RiskScore: 88}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000, Shadow: true,
			}},
		},
	}
	out := judgeSync(context.Background(), Options{Home: home}, "claude-code",
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s-shadow","tool_name":"Bash"}`), policy, "inst-1", judgeHistory{})
	if len(out) != 0 {
		t.Fatalf("shadow 不得阻断，got %q", string(out))
	}
	if risk := loadJudgmentRisk(home, time.Now().UTC(), judgmentRiskLimits{})["s-shadow"]; risk != 88 {
		t.Fatalf("session risk = %d，期望 88", risk)
	}
}

// 影子研判与主动门控跳过都不是检测失败：fail_closed 只应拒绝真实失败。
func TestJudgeFailClosedHonorsShadowAndRiskGateSkip(t *testing.T) {
	closed := runtime.PolicyBundle{Runtime: runtime.Policy{
		Mode: runtime.ModeBlock, Status: runtime.PolicyStatusActive,
		Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
			Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
			FailureMode: runtime.FailureModeClosed,
		}},
	}}
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash"}`)
	run := func(resp judgebridge.Response) []byte {
		t.Helper()
		srv, err := judgebridge.Start(judgebridge.Options{
			Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
				return resp, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer srv.Close()
		home := t.TempDir()
		if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
			t.Fatal(err)
		}
		return judgeSync(context.Background(), Options{Home: home, FailClosed: map[adapter.ProductID]bool{"claude-code": true}},
			"claude-code", payload, closed, "inst-1", judgeHistory{})
	}

	if out := run(judgebridge.Response{Verdict: "undetermined", ErrorCode: "risk_gate_skipped", SemanticsVersion: "runtime-effective-1"}); len(out) != 0 {
		t.Fatalf("门控跳过不得失败关闭: %s", out)
	}
	if out := run(judgebridge.Response{Verdict: "undetermined", Shadow: true, ErrorCode: "sync_semantic_failed", SemanticsVersion: "runtime-effective-1"}); len(out) != 0 {
		t.Fatalf("影子研判不得失败关闭: %s", out)
	}
	if out := run(judgebridge.Response{Verdict: "undetermined", ErrorCode: "sync_semantic_failed", SemanticsVersion: "runtime-effective-1"}); len(out) == 0 {
		t.Fatal("真实失败必须失败关闭")
	}
}

// 规则未拒绝（observe/no-op）时，模型 malicious 会把最终输出升级为 deny。
func TestHandleHookEscalatesNoOpinionToJudgeDeny(t *testing.T) {
	judgeSrv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			return judgebridge.Response{Verdict: "malicious", Confidence: 0.99, RiskScore: 93, Rationale: "data exfiltration"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer judgeSrv.Close()

	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: judgeSrv.URL(), Capability: judgeSrv.Capability()}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.json")
	policyJSON := `{"version":"p-1","runtime":{"mode":"observe","judgment":{"sync":{"enabled":true,"events":["PreToolUse"],"timeout_ms":1000}}},"sensitive":{"mode":"observe"}}`
	if err := os.WriteFile(policyPath, []byte(policyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap-1",
		PolicyPath: policyPath,
		SpoolPath:  filepath.Join(dir, "events.jsonl"),
		Home:       home,
		Adapter:    stubAdapter{id: "claude-code", decision: "{}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"cat ~/.ssh/id_rsa"}}`)
	status, body := postHookPath(t, srv, "/v1/hook/claude-code", payload)
	if status != 200 {
		t.Fatalf("status = %d，body = %s", status, body)
	}
	if !strings.Contains(body, "Axivow Security blocked") {
		t.Fatalf("模型 malicious 应升级为 deny，got %s", body)
	}
}

// 规则已经 deny 时确定性结果具有权威性：同步研判不再执行，避免模型结论被
// 合并逻辑丢弃却仍写入执行记录。
func TestHandleHookSkipsJudgeWhenRuleDenies(t *testing.T) {
	called := make(chan judgebridge.Request, 1)
	judgeSrv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(_ context.Context, req judgebridge.Request) (judgebridge.Response, error) {
			called <- req
			return judgebridge.Response{Verdict: "benign", Confidence: 0.9}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer judgeSrv.Close()

	home := t.TempDir()
	if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: judgeSrv.URL(), Capability: judgeSrv.Capability()}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.json")
	policyJSON := `{"version":"p-1","runtime":{"mode":"block","judgment":{"sync":{"enabled":true,"events":["PreToolUse"],"timeout_ms":1000}}},"sensitive":{"mode":"observe"}}`
	if err := os.WriteFile(policyPath, []byte(policyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	ruleDeny := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"rule says no"}}`
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap-1",
		PolicyPath: policyPath,
		SpoolPath:  filepath.Join(dir, "events.jsonl"),
		Home:       home,
		Adapter:    stubAdapter{id: "claude-code", decision: ruleDeny},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	status, body := postHookPath(t, srv, "/v1/hook/claude-code", payload)
	if status != 200 {
		t.Fatalf("status = %d，body = %s", status, body)
	}
	if body != ruleDeny {
		t.Fatalf("规则 deny 必须保持为最终输出，got %s", body)
	}
	select {
	case req := <-called:
		t.Fatalf("规则 deny 已有确定性结论，不应再调用同步研判: %+v", req.Events)
	case <-time.After(500 * time.Millisecond):
	}
}

func TestSessionRiskBlocksWithoutSyncModel(t *testing.T) {
	dir := t.TempDir()
	policyPath := writeHelperSessionRiskCache(t, dir, 0, map[string]int{"s-risk": 90})
	policy := riskBlockPolicy(70, false)
	policy.Runtime.Judgment.Sync.Enabled = false
	out, _ := sessionRiskBlock(Options{PolicyPath: policyPath, SpoolPath: filepath.Join(dir, "events.jsonl")},
		"claude-code", []byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`),
		policy, "i")
	if !strings.Contains(string(out), "Axivow Security blocked") {
		t.Fatalf("同步模型关闭时异步风险仍应阻断，got %q", out)
	}
}

func TestHandleHookRecordsSessionRiskDenyDecision(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.json")
	policyJSON := `{"version":"p-1","runtime":{"mode":"observe","judgment":{"sync":{"events":["PreToolUse"],"timeout_ms":1000,"risk_block_threshold":40}}},"sensitive":{"mode":"observe"}}`
	if err := os.WriteFile(policyPath, []byte(policyJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	writeHelperSessionRiskCache(t, dir, 0, map[string]int{"s1": 90})
	spool := filepath.Join(dir, "events.jsonl")
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap-1",
		PolicyPath: policyPath,
		SpoolPath:  spool,
		Home:       t.TempDir(),
		Adapter:    stubAdapter{id: "claude-code", decision: "{}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	status, body := postHookPath(t, srv, "/v1/hook/claude-code", payload)
	if status != 200 || !strings.Contains(string(body), "session risk score exceeds threshold") {
		t.Fatalf("status=%d body=%s", status, body)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, `"native_event_name":"AxivowPolicyDecision"`) {
			continue
		}
		var rec struct {
			Fields map[string]any `json:"fields"`
		}
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if rec.Fields["action"] == "denied" && rec.Fields["execution_status"] == "enforced" &&
			rec.Fields["reason"] == sessionRiskDecisionReason {
			found = true
		}
	}
	if !found {
		t.Fatalf("spool 缺少 session-risk denied/enforced 决策: %s", data)
	}
}

// 会话风险阻断必须把触发它的 AI 告警 ID 带回控制面，否则执行结果会写到
// 新告警上，原 AI 告警仍显示 not_applied。
func TestSessionRiskBlockCarriesAlertID(t *testing.T) {
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy-cache.json")
	cache := fmt.Sprintf(`{"updated_at":%q,"sessions":{"s-risk":{"risk_score":90,"alert_id":"alert-ai-9"}}}`,
		time.Now().UTC().Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(dir, "session-risk.json"), []byte(cache), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := riskBlockPolicy(70, false)
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`)
	out, alertID := sessionRiskBlock(Options{PolicyPath: policyPath, SpoolPath: filepath.Join(dir, "events.jsonl")},
		"claude-code", payload, policy, "i")
	if len(out) == 0 || alertID != "alert-ai-9" {
		t.Fatalf("out=%q alertID=%q", out, alertID)
	}

	spool := filepath.Join(dir, "events.jsonl")
	recordSessionRiskDecision(Options{SpoolPath: spool}, "claude-code", payload, policy, "i", alertID)
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	var decision *runtime.EventRecord
	for i := range records {
		if records[i].NativeEventName == "AxivowPolicyDecision" {
			decision = &records[i]
		}
	}
	if decision == nil || decision.Fields["alert_id"] != "alert-ai-9" ||
		decision.Fields["execution_status"] != "enforced" {
		t.Fatalf("session-risk decision = %+v", decision)
	}
}

func TestJudgeSyncUsesBackendEffectiveAction(t *testing.T) {
	cases := []struct {
		name         string
		response     judgebridge.Response
		wantBlock    bool
		wantDecision bool
	}{
		{
			name: "enforceable block",
			response: judgebridge.Response{
				Verdict: "malicious", Confidence: 0.95, EffectiveAction: "block",
				Enforceable: true, SemanticsVersion: "runtime-effective-1",
				JudgmentID: "judgment-1", AlertID: "alert-1", Rationale: "credential theft",
			},
			wantBlock: true, wantDecision: true,
		},
		{
			name: "shadow block is not enforceable",
			response: judgebridge.Response{
				Verdict: "malicious", Confidence: 0.95, EffectiveAction: "block",
				Enforceable: false, Shadow: true, SemanticsVersion: "runtime-effective-1",
				AlertID: "alert-1", Rationale: "credential theft",
			},
			wantBlock: false,
		},
		{
			name: "review is not enforceable",
			response: judgebridge.Response{
				Verdict: "malicious", Confidence: 0.95, EffectiveAction: "review",
				Enforceable: false, SemanticsVersion: "runtime-effective-1",
				AlertID: "alert-1", Rationale: "needs review",
			},
			wantBlock: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := tc.response
			srv, err := judgebridge.Start(judgebridge.Options{
				Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
					return response, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			home := t.TempDir()
			if err := judgebridge.SaveState(judgebridge.StatePath(home), judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
				t.Fatal(err)
			}
			policy := runtime.PolicyBundle{
				Version: "p-1",
				Runtime: runtime.Policy{Mode: runtime.ModeBlock, Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
					Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000, MinConfidence: 0.8,
				}}},
			}
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash"}`)
			out := judgeSync(context.Background(), Options{Home: home, SpoolPath: spool}, "claude-code", payload, policy, "instance-1", judgeHistory{})
			if got := len(out) > 0 && strings.Contains(string(out), "Axivow Security blocked"); got != tc.wantBlock {
				t.Fatalf("block=%v want %v, out=%s", got, tc.wantBlock, out)
			}
			records, _, err := runtime.ReadEventRecords(spool, 0)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, rec := range records {
				if rec.NativeEventName == "AxivowPolicyDecision" {
					found = true
					if rec.Fields["effective_action"] != string(tc.response.EffectiveAction) ||
						rec.Fields["semantics_version"] != tc.response.SemanticsVersion {
						t.Fatalf("decision fields = %+v", rec.Fields)
					}
				}
			}
			if found != tc.wantDecision {
				t.Fatalf("decision event found=%v want %v", found, tc.wantDecision)
			}
		})
	}
}

// judge 失败必须走 D1=C：observe/shadow/offline 放行，只有 enforce 且显式
// fail_closed + failure_mode=closed 才拒绝。
func TestJudgeFailureFollowsFailureMatrix(t *testing.T) {
	closed := runtime.PolicyBundle{Runtime: runtime.Policy{
		Mode: runtime.ModeBlock, Status: runtime.PolicyStatusActive,
		Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
			Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
			FailureMode: runtime.FailureModeClosed,
		}},
	}}
	observe := runtime.PolicyBundle{Runtime: runtime.Policy{
		Mode: runtime.ModeObserve, Status: runtime.PolicyStatusActive,
		Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
			Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
			FailureMode: runtime.FailureModeClosed,
		}},
	}}
	shadowJudge := *closed.Runtime.Judgment
	shadowJudge.Sync.Shadow = true
	shadow := runtime.PolicyBundle{Runtime: closed.Runtime}
	shadow.Runtime.Judgment = &shadowJudge
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash"}`)

	run := func(policy runtime.PolicyBundle, opts Options) ([]byte, string) {
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		opts.Home = t.TempDir() // 没有 judge-bridge.json，必然失败
		opts.SpoolPath = spool
		out := judgeSync(context.Background(), opts, "claude-code", payload, policy, "inst-1", judgeHistory{})
		return out, spool
	}

	if out, _ := run(observe, Options{}); len(out) != 0 {
		t.Fatalf("observe 下研判失败不得拒绝: %s", out)
	}
	if out, _ := run(shadow, Options{FailClosed: map[adapter.ProductID]bool{"claude-code": true}}); len(out) != 0 {
		t.Fatalf("shadow 下研判失败不得拒绝: %s", out)
	}
	if out, spool := run(closed, Options{Offline: true, FailClosed: map[adapter.ProductID]bool{"claude-code": true}}); len(out) != 0 {
		t.Fatalf("offline 下研判失败不得拒绝: %s", out)
	} else {
		assertCoverageGap(t, spool, "offline_no_control_plane")
	}
	out, spool := run(closed, Options{FailClosed: map[adapter.ProductID]bool{"claude-code": true}})
	if len(out) == 0 {
		t.Fatal("显式 fail_closed + enforce 下研判失败必须拒绝")
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range records {
		if rec.NativeEventName == "AxivowPolicyDecision" && rec.Fields["failure_trigger"] == string(FailureJudgeFailClosed) {
			found = true
		}
	}
	if !found {
		t.Fatalf("研判失败拒绝必须写 decision: %+v", records)
	}
}

// assertCoverageGap 断言 spool 中存在指定 reason 的覆盖缺口记录。
func assertCoverageGap(t *testing.T, spoolPath, reason string) {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == reason {
			return
		}
	}
	t.Fatalf("未记录 reason=%s 的覆盖缺口: %+v", reason, records)
}
