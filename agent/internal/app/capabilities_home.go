package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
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

// capabilityHomes returns every real user home that capability probing should
// cover. A machine service runs as root/SYSTEM, so reporting only the first
// user home would present one user's integration as the whole endpoint's
// capability; a multi-user install must not report supported while another
// detected user has no integration. Homes come from the same discoveryHomes
// enumeration as asset discovery, filtered to real user homes and deduplicated
// in enumeration order. When none qualify, the single preferred capabilityHome
// is used so the "not installed" report still has a home to probe.
func (a *App) capabilityHomes() []string {
	seen := make(map[string]bool)
	var homes []string
	for _, home := range a.discoveryHomes() {
		if home == "" || seen[home] || !isScannableHomeDir(home) {
			continue
		}
		seen[home] = true
		homes = append(homes, home)
	}
	if len(homes) == 0 {
		if home := a.capabilityHome(); home != "" {
			homes = append(homes, home)
		}
	}
	return homes
}

// preferredCapabilityHome returns the user home to report capabilities for.
// own is the daemon account's home; globHomes are matches of the effective
// user_homes_glob in glob order. isScannableHomeDir skips Windows pseudo
// profiles, macOS/BSD system accounts, Shared/Guest and non-directories, and a
// real user home other than the daemon's own is preferred.
func preferredCapabilityHome(own string, globHomes []string) string {
	fallback := ""
	for _, home := range globHomes {
		if !isScannableHomeDir(home) {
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

// isPseudoUserHome reports directory names that never identify a real user
// home: Windows pseudo profiles (Public, Default, Default User, All Users) and
// macOS/BSD system accounts, which use a leading underscore (_mbsetupuser,
// _spotlight, ...). It is shared by home scanning and capability probing so the
// two never drift.
func isPseudoUserHome(base string) bool {
	switch {
	case base == "":
		return true
	case !utf8.ValidString(base) || strings.ContainsRune(base, '\ufffd'):
		return true
	case strings.HasPrefix(base, "_"):
		return true
	case strings.EqualFold(base, "Public"),
		strings.EqualFold(base, "Default"),
		strings.EqualFold(base, "Default User"),
		strings.EqualFold(base, "All Users"),
		strings.EqualFold(base, "Administrator"),
		strings.EqualFold(base, "AppData"),
		strings.EqualFold(base, "GLCache"),
		strings.EqualFold(base, "WDAGUtilityAccount"),
		strings.EqualFold(base, "DefaultAppPool"),
		strings.HasPrefix(strings.ToLower(base), "defaultuser"):
		return true
	default:
		return false
	}
}
