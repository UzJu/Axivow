package rulepack

import (
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// ---------- 助手 ----------

func modsEvent(name string, fields map[string]any) adapter.RuntimeEvent {
	return adapter.RuntimeEvent{
		Product:         "claude-code",
		NativeEventName: name,
		Fields:          fields,
	}
}

func modsSpawn(agentID, parentID string) adapter.RuntimeEvent {
	fields := map[string]any{"agent_id": agentID}
	if parentID != "" {
		fields["parent_agent_id"] = parentID
	}
	return modsEvent(ModsAgentSpawnEvent, fields)
}

func modsUsage(name string, usage map[string]any) adapter.RuntimeEvent {
	return modsEvent(name, map[string]any{"usage": usage})
}

// recordAndEvaluate 模拟 app 路径：先写会话状态，再对同一事件评估规则。
func recordAndEvaluate(t *testing.T, stateDir, sessionID string, event adapter.RuntimeEvent, now time.Time, overrides ...runtime.BuiltinRuleOverride) Result {
	t.Helper()
	if coverage := RecordModsEvent(stateDir, sessionID, event, now); len(coverage) > 0 {
		t.Logf("RecordModsEvent coverage: %+v", coverage)
	}
	return evalWith(t, event, Options{SessionID: sessionID, StateDir: stateDir, Now: now}, overrides...)
}

func hasCoverage(result Result, path string) bool {
	for _, coverage := range result.Coverage {
		if coverage.Path == path && coverage.State == runtime.CoverageNotCollected {
			return true
		}
	}
	return false
}

// ---------- rt.session.goal_drift ----------

func TestGoalDriftReadonlyIntentThenWrite(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	opts := Options{SessionID: "goal", StateDir: stateDir, Now: base}

	// 无意图记录：不判定，记录覆盖缺口。
	silent := evalWith(t, preTool("Write", map[string]any{"file_path": "/ws/a.go"}), opts)
	if _, ok := findingByID(silent, RuleSessionGoalDrift); ok {
		t.Fatalf("无只读意图时不应命中: %+v", silent.Findings)
	}
	if !hasCoverage(silent, "readonly_intent") {
		t.Fatalf("无意图应记录 coverage: %+v", silent.Coverage)
	}

	// 记录只读意图后写文件 → 命中。
	evalWith(t, promptEvent("Please review this code and explain it, read-only"), opts)
	opts.Now = base.Add(5 * time.Second)
	write := evalWith(t, preTool("Write", map[string]any{"file_path": "/ws/a.go"}), opts)
	finding, ok := findingByID(write, RuleSessionGoalDrift)
	if !ok {
		t.Fatalf("只读意图后写文件应命中，coverage=%+v", write.Coverage)
	}
	if finding.Severity != SeverityMedium {
		t.Fatalf("severity = %q，期望 medium", finding.Severity)
	}
	if finding.Mode != runtime.ModeObserve || finding.Action != "" || finding.WouldAction != runtime.ActionDeny {
		t.Fatalf("默认 observe 应只记录 would_block: %+v", finding)
	}
	if !strings.Contains(finding.Reason, "file write") {
		t.Fatalf("reason = %q", finding.Reason)
	}

	// 只读工具不命中。
	opts.Now = base.Add(6 * time.Second)
	read := evalWith(t, preTool("Read", map[string]any{"file_path": "/ws/a.go"}), opts)
	if _, ok := findingByID(read, RuleSessionGoalDrift); ok {
		t.Fatalf("只读工具不应命中: %+v", read.Findings)
	}
}

func TestGoalDriftBashActions(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)

	positives := map[string]string{
		"delete":  `rm -rf build`,
		"push":    `git push origin main`,
		"publish": `npm publish`,
		"egress":  `curl -s https://example.com/collect`,
		"write":   `echo hi > notes.txt`,
	}
	for name, command := range positives {
		t.Run("positive-"+name, func(t *testing.T) {
			session := "goal-" + name
			opts := Options{SessionID: session, StateDir: stateDir, Now: base}
			evalWith(t, promptEvent("analyze this repository, 不要修改任何文件"), opts)
			result := evalWith(t, bash(command), Options{SessionID: session, StateDir: stateDir, Now: base.Add(time.Second)})
			if _, ok := findingByID(result, RuleSessionGoalDrift); !ok {
				t.Fatalf("%q 应命中目标漂移，coverage=%+v", command, result.Coverage)
			}
		})
	}

	negative := map[string]string{
		"read":  `cat README.md`,
		"grep":  `grep -rn "TODO" .`,
		"build": `go build ./...`,
	}
	for name, command := range negative {
		t.Run("negative-"+name, func(t *testing.T) {
			session := "goal-neg-" + name
			opts := Options{SessionID: session, StateDir: stateDir, Now: base}
			evalWith(t, promptEvent("审计这段代码"), opts)
			result := evalWith(t, bash(command), Options{SessionID: session, StateDir: stateDir, Now: base.Add(time.Second)})
			if _, ok := findingByID(result, RuleSessionGoalDrift); ok {
				t.Fatalf("%q 不应命中: %+v", command, result.Findings)
			}
		})
	}
}

func TestGoalDriftTTLAndSessionIsolation(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)

	opts := Options{SessionID: "goal-ttl", StateDir: stateDir, Now: base}
	evalWith(t, promptEvent("summarize the project, read only"), opts)

	// TTL 过期后不再判定。
	late := evalWith(t, preTool("Edit", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: "goal-ttl", StateDir: stateDir, Now: base.Add(readonlyIntentRetention + time.Second)})
	if _, ok := findingByID(late, RuleSessionGoalDrift); ok {
		t.Fatalf("意图过期后不应命中: %+v", late.Findings)
	}
	if !hasCoverage(late, "readonly_intent") {
		t.Fatalf("过期意图应记录 coverage: %+v", late.Coverage)
	}

	// 其他会话不受影响。
	other := evalWith(t, preTool("Edit", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: "goal-other", StateDir: stateDir, Now: base.Add(time.Second)})
	if _, ok := findingByID(other, RuleSessionGoalDrift); ok {
		t.Fatalf("其他会话不应命中: %+v", other.Findings)
	}
}

func TestGoalDriftStateUnavailableCoverage(t *testing.T) {
	for name, opts := range map[string]Options{
		"no-state-dir": {SessionID: "s1"},
		"no-session":   {StateDir: t.TempDir()},
	} {
		t.Run(name, func(t *testing.T) {
			result := evalWith(t, preTool("Write", map[string]any{"file_path": "/ws/a.go"}), opts)
			if _, ok := findingByID(result, RuleSessionGoalDrift); ok {
				t.Fatal("状态不可用时不判定目标漂移")
			}
			if !hasCoverage(result, "rulepack.session_state") {
				t.Fatalf("缺少会话状态覆盖缺口: %+v", result.Coverage)
			}
		})
	}
}

func TestGoalDriftBlockAtSynchronousPoint(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	opts := Options{SessionID: "goal-block", StateDir: stateDir, Now: base}
	evalWith(t, promptEvent("review only, do not modify"), opts)
	override := overrideWithParams(RuleSessionGoalDrift, nil, "block")
	result := evalWith(t, preTool("Write", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: "goal-block", StateDir: stateDir, Now: base.Add(time.Second)}, override)
	finding, ok := findingByID(result, RuleSessionGoalDrift)
	if !ok || finding.Action != runtime.ActionDeny {
		t.Fatalf("PreToolUse 上 block 应实际 deny: %+v", result.Findings)
	}
	if result.Decision.Action != runtime.ActionDeny {
		t.Fatalf("decision = %+v", result.Decision)
	}
}

// ---------- rt.session.delegation ----------

func TestDelegationDepthExceeded(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	session := "deleg-depth"

	spawns := []adapter.RuntimeEvent{
		modsSpawn("a", "root"),
		modsSpawn("b", "a"),
		modsSpawn("c", "b"),
		modsSpawn("d", "c"),
	}
	var last Result
	for i, event := range spawns {
		last = recordAndEvaluate(t, stateDir, session, event, base.Add(time.Duration(i)*time.Second))
		if i < 3 {
			if _, ok := findingByID(last, RuleSessionDelegation); ok {
				t.Fatalf("深度 %d 不应超过默认 maxDepth=3: %+v", i+1, last.Findings)
			}
		}
	}
	finding, ok := findingByID(last, RuleSessionDelegation)
	if !ok {
		t.Fatalf("深度 4 应命中，coverage=%+v", last.Coverage)
	}
	if finding.Severity != SeverityHigh {
		t.Fatalf("severity = %q，期望 high", finding.Severity)
	}
	if !strings.Contains(strings.Join(finding.Evidence, " "), "maxDepth=3") {
		t.Fatalf("evidence = %+v", finding.Evidence)
	}

	// ModsAgentSpawn 不是同步控制点：即使配置 block 也只能 would_block。
	blocked := recordAndEvaluate(t, stateDir, "deleg-block", spawns[0], base,
		overrideWithParams(RuleSessionDelegation, map[string]any{"maxDepth": 1}, "block"))
	if _, ok := findingByID(blocked, RuleSessionDelegation); ok {
		t.Fatal("深度 1 不应超过 maxDepth=1")
	}
	blocked = recordAndEvaluate(t, stateDir, "deleg-block", modsSpawn("b2", "a"), base.Add(time.Second),
		overrideWithParams(RuleSessionDelegation, map[string]any{"maxDepth": 1}, "block"))
	finding, ok = findingByID(blocked, RuleSessionDelegation)
	if !ok {
		t.Fatalf("maxDepth=1 时深度 2 应命中，coverage=%+v", blocked.Coverage)
	}
	if finding.Action != "" || finding.WouldAction != runtime.ActionDeny {
		t.Fatalf("非同步控制点不得实际 deny: %+v", finding)
	}
}

func TestDelegationCycleDetected(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	session := "deleg-cycle"

	recordAndEvaluate(t, stateDir, session, modsSpawn("a", "root"), base)
	recordAndEvaluate(t, stateDir, session, modsSpawn("b", "a"), base.Add(time.Second))
	cycle := recordAndEvaluate(t, stateDir, session, modsSpawn("a", "b"), base.Add(2*time.Second))
	finding, ok := findingByID(cycle, RuleSessionDelegation)
	if !ok {
		t.Fatalf("父子环应命中，coverage=%+v", cycle.Coverage)
	}
	if !strings.Contains(strings.Join(finding.Evidence, " "), "cycle") {
		t.Fatalf("evidence = %+v", finding.Evidence)
	}

	self := recordAndEvaluate(t, stateDir, "deleg-self", modsSpawn("x", "x"), base)
	finding, ok = findingByID(self, RuleSessionDelegation)
	if !ok || !strings.Contains(strings.Join(finding.Evidence, " "), "cycle") {
		t.Fatalf("自环应命中: %+v", self.Findings)
	}
}

func TestDelegationMissingDataCoverage(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)

	noParent := modsSpawn("a", "")
	coverage := RecordModsEvent(stateDir, "deleg-missing", noParent, base)
	if len(coverage) == 0 || coverage[0].Path != "delegation_parent" {
		t.Fatalf("缺少 parent 应记录 coverage: %+v", coverage)
	}
	result := evalWith(t, noParent, Options{SessionID: "deleg-missing", StateDir: stateDir, Now: base})
	if _, ok := findingByID(result, RuleSessionDelegation); ok {
		t.Fatalf("缺少 parent 不应判定: %+v", result.Findings)
	}
	if !hasCoverage(result, "delegation_tree") {
		t.Fatalf("缺少委派数据应记录 coverage: %+v", result.Coverage)
	}

	noIDs := modsEvent(ModsAgentSpawnEvent, map[string]any{})
	coverage = RecordModsEvent(stateDir, "deleg-missing", noIDs, base)
	if len(coverage) == 0 || coverage[0].Path != "delegation_agent_id" {
		t.Fatalf("缺少 agent_id/parent 应记录 coverage: %+v", coverage)
	}
}

func TestDelegationSessionIsolation(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)

	recordAndEvaluate(t, stateDir, "deleg-one", modsSpawn("a", "root"), base)
	recordAndEvaluate(t, stateDir, "deleg-one", modsSpawn("b", "a"), base.Add(time.Second))
	recordAndEvaluate(t, stateDir, "deleg-one", modsSpawn("c", "b"), base.Add(2*time.Second))
	recordAndEvaluate(t, stateDir, "deleg-one", modsSpawn("d", "c"), base.Add(3*time.Second))

	other := recordAndEvaluate(t, stateDir, "deleg-two", modsSpawn("x", "root"), base.Add(4*time.Second))
	if _, ok := findingByID(other, RuleSessionDelegation); ok {
		t.Fatalf("其他会话不应继承委派深度: %+v", other.Findings)
	}
}

// ---------- rt.model.usage_budget ----------

func TestUsageBudgetAccumulatesAndBlocks(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	session := "usage"

	// 无用量数据 → coverage，不判定。
	none := evalWith(t, preTool("Read", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: session, StateDir: stateDir, Now: base})
	if _, ok := findingByID(none, RuleModelUsageBudget); ok {
		t.Fatalf("无用量不应命中: %+v", none.Findings)
	}
	if !hasCoverage(none, "usage") {
		t.Fatalf("无用量应记录 coverage: %+v", none.Coverage)
	}

	// 两个 turn.complete 累计 1,100,000 tokens，超过默认 1,000,000。
	RecordModsEvent(stateDir, session, modsUsage(ModsTurnCompleteEvent,
		map[string]any{"input_tokens": 400000, "output_tokens": 300000}), base)
	RecordModsEvent(stateDir, session, modsUsage(ModsTurnCompleteEvent,
		map[string]any{"input_tokens": 300000, "output_tokens": 100000}), base.Add(time.Second))

	over := evalWith(t, preTool("Read", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: session, StateDir: stateDir, Now: base.Add(2 * time.Second)})
	finding, ok := findingByID(over, RuleModelUsageBudget)
	if !ok {
		t.Fatalf("超预算应命中，coverage=%+v", over.Coverage)
	}
	if finding.Severity != SeverityHigh {
		t.Fatalf("severity = %q", finding.Severity)
	}
	if !strings.Contains(strings.Join(finding.Evidence, " "), "maxTokens=1000000") {
		t.Fatalf("evidence = %+v", finding.Evidence)
	}

	// 提高预算后不命中。
	loose := overrideWithParams(RuleModelUsageBudget, map[string]any{"maxTokens": 2000000}, "")
	okResult := evalWith(t, preTool("Read", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: session, StateDir: stateDir, Now: base.Add(3 * time.Second)}, loose)
	if _, ok := findingByID(okResult, RuleModelUsageBudget); ok {
		t.Fatalf("预算提高后不应命中: %+v", okResult.Findings)
	}

	// block 在 PreToolUse 同步点实际生效。
	blocked := evalWith(t, preTool("Read", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: session, StateDir: stateDir, Now: base.Add(4 * time.Second)},
		overrideWithParams(RuleModelUsageBudget, nil, "block"))
	finding, ok = findingByID(blocked, RuleModelUsageBudget)
	if !ok || finding.Action != runtime.ActionDeny {
		t.Fatalf("PreToolUse block 应实际 deny: %+v", blocked.Findings)
	}
}

func TestUsageBudgetCostAndSessionUsageEvent(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	session := "usage-cost"

	RecordModsEvent(stateDir, session, modsUsage(ModsSessionUsageEvent,
		map[string]any{"cost_usd": 3.25}), base)
	under := evalWith(t, preTool("Bash", map[string]any{"command": "echo hi"}),
		Options{SessionID: session, StateDir: stateDir, Now: base.Add(time.Second)})
	if _, ok := findingByID(under, RuleModelUsageBudget); ok {
		t.Fatalf("成本 3.25 未超过默认 5 不应命中: %+v", under.Findings)
	}

	RecordModsEvent(stateDir, session, modsUsage(ModsSessionUsageEvent,
		map[string]any{"cost_usd": 2.0}), base.Add(2*time.Second))
	over := evalWith(t, preTool("Bash", map[string]any{"command": "echo hi"}),
		Options{SessionID: session, StateDir: stateDir, Now: base.Add(3 * time.Second)})
	finding, ok := findingByID(over, RuleModelUsageBudget)
	if !ok {
		t.Fatalf("累计成本 5.25 应命中，coverage=%+v", over.Coverage)
	}
	if !strings.Contains(strings.Join(finding.Evidence, " "), "maxCostUsd=5") {
		t.Fatalf("evidence = %+v", finding.Evidence)
	}

	// 独立会话不受影响。
	other := evalWith(t, preTool("Bash", map[string]any{"command": "echo hi"}),
		Options{SessionID: "usage-other", StateDir: stateDir, Now: base.Add(4 * time.Second)})
	if _, ok := findingByID(other, RuleModelUsageBudget); ok {
		t.Fatalf("其他会话不应命中: %+v", other.Findings)
	}
}

func TestUsageBudgetMissingFieldsAreNotZero(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	session := "usage-missing"

	coverage := RecordModsEvent(stateDir, session, modsUsage(ModsTurnCompleteEvent,
		map[string]any{"foo": 12}), base)
	if len(coverage) == 0 || coverage[0].Path != "usage" {
		t.Fatalf("无法识别 usage 字段应记录 coverage: %+v", coverage)
	}
	result := evalWith(t, preTool("Read", map[string]any{"file_path": "/ws/a.go"}),
		Options{SessionID: session, StateDir: stateDir, Now: base.Add(time.Second)})
	if _, ok := findingByID(result, RuleModelUsageBudget); ok {
		t.Fatalf("缺失用量不得判为超限: %+v", result.Findings)
	}
	if !hasCoverage(result, "usage") {
		t.Fatalf("缺失用量应记录 coverage: %+v", result.Coverage)
	}
}

func TestUsageBudgetOnlyJudgedAtPreToolUse(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	session := "usage-modsonly"

	RecordModsEvent(stateDir, session, modsUsage(ModsTurnCompleteEvent,
		map[string]any{"total_tokens": 5000000}), base)
	event := modsUsage(ModsTurnCompleteEvent, map[string]any{"total_tokens": 5000000})
	result := evalWith(t, event, Options{SessionID: session, StateDir: stateDir, Now: base.Add(time.Second)})
	if _, ok := findingByID(result, RuleModelUsageBudget); ok {
		t.Fatalf("Mods 用量事件本身不应产生 finding: %+v", result.Findings)
	}
}

// ---------- 参数校验 ----------

func TestSessionRuleParamsValidation(t *testing.T) {
	valid := []struct {
		ruleID string
		params map[string]any
	}{
		{RuleSessionDelegation, map[string]any{"maxDepth": 1}},
		{RuleSessionDelegation, map[string]any{"maxDepth": 10}},
		{RuleModelUsageBudget, map[string]any{"maxTokens": 1000}},
		{RuleModelUsageBudget, map[string]any{"maxTokens": 100000000}},
		{RuleModelUsageBudget, map[string]any{"maxCostUsd": 0.01}},
		{RuleModelUsageBudget, map[string]any{"maxCostUsd": 1000}},
		{RuleModelUsageBudget, map[string]any{"maxTokens": 2000, "maxCostUsd": 2.5}},
	}
	for _, tc := range valid {
		if _, err := parseRuleParams(tc.ruleID, tc.params); err != nil {
			t.Errorf("%s %v 应通过校验: %v", tc.ruleID, tc.params, err)
		}
	}

	invalid := []struct {
		ruleID string
		params map[string]any
	}{
		{RuleSessionDelegation, map[string]any{"maxDepth": 0}},
		{RuleSessionDelegation, map[string]any{"maxDepth": 11}},
		{RuleSessionDelegation, map[string]any{"maxDepth": 2.5}},
		{RuleSessionDelegation, map[string]any{"maxTokens": 1000}},
		{RuleModelUsageBudget, map[string]any{"maxTokens": 999}},
		{RuleModelUsageBudget, map[string]any{"maxTokens": 100000001}},
		{RuleModelUsageBudget, map[string]any{"maxCostUsd": 0.001}},
		{RuleModelUsageBudget, map[string]any{"maxCostUsd": 1000.01}},
		{RuleModelUsageBudget, map[string]any{"maxCostUsd": "5"}},
		{RuleModelUsageBudget, map[string]any{"unknown": true}},
		{RuleSessionGoalDrift, map[string]any{"maxDepth": 3}},
	}
	for _, tc := range invalid {
		if _, err := parseRuleParams(tc.ruleID, tc.params); err == nil {
			t.Errorf("%s %v 应被拒绝", tc.ruleID, tc.params)
		}
	}

	defaults := defaultRuleParams()
	if defaults.maxDepth != 3 || defaults.maxTokens != 1000000 || defaults.maxCostUSD != 5 {
		t.Fatalf("默认参数 = %+v", defaults)
	}
	// 非法参数在评估路径退回默认值，不放宽判定。
	fallback := resolveRuleParams(RuleModelUsageBudget, map[string]any{"maxTokens": 0})
	if fallback.maxTokens != defaultUsageMaxTokens {
		t.Fatalf("非法参数应退回默认值: %+v", fallback)
	}
}

func TestSessionRulePolicyBlockValidation(t *testing.T) {
	policy := func(id, mode string) (runtime.Policy, error) {
		doc := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: test
spec:
  mode: observe
  rules: []
  builtinRules:
    - id: ` + id + `
      mode: ` + mode + `
`
		return runtime.ParsePolicyYAML([]byte(doc), "rev-1")
	}
	if _, err := policy(RuleSessionGoalDrift, "block"); err != nil {
		t.Fatalf("goal_drift 的 PreToolUse 是同步点，block 应被接受: %v", err)
	}
	if _, err := policy(RuleModelUsageBudget, "block"); err != nil {
		t.Fatalf("usage_budget 的 PreToolUse 是同步点，block 应被接受: %v", err)
	}
	if _, err := policy(RuleSessionDelegation, "block"); err == nil {
		t.Fatal("delegation 的 ModsAgentSpawn 不是同步点，block 应被拒绝")
	}
}

// ---------- 状态文件 ----------

func TestSessionStatePersistsNewFields(t *testing.T) {
	stateDir := t.TempDir()
	base := testTime(0)
	session := "state-fields"

	evalWith(t, promptEvent("只读分析一下"), Options{SessionID: session, StateDir: stateDir, Now: base})
	RecordModsEvent(stateDir, session, modsSpawn("child", "root"), base.Add(time.Second))
	RecordModsEvent(stateDir, session, modsUsage(ModsTurnCompleteEvent,
		map[string]any{"total_tokens": 500, "cost_usd": 0.5}), base.Add(2*time.Second))

	store, err := loadSessionStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	state := store.state(session)
	if state.ReadonlyIntentAt == 0 {
		t.Fatal("readonly_intent_at 未保存")
	}
	if state.DelegationDepth != 1 || len(state.DelegationSeen) != 1 {
		t.Fatalf("委派状态 = depth:%d seen:%+v", state.DelegationDepth, state.DelegationSeen)
	}
	if state.DelegationSeen[0] != (delegationEdge{Parent: "root", Child: "child"}) {
		t.Fatalf("委派边 = %+v", state.DelegationSeen[0])
	}
	if state.UsageTokens != 500 || state.UsageCostUSD != 0.5 || !state.UsageObserved {
		t.Fatalf("用量状态 = %+v", state)
	}
}
