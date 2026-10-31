package claudecode

import (
	goruntime "runtime"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestProbeCapabilityStateMapping(t *testing.T) {
	cases := []struct {
		in   platform.State
		want adapter.CapabilityState
	}{
		{platform.StateSupported, adapter.CapabilitySupported},
		{platform.StateUnsupported, adapter.CapabilityUnsupported},
		{platform.StatePlanned, adapter.CapabilityUnknown},
		{platform.StatePermissionDenied, adapter.CapabilityUnknown},
		{platform.State("something-else"), adapter.CapabilityUnknown},
	}
	for _, testCase := range cases {
		if got := probeCapabilityState(testCase.in); got != testCase.want {
			t.Errorf("%q => %q，期望 %q", testCase.in, got, testCase.want)
		}
	}
}

func TestCapabilitiesIncludeOSProbeEntries(t *testing.T) {
	caps := Capabilities("")
	byName := make(map[string]adapter.Capability, len(caps))
	for _, capability := range caps {
		byName[capability.Name] = capability
	}

	for _, want := range platform.CapabilitiesForOS(goruntime.GOOS) {
		got, ok := byName[want.Name]
		if !ok {
			t.Fatalf("能力列表缺少 %s", want.Name)
		}
		if got.Surface != "os-probe" {
			t.Errorf("%s: surface = %q，期望 os-probe", want.Name, got.Surface)
		}
		if got.State != probeCapabilityState(want.State) {
			t.Errorf("%s: state = %q，期望 %q", want.Name, got.State, probeCapabilityState(want.State))
		}
		if got.Reason != want.Reason {
			t.Errorf("%s: reason 未透传", want.Name)
		}
	}

	// 旧的占位能力名已由具体探针能力取代，不应继续上报。
	if _, ok := byName["os:network:enumerate"]; ok {
		t.Errorf("不应再上报 os:network:enumerate")
	}
}
