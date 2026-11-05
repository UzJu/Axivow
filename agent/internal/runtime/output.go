package runtime

import (
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// SecurityBrand 是外向阻断文案的品牌前缀。任何 deny/block 输出都必须让用户
// 知道是 Axivow 做的。
const SecurityBrand = "Axivow Security"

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

// AppendCoverage 追加覆盖证据并跳过完全重复项，避免同一字段的相同结论
// 被重复写入。
func AppendCoverage(base, extra []FieldCoverage) []FieldCoverage {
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

// SynchronousDecision 返回 always-on 自保护决策。blockUnsupported 为 true 时，
// 产品/版本尚未证实能输出阻断决策，deny 降级为 would_block，绝不把未写出的
// 决策记成已阻断。
func SynchronousDecision(e adapter.RuntimeEvent, blockUnsupported bool) (Decision, bool) {
	d, ok := SelfProtectionDecision(e)
	if !ok {
		return Decision{}, false
	}
	if blockUnsupported {
		d = Decision{
			Action:      ActionAllow,
			WouldAction: ActionDeny,
			RuleID:      d.RuleID,
			Reason:      d.Reason,
		}
	}
	return d, true
}
