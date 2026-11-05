package judgebridge

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestBridgeLoopbackRoundTrip(t *testing.T) {
	srv, err := Start(Options{
		Capability: "cap-test",
		Handler: func(context.Context, Request) (Response, error) {
			return Response{Verdict: "malicious", RiskScore: 91, Confidence: 0.97, Rationale: "test"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	statePath := filepath.Join(t.TempDir(), "judge-bridge.json")
	if err := SaveState(statePath, State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	resp, err := Judge(context.Background(), statePath, Request{
		CurrentEventID: "e1", DeadlineMS: 1000,
		Events: []Event{{EventID: "e1", NativeEventName: "PreToolUse", ObservedAt: time.Now()}},
	}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Verdict != "malicious" || resp.RiskScore != 91 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestBridgeRejectsNonLoopback(t *testing.T) {
	if _, err := Start(Options{Addr: "0.0.0.0:0", Handler: func(context.Context, Request) (Response, error) {
		return Response{}, nil
	}}); err == nil {
		t.Fatal("expected non-loopback address to be rejected")
	}
}

func TestStateRejectsNonLoopbackURL(t *testing.T) {
	if err := ValidateState(State{URL: "http://example.com/v1/judge", Capability: "x"}); err == nil {
		t.Fatal("expected non-loopback URL to be rejected")
	}
}
