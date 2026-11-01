package rulepack

import (
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// detectModelSwitch 检查 PreModelSwitch 的目标模型是否在 allowedModels 内。
// 字段缺失记录覆盖缺口；allowlist 为空时只观察，不产生可阻断判定。
func detectModelSwitch(in detectInput) detection {
	toModel := strings.TrimSpace(in.facts.toModel)
	fromModel := strings.TrimSpace(in.facts.fromModel)
	if fromModel == "" {
		in.facts.addCoverage("from_model", runtime.CoverageNotCollected, "from_model 缺失，仅按 to_model 检查模型切换 allowlist")
	}
	if toModel == "" {
		in.facts.addCoverage("to_model", runtime.CoverageNotCollected, "to_model 缺失，无法检查模型切换 allowlist")
		return detection{}
	}
	if len(in.params.allowedModels) == 0 {
		return detection{
			hit:           true,
			informational: true,
			reason:        "no model allowlist configured",
			evidence:      []string{"to_model=" + toModel},
		}
	}
	if matchesAllowlist(in.params.allowedModels, toModel) {
		return detection{}
	}
	evidence := []string{"to_model=" + toModel}
	if fromModel != "" {
		evidence = []string{"from_model=" + fromModel, "to_model=" + toModel}
	}
	return detection{
		hit:      true,
		reason:   "model switch target is not in allowedModels",
		evidence: evidence,
	}
}
