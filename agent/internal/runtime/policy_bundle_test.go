package runtime

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLegacyPolicyBundleSplitsSections(t *testing.T) {
	legacy := Policy{
		Version:  "rev-old",
		Mode:     ModeBlock,
		Products: []string{"claude-code"},
		Detectors: []DetectorSpec{{
			Category: "pii.email", Pattern: `[a-z]+@[a-z]+\.[a-z]+`, Validator: "none",
		}},
		CaptureOriginal: true,
		Rules: []Rule{{
			ID: "dlp-deny", Priority: 1, Event: "UserPromptSubmit",
			Detector: "pii.email", Action: ActionDeny,
		}},
		BuiltinRules: []BuiltinRuleOverride{{ID: "rt.command.download_exec", Mode: "block"}},
		FailureMode:  FailureModeClosed,
	}
	bundle := LegacyPolicyBundle(legacy)
	if !bundle.Legacy {
		t.Fatal("旧快照包装的 bundle 必须标记 Legacy")
	}
	if bundle.Version != legacy.Version {
		t.Fatalf("bundle version = %q，期望 %q", bundle.Version, legacy.Version)
	}
	// 两个 section 共享旧 mode/scope。
	for name, section := range map[string]Policy{"runtime": bundle.Runtime, "sensitive": bundle.Sensitive} {
		if section.Mode != ModeBlock {
			t.Fatalf("%s mode = %q，期望 block", name, section.Mode)
		}
		if len(section.Products) != 1 || section.Products[0] != "claude-code" {
			t.Fatalf("%s products = %v", name, section.Products)
		}
		if section.FailureMode != FailureModeClosed {
			t.Fatalf("%s failureMode = %q", name, section.FailureMode)
		}
	}
	// builtinRules 只归 runtime，detectors/rules/captureOriginal 只归 sensitive。
	if len(bundle.Runtime.BuiltinRules) != 1 || bundle.Runtime.BuiltinRules[0].ID != "rt.command.download_exec" {
		t.Fatalf("runtime builtinRules = %+v", bundle.Runtime.BuiltinRules)
	}
	if len(bundle.Runtime.Detectors) != 0 || len(bundle.Runtime.Rules) != 0 {
		t.Fatalf("runtime 不应携带 DLP 字段: detectors=%v rules=%v", bundle.Runtime.Detectors, bundle.Runtime.Rules)
	}
	if len(bundle.Sensitive.Detectors) != 1 || bundle.Sensitive.Detectors[0].Category != "pii.email" {
		t.Fatalf("sensitive detectors = %+v", bundle.Sensitive.Detectors)
	}
	if len(bundle.Sensitive.Rules) != 1 || bundle.Sensitive.Rules[0].ID != "dlp-deny" {
		t.Fatalf("sensitive rules = %+v", bundle.Sensitive.Rules)
	}
	if !bundle.Sensitive.CaptureOriginal {
		t.Fatal("sensitive 应保留 captureOriginal")
	}
	if len(bundle.Sensitive.BuiltinRules) != 0 {
		t.Fatalf("sensitive 不应携带 builtinRules: %+v", bundle.Sensitive.BuiltinRules)
	}
	// 旧快照的内置规则不继承共享 mode/scope，保持历史行为。
	if got := bundle.BuiltinModeFallback(); got != "" {
		t.Fatalf("legacy BuiltinModeFallback = %q，期望空", got)
	}
	if got := bundle.BuiltinProducts(); got != nil {
		t.Fatalf("legacy BuiltinProducts = %v，期望 nil", got)
	}
}

func TestBundleBuiltinFallbackUsesRuntimeSection(t *testing.T) {
	bundle := PolicyBundle{
		Version:   "bundle-1",
		Runtime:   Policy{Version: "rt-1", Mode: ModeBlock, Products: []string{"codex"}},
		Sensitive: Policy{Version: "sens-1", Mode: ModeObserve},
	}
	if got := bundle.BuiltinModeFallback(); got != ModeBlock {
		t.Fatalf("BuiltinModeFallback = %q，期望 block", got)
	}
	if got := bundle.BuiltinProducts(); len(got) != 1 || got[0] != "codex" {
		t.Fatalf("BuiltinProducts = %v", got)
	}
}

func TestBundleSectionsUseOwnDetectors(t *testing.T) {
	bundle := PolicyBundle{
		Version: "bundle-1",
		Runtime: Policy{Version: "rt-1", Mode: ModeObserve},
		Sensitive: Policy{
			Version: "sens-1",
			Mode:    ModeObserve,
			Detectors: []DetectorSpec{{
				Category: "pii.custom_email", Pattern: `[a-z]+@[a-z]+\.example`, Validator: "none",
			}},
			CaptureOriginal: true,
		},
	}
	sensitive := bundle.Sensitive.DetectorSet()
	found := false
	for _, category := range sensitive.Categories() {
		if category == "pii.custom_email" {
			found = true
		}
	}
	if !found {
		t.Fatalf("sensitive detector set 应包含平台分类，得到 %v", sensitive.Categories())
	}
	for _, category := range bundle.Runtime.DetectorSet().Categories() {
		if category == "pii.custom_email" {
			t.Fatal("runtime section 不应携带或编译 DLP detectors")
		}
	}
}

func TestSaveAndLoadPolicyBundleRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "policy-cache.json")
	want := PolicyBundle{
		Version: "bundle-3-7",
		Runtime: Policy{
			Version:      "rev-3-abc",
			Mode:         ModeBlock,
			Products:     []string{"codex"},
			BuiltinRules: []BuiltinRuleOverride{{ID: "rt.command.download_exec", Mode: "block"}},
		},
		Sensitive: Policy{
			Version: "rev-7-def",
			Mode:    ModeObserve,
			Detectors: []DetectorSpec{{
				Category: "pii.email", Pattern: `[a-z]+@[a-z]+\.[a-z]+`, Validator: "none",
			}},
			Rules: []Rule{{
				ID: "rule-1", Priority: 100, Event: "UserPromptSubmit",
				Field: "prompt", Detector: "pii.email", Action: ActionDeny,
			}},
			CaptureOriginal: true,
		},
	}
	if err := SavePolicyBundle(path, want); err != nil {
		t.Fatalf("SavePolicyBundle 失败: %v", err)
	}
	got := LoadPolicyBundle(path)
	if got.Version != want.Version {
		t.Fatalf("bundle version 未往返: %q", got.Version)
	}
	if got.Legacy {
		t.Fatal("新 bundle 不应被标记为 legacy")
	}
	if got.Runtime.Mode != ModeBlock || got.Runtime.Version != "rev-3-abc" {
		t.Fatalf("runtime section 未往返: %+v", got.Runtime)
	}
	if got.Sensitive.Mode != ModeObserve || got.Sensitive.Version != "rev-7-def" {
		t.Fatalf("sensitive section 未往返: %+v", got.Sensitive)
	}
	if len(got.Runtime.BuiltinRules) != 1 || got.Runtime.BuiltinRules[0].ID != "rt.command.download_exec" {
		t.Fatalf("runtime builtinRules 未往返: %+v", got.Runtime.BuiltinRules)
	}
	if len(got.Sensitive.Rules) != 1 || got.Sensitive.Rules[0].ID != "rule-1" {
		t.Fatalf("sensitive rules 未往返: %+v", got.Sensitive.Rules)
	}
	if len(got.Sensitive.Detectors) != 1 || !got.Sensitive.CaptureOriginal {
		t.Fatalf("sensitive detectors/captureOriginal 未往返: %+v", got.Sensitive)
	}
	if got.Runtime.Status != PolicyStatusActive || got.Sensitive.Status != PolicyStatusActive {
		t.Fatalf("未过期 section 应为 active: runtime=%q sensitive=%q", got.Runtime.Status, got.Sensitive.Status)
	}
}

func TestLoadPolicyBundleReadsLegacyCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy-cache.json")
	legacy := Policy{
		Version:           "rev-old",
		Mode:              ModeBlock,
		Products:          []string{"claude-code"},
		ExpiresAtUnixNano: time.Now().Add(time.Hour).UnixNano(),
		FailureMode:       FailureModeOpen,
		BuiltinRules:      []BuiltinRuleOverride{{ID: "rt.command.download_exec", Mode: "block"}},
		Detectors:         []DetectorSpec{{Category: "pii.email", Pattern: `[a-z]+@[a-z]+\.[a-z]+`, Validator: "none"}},
		Rules:             []Rule{{ID: "r1", Priority: 1, Event: "UserPromptSubmit", Detector: "pii.email", Action: ActionDeny}},
		CaptureOriginal:   true,
	}
	if err := SavePolicy(path, legacy); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicyBundle(path)
	if !got.Legacy {
		t.Fatal("旧缓存应包装为 legacy bundle")
	}
	if got.Version != "rev-old" || got.Runtime.Mode != ModeBlock || got.Sensitive.Mode != ModeBlock {
		t.Fatalf("旧缓存包装错误: %+v", got)
	}
	if len(got.Runtime.BuiltinRules) != 1 || len(got.Sensitive.Rules) != 1 {
		t.Fatalf("旧缓存字段拆分错误: runtime=%+v sensitive=%+v", got.Runtime, got.Sensitive)
	}
	if got.Runtime.Status != PolicyStatusActive || got.Sensitive.Status != PolicyStatusActive {
		t.Fatalf("旧缓存状态应为 active: runtime=%q sensitive=%q", got.Runtime.Status, got.Sensitive.Status)
	}
}

func TestLoadPolicyBundleMissingFallsBackObserve(t *testing.T) {
	got := LoadPolicyBundle(filepath.Join(t.TempDir(), "absent.json"))
	for name, section := range map[string]Policy{"runtime": got.Runtime, "sensitive": got.Sensitive} {
		if section.Mode != ModeObserve || section.Status != PolicyStatusMissing {
			t.Fatalf("%s 缺失缓存应回退 Observe/missing，得到 %+v", name, section)
		}
	}
}

func TestLoadPolicyBundleNormalizesSectionsIndependently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy-cache.json")
	bundle := PolicyBundle{
		Version:   "bundle-x",
		Runtime:   Policy{Version: "rt-x", Mode: Mode("enforce")},
		Sensitive: Policy{Version: "sens-x", Mode: ModeBlock},
	}
	if err := SavePolicyBundle(path, bundle); err != nil {
		t.Fatal(err)
	}
	got := LoadPolicyBundle(path)
	if got.Runtime.Mode != ModeObserve || got.Runtime.Status != PolicyStatusInvalid {
		t.Fatalf("非法 runtime section 应回退 Observe/invalid，得到 %+v", got.Runtime)
	}
	if got.Sensitive.Mode != ModeBlock || got.Sensitive.Status != PolicyStatusActive {
		t.Fatalf("合法 sensitive section 不应被另一个 section 降级，得到 %+v", got.Sensitive)
	}
}

func TestPolicyBundleRoundTripKeepsJudgment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	want := PolicyBundle{
		Version: "bundle-judgment",
		Runtime: Policy{
			Version: "runtime-1",
			Mode:    ModeObserve,
			Judgment: &JudgmentPolicy{Sync: JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse", "pre_tool_call"},
				TimeoutMS: 30000, MinConfidence: 0.75, FailureMode: FailureModeOpen,
				RiskBlockThreshold: 70, CanaryPercent: 100,
			}},
		},
		Sensitive: Policy{Version: "sensitive-1", Mode: ModeObserve},
	}
	if err := SavePolicyBundle(path, want); err != nil {
		t.Fatalf("SavePolicyBundle: %v", err)
	}
	got := LoadPolicyBundle(path)
	if got.Runtime.Judgment == nil || !got.Runtime.Judgment.Sync.Enabled {
		t.Fatalf("judgment 未保留: %+v", got.Runtime.Judgment)
	}
	if got.Runtime.Judgment.Sync.TimeoutMS != 30000 ||
		got.Runtime.Judgment.Sync.RiskBlockThreshold != 70 ||
		len(got.Runtime.Judgment.Sync.Events) != 2 {
		t.Fatalf("judgment 字段错误: %+v", got.Runtime.Judgment.Sync)
	}
}
