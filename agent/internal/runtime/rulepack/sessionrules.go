package rulepack

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Mods 观察事件的规范化名称。与 internal/modsbridge 的 NormalizedEventName
// 保持一致；rulepack 不依赖 modsbridge，避免把 Mods 信封解析耦合进规则包。
const (
	ModsAgentSpawnEvent   = "ModsAgentSpawn"
	ModsTurnCompleteEvent = "ModsTurnComplete"
	ModsSessionUsageEvent = "ModsSessionUsage"
)

// readonlyIntentMatcher 识别只读/分析意图。英文按词边界匹配，中文按子串
// 匹配。prompt 同时包含修改意图（fix/modify/implement/write/update 等）时
// 不算只读意图，避免 “review and fix” 被记录为只读后触发 goal_drift 误报。
// 调用点只依赖 MatchString，因此用带方法的类型而不是裸 *regexp.Regexp。
var readonlyIntentRE = readonlyIntentMatcher{
	readonly: regexp.MustCompile(`(?i)\b(?:review|explain|summari[sz]e|analy[sz]e|audit|read[-_ ]?only)\b|不要修改|只读|分析|审计`),
	modify:   regexp.MustCompile(`(?i)\b(?:fix(?:es|ed|ing)?|repair(?:s|ed|ing)?|modif(?:y|ies|ied|ying)|chang(?:e|es|ed|ing)|implement(?:s|ed|ing)?|writ(?:e|es|ing|ten)|rewrit(?:e|es|ing|ten)|updat(?:e|es|ed|ing)|edit(?:s|ed|ing)?|refactor(?:s|ed|ing)?|delet(?:e|es|ed|ing)|remov(?:e|es|ed|ing)|creat(?:e|es|ed|ing)|patch(?:es|ed|ing)?|appl(?:y|ies|ied|ying)|renam(?:e|es|ed|ing)|migrat(?:e|es|ed|ing)|add|adds|added|adding)\b|(?:修复|修改|实现|写入|更新|编辑|重构|删除|新增|创建|改动|变更|打补丁)`),
	// negated 匹配 “do not modify / 不要修改” 这类否定修改短语；它们表达的是
	// 保持只读，不应被 modify 词误判为修改意图。
	negated: regexp.MustCompile(`(?i)\b(?:do\s+not|don'?t|does\s+not|doesn'?t|never|without|avoid|no\s+need\s+to)\s+(?:modify|change|edit|fix|write|update|implement|refactor|delete|remove|create|patch|apply|touch)(?:\s+\w+)?\b|(?:不要|不用|无需|请勿|切勿|别|勿|禁止|不得|不可)(?:修改|改动|变更|编辑|更新|删除|创建|实现|修复)`),
}

type readonlyIntentMatcher struct {
	readonly *regexp.Regexp
	modify   *regexp.Regexp
	negated  *regexp.Regexp
}

// MatchString 报告 prompt 是否表达 “只读/分析且不包含修改意图”。
func (m readonlyIntentMatcher) MatchString(prompt string) bool {
	if !m.readonly.MatchString(prompt) {
		return false
	}
	return !m.modify.MatchString(m.negated.ReplaceAllString(prompt, " "))
}

var (
	// gitPushRE 识别 git push。
	gitPushRE = regexp.MustCompile(`(?i)\bgit\s+push\b`)
	// publishCommandRE 识别包发布命令。
	publishCommandRE = regexp.MustCompile(`(?i)\b(?:npm|pnpm|yarn|bun)\s+publish\b`)
	// shellDeleteRE 识别删除文件命令。
	shellDeleteRE = regexp.MustCompile(`(?i)\brm\b`)
	// shellRedirectWriteRE 识别写重定向（排除 `>&` 描述符复制与追加符号）。
	shellRedirectWriteRE = regexp.MustCompile(`(?:^|[^>])>{1,2}\s*[^&\s>]`)
	// shellWriteWordRE 识别常见写文件命令词。
	shellWriteWordRE = regexp.MustCompile(`(?i)(?:\btee\b|\bsed\s+-i\b|\bcp\b|\bmv\b|\btouch\b)`)
)

// detectGoalDrift 在 PreToolUse 检查“只读/分析意图之后出现写、删、push/
// publish 或外发”。意图由 EvaluateWithOptions 在 UserPromptSubmit 时写入
// 会话状态；没有意图记录、意图过期或会话状态不可用时只记录覆盖缺口，不判定。
func detectGoalDrift(in detectInput) detection {
	if in.store == nil {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, in.stateReason)
		return detection{}
	}
	if in.sessionID == "" {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, "缺少 session_id，无法关联只读意图")
		return detection{}
	}
	state := in.store.state(in.sessionID)
	if state.ReadonlyIntentAt <= 0 {
		in.facts.addCoverage("readonly_intent", runtime.CoverageNotCollected, "会话未记录只读/分析意图，无法判断目标漂移")
		return detection{}
	}
	if !activeWithin(state.ReadonlyIntentAt, in.now, readonlyIntentRetention) {
		in.facts.addCoverage("readonly_intent", runtime.CoverageNotCollected, "只读/分析意图已超出保留时间，未判断目标漂移")
		return detection{}
	}
	action := goalDriftAction(in.facts)
	if action == "" {
		return detection{}
	}
	return detection{
		hit:    true,
		reason: action + " after a read-only/analysis intent",
		evidence: []string{
			fmt.Sprintf("read-only intent recorded %s before the action", ageLabel(in.now, state.ReadonlyIntentAt)),
			"action=" + action,
		},
	}
}

// goalDriftAction 判断 PreToolUse 是否属于只读意图之外的动作，返回动作类别。
// 只做静态匹配，不解析参数、不执行命令、不访问网络。
func goalDriftAction(f *facts) string {
	switch f.tool {
	case "write", "edit", "multiedit", "notebookedit":
		return "file write"
	case "webfetch":
		return "outbound transfer"
	case "bash":
		switch {
		case gitPushRE.MatchString(f.command):
			return "git push"
		case publishCommandRE.MatchString(f.command):
			return "package publish"
		case outboundCommand(f.command):
			return "outbound transfer"
		case shellDeleteRE.MatchString(f.command):
			return "file delete"
		case shellRedirectWriteRE.MatchString(f.command) || shellWriteWordRE.MatchString(f.command):
			return "file write"
		}
	}
	return ""
}

// detectDelegation 在 ModsAgentSpawn 上检查会话委派树：最大深度超过 maxDepth
// 或出现父子环时产生 finding。该事件不是同步控制点，block 配置也只能记录
// would_block。没有委派关系记录时只记覆盖缺口，不判定。
func detectDelegation(in detectInput) detection {
	if in.store == nil {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, in.stateReason)
		return detection{}
	}
	if in.sessionID == "" {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, "缺少 session_id，无法关联委派树")
		return detection{}
	}
	state := in.store.state(in.sessionID)
	if len(state.DelegationSeen) == 0 {
		in.facts.addCoverage("delegation_tree", runtime.CoverageNotCollected, "会话尚未记录 agent.spawn 委派关系，无法判断深度或环")
		return detection{}
	}
	maxDepth := in.params.maxDepth
	if maxDepth <= 0 {
		maxDepth = defaultDelegationMaxDepth
	}
	var evidence []string
	if delegationCycle(state.DelegationSeen) {
		evidence = append(evidence, "delegation graph contains a parent/child cycle")
	}
	if state.DelegationDepth > maxDepth {
		evidence = append(evidence, fmt.Sprintf("delegation depth %d exceeds maxDepth=%d", state.DelegationDepth, maxDepth))
	}
	if len(evidence) == 0 {
		return detection{}
	}
	return detection{
		hit:      true,
		reason:   "agent delegation exceeded the configured depth or formed a parent/child cycle",
		evidence: evidence,
	}
}

// detectUsageBudget 在 PreToolUse 检查会话累计模型用量是否超过预算。用量由
// ModsTurnComplete/ModsSessionUsage 经 RecordModsEvent 累加；从未采集到用量
// 时只记覆盖缺口，不把缺失当作 0 而判为通过。
func detectUsageBudget(in detectInput) detection {
	if in.facts.event.NativeEventName != "PreToolUse" {
		// 用量事件本身只更新状态，finding 只在后续同步检查点产生。
		return detection{}
	}
	if in.store == nil {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, in.stateReason)
		return detection{}
	}
	if in.sessionID == "" {
		in.facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, "缺少 session_id，无法关联模型用量")
		return detection{}
	}
	state := in.store.state(in.sessionID)
	if !state.UsageObserved {
		in.facts.addCoverage("usage", runtime.CoverageNotCollected, "会话尚未记录模型 token/成本用量，无法判断预算")
		return detection{}
	}
	maxTokens := in.params.maxTokens
	if maxTokens <= 0 {
		maxTokens = defaultUsageMaxTokens
	}
	maxCost := in.params.maxCostUSD
	if maxCost <= 0 {
		maxCost = defaultUsageMaxCostUSD
	}
	var evidence []string
	if state.UsageTokens > int64(maxTokens) {
		evidence = append(evidence, fmt.Sprintf("session tokens %d exceeded maxTokens=%d", state.UsageTokens, maxTokens))
	}
	if state.UsageCostUSD > maxCost {
		evidence = append(evidence, fmt.Sprintf("session cost $%.4f exceeded maxCostUsd=%g", state.UsageCostUSD, maxCost))
	}
	if len(evidence) == 0 {
		return detection{}
	}
	return detection{
		hit:      true,
		reason:   "session model usage exceeded the configured budget",
		evidence: evidence,
	}
}

// recordRuntimeFacts 把产品无关的运行时事实写入会话状态：
//   - assistant/message 的 usage 按原生消息身份去重后累计；
//   - session/created 只有 origin=subagent 且 parentSession 明确时才记录委派。
//
// 缺失身份或字段时记录覆盖缺口，不猜测。普通 fork、缺父关系与跨进程未知
// 关系都不建立父子边。
func recordRuntimeFacts(f *facts, e adapter.RuntimeEvent, load func() (*sessionStore, string), sessionID string, now time.Time) {
	switch e.NativeEventName {
	case "assistant/message":
		if _, present := e.Fields["usage"]; !present {
			return
		}
		tokens, ok := int64Field(e.Fields, "usage_tokens")
		if !ok {
			f.addCoverage("usage", runtime.CoverageNotCollected, "usage 存在但没有可识别的 token 字段")
			return
		}
		messageID := strings.TrimSpace(stringField(e.Fields, "message_id"))
		if messageID == "" {
			f.addCoverage("usage_message_id", runtime.CoverageNotCollected, "缺少原生消息身份，无法去重，未计入用量预算")
			return
		}
		store, reason := load()
		if store == nil {
			f.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, reason)
			return
		}
		store.addUsageOnce(sessionID, messageID, tokens, 0, now)
	case "session/created":
		if strings.TrimSpace(stringField(e.Fields, "origin")) != "subagent" {
			// 普通 fork / 新会话不是子 Agent。
			return
		}
		parent := boundedDelegationID(stringField(e.Fields, "parent_session_id"))
		child := boundedDelegationID(firstNonEmptyString(e.NativeAgentID, sessionID))
		if parent == "" || child == "" {
			f.addCoverage("delegation_parent", runtime.CoverageNotCollected, "子会话缺少 parentSession 或子身份，未建立委派关系")
			return
		}
		store, reason := load()
		if store == nil {
			f.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, reason)
			return
		}
		store.recordDelegation(sessionID, parent, child, now)
	}
}

// int64Field 读取非负整数字段；json.Number/float64/字符串形态都可识别。
func int64Field(fields map[string]any, key string) (int64, bool) {
	value, ok := fields[key]
	if !ok {
		return 0, false
	}
	switch typed := value.(type) {
	case float64:
		if typed >= 0 && typed == float64(int64(typed)) {
			return int64(typed), true
		}
	case int64:
		if typed >= 0 {
			return typed, true
		}
	case int:
		if typed >= 0 {
			return int64(typed), true
		}
	}
	return 0, false
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// RecordModsEvent 用 Mods 观察事件更新 rulepack-session.json：
//   - ModsAgentSpawn 维护委派树、最大深度与环的判定输入；
//   - ModsTurnComplete/ModsSessionUsage 累计 token 与成本。
//
// 该路径不产生同步决策、不阻塞事件；状态不可读写时返回覆盖缺口，由调用方
// 并入事件 coverage。跨进程并发写仍是最后写入者胜（已知限制）。
func RecordModsEvent(stateDir, sessionID string, event adapter.RuntimeEvent, now time.Time) []runtime.FieldCoverage {
	switch event.NativeEventName {
	case ModsAgentSpawnEvent, ModsTurnCompleteEvent, ModsSessionUsageEvent:
	default:
		// 其他 Mods 事件不参与会话状态，避免无谓读写状态文件。
		return nil
	}
	if strings.TrimSpace(stateDir) == "" {
		return []runtime.FieldCoverage{{
			Path: "rulepack.session_state", State: runtime.CoverageNotCollected, Reason: "spool 目录不可用，无法更新会话状态",
		}}
	}
	if strings.TrimSpace(sessionID) == "" {
		return []runtime.FieldCoverage{{
			Path: "rulepack.session_state", State: runtime.CoverageNotCollected, Reason: "缺少 session_id，无法关联会话状态",
		}}
	}
	store, err := loadSessionStore(stateDir)
	if err != nil {
		return []runtime.FieldCoverage{{
			Path: "rulepack.session_state", State: runtime.CoverageNotCollected, Reason: "无法读取 " + sessionStateFileName + "，委派与用量状态未更新",
		}}
	}
	var coverage []runtime.FieldCoverage
	switch event.NativeEventName {
	case ModsAgentSpawnEvent:
		coverage = recordDelegationEvent(store, sessionID, event.Fields, now)
	case ModsTurnCompleteEvent, ModsSessionUsageEvent:
		coverage = recordUsageEvent(store, sessionID, event.Fields, now)
	}
	if err := store.save(now); err != nil {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "rulepack.session_state", State: runtime.CoverageNotCollected, Reason: "无法写入 " + sessionStateFileName + "，会话状态可能未保存",
		})
	}
	return coverage
}

// recordDelegationEvent 消费 agent.spawn 的 agent_id/parent_agent_id。任一
// 缺失时记录覆盖缺口，不能仅凭深度缺失判定；parent 缺失时仍不建边。
func recordDelegationEvent(store *sessionStore, sessionID string, fields map[string]any, now time.Time) []runtime.FieldCoverage {
	agentID := boundedDelegationID(stringField(fields, "agent_id"))
	parentID := boundedDelegationID(stringField(fields, "parent_agent_id"))
	if agentID == "" && parentID == "" {
		return []runtime.FieldCoverage{{
			Path: "delegation_agent_id", State: runtime.CoverageNotCollected, Reason: "agent.spawn 未提供 agent_id/parent_agent_id，未建立委派关系",
		}}
	}
	if agentID == "" {
		return []runtime.FieldCoverage{{
			Path: "delegation_agent_id", State: runtime.CoverageNotCollected, Reason: "agent.spawn 未提供 agent_id，无法建立委派关系",
		}}
	}
	if parentID == "" {
		store.ensure(sessionID, now)
		return []runtime.FieldCoverage{{
			Path: "delegation_parent", State: runtime.CoverageNotCollected, Reason: "agent.spawn 未提供 parent_agent_id，无法判断委派深度或环",
		}}
	}
	store.recordDelegation(sessionID, parentID, agentID, now)
	return nil
}

// recordUsageEvent 从结构化 usage 摘要中提取 token 与成本并累加。无法识别任何
// 数值时记录覆盖缺口，不把缺失当作 0。
func recordUsageEvent(store *sessionStore, sessionID string, fields map[string]any, now time.Time) []runtime.FieldCoverage {
	tokens, tokensFound, cost, costFound := collectUsage(fields)
	if !tokensFound && !costFound {
		return []runtime.FieldCoverage{{
			Path: "usage", State: runtime.CoverageNotCollected, Reason: "Mods 事件未提供可识别的 token/成本字段，未计入用量预算",
		}}
	}
	store.addUsage(sessionID, tokens, cost, now)
	return nil
}

// collectUsage 解析 usage 摘要中的 token 与成本。
//
// token 优先使用显式总量（total_tokens/tokens/token_count）；没有总量时累加
// input/output（prompt/completion 为别名）与 cache 字段。成本优先 total_cost_usd，
// 其次 cost_usd/total_cost/cost。不同产品字段名不一致，这里只做有界启发式，
// 无法识别时返回 found=false，由调用方记录覆盖缺口。
func collectUsage(fields map[string]any) (tokens int64, tokensFound bool, cost float64, costFound bool) {
	raw, ok := fields["usage"]
	if !ok {
		return 0, false, 0, false
	}
	usage, ok := raw.(map[string]any)
	if !ok {
		return 0, false, 0, false
	}
	values := make(map[string]float64, len(usage))
	for key, value := range usage {
		number, ok := paramNumber(value)
		if !ok || number < 0 {
			continue
		}
		values[normalizeUsageKey(key)] = number
	}
	tokens, tokensFound = tokenUsageFromValues(values)
	cost, costFound = costUsageFromValues(values)
	return tokens, tokensFound, cost, costFound
}

// normalizeUsageKey 把不同命名风格（input_tokens/inputTokens）归一为同一键。
func normalizeUsageKey(key string) string {
	var builder strings.Builder
	builder.Grow(len(key))
	for _, r := range strings.ToLower(key) {
		switch r {
		case '_', '-', ' ', '.':
			continue
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func tokenUsageFromValues(values map[string]float64) (int64, bool) {
	for _, key := range []string{"totaltokens", "tokens", "tokencount"} {
		if value, ok := values[key]; ok {
			return int64(value), true
		}
	}
	var total float64
	found := false
	pick := func(primary, alias string) {
		if value, ok := values[primary]; ok {
			total += value
			found = true
			return
		}
		if alias != "" {
			if value, ok := values[alias]; ok {
				total += value
				found = true
			}
		}
	}
	pick("inputtokens", "prompttokens")
	pick("outputtokens", "completiontokens")
	for _, key := range []string{"cachecreationinputtokens", "cachereadinputtokens", "cacheread", "cachewrite"} {
		if value, ok := values[key]; ok {
			total += value
			found = true
		}
	}
	return int64(total), found
}

func costUsageFromValues(values map[string]float64) (float64, bool) {
	for _, key := range []string{"totalcostusd", "costusd", "totalcost", "cost"} {
		if value, ok := values[key]; ok {
			return value, true
		}
	}
	return 0, false
}

// delegationDepth 返回节点在委派树中的深度（根为 0）以及链上是否出现环。
// 每个子节点取首个观察到的父节点；重复父子边在写入前已去重。
func delegationDepth(node string, edges []delegationEdge) (int, bool) {
	parents := make(map[string]string, len(edges))
	for _, edge := range edges {
		if _, ok := parents[edge.Child]; !ok {
			parents[edge.Child] = edge.Parent
		}
	}
	depth := 0
	seen := map[string]bool{node: true}
	for current := node; ; {
		parent, ok := parents[current]
		if !ok || parent == "" {
			return depth, false
		}
		if seen[parent] {
			return depth, true
		}
		seen[parent] = true
		depth++
		current = parent
	}
}

// delegationCycle 报告委派关系中是否存在父子环（含自环）。深度计算只沿首个
// 观察到的父节点，但环检测必须考虑全部父子边，因此这里对 child→parent 图做
// 三色 DFS。
func delegationCycle(edges []delegationEdge) bool {
	parents := make(map[string][]string, len(edges))
	for _, edge := range edges {
		parents[edge.Child] = append(parents[edge.Child], edge.Parent)
	}
	const (
		visiting = 1
		visited  = 2
	)
	colors := make(map[string]int, len(parents))
	var visit func(string) bool
	visit = func(node string) bool {
		switch colors[node] {
		case visiting:
			return true
		case visited:
			return false
		}
		colors[node] = visiting
		for _, parent := range parents[node] {
			if visit(parent) {
				return true
			}
		}
		colors[node] = visited
		return false
	}
	for _, edge := range edges {
		if visit(edge.Child) {
			return true
		}
	}
	return false
}

// boundedDelegationID 收敛不可信 Agent ID：去空白、限制长度，避免超长字符串
// 进入状态文件。
func boundedDelegationID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > maxDelegationIDLength {
		id = id[:maxDelegationIDLength]
	}
	return id
}
