package app

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/config"
)

// A failed organization-settings read falls back to the deployment judgment
// config. The deployment shadow default must therefore seed the async shadow
// switch too, or the async pipeline fails open and publishes normal alerts.
func TestJudgmentConfigSeedsAsyncShadowFromDeployment(t *testing.T) {
	cfg := config.Config{}
	cfg.RuntimeJudgment.Shadow = true
	mapped := judgmentConfigFrom(cfg)
	if !mapped.Shadow || !mapped.ShadowEnabled {
		t.Fatalf("部署 shadow 必须同时作为异步影子回退: shadow=%v enabled=%v",
			mapped.Shadow, mapped.ShadowEnabled)
	}

	cfg.RuntimeJudgment.Shadow = false
	mapped = judgmentConfigFrom(cfg)
	if mapped.Shadow || mapped.ShadowEnabled {
		t.Fatalf("部署 shadow=false 不应强制影子: shadow=%v enabled=%v",
			mapped.Shadow, mapped.ShadowEnabled)
	}
}
