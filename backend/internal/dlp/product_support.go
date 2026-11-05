package dlp

import (
	"fmt"
	"slices"
	"strings"
)

// 内置规则在产品上的支持状态。block 只用于至少一个 canonical 控制点在该产品
// 已验证为同步点且规则事实可见的情况；未验证能力不得冒充 block。
const (
	ProductSupportBlock       = "block"
	ProductSupportObserve     = "observe"
	ProductSupportUnsupported = "unsupported"
	ProductSupportUnknown     = "unknown"
)

// ProductSupport 描述一条规则在单个产品上的执行能力。ControlPoints 是该产品
// 对应的原生事件名（unsupported 时为空数组）；block 只有在产品完成实机阻断
// 验证时才能出现。Claude Code 为端到端验证；Codex 仅 hook 进程级验证，block
// 时 reason 注明该限制；其余产品一律不得 block。
type ProductSupport struct {
	Product       string   `json:"product"`
	Status        string   `json:"status"`
	ControlPoints []string `json:"control_points"`
	Reason        string   `json:"reason"`
}

// Canonical control points 见 docs/superpowers/plans/security/15-runtime-capability-model.md。
// 规则只引用 canonical 控制点；产品差异由本文件的静态矩阵表达。
const (
	CanonicalToolBefore      = "tool.before"
	CanonicalToolAfter       = "tool.after"
	CanonicalPromptSubmit    = "prompt.submit"
	CanonicalApprovalRequest = "approval.request"
	CanonicalConfigChange    = "config.change"
	CanonicalBatchAfter      = "batch.after"
	CanonicalModelSwitch     = "model.switch"
	CanonicalAgentSpawn      = "agent.spawn"
	CanonicalTurnUsage       = "turn.usage"
)

// productSupportProducts 是产品支持矩阵的固定顺序，与 Agent 已注册的产品一致。
var productSupportProducts = []string{
	"claude-code",
	"codex",
	"cursor",
	"kilocode",
	"cline",
	"hermes",
	"openclaw",
	"qoder",
	"qoder-cn",
	"workbuddy",
	"deepseek-harness",
}

// productBlockVerification 记录产品同步阻断能力的实机验证程度。adapter 目录
// 声明了同步点、且 adapter 已接 ruleexec，并不等于真实产品执行路径已完成
// 端到端验证；block 还要求产品达到对应验证等级。
type productBlockVerification int

const (
	// blockVerificationNone：尚未完成实机阻断验证，只能 observe/unknown。
	blockVerificationNone productBlockVerification = iota
	// blockVerificationHookProcess：仅 hook 进程级验证，真实产品执行路径未完成。
	blockVerificationHookProcess
	// blockVerificationVerified：端到端实机验证。
	blockVerificationVerified
)

// productBlockVerificationLevels 只登记已完成阻断验证的产品；未登记产品默认
// blockVerificationNone，即使 adapter 目录声明了同步点也不得标 block。
var productBlockVerificationLevels = map[string]productBlockVerification{
	"claude-code": blockVerificationVerified,
	"codex":       blockVerificationHookProcess,
}

// ruleBlockProductAllowlist 收窄特定规则的 block 产品范围。未登记的规则允许
// 所有达到 block 验证等级的产品；空列表表示任何产品都暂不可 block。
var ruleBlockProductAllowlist = map[string][]string{
	// goal_drift 依赖意图事实：Claude Code 端到端验证，Codex 仅在 Hook 进程级
	// 验证（真实 codex exec 端到端未完成），block 时由 reason 注明该限制。
	RuleSessionGoalDrift: {"claude-code", "codex"},
	// usage_budget 的 Mods usage 事件尚未实机验证，任何产品暂不可 block；
	// Backend block 校验据此拒绝配置。
	RuleModelUsageBudget: {},
}

// ruleControlPointCanonical 把规则控制点（沿用 Claude Code 原生事件名）映射到
// canonical 控制点。未登记的控制点不会出现在 product_support 中。
var ruleControlPointCanonical = map[string]string{
	"PreToolUse":        CanonicalToolBefore,
	"PostToolUse":       CanonicalToolAfter,
	"UserPromptSubmit":  CanonicalPromptSubmit,
	"PermissionRequest": CanonicalApprovalRequest,
	"ConfigChange":      CanonicalConfigChange,
	"PostToolBatch":     CanonicalBatchAfter,
	"PreModelSwitch":    CanonicalModelSwitch,
	"ModsAgentSpawn":    CanonicalAgentSpawn,
	"ModsTurnComplete":  CanonicalTurnUsage,
	"ModsSessionUsage":  CanonicalTurnUsage,
}

// canonicalProductCapability 是某产品对 canonical 控制点的静态能力声明。
// Synchronous 表示该原生事件已实机验证为同步阻断点；FactsVisible 表示规则
// 判定所需事实在该事件上可见；Verified 为 false 的映射只能标 unknown。
type canonicalProductCapability struct {
	Native       []string
	Synchronous  bool
	FactsVisible bool
	Verified     bool
}

func verifiedCapability(synchronous bool, natives ...string) canonicalProductCapability {
	return canonicalProductCapability{
		Native:       natives,
		Synchronous:  synchronous,
		FactsVisible: true,
		Verified:     true,
	}
}

// productCanonicalCapabilities 依据 15-runtime-capability-model.md §2 的映射，
// 并按各 adapter 已声明的同步点标注。Synchronous 只是 adapter/契约层声明，
// 是否允许 block 还由 productBlockVerificationLevels 决定；Cursor/Kilo/Cline/
// Hermes/OpenClaw/Qoder/WorkBuddy 的事件虽已接 ruleexec，但未完成实机阻断
// 验证，因此一律不得 block。
//
// claude-code：ModsAgentSpawn/ModsTurnComplete/ModsSessionUsage 与 PreModelSwitch
// 只观察；其余同步点以 M1 契约为准。
// cursor：preToolUse 之外的 beforeShellExecution/beforeReadFile 未单独列出，
// 但同属 tool.before，无法命中时仍以 preToolUse 为准。
// agent.spawn 只登记 Claude Code：其他产品的原生子 Agent 事件缺少委派树所需的
// 父子链字段，规则事实不可见，因此委派规则对这些产品为 unsupported。
var productCanonicalCapabilities = func() map[string]map[string]canonicalProductCapability {
	claudeCode := map[string]canonicalProductCapability{
		CanonicalToolBefore:      verifiedCapability(true, "PreToolUse"),
		CanonicalToolAfter:       verifiedCapability(false, "PostToolUse"),
		CanonicalPromptSubmit:    verifiedCapability(true, "UserPromptSubmit"),
		CanonicalApprovalRequest: verifiedCapability(true, "PermissionRequest"),
		CanonicalConfigChange:    verifiedCapability(true, "ConfigChange"),
		CanonicalBatchAfter:      verifiedCapability(true, "PostToolBatch"),
		CanonicalModelSwitch:     verifiedCapability(false, "PreModelSwitch"),
		CanonicalAgentSpawn:      verifiedCapability(false, "ModsAgentSpawn"),
		CanonicalTurnUsage:       verifiedCapability(false, "ModsTurnComplete", "ModsSessionUsage"),
	}
	codex := map[string]canonicalProductCapability{
		CanonicalToolBefore:      verifiedCapability(true, "PreToolUse"),
		CanonicalToolAfter:       verifiedCapability(false, "PostToolUse"),
		CanonicalPromptSubmit:    verifiedCapability(true, "UserPromptSubmit"),
		CanonicalApprovalRequest: verifiedCapability(true, "PermissionRequest"),
	}
	cursor := map[string]canonicalProductCapability{
		CanonicalToolBefore:   verifiedCapability(true, "preToolUse"),
		CanonicalToolAfter:    verifiedCapability(false, "postToolUse"),
		CanonicalPromptSubmit: verifiedCapability(true, "beforeSubmitPrompt"),
	}
	kilocode := map[string]canonicalProductCapability{
		CanonicalToolBefore:   verifiedCapability(true, "tool.execute.before"),
		CanonicalToolAfter:    verifiedCapability(false, "tool.execute.after"),
		CanonicalPromptSubmit: verifiedCapability(false, "chat.message"),
	}
	cline := map[string]canonicalProductCapability{
		CanonicalToolBefore:   verifiedCapability(true, "PreToolUse"),
		CanonicalToolAfter:    verifiedCapability(false, "PostToolUse"),
		CanonicalPromptSubmit: verifiedCapability(true, "UserPromptSubmit"),
	}
	hermes := map[string]canonicalProductCapability{
		CanonicalToolBefore:   verifiedCapability(true, "pre_tool_call"),
		CanonicalToolAfter:    verifiedCapability(false, "post_tool_call"),
		CanonicalPromptSubmit: verifiedCapability(false, "pre_llm_call"),
	}
	openclaw := map[string]canonicalProductCapability{
		CanonicalToolBefore:   verifiedCapability(true, "before_tool_call"),
		CanonicalToolAfter:    verifiedCapability(false, "after_tool_call"),
		CanonicalPromptSubmit: verifiedCapability(true, "before_agent_run"),
	}
	qoder := map[string]canonicalProductCapability{
		CanonicalToolBefore:      verifiedCapability(true, "PreToolUse"),
		CanonicalToolAfter:       verifiedCapability(false, "PostToolUse"),
		CanonicalPromptSubmit:    verifiedCapability(true, "UserPromptSubmit"),
		CanonicalApprovalRequest: verifiedCapability(true, "PermissionRequest"),
	}
	workbuddy := map[string]canonicalProductCapability{
		CanonicalToolBefore:   verifiedCapability(true, "PreToolUse"),
		CanonicalToolAfter:    verifiedCapability(false, "PostToolUse"),
		CanonicalPromptSubmit: verifiedCapability(true, "UserPromptSubmit"),
	}
	// DeepSeek Harness 的映射按上游源码契约登记，但两个同步点尚未在真实
	// Harness 运行时验证（能力面板为 pending_review），因此不进入
	// productBlockVerificationLevels，任何规则都不得标 block。
	deepseekHarness := map[string]canonicalProductCapability{
		CanonicalToolBefore:   verifiedCapability(true, "tools/pre-execute"),
		CanonicalToolAfter:    verifiedCapability(false, "tool/result"),
		CanonicalPromptSubmit: verifiedCapability(false, "user/message"),
		// 只有 origin=subagent + parentSession 的 session/created 构成委派事实。
		CanonicalAgentSpawn: verifiedCapability(false, "session/created"),
		// assistant/message.usage 是唯一用量来源；缺失不是零用量。
		CanonicalTurnUsage: verifiedCapability(false, "assistant/message"),
	}
	return map[string]map[string]canonicalProductCapability{
		"claude-code": claudeCode,
		"codex":       codex,
		"cursor":      cursor,
		"kilocode":    kilocode,
		"cline":       cline,
		"hermes":      hermes,
		"openclaw":    openclaw,
		"qoder":       qoder,
		"qoder-cn":    qoder,
		"workbuddy":   workbuddy,

		"deepseek-harness": deepseekHarness,
	}
}()

// ruleProductFactRequirement 声明规则对额外事实来源的依赖。required 中的
// canonical 控制点必须在该产品可见，否则规则无法产生判定；requireSynchronous
// 表示事实来源本身也必须是已验证同步点，映射仅观察时只能 would_block。
type ruleProductFactRequirement struct {
	required           []string
	requireSynchronous bool
}

var ruleProductFactRequirements = map[string]ruleProductFactRequirement{
	// goal_drift 记录 UserPromptSubmit 的意图，再在 PreToolUse 判定；意图来源
	// 仅观察映射（Kilo chat.message、Hermes pre_llm_call）时事实有限，只观察。
	RuleSessionGoalDrift: {
		required:           []string{CanonicalPromptSubmit},
		requireSynchronous: true,
	},
	// usage_budget 从 usage 事件累计 token/成本，再在 PreToolUse 判定。usage
	// 事件只在 Claude Code 可见；其他产品缺少该事实时不能标 block。
	RuleModelUsageBudget: {
		required: []string{CanonicalTurnUsage},
	},
}

// builtinRuleProductSupport 返回一条规则对全部已注册产品的静态支持矩阵。
func builtinRuleProductSupport(rule BuiltinRule) []ProductSupport {
	points := make([]string, 0, len(rule.ControlPoints))
	seen := make(map[string]bool, len(rule.ControlPoints))
	for _, point := range rule.ControlPoints {
		canonical, ok := ruleControlPointCanonical[point]
		if !ok || seen[canonical] {
			continue
		}
		seen[canonical] = true
		points = append(points, canonical)
	}
	requirement := ruleProductFactRequirements[rule.ID]
	support := make([]ProductSupport, 0, len(productSupportProducts))
	for _, product := range productSupportProducts {
		support = append(support, productSupportForPoints(product, rule.ID, points, requirement))
	}
	return support
}

func productSupportForPoints(product, ruleID string, points []string, requirement ruleProductFactRequirement) ProductSupport {
	support := ProductSupport{
		Product:       product,
		ControlPoints: []string{},
	}
	capabilities := productCanonicalCapabilities[product]
	blockEligible := productBlockEligible(product, ruleID)
	var blockPoints, observePoints, visiblePoints []string
	unverified := false
	for _, canonical := range points {
		capability, ok := capabilities[canonical]
		if !ok {
			continue
		}
		support.ControlPoints = appendUniqueStrings(support.ControlPoints, capability.Native...)
		visiblePoints = append(visiblePoints, capability.Native...)
		switch {
		case !capability.Verified:
			unverified = true
		case !blockEligible:
			// 产品未完成阻断验证：事件可见，但只能 unknown/observe，不得 block。
		case capability.Synchronous && capability.FactsVisible:
			blockPoints = append(blockPoints, capability.Native...)
		default:
			observePoints = append(observePoints, capability.Native...)
		}
	}

	factMissing := false
	factLimited := false
	var factNative, missingFacts []string
	for _, canonical := range requirement.required {
		capability, ok := capabilities[canonical]
		if !ok {
			factMissing = true
			missingFacts = append(missingFacts, canonical)
			continue
		}
		support.ControlPoints = appendUniqueStrings(support.ControlPoints, capability.Native...)
		factNative = append(factNative, capability.Native...)
		if !capability.Verified {
			unverified = true
			factMissing = true
		}
		if requirement.requireSynchronous && !capability.Synchronous {
			factLimited = true
		}
	}
	hasVisible := len(visiblePoints) > 0 || len(factNative) > 0
	note := ruleUnverifiedNote(ruleID)

	switch {
	case blockEligible && len(blockPoints) > 0 && !factMissing && !factLimited && !unverified:
		support.Status = ProductSupportBlock
		support.Reason = blockSupportReason(product)
	case !blockEligible && hasVisible:
		support.Status = ProductSupportUnknown
		support.Reason = unverifiedSupportReason(visiblePoints, factNative, missingFacts, note)
	case factMissing || unverified:
		support.Status = ProductSupportUnknown
		support.Reason = unverifiedSupportReason(visiblePoints, factNative, missingFacts, note)
	case factLimited:
		support.Status = ProductSupportObserve
		support.Reason = factLimitedReason(requirement, capabilities)
	case len(observePoints) > 0:
		support.Status = ProductSupportObserve
		support.Reason = observeSupportReason(observePoints)
	default:
		support.Status = ProductSupportUnsupported
		support.Reason = unsupportedSupportReason(points)
		support.ControlPoints = []string{}
	}
	return support
}

// productBlockEligible 要求产品完成阻断验证，并且规则没有把该产品排除在
// block 范围之外。
func productBlockEligible(product, ruleID string) bool {
	if productBlockVerificationLevels[product] == blockVerificationNone {
		return false
	}
	allow, restricted := ruleBlockProductAllowlist[ruleID]
	if !restricted {
		return true
	}
	return slices.Contains(allow, product)
}

func blockSupportReason(product string) string {
	if productBlockVerificationLevels[product] == blockVerificationHookProcess {
		return "仅 hook 进程级验证，真实 codex exec 未完成"
	}
	return ""
}

func ruleUnverifiedNote(ruleID string) string {
	switch ruleID {
	case RuleSessionGoalDrift:
		return "规则依赖已验证的意图事实"
	case RuleModelUsageBudget:
		return "usage 事件未验证"
	default:
		return ""
	}
}

func unverifiedSupportReason(rulePoints, factPoints, missingFacts []string, note string) string {
	visible := appendUniqueStrings(append([]string{}, rulePoints...), factPoints...)
	parts := make([]string, 0, 4)
	if len(visible) > 0 {
		parts = append(parts, "可见 "+strings.Join(visible, "、"))
	}
	if len(missingFacts) > 0 {
		parts = append(parts, "缺少 "+strings.Join(missingFacts, "、")+" 事件")
	}
	if note != "" {
		parts = append(parts, note)
	}
	parts = append(parts, "未完成实机验证，不得标记为 block")
	return strings.Join(parts, "；")
}

func factLimitedReason(requirement ruleProductFactRequirement, capabilities map[string]canonicalProductCapability) string {
	var sources []string
	for _, canonical := range requirement.required {
		capability, ok := capabilities[canonical]
		if !ok {
			continue
		}
		sources = append(sources, capability.Native...)
	}
	return fmt.Sprintf("判定点已验证为同步点，但事实来源 %s 仅观察映射，事实有限，只能产生 would_block", strings.Join(sources, "、"))
}

func observeSupportReason(observePoints []string) string {
	return fmt.Sprintf("%s 未验证为同步控制点，只能产生 would_block", strings.Join(observePoints, "、"))
}

func unsupportedSupportReason(points []string) string {
	if len(points) == 0 {
		return "该产品没有规则所需的控制点"
	}
	return fmt.Sprintf("该产品没有 %s 对应的事件或控制点", strings.Join(points, "、"))
}

func appendUniqueStrings(target []string, values ...string) []string {
	for _, value := range values {
		seen := false
		for _, existing := range target {
			if existing == value {
				seen = true
				break
			}
		}
		if !seen {
			target = append(target, value)
		}
	}
	return target
}
