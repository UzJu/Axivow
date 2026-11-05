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
				f.Quote = canaryValuePrefix + "_deadbeef"
				o.Findings = []sandboxscan.Finding{f}
				return o
			}(), hash: "abc",
		},
		"canary original in trigger": {
			obs: func() Observation {
				o := validObservation()
				f := validFinding()
				f.Trigger = "observed " + canaryValuePrefix + "_deadbeef"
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
