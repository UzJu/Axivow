package main

import (
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

// applyDeepSeekHarnessSettings copies integrations.deepseek_harness into the
// registered adapter. Profile and home change the instance identity, so this
// must run before any hook decision or discovery pass.
func applyDeepSeekHarnessSettings(registry *integration.Registry, cfg config.Config) {
	dsh := cfg.Integrations.DeepSeekHarness
	integration.ConfigureDeepSeekHarness(registry, integration.DeepSeekHarnessSettings{
		Enabled:            dsh.IsEnabled(),
		Home:               dsh.Home,
		Profile:            dsh.Profile,
		BinaryPath:         dsh.BinaryPath,
		HookTimeoutSeconds: dsh.HookTimeoutSeconds,
		FailClosed:         dsh.FailClosed,
		MaxObserveInflight: dsh.MaxObserveInflight,
		StateDir:           filepath.Dir(cfg.EventSpoolPath()),
		TrustControlPoints: dsh.TrustControlPoints,
	})
}
