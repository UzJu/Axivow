package config

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestSessionMemorySummaryDefaults(t *testing.T) {
	c := Config{}
	c.applyDefaults()
	summary := c.RuntimeJudgment.SessionMemory.Summary
	if summary.Enabled {
		t.Fatal("summary 默认必须关闭")
	}
	if summary.SegmentEvents != 50 {
		t.Fatalf("segment_events 默认 = %d，期望 50", summary.SegmentEvents)
	}
	if summary.SegmentBytes != 65536 {
		t.Fatalf("segment_bytes 默认 = %d，期望 65536", summary.SegmentBytes)
	}
	if summary.MaxCallsPerSession != 40 {
		t.Fatalf("max_calls_per_session 默认 = %d，期望 40", summary.MaxCallsPerSession)
	}
	if summary.MaxInputTokens != 12000 {
		t.Fatalf("max_input_tokens 默认 = %d，期望 12000", summary.MaxInputTokens)
	}
}

func TestSessionMemorySummaryValidation(t *testing.T) {
	mutations := map[string]func(*SessionMemorySummaryConfig){
		"segment_events":        func(c *SessionMemorySummaryConfig) { c.SegmentEvents = 201 },
		"segment_bytes":         func(c *SessionMemorySummaryConfig) { c.SegmentBytes = 4095 },
		"max_calls_per_session": func(c *SessionMemorySummaryConfig) { c.MaxCallsPerSession = 501 },
		"max_input_tokens":      func(c *SessionMemorySummaryConfig) { c.MaxInputTokens = 999 },
	}
	for field, mutate := range mutations {
		t.Run(field, func(t *testing.T) {
			cfg := validJudgmentTestConfig()
			cfg.RuntimeJudgment.SessionMemory.Enabled = true
			cfg.RuntimeJudgment.SessionMemory.Summary.Enabled = true
			mutate(&cfg.RuntimeJudgment.SessionMemory.Summary)
			err := cfg.validate("backend.yaml")
			if err == nil || !strings.Contains(err.Error(), "summary."+field) {
				t.Fatalf("%s 越界应被拒绝: %v", field, err)
			}
		})
	}
}

func TestSessionMemorySummaryRequiresSessionMemory(t *testing.T) {
	cfg := validJudgmentTestConfig()
	cfg.RuntimeJudgment.SessionMemory.Enabled = false
	cfg.RuntimeJudgment.SessionMemory.Summary.Enabled = true
	err := cfg.validate("backend.yaml")
	if err == nil || !strings.Contains(err.Error(), "session_memory.enabled") {
		t.Fatalf("摘要不能脱离会话记忆启用: %v", err)
	}
}

func TestSessionMemorySummaryValidationSkippedWhenDisabled(t *testing.T) {
	cfg := validJudgmentTestConfig()
	cfg.RuntimeJudgment.SessionMemory.Summary = SessionMemorySummaryConfig{
		Enabled: false, SegmentEvents: -5, SegmentBytes: -5, MaxCallsPerSession: -5, MaxInputTokens: -5,
	}
	if err := cfg.validate("backend.yaml"); err != nil {
		t.Fatalf("未启用时不应校验摘要范围: %v", err)
	}
}

func TestSessionMemorySummaryRequiresRuntimeJudgment(t *testing.T) {
	cfg := validJudgmentTestConfig()
	cfg.RuntimeJudgment.Enabled = false
	cfg.RuntimeJudgment.SessionMemory.Summary.Enabled = true
	err := cfg.validate("backend.yaml")
	if err == nil || !strings.Contains(err.Error(), "summary.enabled") {
		t.Fatalf("summary 不能脱离 runtime_judgment 启用: %v", err)
	}
}

func TestSessionMemorySummaryRejectsUnknownFields(t *testing.T) {
	raw := `
runtime_judgment:
  session_memory:
    summary:
      enabled: false
      unknown_field: 1
`
	decoder := yaml.NewDecoder(strings.NewReader(raw))
	decoder.KnownFields(true)
	var cfg Config
	if err := decoder.Decode(&cfg); err == nil {
		t.Fatal("summary 未知字段必须被拒绝")
	}
}
