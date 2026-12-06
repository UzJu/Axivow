package config

import (
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func validJudgmentTestConfig() Config {
	c := Config{
		HTTPAddr: "127.0.0.1:8000",
		GRPCAddr: "127.0.0.1:9443",
		Database: Database{
			Host: "localhost", Port: 5432, Name: "axivow", User: "axivow",
			PasswordFile: "secret", SSLMode: "disable",
		},
		Session:    Session{IdleTimeout: Duration(time.Hour), AbsoluteTimeout: Duration(2 * time.Hour)},
		Auth:       Auth{LoginMaxFailures: 5, LoginFailureWindow: Duration(10 * time.Minute), LoginLockDuration: Duration(15 * time.Minute)},
		Enrollment: Enrollment{TokenTTL: Duration(time.Hour)},
		Assets:     Assets{SkillUploadMaxBytes: 1024},
		RuntimeJudgment: JudgmentConfig{
			Enabled: true, DataPolicy: "metadata_only", MaxEvents: 40,
			MaxInputTokens: 8000, IntervalSeconds: 5,
		},
	}
	c.applyDefaults()
	return c
}

func TestSessionMemoryDefaults(t *testing.T) {
	c := Config{}
	c.applyDefaults()
	memoryConfig := c.RuntimeJudgment.SessionMemory
	if memoryConfig.Enabled {
		t.Fatal("session_memory 默认必须关闭")
	}
	if memoryConfig.RecentWindowEvents != 20 {
		t.Fatalf("recent_window_events 默认 = %d，期望 20", memoryConfig.RecentWindowEvents)
	}
	if memoryConfig.RelevanceLimit != 20 {
		t.Fatalf("relevance_limit 默认 = %d，期望 20", memoryConfig.RelevanceLimit)
	}
	if memoryConfig.MaxInputTokens != 12000 {
		t.Fatalf("max_input_tokens 默认 = %d，期望 12000", memoryConfig.MaxInputTokens)
	}
}

func TestSessionMemoryValidation(t *testing.T) {
	mutations := map[string]func(*SessionMemoryConfig){
		"recent_window_events": func(c *SessionMemoryConfig) { c.RecentWindowEvents = 201 },
		"relevance_limit":      func(c *SessionMemoryConfig) { c.RelevanceLimit = 101 },
		"max_input_tokens":     func(c *SessionMemoryConfig) { c.MaxInputTokens = 999 },
	}
	for field, mutate := range mutations {
		t.Run(field, func(t *testing.T) {
			cfg := validJudgmentTestConfig()
			cfg.RuntimeJudgment.SessionMemory.Enabled = true
			mutate(&cfg.RuntimeJudgment.SessionMemory)
			err := cfg.validate("backend.yaml")
			if err == nil || !strings.Contains(err.Error(), "session_memory."+field) {
				t.Fatalf("%s 越界应被拒绝: %v", field, err)
			}
		})
	}
}

func TestSessionMemoryValidationSkippedWhenDisabled(t *testing.T) {
	cfg := validJudgmentTestConfig()
	cfg.RuntimeJudgment.SessionMemory = SessionMemoryConfig{
		Enabled: false, RecentWindowEvents: -5, RelevanceLimit: -5, MaxInputTokens: -5,
	}
	if err := cfg.validate("backend.yaml"); err != nil {
		t.Fatalf("未启用时不应校验会话记忆范围: %v", err)
	}
}

func TestSessionMemoryRequiresRuntimeJudgment(t *testing.T) {
	cfg := validJudgmentTestConfig()
	cfg.RuntimeJudgment.Enabled = false
	cfg.RuntimeJudgment.SessionMemory.Enabled = true
	err := cfg.validate("backend.yaml")
	if err == nil || !strings.Contains(err.Error(), "session_memory.enabled") {
		t.Fatalf("session_memory 不能脱离 runtime_judgment 启用: %v", err)
	}
}

func TestSessionMemoryRejectsUnknownFields(t *testing.T) {
	raw := `
runtime_judgment:
  session_memory:
    enabled: false
    unknown_field: 1
`
	decoder := yaml.NewDecoder(strings.NewReader(raw))
	decoder.KnownFields(true)
	var cfg Config
	if err := decoder.Decode(&cfg); err == nil {
		t.Fatal("session_memory 未知字段必须被拒绝")
	}
}

func TestJudgmentDeploymentSwitches(t *testing.T) {
	raw := `
runtime_judgment:
  enabled: true
  profile_id: "primary"
  economy_profile_id: "economy"
  incremental_disabled: true
`
	decoder := yaml.NewDecoder(strings.NewReader(raw))
	decoder.KnownFields(true)
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !cfg.RuntimeJudgment.IncrementalDisabled {
		t.Fatal("incremental_disabled 未解析")
	}
	if cfg.RuntimeJudgment.EconomyProfileID != "economy" {
		t.Fatalf("economy_profile_id = %q", cfg.RuntimeJudgment.EconomyProfileID)
	}
}
