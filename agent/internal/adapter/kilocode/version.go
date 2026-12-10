package kilocode

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
)

const (
	// MinSupportedVersion 是契约支持的最低 Kilo 版本。低于该版本或无法探测时
	// 报告 unsupported/unknown，不猜测兼容性。
	MinSupportedVersion = "7.8.0"
	// DenyVerifiedVersion 完成了真实客户端 sentinel deny 对照（2026-12-08，
	// Linux VM：write 工具被拒绝，目标文件未写入）。只有该精确版本可声明
	// hook:tool.execute.before 阻断已生效。
	DenyVerifiedVersion = "7.8.40"
	versionTimeout      = 3 * time.Second
	versionMaxLen       = 64
)

// versionPattern extracts the first semver-ish version from `kilo --version`.
// Only the first match is used: if the output contains several versions (for
// example a bundled plugin version before the CLI version), the reported version
// may be higher than the real CLI version. A passed floor check is therefore not
// a proof of compatibility for unusual output formats.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// versionCore matches the numeric major.minor.patch prefix used for the floor
// comparison; pre-release/build suffixes do not lower the floor.
var versionCore = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)`)

// DetectVersion probes the installed Kilo CLI version. The configured
// binary_path is tried first, then `kilo` and `kilocode` from PATH. Every
// attempt is bounded by a 3 second timeout. A missing binary, timeout or
// unparsable output returns ("", reason) rather than a guessed version.
func DetectVersion(binaryPath string) (string, string) {
	candidates, reasons := resolveKiloBinaries(binaryPath)
	if len(candidates) == 0 {
		if len(reasons) > 0 {
			return "", strings.Join(reasons, "；")
		}
		return "", "未找到 kilo/kilocode 可执行文件（PATH 或 integrations.kilocode.binary_path）"
	}
	for _, path := range candidates {
		ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
		version, reason := detectVersionFrom(ctx, path)
		cancel()
		if version != "" {
			return version, ""
		}
		if reason != "" {
			reasons = append(reasons, reason)
		}
	}
	return "", strings.Join(reasons, "；")
}

// DetectVersionAt probes exactly one already resolved binary path. Discovery
// uses it after resolving the install location so the reported version always
// comes from the same binary the install asset names, never from a second PATH
// lookup that could pick a different executable.
func DetectVersionAt(path string) (string, string) {
	if strings.TrimSpace(path) == "" {
		return "", "未提供 kilo/kilocode 可执行文件路径"
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	return detectVersionFrom(ctx, path)
}

// resolveKiloBinaries returns the binaries to probe in order. The configured
// override is used even when it is not executable so the caller sees why it
// failed; PATH lookups follow.
func resolveKiloBinaries(binaryPath string) ([]string, []string) {
	var paths []string
	var reasons []string
	seen := map[string]bool{}
	add := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		paths = append(paths, path)
	}
	add(binaryPath)
	for _, name := range []string{"kilo", "kilocode"} {
		path, err := exec.LookPath(name)
		if err != nil || path == "" {
			reasons = append(reasons, "未在 PATH 中找到 "+name)
			continue
		}
		add(path)
	}
	return paths, reasons
}

// detectVersionFrom runs one binary with --version and parses its output.
func detectVersionFrom(ctx context.Context, path string) (string, string) {
	name := filepath.Base(path)
	out, err := execpaths.VersionCommand(ctx, path, runtime.GOOS).Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", "执行 " + name + " --version 超时"
		}
		return "", "无法执行 " + name + " --version（未安装或不可执行）"
	}
	return parseVersionOutput(out)
}

// parseVersionOutput extracts the first version from --version output and keeps
// at most 64 characters. Output is never copied into the reason so a stray
// credential in the CLI output cannot leak into logs or capability reports.
func parseVersionOutput(out []byte) (string, string) {
	if match := versionPattern.FindString(string(out)); match != "" {
		if len(match) > versionMaxLen {
			match = match[:versionMaxLen]
		}
		return match, ""
	}
	if strings.TrimSpace(string(out)) == "" {
		return "", "--version 输出为空"
	}
	return "", "--version 输出中没有版本号"
}

// SupportsVersion reports whether version meets the Kilo 7.8.0 floor. Unknown
// or malformed versions never pass.
func SupportsVersion(version string) bool {
	return versionAtLeast(version, MinSupportedVersion)
}

// versionAtLeast compares the numeric major.minor.patch of two versions.
func versionAtLeast(version, floor string) bool {
	versionMajor, versionMinor, versionPatch, ok := splitVersion(version)
	if !ok {
		return false
	}
	floorMajor, floorMinor, floorPatch, ok := splitVersion(floor)
	if !ok {
		return false
	}
	switch {
	case versionMajor != floorMajor:
		return versionMajor > floorMajor
	case versionMinor != floorMinor:
		return versionMinor > floorMinor
	default:
		return versionPatch >= floorPatch
	}
}

// splitVersion parses major.minor.patch from a version string, ignoring an
// optional leading v and any pre-release/build suffix.
func splitVersion(version string) (int, int, int, bool) {
	version = strings.TrimSpace(version)
	version = strings.TrimPrefix(version, "v")
	match := versionCore.FindStringSubmatch(version)
	if match == nil {
		return 0, 0, 0, false
	}
	major, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, 0, 0, false
	}
	minor, err := strconv.Atoi(match[2])
	if err != nil {
		return 0, 0, 0, false
	}
	patch, err := strconv.Atoi(match[3])
	if err != nil {
		return 0, 0, 0, false
	}
	return major, minor, patch, true
}
