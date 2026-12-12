package publication

import (
	"strings"
	"testing"
)

func publishable() Input {
	return Input{
		SessionID: "sess-1", Lane: LaneDetection,
		Categories:   []string{"prompt_injection", "data_egress"},
		ControlPoint: "PreToolUse", Verdict: "malicious", Status: "succeeded",
	}
}

func TestDecidePublishesActionableSucceededJudgment(t *testing.T) {
	decision := Decide(publishable())
	if !decision.Publish || decision.SuppressedReason != "" {
		t.Fatalf("应发布: %+v", decision)
	}
	if decision.AggregationVersion != AggregationVersion || AggregationVersion != 3 {
		t.Fatalf("aggregation_version=%d", decision.AggregationVersion)
	}
	if !strings.HasPrefix(decision.AlertKey, "rt|v1|detection|sess-1|") {
		t.Fatalf("key=%q", decision.AlertKey)
	}
	suspicious := publishable()
	suspicious.Verdict = "suspicious"
	if got := Decide(suspicious); !got.Publish {
		t.Fatalf("suspicious 应发布: %+v", got)
	}
}

func TestDecideSuppressionReasons(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Input)
		reason string
	}{
		{"empty session", func(in *Input) { in.SessionID = " " }, "session_missing"},
		{"failed status", func(in *Input) { in.Status = "failed" }, "status_not_succeeded"},
		{"undetermined status", func(in *Input) { in.Status = "undetermined" }, "status_not_succeeded"},
		{"benign verdict", func(in *Input) { in.Verdict = "benign" }, "verdict_not_actionable"},
		{"undetermined verdict", func(in *Input) { in.Verdict = "undetermined" }, "verdict_not_actionable"},
		{"control arm", func(in *Input) {
			in.ExperimentID = "exp-1"
			in.Arm = "control_no_alert"
		}, "control_no_alert"},
		{"experiment suppressed", func(in *Input) {
			in.ExperimentID = "exp-1"
			in.Arm = "shadow"
			in.ExperimentSuppressed = true
		}, "experiment_projection_suppressed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := publishable()
			tc.mutate(&in)
			decision := Decide(in)
			if decision.Publish || decision.SuppressedReason != tc.reason {
				t.Fatalf("publish=%v reason=%q，want reason %q", decision.Publish, decision.SuppressedReason, tc.reason)
			}
			if decision.AlertKey == "" {
				t.Fatalf("抑制决定仍应给出稳定键")
			}
		})
	}
}

func TestAlertKeyStableAndOrderIndependent(t *testing.T) {
	a := publishable()
	b := publishable()
	b.Categories = []string{"data_egress", "prompt_injection"}
	if got, want := AlertKey(b), AlertKey(a); got != want {
		t.Fatalf("category 顺序不应改变键:\n%s\n%s", got, want)
	}
	again := AlertKey(publishable())
	if again != AlertKey(a) {
		t.Fatalf("同一输入必须得到同一键")
	}
	otherControlPoint := publishable()
	otherControlPoint.ControlPoint = "UserPromptSubmit"
	if AlertKey(otherControlPoint) == AlertKey(a) {
		t.Fatalf("control point 应进入 anchorScope")
	}
	otherCategory := publishable()
	otherCategory.Categories = []string{"credential_access", "data_egress"}
	if AlertKey(otherCategory) == AlertKey(a) {
		t.Fatalf("category 集合应进入键")
	}
}

func TestAlertKeyExperimentIsolation(t *testing.T) {
	base := publishable()
	baseKey := AlertKey(base)

	exp := publishable()
	exp.ExperimentID = "exp-1"
	exp.Arm = "primary"
	expKey := AlertKey(exp)
	if expKey == baseKey {
		t.Fatalf("实验告警必须与非实验告警隔离")
	}
	if !strings.HasSuffix(expKey, "|exp:exp-1|arm:primary") {
		t.Fatalf("实验段缺失: %q", expKey)
	}

	otherArm := exp
	otherArm.Arm = "canary"
	if AlertKey(otherArm) == expKey {
		t.Fatalf("不同 arm 必须隔离")
	}
	otherExperiment := exp
	otherExperiment.ExperimentID = "exp-2"
	if AlertKey(otherExperiment) == expKey {
		t.Fatalf("不同实验必须隔离")
	}
}

func TestAlertKeyNeverCarriesRawSeparators(t *testing.T) {
	in := publishable()
	in.SessionID = "sess|1\nwith space"
	in.ControlPoint = "Pre|Tool\nUse"
	in.Categories = []string{"Prompt|Injection"}
	key := AlertKey(in)
	if strings.Contains(key, "\n") {
		t.Fatalf("键不得包含换行: %q", key)
	}
	// The key has a fixed number of separators plus the experiment suffix; the
	// injected pipes inside fields must not add structural segments.
	if got := strings.Count(key, "|"); got != 5 {
		t.Fatalf("结构分隔符数量=%d key=%q", got, key)
	}
	if strings.Contains(key, "Prompt|Injection") {
		t.Fatalf("category 原文未归一化: %q", key)
	}
}
