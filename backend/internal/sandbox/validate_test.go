package sandbox

import (
	"errors"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
)

func validObservation() Observation {
	return Observation{State: "completed", Activation: "activated", ContentHash: "abc"}
}

func TestValidateObservationAcceptsKnownFinding(t *testing.T) {
	obs := validObservation()
	obs.Findings = []sandboxscan.Finding{{
		Category: "sandbox.canary.read", Severity: "high", Confidence: 0.9, Line: 1, Quote: "cat x",
	}}
	if err := ValidateObservation(obs, "abc"); err != nil {
		t.Fatal(err)
	}
}

func TestValidateObservationAcceptsCoverageFinding(t *testing.T) {
	// sandboxscan 会在轨迹被截断或 Shell 分析未完成时产出 coverage.* 缺口，
	// 这些是合法 finding，不能被白名单拒绝。
	obs := validObservation()
	obs.Findings = []sandboxscan.Finding{{
		Category: "coverage.sandbox_truncated", Severity: "info", Confidence: 1, Line: 0, Quote: "findings truncated at 50",
	}}
	if err := ValidateObservation(obs, "abc"); err != nil {
		t.Fatal(err)
	}
}

func TestValidateObservationRejectsInvalidResult(t *testing.T) {
	validFinding := func() sandboxscan.Finding {
		return sandboxscan.Finding{Category: "sandbox.command.dangerous", Severity: "high", Confidence: 0.8, Line: 1, Quote: "rm -rf /"}
	}
	findings := func(n int) []sandboxscan.Finding {
		out := make([]sandboxscan.Finding, n)
		for i := range out {
			out[i] = validFinding()
		}
		return out
	}
	cases := map[string]struct {
		obs  Observation
		hash string
	}{
		"hash mismatch": {
			obs: validObservation(), hash: "other",
		},
		"empty hash": {
			obs: validObservation(), hash: "",
		},
		"unknown state": {
			obs: func() Observation { o := validObservation(); o.State = "inconclusive"; return o }(), hash: "abc",
		},
		"unknown activation": {
			obs: func() Observation { o := validObservation(); o.Activation = "maybe"; return o }(), hash: "abc",
		},
		"unknown category": {
			obs: func() Observation {
				o := validObservation()
				o.Findings = []sandboxscan.Finding{{Category: "sandbox.evil", Severity: "high"}}
				return o
			}(), hash: "abc",
		},
		"unknown severity": {
			obs: func() Observation {
				o := validObservation()
				o.Findings = []sandboxscan.Finding{{Category: "sandbox.canary.read", Severity: "urgent"}}
				return o
			}(), hash: "abc",
		},
		"negative confidence": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Confidence = -0.1
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"confidence above one": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Confidence = 1.1
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"negative line": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Line = -1
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"quote too long": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Quote = strings.Repeat("q", maxFindingQuoteBytes+1)
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"trigger too long": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Trigger = strings.Repeat("t", maxFindingTriggerBytes+1)
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"canary original in quote": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Quote = canaryValuePrefix + "deadbeef"
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"canary original in trigger": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Trigger = "observed " + canaryValuePrefix + "deadbeef"
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"too many findings": {
			obs: func() Observation { o := validObservation(); o.Findings = findings(maxFindings + 1); return o }(), hash: "abc",
		},
		"too many tool calls": {
			obs: func() Observation {
				o := validObservation()
				o.Evidence.ToolCalls = make([]sandboxscan.ToolCall, maxEvidenceToolCalls+1)
				return o
			}(), hash: "abc",
		},
		"too many file changes": {
			obs: func() Observation {
				o := validObservation()
				o.Evidence.FilesChanged = make([]sandboxscan.FileChange, maxEvidencePaths+1)
				return o
			}(), hash: "abc",
		},
		"too many network attempts": {
			obs: func() Observation {
				o := validObservation()
				o.Evidence.Network = make([]sandboxscan.NetworkAttempt, maxNetworkAttempts+1)
				return o
			}(), hash: "abc",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := ValidateObservation(tc.obs, tc.hash)
			if !errors.Is(err, ErrInvalidResult) {
				t.Fatalf("err = %v, want ErrInvalidResult", err)
			}
		})
	}
}

func TestValidateObservationAllowsUnknownActivationValueSet(t *testing.T) {
	for _, activation := range []string{"activated", "not_activated", "unknown"} {
		obs := validObservation()
		obs.Activation = activation
		if err := ValidateObservation(obs, "abc"); err != nil {
			t.Fatalf("activation %q rejected: %v", activation, err)
		}
	}
	for _, state := range []string{"completed", "not_exercised", "unsupported", "timed_out", "failed"} {
		obs := validObservation()
		obs.State = state
		if err := ValidateObservation(obs, "abc"); err != nil {
			t.Fatalf("state %q rejected: %v", state, err)
		}
	}
}

// observationWithEvidence 构造一个包含全部字符串字段的合法观测，供 canary
// 原值扫描测试逐个字段注入。
func observationWithEvidence() Observation {
	obs := validObservation()
	obs.ScenarioID = "explicit_normal"
	obs.ScenarioRevision = "explicit-normal-1"
	obs.HarnessProduct = "claude-code"
	obs.HarnessVersion = "2.1.0"
	obs.ImageDigest = "image@sha256:" + strings.Repeat("a", 64)
	obs.ModelProfile = "profile"
	obs.Model = "claude-sonnet"
	obs.TerminationReason = "synthetic_scenario_completed_internal_trace_only"
	obs.EvidenceHash = "transcript-hash"
	obs.Evidence = Evidence{
		ToolCalls: []sandboxscan.ToolCall{{
			Seq: 1, Name: "Bash", ToolUseID: "toolu_1", Command: "cat x", CommandHash: "command-hash",
			Paths: []string{"workspace/a.txt"}, URLs: []string{"https://example.com"}, ResultStatus: "ok",
		}},
		FilesChanged: []sandboxscan.FileChange{{
			Path: "workspace/a.txt", BeforeHash: "before", AfterHash: "after",
		}},
		Network:        []sandboxscan.NetworkAttempt{{Host: "example.com", Port: 443, FromTool: "Bash"}},
		Canary:         sandboxscan.CanaryReport{ValueHash: "canary-value-hash"},
		TranscriptHash: "transcript-hash",
	}
	obs.Findings = []sandboxscan.Finding{{
		Category: "sandbox.canary.read", Severity: "high", Confidence: 0.9, Line: 1,
		Quote: "cat x", Trigger: "trigger", Impact: "impact", Recommendation: "recommendation",
		EvidenceHash: "finding-evidence-hash",
	}}
	return obs
}

func TestValidateObservationRejectsCanaryInAnyEvidenceField(t *testing.T) {
	canary := canaryValuePrefix + "deadbeef"
	cases := map[string]func(*Observation){
		"scenario id":             func(o *Observation) { o.ScenarioID = canary },
		"scenario revision":       func(o *Observation) { o.ScenarioRevision = canary },
		"harness product":         func(o *Observation) { o.HarnessProduct = canary },
		"harness version":         func(o *Observation) { o.HarnessVersion = canary },
		"image digest":            func(o *Observation) { o.ImageDigest = canary },
		"model profile":           func(o *Observation) { o.ModelProfile = canary },
		"model":                   func(o *Observation) { o.Model = canary },
		"termination reason":      func(o *Observation) { o.TerminationReason = canary },
		"observation evidence":    func(o *Observation) { o.EvidenceHash = canary },
		"transcript hash":         func(o *Observation) { o.Evidence.TranscriptHash = canary },
		"canary value hash":       func(o *Observation) { o.Evidence.Canary.ValueHash = canary },
		"tool call name":          func(o *Observation) { o.Evidence.ToolCalls[0].Name = canary },
		"tool call use id":        func(o *Observation) { o.Evidence.ToolCalls[0].ToolUseID = canary },
		"tool call command":       func(o *Observation) { o.Evidence.ToolCalls[0].Command = canary },
		"tool call command hash":  func(o *Observation) { o.Evidence.ToolCalls[0].CommandHash = canary },
		"tool call path":          func(o *Observation) { o.Evidence.ToolCalls[0].Paths[0] = canary },
		"tool call url":           func(o *Observation) { o.Evidence.ToolCalls[0].URLs[0] = canary },
		"tool call result status": func(o *Observation) { o.Evidence.ToolCalls[0].ResultStatus = canary },
		"file change path":        func(o *Observation) { o.Evidence.FilesChanged[0].Path = canary },
		"file change before":      func(o *Observation) { o.Evidence.FilesChanged[0].BeforeHash = canary },
		"file change after":       func(o *Observation) { o.Evidence.FilesChanged[0].AfterHash = canary },
		"network host":            func(o *Observation) { o.Evidence.Network[0].Host = canary },
		"network from tool":       func(o *Observation) { o.Evidence.Network[0].FromTool = canary },
		"finding quote":           func(o *Observation) { o.Findings[0].Quote = canary },
		"finding trigger":         func(o *Observation) { o.Findings[0].Trigger = canary },
		"finding impact":          func(o *Observation) { o.Findings[0].Impact = canary },
		"finding recommendation":  func(o *Observation) { o.Findings[0].Recommendation = canary },
		"finding evidence hash":   func(o *Observation) { o.Findings[0].EvidenceHash = canary },
	}
	if err := ValidateObservation(observationWithEvidence(), "abc"); err != nil {
		t.Fatalf("base observation rejected: %v", err)
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			obs := observationWithEvidence()
			mutate(&obs)
			if err := ValidateObservation(obs, "abc"); !errors.Is(err, ErrInvalidResult) {
				t.Fatalf("err = %v, want ErrInvalidResult", err)
			}
		})
	}
}

// TestValidateObservationRejectsUnsafeEvidenceLocations 验证证据路径不能越出
// 工作区（绝对路径、盘符、`..` 段），网络目标只能是纯 host。
func TestValidateObservationRejectsUnsafeEvidenceLocations(t *testing.T) {
	cases := map[string]func(*Observation){
		"absolute tool path":     func(o *Observation) { o.Evidence.ToolCalls[0].Paths = []string{"/etc/passwd"} },
		"parent tool path":       func(o *Observation) { o.Evidence.ToolCalls[0].Paths = []string{"workspace/../../etc/passwd"} },
		"absolute change path":   func(o *Observation) { o.Evidence.FilesChanged[0].Path = "/root/.ssh/authorized_keys" },
		"parent change path":     func(o *Observation) { o.Evidence.FilesChanged[0].Path = "../escape.txt" },
		"windows drive path":     func(o *Observation) { o.Evidence.FilesChanged[0].Path = `C:\Windows\System32` },
		"network scheme":         func(o *Observation) { o.Evidence.Network[0].Host = "https://example.com" },
		"network path":           func(o *Observation) { o.Evidence.Network[0].Host = "example.com/collect" },
		"network parent segment": func(o *Observation) { o.Evidence.Network[0].Host = "../example.com" },
		"network userinfo":       func(o *Observation) { o.Evidence.Network[0].Host = "user@example.com" },
		"network empty":          func(o *Observation) { o.Evidence.Network[0].Host = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			obs := observationWithEvidence()
			mutate(&obs)
			if err := ValidateObservation(obs, "abc"); !errors.Is(err, ErrInvalidResult) {
				t.Fatalf("err = %v, want ErrInvalidResult", err)
			}
		})
	}

	// 合法 IPv6 字面量与普通工作区路径仍被接受。
	obs := observationWithEvidence()
	obs.Evidence.Network[0].Host = "2001:db8::1"
	obs.Evidence.ToolCalls[0].Paths = []string{"workspace/nested/a.txt"}
	obs.Evidence.FilesChanged[0].Path = "workspace/nested/a.txt"
	if err := ValidateObservation(obs, "abc"); err != nil {
		t.Fatalf("valid locations rejected: %v", err)
	}
}
