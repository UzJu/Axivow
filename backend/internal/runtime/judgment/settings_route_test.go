package judgment

import (
	"reflect"
	"testing"
)

func TestRouteBlockingState(t *testing.T) {
	base := DefaultSettings()
	base.Enabled = true
	base.SemanticDetectionEnabled = true
	base.Shadow = false
	base.DetectionPlan.Mode = "primary"

	cases := []struct {
		name    string
		mutate  func(*Settings)
		state   string
		reasons []string
	}{
		{name: "block", mutate: func(*Settings) {}, state: "block", reasons: []string{}},
		{name: "sync off", mutate: func(s *Settings) { s.Enabled = false }, state: "off", reasons: []string{"blocking_disabled"}},
		{name: "sync shadow", mutate: func(s *Settings) { s.Shadow = true }, state: "observe", reasons: []string{"sync_shadow_mode"}},
		{name: "semantic off", mutate: func(s *Settings) { s.SemanticDetectionEnabled = false }, state: "observe", reasons: []string{"semantic_detection_disabled"}},
		{name: "plan shadow", mutate: func(s *Settings) { s.DetectionPlan.Mode = "shadow" }, state: "observe", reasons: []string{"detection_plan_shadow"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := base
			tc.mutate(&item)
			route := item.Route(true)
			if route.BlockingState != tc.state {
				t.Fatalf("blocking_state=%q want %q", route.BlockingState, tc.state)
			}
			if !reflect.DeepEqual(route.BlockingReasons, tc.reasons) {
				t.Fatalf("blocking_reasons=%v want %v", route.BlockingReasons, tc.reasons)
			}
		})
	}
}

func TestRouteBlockingReasonsNeverNil(t *testing.T) {
	route := DefaultSettings().Route(false)
	if route.BlockingReasons == nil || route.Reasons == nil {
		t.Fatalf("route reasons must serialize as arrays: blocking=%v async=%v", route.BlockingReasons, route.Reasons)
	}
	if route.BlockingState != "off" {
		t.Fatalf("default settings must not block: %q", route.BlockingState)
	}
}

func TestRouteAsyncModeUnchangedByBlocking(t *testing.T) {
	item := DefaultSettings()
	item.Enabled = true
	item.SemanticDetectionEnabled = true
	item.Shadow = false
	item.DetectionPlan.Mode = "primary"

	item.AsyncEnabled = false
	if route := item.Route(true); route.Mode != "disabled" {
		t.Fatalf("async off route=%q", route.Mode)
	}
	item.AsyncEnabled = true
	item.ShadowEnabled = true
	if route := item.Route(true); route.Mode != "shadow" {
		t.Fatalf("shadow route=%q", route.Mode)
	}
	item.ShadowEnabled = false
	if route := item.Route(true); route.Mode != "active" {
		t.Fatalf("active route=%q", route.Mode)
	}
}
