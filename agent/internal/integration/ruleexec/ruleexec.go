// Package ruleexec 是各产品 adapter 共用的同步规则执行入口。
//
// 它把三层判定合并成一个统一 Decision：
//   - 平台策略规则（runtime.Decide，输入已脱敏事件与 DLP 命中集合）；
//   - 内置运行时规则（rulepack.EvaluateWithOptions，默认 observe，可由策略
//     逐条切到 block，且 block 只在产品已验证的同步控制点执行）；
//   - always-on 自保护（runtime.SelfProtectionDecision，不受策略 mode 影响）。
//
// adapter 只负责解析各产品原生事件、执行 DLP 和写出产品原生输出契约；规则
// 合并逻辑集中在这里，避免每个 adapter 各写一套。
package ruleexec

import (
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// SecurityBrand 是外向阻断文案的品牌前缀。任何 deny/block 输出都必须让用户
// 知道是 Axivow 做的；observe/shadow 不加，避免打扰。
const SecurityBrand = "Axivow Security"

// Options 是一次同步规则评估的上下文。
type Options struct {
	// Matches 是 DLP 对已脱敏事件字段产生的命中集合，交给 runtime.Decide。
	Matches map[string]bool
	// SessionID 与 StateDir 供污点/资源计数规则读写会话状态。两者任一为空时
	// rulepack 只记录覆盖缺口，不会把“未检查”当成通过。
	SessionID string
	StateDir  string
	// BlockUnsupported 表示事件所属产品/版本尚未证实能真正输出阻断决策
	// （例如 Cursor 低于 hooks 门槛、Cline 不在逐事件核对基线）。设置后命中
	// deny 一律降级为 would_block，绝不把未写出的决策记成已阻断。
	BlockUnsupported bool
	// RulesUnverified 表示产品没有完成全量实机验证：平台策略与未列入
	// VerifiedBlockRules 的内置规则只能 observe/would_block。always-on 自保护
	// 不受此开关影响（仍由 BlockUnsupported 控制）。
	RulesUnverified bool
	// VerifiedBlockRules 是已在该产品/控制点上完成实机阻断验证的内置规则 ID。
	// 只有列出的规则可以在同步点实际 deny；未列出的规则即使策略设为 block，
	// 也只记录 would_block。为空表示没有任何逐规则验证。
	VerifiedBlockRules map[string]bool
	// Now 为空时使用当前时间。
	Now time.Time
}

// Result 是一次合并评估的结果。
type Result struct {
	// Decision 是平台策略、内置规则与自保护合并后的统一决策。
	Decision runtime.Decision
	// Findings 是本次命中的内置规则（已按 severity/priority/ID 稳定排序）。
	Findings []rulepack.Finding
	// Coverage 是规则评估阶段新增的字段覆盖缺口（不含 DLP 的 coverage）。
	Coverage []runtime.FieldCoverage
	// SelfProtection 表示 Decision 来自 always-on 自保护，而不是策略或内置规则。
	SelfProtection bool
}

// Evaluate 对单个已脱敏事件执行完整同步规则评估。e 必须是 DLP 之后的事件，
// opts.Matches 必须来自同一次 DLP 扫描；否则 DLP 平台规则无法按分类命中。
// source 接受新的 PolicyBundle 或旧的单段 Policy（包装为共享 mode/scope 的
// 兼容 bundle）。
//
// bundle 的两个 section 严格分工：
//   - sensitive：DLP 平台规则（Rules/Mode/scope/CaptureOriginal）由
//     runtime.Decide 决策；detectors 只用于事件脱敏（adapter 侧）。
//   - runtime：内置运行时规则（BuiltinRules）由 rulepack 评估，section 的
//     mode/scope 是规则的全局 fallback。
//
// 任一 section 的 block 不会被另一 section 的 observe 降级。
func Evaluate(e adapter.RuntimeEvent, source runtime.PolicySource, opts Options) Result {
	bundle := source.AsPolicyBundle()
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	primary := runtime.Decide(bundle.Sensitive, e, opts.Matches)
	// 平台策略没有逐规则验证状态，RulesUnverified 产品仍按未验证处理；内置
	// 规则由 VerifiedBlockRules 逐条放行。
	if opts.BlockUnsupported || opts.RulesUnverified {
		primary = downgradeUnverified(primary)
	}
	// rulepack 的检测器按 Claude Code 形状提取事实；canonicalForRulepack 把
	// 其他产品的原生工具事件映射到同一形状，再按原始事件重新校验同步点是否
	// 真正可阻断。
	builtin := rulepack.EvaluateWithOptions(canonicalForRulepack(e), bundle.Runtime.BuiltinRules, rulepack.Options{
		SessionID: strings.TrimSpace(opts.SessionID),
		StateDir:  strings.TrimSpace(opts.StateDir),
		Now:       now,
		Mode:      bundle.BuiltinModeFallback(),
		Products:  bundle.BuiltinProducts(),
	})
	builtin = reconcileFindings(e, builtin, !opts.BlockUnsupported, opts.VerifiedBlockRules, opts.RulesUnverified)
	result := Result{
		Decision: merge(primary, builtin.Decision),
		Findings: builtin.Findings,
		Coverage: builtin.Coverage,
	}
	result.Coverage = AppendCoverage(result.Coverage, canonicalCoverage(e))
	// 版本/能力未证实可阻断时，连已验证的内置规则也不能实际 deny。
	if opts.BlockUnsupported {
		result.Decision = downgradeUnverified(result.Decision)
	}
	// 自保护 always-on：即使策略被改成 observe 或内置规则未启用，删除 Axivow /
	// 产品接入文件的请求仍要拒绝。产品/版本未证实可阻断时只记录 would_block。
	if self, ok := runtime.SelfProtectionDecision(e); ok {
		if opts.BlockUnsupported {
			self = runtime.Decision{
				Action:      runtime.ActionAllow,
				WouldAction: runtime.ActionDeny,
				RuleID:      self.RuleID,
				Reason:      self.Reason,
			}
		}
		result.Decision = self
		result.SelfProtection = true
	}
	return result
}

// downgradeUnverified 把未验证控制点上本会执行的决策降级为 would_*，同时保留
// 规则归属与原因，供告警与审计使用。
func downgradeUnverified(d runtime.Decision) runtime.Decision {
	switch d.Action {
	case runtime.ActionDeny, runtime.ActionRedact:
		return runtime.Decision{
			Action:      runtime.ActionAllow,
			WouldAction: d.Action,
			RuleID:      d.RuleID,
			Replacement: d.Replacement,
			Reason:      d.Reason,
		}
	}
	return d
}

// merge 合并 DLP 策略决策与内置规则决策：实际 deny 优先，其次是已执行的
// redact；都未执行时保留一方记录的 would_*，供告警使用。
func merge(primary, builtin runtime.Decision) runtime.Decision {
	if builtin.Action == runtime.ActionDeny {
		return builtin
	}
	if primary.Action == runtime.ActionDeny {
		return primary
	}
	if primary.Action == runtime.ActionRedact {
		return primary
	}
	if builtin.WouldAction == runtime.ActionDeny {
		return builtin
	}
	// primary 可能已被降级为 would_*（例如过期策略 fail-closed 或无 rule_id
	// 的平台策略）；保留它的观察决策，不能因为 RuleID 为空而丢弃。
	if primary.WouldAction != "" {
		return primary
	}
	if primary.RuleID != "" {
		return primary
	}
	return builtin
}

// BrandReason 给用户可见的 deny/block 原因加上统一品牌前缀。已经带品牌的原因
// 原样返回；空原因返回 “Axivow Security blocked”。
func BrandReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if strings.HasPrefix(reason, SecurityBrand) {
		return reason
	}
	if reason == "" {
		return SecurityBrand + " blocked"
	}
	return SecurityBrand + " blocked: " + reason
}

// AppendCoverage 追加覆盖证据并跳过完全重复项，避免 DLP 与内置规则对同一字段
// 给出相同结论时重复写入。
func AppendCoverage(base, extra []runtime.FieldCoverage) []runtime.FieldCoverage {
	for _, item := range extra {
		duplicate := false
		for _, existing := range base {
			if existing.Path == item.Path && existing.State == item.State && existing.Reason == item.Reason {
				duplicate = true
				break
			}
		}
		if !duplicate {
			base = append(base, item)
		}
	}
	return base
}

// FindingsField 把稳定排序后的内置规则命中序列化为决策事件字段；证据截断，
// 避免把完整命令或提示原文写入记录。
func FindingsField(findings []rulepack.Finding) []map[string]any {
	out := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		action := string(finding.Action)
		if action == "" && finding.WouldAction != "" {
			action = "would_" + string(finding.WouldAction)
		}
		if action == "" {
			action = "detected"
		}
		entry := map[string]any{
			"rule_id":       finding.RuleID,
			"category":      string(finding.Category),
			"severity":      finding.Severity,
			"mode":          string(finding.Mode),
			"control_point": finding.ControlPoint,
			"action":        action,
			"reason":        finding.Reason,
		}
		if evidence := compactEvidence(finding.Evidence); len(evidence) > 0 {
			entry["evidence"] = evidence
		}
		out = append(out, entry)
	}
	return out
}

// compactEvidence 限制写入决策记录的证据条数与长度。检测层保证证据本身不含
// 完整原文。
func compactEvidence(evidence []string) []string {
	if len(evidence) == 0 {
		return nil
	}
	limit := len(evidence)
	if limit > 5 {
		limit = 5
	}
	out := make([]string, 0, limit)
	for _, item := range evidence[:limit] {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if len(item) > 160 {
			item = item[:160] + "…"
		}
		out = append(out, item)
	}
	return out
}
