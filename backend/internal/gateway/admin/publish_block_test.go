package admin

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func blockRuleConfig() ([]dlp.Detector, []inspect.Rule) {
	return []dlp.Detector{{
			Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true,
		}},
		[]inspect.Rule{{ID: "r1", Detector: "pii.phone_cn", Direction: "response", Action: "block"}}
}

func TestPublishRejectsResponseBlockOnNonStrictRoute(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	detectors, rules := blockRuleConfig()
	err := s.SetConfig([]routing.Route{{
		Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Provider: "openai",
		StreamingProfile: "experience",
	}}, nil, detectors, rules)
	if err != nil {
		t.Fatalf("SetConfig: %v", err)
	}

	if _, err := s.Publish(sig, time.Hour); !errors.Is(err, ErrBlockRequiresStrictStreaming) {
		t.Fatalf("publish error = %v, want ErrBlockRequiresStrictStreaming", err)
	}
	if st := s.PublishStatus(context.Background()); st.Version != "" {
		t.Fatalf("rejected publish must not advance the revision: %+v", st)
	}
	if sig.calls.Load() != 0 {
		t.Fatalf("rejected publish must not sign: calls = %d", sig.calls.Load())
	}
}

func TestPublishAllowsResponseBlockOnStrictRoutes(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	detectors, rules := blockRuleConfig()
	err := s.SetConfig([]routing.Route{{
		Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Provider: "openai",
		StreamingProfile: "strict",
	}}, nil, detectors, rules)
	if err != nil {
		t.Fatalf("SetConfig: %v", err)
	}

	rev, err := s.Publish(sig, time.Hour)
	if err != nil {
		t.Fatalf("publish with strict routes = %v", err)
	}
	if rev.Version != "1" {
		t.Fatalf("version = %q", rev.Version)
	}
}

func TestPublishAllowsObserveModeBlockOnNonStrictRoute(t *testing.T) {
	sig := newCountingSigner(t)
	s := New([]byte("server-secret"))
	detectors, rules := blockRuleConfig()
	rules[0].Mode = "observe"
	err := s.SetConfig([]routing.Route{{
		Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Provider: "openai",
	}}, nil, detectors, rules)
	if err != nil {
		t.Fatalf("SetConfig: %v", err)
	}

	if _, err := s.Publish(sig, time.Hour); err != nil {
		t.Fatalf("observe-mode block rule must not require strict routes: %v", err)
	}
}
