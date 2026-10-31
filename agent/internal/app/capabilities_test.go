package app

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestToProtoCapabilitiesMapsPendingReviewToUnknown(t *testing.T) {
	caps := toProtoCapabilities("cursor", "0.1.0", []adapter.Capability{{
		Name:    "hook:runtime",
		State:   adapter.CapabilityPendingReview,
		Reason:  "等待首个 Cursor hook 事件",
		Surface: "unknown",
	}})
	if len(caps) != 1 {
		t.Fatalf("能力数 = %d", len(caps))
	}
	got := caps[0]
	if got.State != agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED {
		t.Fatalf("pending_review 应映射为 CAPABILITY_STATE_UNKNOWN（UNSPECIFIED），得到 %v", got.State)
	}
	if !strings.Contains(got.Reason, "等待首个 Cursor hook 事件") {
		t.Fatalf("pending_review reason 丢失：%q", got.Reason)
	}
	if got.Capability != "hook:runtime" || got.AgentProduct != "cursor" {
		t.Fatalf("能力标识错误：%+v", got)
	}
}

func TestToProtoCapabilitiesPendingReviewDefaultReason(t *testing.T) {
	caps := toProtoCapabilities("cursor", "0.1.0", []adapter.Capability{{
		Name:  "hook:runtime",
		State: adapter.CapabilityPendingReview,
	}})
	if got := caps[0].Reason; got != "等待首个 Cursor hook 事件" {
		t.Fatalf("空 reason 时应补充默认说明，得到 %q", got)
	}
}

func TestToProtoCapabilitiesKeepsKnownStates(t *testing.T) {
	caps := toProtoCapabilities("cursor", "0.1.0", []adapter.Capability{
		{Name: "a", State: adapter.CapabilitySupported},
		{Name: "b", State: adapter.CapabilityUnsupported},
		{Name: "c", State: adapter.CapabilityUnknown},
	})
	want := []agentv1.CapabilityState{
		agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED,
		agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED,
		agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED,
	}
	for i, state := range want {
		if caps[i].State != state {
			t.Fatalf("%s 状态 = %v，期望 %v", caps[i].Capability, caps[i].State, state)
		}
	}
}
