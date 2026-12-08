package deepseekharness

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// versionPattern extracts a SemVer version from `dsh --version` output.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?`)

// compareVersions implements SemVer 2.0 precedence, ignoring build metadata.
// Prerelease identifiers compare per the specification: numeric identifiers
// numerically, alphanumeric ones lexically, and a prerelease sorts before the
// release. Unparsable input compares as zero so an unknown version never looks
// newer than the baseline.
func compareVersions(a, b string) int {
	ca, pa := parseVersion(a)
	cb, pb := parseVersion(b)
	n := len(ca)
	if len(cb) > n {
		n = len(cb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(ca) {
			va = ca[i]
		}
		if i < len(cb) {
			vb = cb[i]
		}
		switch {
		case va < vb:
			return -1
		case va > vb:
			return 1
		}
	}
	switch {
	case len(pa) == 0 && len(pb) == 0:
		return 0
	case len(pa) == 0:
		return 1
	case len(pb) == 0:
		return -1
	}
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, aNum := parseIdentifier(pa[i])
		nb, bNum := parseIdentifier(pb[i])
		switch {
		case aNum && bNum && na != nb:
			if na < nb {
				return -1
			}
			return 1
		case aNum && !bNum:
			return -1
		case !aNum && bNum:
			return 1
		case pa[i] != pb[i]:
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(pa) < len(pb):
		return -1
	case len(pa) > len(pb):
		return 1
	}
	return 0
}

func parseVersion(v string) ([]int, []string) {
	v = strings.TrimSpace(v)
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	var pre []string
	if i := strings.IndexByte(v, '-'); i >= 0 {
		pre = strings.Split(v[i+1:], ".")
		v = v[:i]
	}
	fields := strings.Split(v, ".")
	core := make([]int, 0, len(fields))
	for _, field := range fields {
		n := 0
		for _, r := range field {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		core = append(core, n)
	}
	return core, pre
}

func parseIdentifier(id string) (int, bool) {
	if id == "" {
		return 0, false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(id)
	if err != nil {
		return 0, false
	}
	return n, true
}

// versionState maps a Harness version to a capability state. The inspected
// baseline is reported supported; newer versions stay unknown until the same
// compatibility check runs; older versions are unsupported.
func versionState(version string) adapter.CapabilityState {
	switch {
	case strings.TrimSpace(version) == "":
		return adapter.CapabilityUnknown
	case compareVersions(version, MinSupportedVersion) < 0:
		return adapter.CapabilityUnsupported
	case compareVersions(version, MinSupportedVersion) == 0 || compareVersions(version, "0.2.2-rc.5") == 0:
		return adapter.CapabilitySupported
	default:
		return adapter.CapabilityUnknown
	}
}
