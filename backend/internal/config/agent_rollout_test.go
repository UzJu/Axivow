package config

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestAgentRolloutDefaults(t *testing.T) {
	c := baseGatewayTestConfig()
	if c.AgentRollout.ScanIntervalSeconds != 15 {
		t.Fatalf("agent_rollout.scan_interval_seconds 默认 = %d，期望 15", c.AgentRollout.ScanIntervalSeconds)
	}
	if c.AgentRollout.AdvanceIntervalSeconds != 300 {
		t.Fatalf("agent_rollout.advance_interval_seconds 默认 = %d，期望 300", c.AgentRollout.AdvanceIntervalSeconds)
	}
	if err := c.validate("backend.yaml"); err != nil {
		t.Fatalf("默认配置应通过校验: %v", err)
	}
}

func TestAgentRolloutRangeValidation(t *testing.T) {
	cases := []struct {
		name  string
		set   func(*Config, int)
		bad   []int
		good  []int
		field string
	}{
		{
			"scan_interval", func(c *Config, v int) { c.AgentRollout.ScanIntervalSeconds = v },
			[]int{-1, 4, 301}, []int{5, 15, 300}, "agent_rollout.scan_interval_seconds",
		},
		{
			"advance_interval", func(c *Config, v int) { c.AgentRollout.AdvanceIntervalSeconds = v },
			[]int{-1, 29, 86401}, []int{30, 300, 86400}, "agent_rollout.advance_interval_seconds",
		},
	}
	for _, tc := range cases {
		for _, v := range tc.bad {
			c := baseGatewayTestConfig()
			tc.set(&c, v)
			err := c.validate("backend.yaml")
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("%s=%d 应被拒绝: %v", tc.name, v, err)
			}
		}
		for _, v := range tc.good {
			c := baseGatewayTestConfig()
			tc.set(&c, v)
			if err := c.validate("backend.yaml"); err != nil {
				t.Fatalf("%s=%d 应通过: %v", tc.name, v, err)
			}
		}
	}
}

func TestAgentRolloutRejectsUnknownField(t *testing.T) {
	raw := "agent_rollout:\n  scan_interval_seconds: 15\n  unknown_key: 1\n"
	decoder := yaml.NewDecoder(strings.NewReader(raw))
	decoder.KnownFields(true)
	var cfg Config
	err := decoder.Decode(&cfg)
	if err == nil || !strings.Contains(err.Error(), "unknown_key") {
		t.Fatalf("未知字段应被拒绝: %v", err)
	}
}
