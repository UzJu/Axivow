package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/integration"
)

// applyCursorSettings copies integrations.cursor into the registered adapter so
// Install, HandleHook and HookAllowed use the YAML values, not adapter defaults.
func applyCursorSettings(registry *integration.Registry, cfg config.Config) {
	cursorCfg := cfg.Integrations.Cursor
	// Install writes the Axivow-owned marker under the user's real home
	// ($HOME/.axivow/cursor-integration.json). The hook process must read the
	// same marker; deriving it from the policy cache directory makes a freshly
	// installed integration look missing and silently skips every hook.
	statePath := ""
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		statePath = filepath.Join(home, ".axivow", "cursor-integration.json")
	}
	integration.ConfigureCursor(registry, integration.CursorSettings{
		Enabled:        cursorCfg.IsEnabled(),
		Scope:          cursorCfg.Scope,
		ProjectRoots:   cfg.CursorProjectRoots(),
		TimeoutSeconds: cursorCfg.TimeoutSeconds(),
		FailClosed:     cursorCfg.FailClosed,
		StatePath:      statePath,
		EvidencePath:   integration.EvidencePathForSpool(cfg.EventSpoolPath()),
	})
}

// printInstallOutcome reports what was actually written instead of assuming
// success. Skipped and partial installs must never look like a clean install.
func printInstallOutcome(displayName string, outcome integration.InstallOutcome) {
	name := installDisplayName(displayName)
	switch outcome.Status {
	case integration.InstallStatusSkipped:
		fmt.Printf("  skip  %-20s %s\n", name, strings.TrimSpace(outcome.Reason))
	case integration.InstallStatusPartial:
		if len(outcome.Paths) == 0 {
			fmt.Printf("  warn  %-20s %s\n", name, strings.TrimSpace(outcome.Reason))
			return
		}
		fmt.Printf("  warn  %-20s %s; %s\n", name, strings.Join(outcome.Paths, ", "), strings.TrimSpace(outcome.Reason))
	default:
		if len(outcome.Paths) == 0 {
			fmt.Printf("  ok    %-20s\n", name)
			return
		}
		fmt.Printf("  ok    %-20s %s\n", name, strings.Join(outcome.Paths, ", "))
	}
}

// installDisplayName keeps installer output ASCII while leaving product
// descriptors (which the console renders) untouched.
func installDisplayName(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(name, "（国内版）", " (China)"))
}
