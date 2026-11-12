package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// capabilityHome picks a real user home for capability probing. The daemon
// runs as root/LocalSystem; os.UserHomeDir() would probe /var/root or the
// system profile and report installed Hooks/Mods as unknown even when the
// user integration exists. The candidate homes come from the same effective
// user_homes_glob as discovery, so both cover the same users.
func (a *App) capabilityHome() string {
	own, _ := os.UserHomeDir()
	var globHomes []string
	if glob := a.config.Discovery.EffectiveUserHomesGlob(runtime.GOOS); glob != "" {
		globHomes, _ = filepath.Glob(glob)
	}
	if home := preferredCapabilityHome(own, globHomes); home != "" {
		return home
	}
	if homes := a.discoveryHomes(); len(homes) > 0 {
		return homes[0]
	}
	return own
}

// preferredCapabilityHome returns the user home to report capabilities for.
// own is the daemon account's home; globHomes are discovery.user_homes_glob
// matches in glob order. Windows pseudo profiles are skipped, and a real user
// home other than the daemon's own is preferred.
func preferredCapabilityHome(own string, globHomes []string) string {
	fallback := ""
	for _, home := range globHomes {
		base := filepath.Base(filepath.Clean(home))
		if !isScannableHomeDir(home) || isPseudoUserHome(base) {
			continue
		}
		if fallback == "" {
			fallback = home
		}
		if own == "" || filepath.Clean(home) != filepath.Clean(own) {
			return home
		}
	}
	return fallback
}

// isPseudoUserHome reports names under a users root that are not real user
// profiles (Windows creates Public and Default; some installs add the others).
// macOS/BSD system accounts use a leading underscore (_mbsetupuser,
// _spotlight, ...), so the default /Users/* enumeration must not treat them as
// the user to probe.
func isPseudoUserHome(base string) bool {
	switch {
	case base == "":
		return true
	case strings.HasPrefix(base, "_"):
		return true
	case strings.EqualFold(base, "Public"),
		strings.EqualFold(base, "Default"),
		strings.EqualFold(base, "Default User"),
		strings.EqualFold(base, "All Users"):
		return true
	default:
		return false
	}
}
