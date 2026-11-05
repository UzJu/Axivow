package admin

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
)

func TestGatewayRulesMapActionsAndDirections(t *testing.T) {
	rules := GatewayRules([]dlp.Rule{
		{ID: "deny1", Detector: "credential.aws", Action: "deny"},
		{ID: "mask1", Detector: "pii.phone_cn", Action: "redact"},
		{ID: "obs1", Detector: "pii.email", Action: "deny", Mode: "observe"},
		{ID: "empty"},
	}, "block")
	if len(rules) != 6 {
		t.Fatalf("want 6 rules, got %d", len(rules))
	}
	byID := map[string]string{}
	for _, r := range rules {
		byID[r.ID] = r.Action
		if r.Direction != "request" && r.Direction != "response" {
			t.Fatalf("bad direction %q", r.Direction)
		}
	}
	if byID["deny1-request"] != "block" || byID["mask1-response"] != "redact" || byID["obs1-request"] != "alert" {
		t.Fatalf("mapping = %v", byID)
	}
}
