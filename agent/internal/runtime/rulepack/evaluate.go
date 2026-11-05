package rulepack

import (
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Finding 是一条内置规则的命中结果。Action 为 deny 表示该命中已在同步
// 控制点实际阻断；WouldAction 为 deny 表示只记录了 would_block（observe
// 模式，或 block 配置落在非同步控制点）。Action/WouldAction 都为空表示
// 仅观察的信息性记录（例如 MCP/model 未配置 allowlist），不构成阻断依据。
type Finding struct {
	RuleID       string
	Category     Category
	ControlPoint string
	Severity     string
	Mode         runtime.Mode
	Action       runtime.Action
	WouldAction  runtime.Action
	Reason       string
	Evidence     []string
}

// Result 是一次内置规则评估的结果。Coverage 只包含本次评估无法检查的
// 字段；Decision 是命中结果合并后的策略决策（未命中时为零值）。
type Result struct {
	Findings []Finding
	Coverage []runtime.FieldCoverage
	Decision runtime.Decision
}

// Options 提供会话状态相关的评估上下文。SessionID/StateDir 为空时，污点与
// 资源计数规则记录覆盖缺口而不是假装检查完成；Now 为空使用当前时间。
// Mode 是策略 runtime section 的全局模式：规则未显式配置 mode 时作为 fallback，
// 规则自身 mode 覆盖它。Products 是 runtime section 的 scope.products：非空时
// 只评估这些产品的事件。
type Options struct {
	SessionID string
	StateDir  string
	Now       time.Time
	Mode      runtime.Mode
	Products  []string
}

// Evaluate 对单个事件执行全部已启用的内置规则（无会话状态上下文）。
func Evaluate(e adapter.RuntimeEvent, overrides []runtime.BuiltinRuleOverride) Result {
	return EvaluateWithOptions(e, overrides, Options{})
}

// EvaluateWithOptions 对单个事件执行全部已启用的内置规则。overrides 来自策略
// 的 spec.builtinRules：未列出的规则使用默认值；Enabled 缺省为 true；Mode 为空
// 使用规则默认模式；Params 按规则目录解析。多个命中按 severity、规则 priority、
// rule ID 稳定排序。
func EvaluateWithOptions(e adapter.RuntimeEvent, overrides []runtime.BuiltinRuleOverride, opts Options) Result {
	if !productInScope(opts.Products, e.Product) {
		return Result{}
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	result := Result{}
	config := effectiveOverrides(overrides)
	facts := extractFacts(e)

	var store *sessionStore
	stateReason := ""
	stateLoaded := false
	releaseLock := func() {}
	loadState := func() (*sessionStore, string) {
		if stateLoaded {
			return store, stateReason
		}
		stateLoaded = true
		switch {
		case opts.StateDir == "":
			stateReason = "spool 目录不可用，无法读写会话状态"
		case opts.SessionID == "":
			stateReason = "缺少 session_id，无法关联会话状态"
		default:
			// 跨进程互斥覆盖“读取-修改-写回”整段：helper 与 CLI 回退并发评估
			// 同一事件时不能互相覆盖计数或污点。取锁失败记录缺口，不假装已更新。
			unlock, err := acquireStateLock(opts.StateDir, stateLockTimeout)
			if err != nil {
				stateReason = "无法取得会话状态锁（" + err.Error() + "），污点与资源规则未完成检查"
				return nil, stateReason
			}
			releaseLock = unlock
			loaded, err := loadSessionStore(opts.StateDir)
			if err != nil {
				stateReason = "无法读取 " + sessionStateFileName + "，污点与资源规则未完成检查"
				return nil, stateReason
			}
			store = loaded
		}
		return store, stateReason
	}
	defer func() { releaseLock() }()

	// 产品无关事实：usage 按消息身份去重累计，子会话只按显式 origin 记录委派。
	// 两者共享本次评估的会话状态锁与写回边界。
	recordRuntimeFacts(&facts, e, loadState, opts.SessionID, now)

	// M5c：UserPromptSubmit 的只读/分析意图写入会话状态，供后续 PreToolUse
	// 的 goal_drift 规则检查。关键词判定是启发式的，只记录时间，不保存 prompt
	// 原文；状态不可用时由 goal_drift 报告覆盖缺口。
	if e.NativeEventName == "UserPromptSubmit" {
		if prompt := strings.TrimSpace(stringField(e.Fields, "prompt")); prompt != "" && readonlyIntentRE.MatchString(prompt) {
			if promptStore, _ := loadState(); promptStore != nil {
				promptStore.markReadonlyIntent(opts.SessionID, now)
			}
		}
	}

	for _, rule := range Catalog() {
		cfg, overridden := config[rule.ID]
		if overridden && !cfg.enabled {
			continue
		}
		if !rule.Implemented || !ruleApplies(rule, e.NativeEventName) {
			continue
		}
		// 规则级 mode 覆盖策略 runtime section 的全局 fallback；两者都未给出时
		// 使用规则默认模式（M3a 全部为 observe），保持失效安全。
		mode := rule.DefaultMode
		if opts.Mode == runtime.ModeObserve || opts.Mode == runtime.ModeBlock {
			mode = opts.Mode
		}
		if overridden && cfg.mode != "" {
			mode = cfg.mode
		}
		params := resolveRuleParams(rule.ID, cfg.params)
		var ruleStore *sessionStore
		var ruleStateReason string
		if needsSessionState(rule.ID) {
			ruleStore, ruleStateReason = loadState()
		}
		det := detectRule(detectInput{
			facts:       &facts,
			params:      params,
			store:       ruleStore,
			stateReason: ruleStateReason,
			sessionID:   opts.SessionID,
			now:         now,
		}, rule.ID)
		if !det.hit {
			continue
		}
		finding := Finding{
			RuleID:       rule.ID,
			Category:     rule.Category,
			ControlPoint: e.NativeEventName,
			Severity:     rule.Severity,
			Mode:         mode,
			Reason:       det.reason,
			Evidence:     det.evidence,
		}
		if det.informational {
			// 空 allowlist 等配置只允许观察：即使 mode=block 也不产生阻断。
			finding.Mode = runtime.ModeObserve
		} else if mode == runtime.ModeBlock && runtime.IsSynchronousEvent(string(e.Product), e.NativeEventName) {
			finding.Action = runtime.ActionDeny
		} else {
			finding.WouldAction = runtime.ActionDeny
		}
		result.Findings = append(result.Findings, finding)
	}
	if store != nil {
		if err := store.save(now); err != nil {
			facts.addCoverage("rulepack.session_state", runtime.CoverageNotCollected, "无法写入 "+sessionStateFileName+"，本次会话状态可能未保存")
		}
	}
	sortFindings(result.Findings)
	result.Decision = buildDecision(result.Findings)
	// 检测阶段可能追加覆盖缺口（例如缺少 cwd），必须在规则评估后读取。
	result.Coverage = facts.coverage
	return result
}

// needsSessionState 报告规则是否依赖会话状态文件。
func needsSessionState(ruleID string) bool {
	switch ruleID {
	case RuleSessionTaint, RuleResourceAbuse, RuleSessionGoalDrift, RuleSessionDelegation, RuleModelUsageBudget:
		return true
	default:
		return false
	}
}

type overrideConfig struct {
	enabled bool
	mode    runtime.Mode
	params  map[string]any
}

// effectiveOverrides 把策略覆盖规范化为按 ID 索引的配置。未知 mode 视为
// 未配置（使用规则默认），保持失效安全：不会意外进入 block。
func effectiveOverrides(overrides []runtime.BuiltinRuleOverride) map[string]overrideConfig {
	if len(overrides) == 0 {
		return nil
	}
	out := make(map[string]overrideConfig, len(overrides))
	for _, override := range overrides {
		id := strings.TrimSpace(override.ID)
		if id == "" {
			continue
		}
		mode := runtime.Mode(strings.TrimSpace(override.Mode))
		if mode != runtime.ModeObserve && mode != runtime.ModeBlock {
			mode = ""
		}
		out[id] = overrideConfig{enabled: override.IsEnabled(), mode: mode, params: override.Params}
	}
	return out
}

// detection 是单条规则的检测结果。informational 表示只观察、不构成阻断
// 依据（例如未配置 allowlist 时的 MCP/model 调用）。
type detection struct {
	reason        string
	evidence      []string
	hit           bool
	informational bool
}

// detectInput 是检测器需要的评估上下文。
type detectInput struct {
	facts       *facts
	params      ruleParams
	store       *sessionStore
	stateReason string
	sessionID   string
	now         time.Time
}

func ruleApplies(rule Rule, eventName string) bool {
	for _, controlPoint := range rule.ControlPoints {
		if controlPoint == eventName {
			return true
		}
	}
	return false
}

// productInScope 报告事件产品是否落在 runtime section 的 scope.products 中。
// 空 scope 适用于所有产品，与 runtime.Decide 的语义一致。
func productInScope(products []string, product adapter.ProductID) bool {
	if len(products) == 0 {
		return true
	}
	for _, candidate := range products {
		if strings.TrimSpace(candidate) == string(product) {
			return true
		}
	}
	return false
}

// sortFindings 先按严重级别降序，再按规则 priority 升序，最后按 rule ID，
// 保证同一事件的输出顺序稳定。
func sortFindings(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		left, right := findings[i], findings[j]
		leftSeverity, rightSeverity := severityRank(left.Severity), severityRank(right.Severity)
		if leftSeverity != rightSeverity {
			return leftSeverity > rightSeverity
		}
		leftPriority, rightPriority := rulePriority(left.RuleID), rulePriority(right.RuleID)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		return left.RuleID < right.RuleID
	})
}

func rulePriority(id string) int {
	if rule, ok := Lookup(id); ok {
		return rule.Priority
	}
	return 1 << 30
}

// buildDecision 把排序后的命中合并为一个决策：任一命中实际 deny 时取排序
// 最靠前的 deny；否则记录 would_block 与最靠前的阻断性命中；只有信息性命中
// 时记录 observed 决策，不声明 would_block。
func buildDecision(findings []Finding) runtime.Decision {
	if len(findings) == 0 {
		return runtime.Decision{}
	}
	blocking := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		if finding.Action == runtime.ActionDeny || finding.WouldAction == runtime.ActionDeny {
			blocking = append(blocking, finding)
		}
	}
	if len(blocking) == 0 {
		top := findings[0]
		return runtime.Decision{
			Action: runtime.ActionAllow,
			RuleID: top.RuleID,
			Reason: "builtin rule observed without enforcement: " + top.RuleID + " — " + top.Reason,
		}
	}
	for _, finding := range blocking {
		if finding.Action != runtime.ActionDeny {
			continue
		}
		return runtime.Decision{
			Action: runtime.ActionDeny,
			RuleID: finding.RuleID,
			Reason: "builtin rule matched: " + finding.RuleID + " — " + finding.Reason,
		}
	}
	top := blocking[0]
	reason := "builtin rule matched in observe mode; recorded as would_block: " + top.RuleID
	if top.Mode == runtime.ModeBlock {
		reason = "synchronous blocking is not supported at this control point; recorded as would_block: " + top.RuleID
	}
	return runtime.Decision{
		Action:      runtime.ActionAllow,
		WouldAction: runtime.ActionDeny,
		RuleID:      top.RuleID,
		Reason:      reason,
	}
}

// detectRule 按规则 ID 分派确定性检测。返回纯文本原因、证据片段与是否命中；
// 证据不包含完整命令或提示，避免把敏感原文写入决策记录。
func detectRule(in detectInput, ruleID string) detection {
	switch ruleID {
	case RuleMCPToolPolicy:
		return detectMCPToolPolicy(in)
	case RuleModelSwitch:
		return detectModelSwitch(in)
	case RuleSessionTaint:
		return detectSessionTaint(in)
	case RuleResourceAbuse:
		return detectResourceAbuse(in)
	case RuleInjectionClassifier:
		return detectInjectionClassifier(in)
	case RuleSessionGoalDrift:
		return detectGoalDrift(in)
	case RuleSessionDelegation:
		return detectDelegation(in)
	case RuleModelUsageBudget:
		return detectUsageBudget(in)
	default:
		return detectStateless(in.facts, ruleID)
	}
}

// detectStateless 分派不依赖会话状态的 M3a 规则。
func detectStateless(facts *facts, ruleID string) detection {
	reason, evidence, hit := detect(ruleID, facts)
	return detection{reason: reason, evidence: evidence, hit: hit}
}

// detect 按规则 ID 分派确定性检测（M3a 无状态规则）。
func detect(ruleID string, facts *facts) (string, []string, bool) {
	switch ruleID {
	case RuleDownloadExec:
		return detectDownloadExec(facts.command)
	case RuleRecursiveDelete:
		return detectRecursiveDelete(facts)
	case RulePrivilege:
		return detectPrivilege(facts.command)
	case RuleObfuscatedExec:
		return detectObfuscatedExec(facts.command)
	case RuleReverseShell:
		return detectReverseShell(facts.command)
	case RuleSensitiveRead:
		return detectSensitiveRead(facts)
	case RuleOutsideWorkspaceWrite:
		return detectOutsideWorkspaceWrite(facts)
	case RuleEgressIPLiteral:
		return detectEgressIPLiteral(facts)
	case RuleEgressPrivateNetwork:
		return detectEgressPrivateNetwork(facts)
	case RuleEgressUserinfo:
		return detectEgressUserinfo(facts)
	case RuleInjectionHiddenUnicode:
		return detectHiddenUnicode(facts.injection)
	case RuleInjectionRoleMarker:
		return detectRoleMarker(facts.injection)
	default:
		return "", nil, false
	}
}
