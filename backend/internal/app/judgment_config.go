package app

import (
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// judgmentConfigFrom maps deployment configuration onto the judgment runner.
// Organization settings overlay this default later.
func judgmentConfigFrom(cfg config.Config) judgment.Config {
	return judgment.Config{
		ProfileID:      cfg.RuntimeJudgment.ProfileID,
		DataPolicy:     judgment.DataPolicy(cfg.RuntimeJudgment.DataPolicy),
		MaxEvents:      cfg.RuntimeJudgment.MaxEvents,
		MaxInputTokens: cfg.RuntimeJudgment.MaxInputTokens,
		// The deployment shadow default also seeds the asynchronous switch. A
		// failed organization-settings read falls back to this configuration;
		// without the seed the async pipeline would fail open and publish
		// normal alerts. Organization settings override both fields.
		Shadow:                      cfg.RuntimeJudgment.Shadow,
		ShadowEnabled:               cfg.RuntimeJudgment.Shadow,
		SessionMemoryEnabled:        cfg.RuntimeJudgment.SessionMemory.Enabled,
		RecentWindowEvents:          cfg.RuntimeJudgment.SessionMemory.RecentWindowEvents,
		RelevanceLimit:              cfg.RuntimeJudgment.SessionMemory.RelevanceLimit,
		SessionMemoryMaxInputTokens: cfg.RuntimeJudgment.SessionMemory.MaxInputTokens,
		EconomyProfileID:            cfg.RuntimeJudgment.EconomyProfileID,
		IncrementalDisabled:         cfg.RuntimeJudgment.IncrementalDisabled,
	}
}
