package runtime

import (
	"testing"
)

func TestDecisionLabelsForClaudeCode(t *testing.T) {
	cases := []struct {
		name       string
		d          Decision
		wantAction string
		wantStatus string
	}{
		{"deny", Decision{Action: ActionDeny}, "denied", "enforced"},
		{"would block", Decision{WouldAction: ActionDeny}, "would_block", "not_applied"},
		{"无动作", Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := DecisionLabelsFor("claude-code", tc.d)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("得到 (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			// DecisionLabels 是 Claude Code 的薄封装，必须给出完全相同的标签。
			if a, s := DecisionLabels(tc.d); a != action || s != status {
				t.Fatalf("DecisionLabels 与 DecisionLabelsFor(claude-code) 不一致: (%q, %q)", a, s)
			}
		})
	}
}

func TestDecisionLabelsForCodex(t *testing.T) {
	// action 与 Claude Code 一致（Axivow 做出的决定），execution_status 用
	// emitted_* 表示“已写出”，Codex 不回执效果，不得使用 enforced。
	cases := []struct {
		name       string
		d          Decision
		wantAction string
		wantStatus string
	}{
		{"deny", Decision{Action: ActionDeny}, "denied", "emitted_deny"},
		{"would block", Decision{WouldAction: ActionDeny}, "would_block", "not_applied"},
		{"无动作", Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := DecisionLabelsFor("codex", tc.d)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("得到 (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			if status == "enforced" {
				t.Fatal("Codex 不得声称 enforced")
			}
		})
	}
}

func TestWorkBuddyEmissionStatusNeverEnforced(t *testing.T) {
	_, status := DecisionLabelsFor("workbuddy", Decision{Action: ActionDeny})
	if status == "enforced" {
		t.Fatal("workbuddy must not claim enforced")
	}
	if status != "emitted_deny" {
		t.Fatalf("status = %q", status)
	}
}

func TestDecisionLabelsForCursor(t *testing.T) {
	// Cursor 同样不回执 hook 决策是否生效，只能表达“已写出”；不得使用 enforced。
	cases := []struct {
		name       string
		d          Decision
		wantAction string
		wantStatus string
	}{
		{"deny", Decision{Action: ActionDeny}, "denied", "emitted_deny"},
		{"would block", Decision{WouldAction: ActionDeny}, "would_block", "not_applied"},
		{"无动作", Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := DecisionLabelsFor("cursor", tc.d)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("得到 (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			if status == "enforced" {
				t.Fatal("Cursor 不得声称 enforced")
			}
		})
	}
}

func TestClineDecisionLabels(t *testing.T) {
	// 契约 §5.4：Cline 不回执策略是否生效，execution_status 只能使用
	// emitted_deny / emitted_redact / not_applied，绝不声称 enforced。
	cases := []struct {
		name       string
		d          Decision
		wantAction string
		wantStatus string
	}{
		{"deny", Decision{Action: ActionDeny}, "denied", "emitted_deny"},
		{"非同步命中 would block", Decision{WouldAction: ActionDeny}, "would_block", "not_applied"},
		{"无动作", Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := DecisionLabelsFor("cline", tc.d)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("得到 (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			if status == "enforced" {
				t.Fatal("Cline 不得声称 enforced")
			}
		})
	}
}

func TestHermesDecisionLabelsUseEmittedDeny(t *testing.T) {
	// Hermes shell hook 不向进程回执决策是否生效；stdout block 只能记“已写出”，
	// 不能被记成 enforced 或 not_applied。
	cases := []struct {
		name       string
		d          Decision
		wantAction string
		wantStatus string
	}{
		{"deny", Decision{Action: ActionDeny}, "denied", "emitted_deny"},
		{"would block", Decision{WouldAction: ActionDeny}, "would_block", "not_applied"},
		{"无动作", Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := DecisionLabelsFor("hermes", tc.d)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("得到 (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			if status == "enforced" {
				t.Fatal("Hermes 不得声称 enforced")
			}
		})
	}
}

func TestDecisionLabelsForUnknownProductDoesNotClaimEnforcement(t *testing.T) {
	for _, d := range []Decision{{Action: ActionDeny}} {
		action, status := DecisionLabelsFor("unknown-product", d)
		if action != "denied" {
			t.Fatalf("action 应描述 Axivow 的决定，得到 %q", action)
		}
		if status != "not_applied" {
			t.Fatalf("未知产品不得声称已生效，得到 (%q, %q)", action, status)
		}
	}
}

func TestDecisionLabelsForKilo(t *testing.T) {
	// action 与 Claude Code 一致（Axivow 做出的决定）；Kilo 不返回生效回执，
	// execution_status 只能用 emitted_deny/emitted_redact，绝不声称 enforced。
	cases := []struct {
		name       string
		d          Decision
		wantAction string
		wantStatus string
	}{
		{"deny", Decision{Action: ActionDeny}, "denied", "emitted_deny"},
		{"would block", Decision{WouldAction: ActionDeny}, "would_block", "not_applied"},
		{"无动作", Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := DecisionLabelsFor("kilocode", tc.d)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("得到 (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			if status == "enforced" {
				t.Fatal("Kilo 不得声称 enforced")
			}
		})
	}
}
