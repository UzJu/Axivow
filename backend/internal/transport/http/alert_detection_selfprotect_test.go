package httptransport

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestSelfProtectionAlertDetectionIsDeterministic(t *testing.T) {
	alert := runtime.Alert{
		ProtectionID:   runtime.SelfProtectionProtectionID,
		Category:       "policy_bypass",
		DetectionName:  "修改或移除 Axivow",
		DecisionAction: "denied",
		EffectStatus:   "enforced",
		Reason:         "attempted to modify or remove Axivow Security files, plugin, or service",
	}

	// Self-protection alerts are rule-derived, not AI-derived, so viewer
	// permissions must not hide the category or the endpoint reason.
	for _, read := range []bool{true, false} {
		got := buildAlertDetection(alert, read)
		if got.Source != "self_protection" || got.SourceLabel != "端点自保护" {
			t.Fatalf("read=%v source=%q label=%q", read, got.Source, got.SourceLabel)
		}
		if got.DisplayTitle != "端点自保护：修改或移除 Axivow" ||
			got.BasisTitle != "修改或移除 Axivow" {
			t.Fatalf("read=%v title=%q basis=%q", read, got.DisplayTitle, got.BasisTitle)
		}
		if got.CategoryLabel != "策略绕过" || got.HitObject != "Axivow 文件、插件或服务" {
			t.Fatalf("read=%v category=%q hit=%q", read, got.CategoryLabel, got.HitObject)
		}
		if got.Reason == "" || got.EvidenceLabel != "关联事件" {
			t.Fatalf("read=%v reason/evidence lost: %+v", read, got)
		}
		if !strings.Contains(got.Explanation, "已阻断") {
			t.Fatalf("read=%v explanation=%q", read, got.Explanation)
		}
	}

	wouldBlock := alert
	wouldBlock.DecisionAction = "would_block"
	wouldBlock.EffectStatus = "not_applied"
	unconfirmed := buildAlertDetection(wouldBlock, false)
	if !strings.Contains(unconfirmed.Explanation, "未能确认阻断已生效") {
		t.Fatalf("would_block explanation=%q", unconfirmed.Explanation)
	}
}
