package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Kilo 与 Codex 共用 CLI 入口的超限保护：超过 1 MiB 时写覆盖缺口，
// 而不是静默丢弃；detail 不得包含输入原文。
func TestRunHookCommandOversizeRecordsCoverageGapKilo(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	discardStdout(t)
	replaceStdin(t, bytes.Repeat([]byte("s"), 1<<20+1))

	if code := runHookCommand([]string{"--agent", "kilocode", "--config", configPath}); code != 1 {
		t.Fatalf("超限输入退出码 = %d，期望 1", code)
	}
	records, _, err := runtime.ReadEventRecords(spoolPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("记录数 = %d，期望 1 条覆盖缺口", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != runtime.CoverageGapEventName {
		t.Fatalf("native_event_name = %q，期望 %q", rec.NativeEventName, runtime.CoverageGapEventName)
	}
	if rec.Fields["reason"] != "hook_input_unchecked" {
		t.Fatalf("reason = %v", rec.Fields["reason"])
	}
	if rec.AgentProduct != "kilocode" {
		t.Fatalf("agent_product = %q，期望 kilocode", rec.AgentProduct)
	}
	detail, _ := rec.Fields["detail"].(string)
	if strings.Contains(detail, "ssssssss") {
		t.Fatalf("detail 不得包含输入原文: %q", detail)
	}
}

func TestShouldInstallRespectsWorkBuddyEnabled(t *testing.T) {
	workBuddyAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("缺少 workbuddy adapter")
	}
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	disabled := false
	cfg := &config.Config{}
	cfg.Integrations.WorkBuddy.Enabled = &disabled
	if shouldInstall(true, cfg, workBuddyAdapter) {
		t.Fatal("enabled=false 时应跳过 WorkBuddy 安装")
	}
	if !shouldInstall(false, cfg, workBuddyAdapter) {
		t.Fatal("卸载不应受 WorkBuddy enabled=false 影响")
	}
	if !shouldInstall(true, cfg, codexAdapter) {
		t.Fatal("其他产品不受 WorkBuddy 开关影响")
	}
	if shouldInstall(true, nil, workBuddyAdapter) {
		t.Fatal("配置不可用时应跳过 WorkBuddy 安装（无法确认 enabled）")
	}
}

// 每个产品读取自己的配置块；WorkBuddy 没有短超时，Claude Code 不消费超时。
func TestHookTimeoutsUsePerProductConfig(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.Codex.HookTimeoutSeconds = 8
	cfg.Integrations.Codex.HookTimeoutShortSeconds = 2
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 30

	if normal, short := hookTimeouts(cfg, adapter.ProductID("codex")); normal != 8 || short != 2 {
		t.Fatalf("codex 超时 = %d/%d，期望 8/2", normal, short)
	}
	if normal, short := hookTimeouts(cfg, adapter.ProductID("workbuddy")); normal != 30 || short != 0 {
		t.Fatalf("workbuddy 超时 = %d/%d，期望 30/0", normal, short)
	}
	if normal, short := hookTimeouts(cfg, adapter.ProductID("claude-code")); normal != 0 || short != 0 {
		t.Fatalf("claude-code 超时 = %d/%d，期望 0/0", normal, short)
	}
}

// 配置加载失败时 WorkBuddy 必须被跳过安装：adapter 不做默认归一化，写入
// "timeout": 0 会绕过 1–120 约定。配置不可用时无法确认 enabled，所有带安装
// 开关的产品都跳过；无开关的产品与 enabled=false 仍按原规则处理。
func TestWorkBuddyInstallSkippedWithoutLoadedConfig(t *testing.T) {
	workBuddyAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("workbuddy"))
	if !ok {
		t.Fatal("缺少 workbuddy adapter")
	}
	codexAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("codex"))
	if !ok {
		t.Fatal("缺少 codex adapter")
	}
	claudeAdapter, ok := integration.DefaultAdapters().Get(adapter.ProductID("claude-code"))
	if !ok {
		t.Fatal("缺少 claude-code adapter")
	}

	if reason := skipInstallReason(nil, workBuddyAdapter); reason == "" {
		t.Fatal("cfg=nil 时必须跳过 WorkBuddy 安装，避免写入 timeout 0")
	}
	if reason := skipInstallReason(nil, codexAdapter); reason == "" {
		t.Fatal("cfg=nil 时无法确认 enabled，应跳过 Codex 安装")
	}
	if reason := skipInstallReason(nil, claudeAdapter); reason != "" {
		t.Fatalf("cfg=nil 不应跳过无安装开关的 Claude Code：%s", reason)
	}

	cfg := &config.Config{}
	cfg.Integrations.WorkBuddy.HookTimeoutSeconds = 10
	if reason := skipInstallReason(cfg, workBuddyAdapter); reason != "" {
		t.Fatalf("已加载配置但合法超时时不应跳过：%s", reason)
	}

	disabled := false
	cfg.Integrations.WorkBuddy.Enabled = &disabled
	if reason := skipInstallReason(cfg, workBuddyAdapter); reason == "" {
		t.Fatal("enabled=false 时应跳过 WorkBuddy 安装")
	}
}

// 输入超过 1 MiB 时必须先输出合法 {} 再返回非阻断退出码 1：WorkBuddy 把空
// stdout 当非法 JSON，Claude Code/Codex 则把 {} 视为无意见。
func TestRunHookCommandOversizeWritesNoOpinion(t *testing.T) {
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStdin, oldStdout := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = inR, outW
	defer func() {
		os.Stdin, os.Stdout = oldStdin, oldStdout
		_ = inR.Close()
		_ = outR.Close()
	}()

	go func() {
		_, _ = inW.Write(bytes.Repeat([]byte("a"), 1<<20+1))
		_ = inW.Close()
	}()

	code := runHookCommand(nil)
	_ = outW.Close()
	out, readErr := io.ReadAll(outR)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if code != 1 {
		t.Fatalf("超限输入退出码 = %d，期望 1", code)
	}
	if string(out) != "{}\n" {
		t.Fatalf("超限输入 stdout = %q，期望 %q", out, "{}\n")
	}
}

// TestHookExitCode 覆盖 fail-closed 退出码组合：只有 hermes + fail_closed +
// FailClosedError 才升级为 2；其他产品与普通错误保持 1。
func TestHookExitCode(t *testing.T) {
	failClosedErr := &integration.FailClosedError{Reason: "internal error"}
	otherErr := errors.New("internal error")
	cases := []struct {
		name       string
		agentID    string
		failClosed bool
		err        error
		want       int
	}{
		{"hermes fail-closed FailClosedError", productHermes, true, failClosedErr, 2},
		{"hermes fail-closed other error", productHermes, true, otherErr, 1},
		{"hermes fail-open FailClosedError", productHermes, false, failClosedErr, 1},
		{"claude-code fail-closed FailClosedError", "claude-code", true, failClosedErr, 1},
		{"codex fail-closed FailClosedError", "codex", true, failClosedErr, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hookExitCode(tc.agentID, tc.failClosed, tc.err); got != tc.want {
				t.Fatalf("hookExitCode(%q, %v, %v) = %d，期望 %d", tc.agentID, tc.failClosed, tc.err, got, tc.want)
			}
		})
	}
}

// saveTestHelperState 写入指向测试 HTTP 服务的 helper 状态。
func saveTestHelperState(t *testing.T, spoolPath, url string) {
	t.Helper()
	if err := helper.SaveState(helper.StatePath(spoolPath), helper.State{URL: url, Capability: "cap-test"}); err != nil {
		t.Fatalf("写入 helper 状态: %v", err)
	}
}

// 同步事件继续走 /v1/hook 并原样写回 helper 决策。
func TestRunHookCommandSynchronousEventUsesHookEndpoint(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/v1/hook" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"decision":"block","reason":"deny-by-test"}`))
	}))
	t.Cleanup(srv.Close)
	saveTestHelperState(t, spoolPath, srv.URL)
	replaceStdin(t, []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"ls"}}`))

	var code int
	out := captureStdout(t, func() {
		code = runHookCommand([]string{"--agent", "claude-code", "--event", "PreToolUse", "--config", configPath})
	})
	if code != 0 {
		t.Fatalf("退出码 = %d，期望 0", code)
	}
	if out != `{"decision":"block","reason":"deny-by-test"}` {
		t.Fatalf("stdout = %q", out)
	}
	if len(paths) != 1 || paths[0] != "/v1/hook" {
		t.Fatalf("请求路径 = %v，期望 [/v1/hook]", paths)
	}
}

// 观察事件走 /v1/events 批量接口：不等待决策、不向 stdout 写任何内容。
func TestRunHookCommandObservationEventUsesBatchEndpoint(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	var paths []string
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		if r.URL.Path != "/v1/events" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"accepted":1}`))
	}))
	t.Cleanup(srv.Close)
	saveTestHelperState(t, spoolPath, srv.URL)
	replaceStdin(t, []byte(`{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Bash"}`))

	var code int
	out := captureStdout(t, func() {
		code = runHookCommand([]string{"--agent", "claude-code", "--event", "PostToolUse", "--config", configPath})
	})
	if code != 0 {
		t.Fatalf("退出码 = %d，期望 0", code)
	}
	if out != "" {
		t.Fatalf("观察事件不得写 stdout，实际 %q", out)
	}
	if len(paths) != 1 || paths[0] != "/v1/events" {
		t.Fatalf("请求路径 = %v，期望 [/v1/events]", paths)
	}
	if len(bodies) != 1 || !strings.Contains(bodies[0], `"PostToolUse"`) || !strings.Contains(bodies[0], `"events"`) {
		t.Fatalf("批量请求体 = %v", bodies)
	}
}

// helper 不可达时观察事件回退本地：只写 spool，stdout 保持为空，不伪造决策。
func TestRunHookCommandObservationEventFallsBackWithoutDecision(t *testing.T) {
	configPath, spoolPath := writeHookTestConfig(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	saveTestHelperState(t, spoolPath, url)
	replaceStdin(t, []byte(`{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Bash"}`))

	var code int
	out := captureStdout(t, func() {
		code = runHookCommand([]string{"--agent", "claude-code", "--event", "PostToolUse", "--config", configPath})
	})
	if code != 0 {
		t.Fatalf("helper 不可达时应本地回退，退出码 = %d，期望 0", code)
	}
	if out != "" {
		t.Fatalf("本地回退不得写 stdout，实际 %q", out)
	}
	data, err := os.ReadFile(spoolPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "AxivowHelperUnavailable") || !strings.Contains(string(data), "PostToolUse") {
		t.Fatalf("spool 应包含覆盖缺口与观察事件：%s", data)
	}
}

// TestObserveOnlyEventRouting 固定 M1 的路由边界：只有 Claude Code 的 5 个
// 同步控制点走决策路径，其余 Claude Code 事件与所有其他产品保持原语义。
func TestObserveOnlyEventRouting(t *testing.T) {
	cases := []struct {
		product string
		event   string
		want    bool
	}{
		{"claude-code", "UserPromptSubmit", false},
		{"claude-code", "PreToolUse", false},
		{"claude-code", "PermissionRequest", false},
		{"claude-code", "ConfigChange", false},
		{"claude-code", "PostToolBatch", false},
		{"claude-code", "PostToolUse", true},
		{"claude-code", "MessageDisplay", true},
		{"claude-code", "", false},
		{"codex", "PostToolUse", false},
		{"hermes", "post_tool_call", false},
	}
	for _, tc := range cases {
		if got := observeOnlyEvent(tc.product, tc.event); got != tc.want {
			t.Errorf("observeOnlyEvent(%q, %q) = %v，期望 %v", tc.product, tc.event, got, tc.want)
		}
	}
}

// TestHookBudgetDerivedFromClientTimeout 固定预算不变量：探针等待严格小于
// 产品客户端超时，内部授权/研判预算之和不超过等待上限。
func TestHookBudgetDerivedFromClientTimeout(t *testing.T) {
	cfg := &config.Config{}
	products := []adapter.ProductID{
		"claude-code", "codex", "cursor", "kilocode", "openclaw",
		"qoder", "qoder-cn", "workbuddy", "hermes", "cline", "deepseek-harness",
	}
	for _, product := range products {
		client := clientBudgetMS(cfg, product, runtime.PolicyBundle{})
		b := hookBudget(cfg, product, runtime.PolicyBundle{})
		if b.WaitMS >= client {
			t.Fatalf("%s: WaitMS=%d 必须小于客户端预算 %d", product, b.WaitMS, client)
		}
		if b.JudgeMS+storeReserveForTest > b.WaitMS {
			t.Fatalf("%s: 内部预算超限 %+v", product, b)
		}
	}
}

const storeReserveForTest = 50

// decision_budget_ms 是唯一允许覆盖客户端预算的配置；Override 后仍是
// WaitMS < decision_budget_ms。
func TestHookBudgetHonorsDecisionBudgetOverride(t *testing.T) {
	cfg := &config.Config{}
	cfg.Runtime.Hook.DecisionBudgetMS = 500
	cfg.Runtime.Hook.ResponseReserveMS = 100
	b := hookBudget(cfg, "claude-code", runtime.PolicyBundle{})
	if b.WaitMS >= 500 {
		t.Fatalf("decision_budget_ms=500 时 WaitMS=%d 必须更小", b.WaitMS)
	}
	if b.JudgeMS > 500-b.ReserveMS {
		t.Fatalf("JudgeMS=%d 超出预算", b.JudgeMS)
	}
}

// TestHookBudgetKilocoverSlowJudgment 确认 Kilo 默认 1500ms 必须给同步研判留出足够时间。
func TestHookBudgetKilocoverSlowJudgment(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.Kilocode.HookTimeoutMS = 1500
	b := hookBudget(cfg, "kilocode", runtime.PolicyBundle{})
	if b.WaitMS >= 1500 {
		t.Fatalf("WaitMS=%d 必须小于 1500", b.WaitMS)
	}
	if b.JudgeMS < 350 {
		t.Fatalf("JudgeMS=%d 必须覆盖慢研判", b.JudgeMS)
	}
}

func syncPolicy(timeoutMS int) runtime.PolicyBundle {
	return runtime.PolicyBundle{Runtime: runtime.Policy{
		Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{Enabled: true, TimeoutMS: timeoutMS}},
	}}
}

// Claude Code 安装器不写客户端 timeout。策略允许 15000ms 同步研判时，预算必须
// 按策略对齐而不是停在 2000ms，同时严格低于客户端最紧的 30s 同步 Hook 上限。
func TestHookBudgetClaudeCodeAlignsWithPolicyTimeout(t *testing.T) {
	b := hookBudget(&config.Config{}, "claude-code", syncPolicy(15000))
	if b.WaitMS >= claudeCodeMaxClientBudgetMS {
		t.Fatalf("WaitMS=%d 必须严格小于客户端上限 %d", b.WaitMS, claudeCodeMaxClientBudgetMS)
	}
	if b.ClientMS <= defaultClientBudgetMS {
		t.Fatalf("ClientMS=%d 必须按策略超时抬升", b.ClientMS)
	}
	// helper 等待上限为 15000ms，扣掉落盘预留后仍须覆盖 2.5s 以上的慢研判。
	if b.JudgeMS < 14000 {
		t.Fatalf("JudgeMS=%d 不足以覆盖策略允许的 15000ms 研判", b.JudgeMS)
	}
}
