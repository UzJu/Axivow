package ruleexec

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// dualModeBundle 构造一个 codex 的 bundle：runtime 与 sensitive 分别使用
// 传入的 mode，内置规则覆盖不带 mode（必须继承 runtime section 的 fallback）。
func dualModeBundle(runtimeMode, sensitiveMode runtime.Mode) runtime.PolicyBundle {
	return runtime.PolicyBundle{
		Version: "bundle-dual",
		Runtime: runtime.Policy{
			Version:      "rt-rev",
			Mode:         runtimeMode,
			Products:     []string{"codex"},
			BuiltinRules: []runtime.BuiltinRuleOverride{{ID: rulepack.RulePrivilege}},
		},
		Sensitive: runtime.Policy{
			Version:  "sens-rev",
			Mode:     sensitiveMode,
			Products: []string{"codex"},
			Rules: []runtime.Rule{{
				ID: "dlp-deny", Priority: 1, Event: "PreToolUse",
				Detector: "secret.api_key", Action: runtime.ActionDeny,
			}},
		},
	}
}

func TestEvaluateRuntimeBlockSensitiveObserve(t *testing.T) {
	bundle := dualModeBundle(runtime.ModeBlock, runtime.ModeObserve)
	matches := map[string]bool{"secret.api_key": true}

	// 内置规则命中：runtime block 必须执行 deny。
	result := Evaluate(bashEvent("codex", "sudo chmod 777 /etc/passwd"), bundle, Options{Matches: matches})
	if result.Decision.Action != runtime.ActionDeny || result.Decision.RuleID != rulepack.RulePrivilege {
		t.Fatalf("runtime block 应让内置规则实际 deny: %+v", result.Decision)
	}

	// DLP 规则命中：sensitive observe 只能记录 would_deny，不得 block。
	result = Evaluate(bashEvent("codex", "echo hello"), bundle, Options{Matches: matches})
	if result.Decision.Action != runtime.ActionAllow || result.Decision.WouldAction != runtime.ActionDeny {
		t.Fatalf("sensitive observe 只能记录 would_deny: %+v", result.Decision)
	}
	if result.Decision.RuleID != "dlp-deny" {
		t.Fatalf("would_deny 应归属 DLP 规则，得到 %q", result.Decision.RuleID)
	}
}

func TestEvaluateRuntimeObserveSensitiveBlock(t *testing.T) {
	bundle := dualModeBundle(runtime.ModeObserve, runtime.ModeBlock)
	matches := map[string]bool{"secret.api_key": true}

	// 两者都命中：sensitive block 实际 deny；内置规则只记录 would_deny。
	result := Evaluate(bashEvent("codex", "sudo chmod 777 /etc/passwd"), bundle, Options{Matches: matches})
	if result.Decision.Action != runtime.ActionDeny || result.Decision.RuleID != "dlp-deny" {
		t.Fatalf("sensitive block 应实际 deny: %+v", result.Decision)
	}
	if len(result.Findings) != 1 || result.Findings[0].Action != "" || result.Findings[0].WouldAction != runtime.ActionDeny {
		t.Fatalf("runtime observe 下内置规则只能记录 would_deny: %+v", result.Findings)
	}

	// 只有内置规则命中：runtime observe 不得 block。
	result = Evaluate(bashEvent("codex", "sudo chmod 777 /etc/passwd"), bundle, Options{})
	if result.Decision.Action != runtime.ActionAllow || result.Decision.WouldAction != runtime.ActionDeny {
		t.Fatalf("runtime observe 只能记录 would_block: %+v", result.Decision)
	}
	if result.Decision.RuleID != rulepack.RulePrivilege {
		t.Fatalf("would_block 应归属内置规则，得到 %q", result.Decision.RuleID)
	}
}

func TestEvaluateSensitiveBlockCanRedact(t *testing.T) {
	bundle := dualModeBundle(runtime.ModeObserve, runtime.ModeBlock)
	bundle.Sensitive.Rules = []runtime.Rule{{
		ID: "dlp-redact", Priority: 1, Event: "PreToolUse", Field: "tool_input",
		Detector: "secret.api_key", Action: runtime.ActionRedact, Replacement: "[REDACTED]",
	}}
	result := Evaluate(bashEvent("codex", "echo hello"), bundle, Options{
		Matches: map[string]bool{"tool_input\x00secret.api_key": true},
	})
	if result.Decision.Action != runtime.ActionRedact || result.Decision.RuleID != "dlp-redact" {
		t.Fatalf("sensitive block 应允许 redact: %+v", result.Decision)
	}
	if result.Decision.Replacement != "[REDACTED]" {
		t.Fatalf("redact replacement 丢失: %+v", result.Decision)
	}
}

func TestEvaluateBothSectionsBlock(t *testing.T) {
	bundle := dualModeBundle(runtime.ModeBlock, runtime.ModeBlock)
	matches := map[string]bool{"secret.api_key": true}

	result := Evaluate(bashEvent("codex", "sudo chmod 777 /etc/passwd"), bundle, Options{Matches: matches})
	if result.Decision.Action != runtime.ActionDeny {
		t.Fatalf("两个 section block 时应 deny: %+v", result.Decision)
	}

	// 只有 DLP 命中时，sensitive block 仍能独立 deny。
	result = Evaluate(bashEvent("codex", "echo hello"), bundle, Options{Matches: matches})
	if result.Decision.Action != runtime.ActionDeny || result.Decision.RuleID != "dlp-deny" {
		t.Fatalf("DLP 命中应独立 deny: %+v", result.Decision)
	}
}

func TestEvaluateBothSectionsObserve(t *testing.T) {
	bundle := dualModeBundle(runtime.ModeObserve, runtime.ModeObserve)
	matches := map[string]bool{"secret.api_key": true}

	result := Evaluate(bashEvent("codex", "sudo chmod 777 /etc/passwd"), bundle, Options{Matches: matches})
	if result.Decision.Action != runtime.ActionAllow || result.Decision.WouldAction != runtime.ActionDeny {
		t.Fatalf("两个 section observe 时不得 deny: %+v", result.Decision)
	}
}

func TestEvaluateSectionScopesAreIndependent(t *testing.T) {
	// runtime scope 不包含 codex：即使 runtime block，也不评估内置规则。
	bundle := dualModeBundle(runtime.ModeBlock, runtime.ModeBlock)
	bundle.Runtime.Products = []string{"claude-code"}
	result := Evaluate(bashEvent("codex", "sudo chmod 777 /etc/passwd"), bundle, Options{
		Matches: map[string]bool{"secret.api_key": true},
	})
	if result.Decision.Action != runtime.ActionDeny || result.Decision.RuleID != "dlp-deny" {
		t.Fatalf("runtime scope 外不应执行内置规则，sensitive 仍应 deny: %+v", result.Decision)
	}
	if len(result.Findings) != 0 {
		t.Fatalf("runtime scope 外不应产生内置规则 finding: %+v", result.Findings)
	}

	// sensitive scope 不包含 codex：DLP 规则不决策，runtime block 仍生效。
	bundle = dualModeBundle(runtime.ModeBlock, runtime.ModeBlock)
	bundle.Sensitive.Products = []string{"claude-code"}
	result = Evaluate(bashEvent("codex", "sudo chmod 777 /etc/passwd"), bundle, Options{
		Matches: map[string]bool{"secret.api_key": true},
	})
	if result.Decision.Action != runtime.ActionDeny || result.Decision.RuleID != rulepack.RulePrivilege {
		t.Fatalf("sensitive scope 外不应执行 DLP 规则，runtime 仍应 deny: %+v", result.Decision)
	}
}
