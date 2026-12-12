package inventory

import (
	"net/url"
	"regexp"
	"strings"
)

// EffectiveTransport preserves an explicit transport. With a single concrete
// target it can recover stdio or HTTP for older configuration observations.
func (c MCPServerConfiguration) EffectiveTransport() string {
	declared := normalizeMCPTransport(c.Transport)
	if declared != "" && declared != "unknown" {
		return declared
	}
	command, endpoint := strings.TrimSpace(c.Command), strings.TrimSpace(c.Endpoint)
	if command != "" && endpoint == "" {
		return "stdio"
	}
	if command == "" && endpoint != "" {
		if u, err := url.Parse(endpoint); err == nil && u.Hostname() != "" &&
			(strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
			return "http"
		}
	}
	return declared
}

func normalizeMCPTransport(value string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(value)), "_", "-")
}

var (
	npmPackageSpec = regexp.MustCompile(`^(?:@[A-Za-z0-9][A-Za-z0-9._-]*/)?[A-Za-z0-9][A-Za-z0-9._-]*(?:@[A-Za-z0-9.*+~^<>=| -]+)?$`)
	uvPackageSpec  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(?:\[[A-Za-z0-9._,-]+\])?(?:(?:[<>=!~]+|@)[A-Za-z0-9.*+!,=<>@ -]+)?$`)
	npmPin         = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
	uvPin          = regexp.MustCompile(`(?i)^v?(?:[0-9]+!)?[0-9]+(?:\.[0-9]+)*(?:(?:[-_.]?(?:a|b|rc|alpha|beta|pre|preview|c))[-_.]?[0-9]*)?(?:(?:[-_.]?(?:post|rev|r))[-_.]?[0-9]*|-[0-9]+)?(?:[-_.]?dev[-_.]?[0-9]*)?(?:\+[a-z0-9]+(?:[-_.][a-z0-9]+)*)?$`)
)

// inspectRunner returns the runner and a recognized package requirement. An
// empty requirement leaves pinning unknown. Args from the configuration are
// already tokenized. The command-only form supports older observation rows.
func inspectRunner(target string, args []string) (runner, spec string, pinned bool) {
	runner, args = runnerCommand(target, args)
	switch runner {
	case "npx", "bunx", "uvx":
	default:
		return "", "", false
	}
	var explicit []string
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		option, value, assigned := strings.Cut(arg, "=")
		switch {
		case arg == "--" && len(explicit) == 0 && i+1 < len(args):
			explicit = append(explicit, args[i+1])
		case arg == "--":
		case runner == "uvx" && option == "--from", runner != "uvx" && (option == "--package" || option == "-p"):
			if !assigned && i+1 < len(args) {
				i++
				value = args[i]
			}
			explicit = append(explicit, value)
			continue
		case arg == "--yes" || arg == "-y" || arg == "--quiet" || arg == "-q" || arg == "--verbose" || arg == "--offline" || arg == "--bun":
			continue
		case strings.HasPrefix(arg, "-"):
			return runner, "", false
		case len(explicit) == 0:
			explicit = append(explicit, arg)
		}
		break
	}
	unknown := false
	for _, requirement := range explicit {
		requirement = strings.Trim(strings.TrimSpace(requirement), `"'`)
		known, pinned := packagePin(runner, requirement)
		if !known {
			unknown = true
			continue
		}
		if !pinned {
			return runner, requirement, false
		}
		if spec == "" {
			spec = requirement
		}
	}
	if unknown {
		return runner, "", false
	}
	return runner, spec, spec != ""
}

func runnerCommand(target string, args []string) (string, []string) {
	if args != nil {
		return executableBase(strings.TrimSpace(target)), args
	}
	fields := strings.Fields(target)
	for i, field := range fields {
		if env, _, ok := strings.Cut(field, "="); ok && env != "" && strings.Trim(env, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_") == "" {
			continue
		}
		return executableBase(field), fields[i+1:]
	}
	return "", nil
}

func executableBase(value string) string {
	value = strings.Trim(value, `"'`)
	if index := strings.LastIndexAny(value, `/\`); index >= 0 {
		value = value[index+1:]
	}
	value = strings.ToLower(value)
	for _, extension := range []string{".cmd", ".exe", ".bat", ".ps1"} {
		value = strings.TrimSuffix(value, extension)
	}
	return value
}

func packagePin(runner, spec string) (known, pinned bool) {
	if runner == "uvx" {
		if !uvPackageSpec.MatchString(spec) {
			return false, false
		}
		if _, version, ok := strings.Cut(spec, "=="); ok {
			return true, uvPin.MatchString(strings.TrimSpace(version))
		}
		_, version, _ := strings.Cut(spec, "@")
		return true, uvPin.MatchString(strings.TrimSpace(version))
	}
	if !npmPackageSpec.MatchString(spec) {
		return false, false
	}
	index := strings.LastIndex(spec, "@")
	return true, index > 0 && npmPin.MatchString(strings.TrimSpace(spec[index+1:]))
}
