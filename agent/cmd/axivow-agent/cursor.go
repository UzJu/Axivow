package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

// applyCursorSettings copies integrations.cursor into the registered adapter so
// Install, HandleHook and HookAllowed use the YAML values, not adapter defaults.
func applyCursorSettings(registry *integration.Registry, cfg config.Config) {
	cursorCfg := cfg.Integrations.Cursor
	statePath := ""
	if cfg.PolicyCachePath() != "" {
		statePath = filepath.Join(filepath.Dir(cfg.PolicyCachePath()), "cursor-integration.json")
	}
	integration.ConfigureCursor(registry, integration.CursorSettings{
		Enabled:                 cursorCfg.IsEnabled(),
		Scope:                   cursorCfg.Scope,
		ProjectRoots:            cfg.CursorProjectRoots(),
		TimeoutSeconds:          cursorCfg.TimeoutSeconds(),
		FailClosed:              cursorCfg.FailClosed,
		RedactAllowUpdatedInput: cursorCfg.AllowUpdatedInput(),
		StatePath:               statePath,
		EvidencePath:            integration.EvidencePathForSpool(cfg.EventSpoolPath()),
	})
}

// printInstallOutcome reports what was actually written instead of assuming
// success. Skipped and partial installs must never look like a clean install.
func printInstallOutcome(displayName string, outcome integration.InstallOutcome) {
	switch outcome.Status {
	case integration.InstallStatusSkipped:
		fmt.Printf("已跳过 %s 集成：%s\n", displayName, outcome.Reason)
	case integration.InstallStatusPartial:
		fmt.Printf("已部分安装 %s 集成：%s；%s\n", displayName, strings.Join(outcome.Paths, ", "), outcome.Reason)
	default:
		if len(outcome.Paths) == 0 {
			fmt.Printf("已安装 %s 集成\n", displayName)
			return
		}
		fmt.Printf("已安装 %s 集成：%s\n", displayName, strings.Join(outcome.Paths, ", "))
	}
}
