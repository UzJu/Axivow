package config

import "fmt"

// AgentRolloutConfig 控制自动推进 Worker。两个值都是部署级容量参数，
// 不通过环境变量覆盖；Worker 扫描间隔与“上一波完成后的最小停留”分开配置。
type AgentRolloutConfig struct {
	ScanIntervalSeconds    int `yaml:"scan_interval_seconds"`
	AdvanceIntervalSeconds int `yaml:"advance_interval_seconds"`
}

const (
	defaultAgentRolloutScanIntervalSeconds    = 15
	minAgentRolloutScanIntervalSeconds        = 5
	maxAgentRolloutScanIntervalSeconds        = 300
	defaultAgentRolloutAdvanceIntervalSeconds = 300
	minAgentRolloutAdvanceIntervalSeconds     = 30
	maxAgentRolloutAdvanceIntervalSeconds     = 86400
)

// applyAgentRolloutDefaults 填充未显式提供的自动推进配置（零值视为未提供）。
func (c *Config) applyAgentRolloutDefaults() {
	if c.AgentRollout.ScanIntervalSeconds == 0 {
		c.AgentRollout.ScanIntervalSeconds = defaultAgentRolloutScanIntervalSeconds
	}
	if c.AgentRollout.AdvanceIntervalSeconds == 0 {
		c.AgentRollout.AdvanceIntervalSeconds = defaultAgentRolloutAdvanceIntervalSeconds
	}
}

// validateAgentRollout 校验自动推进配置范围；显式越界值在启动时失败。
func (c Config) validateAgentRollout() error {
	rolloutCfg := c.AgentRollout
	if rolloutCfg.ScanIntervalSeconds < minAgentRolloutScanIntervalSeconds ||
		rolloutCfg.ScanIntervalSeconds > maxAgentRolloutScanIntervalSeconds {
		return fmt.Errorf("agent_rollout.scan_interval_seconds 必须在 %d 到 %d 之间（实际 %d）",
			minAgentRolloutScanIntervalSeconds, maxAgentRolloutScanIntervalSeconds, rolloutCfg.ScanIntervalSeconds)
	}
	if rolloutCfg.AdvanceIntervalSeconds < minAgentRolloutAdvanceIntervalSeconds ||
		rolloutCfg.AdvanceIntervalSeconds > maxAgentRolloutAdvanceIntervalSeconds {
		return fmt.Errorf("agent_rollout.advance_interval_seconds 必须在 %d 到 %d 之间（实际 %d）",
			minAgentRolloutAdvanceIntervalSeconds, maxAgentRolloutAdvanceIntervalSeconds, rolloutCfg.AdvanceIntervalSeconds)
	}
	return nil
}
