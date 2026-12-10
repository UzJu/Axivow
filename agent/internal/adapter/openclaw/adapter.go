// Package openclaw 是 OpenClaw 产品 adapter。OpenClaw 没有 Claude Code 式的
// 外部进程 hook；阻断只能由 Gateway 进程内的 TypeScript 桥接插件完成。本包
// 负责版本/路径解析、资产发现、事件标准化、策略判定与安装状态；插件只做
// 事件转发与决策回传。
package openclaw

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
)

const (
	productID      = "openclaw"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
	// MinSupportedVersion 是当前完成完整兼容验证的 OpenClaw 版本。高于该版本
	// 允许安装，但能力保持 unknown，直到跑完同一套兼容检查。
	MinSupportedVersion = "2026.10.9"
	// DenyVerifiedVersion 在完整兼容检查之外完成了真实客户端 sentinel deny 对照
	// （2026-12-08，Linux VM：受保护文件未写入，并记录 AxivowPolicyDecision）。
	DenyVerifiedVersion = "2026.12.5"
	// LegacySupportedVersion 是完成旧版回退兼容验证的基线（2026.4.x）。该版本的
	// 观察采集已实机验证，但没有 before_agent_run、也不需要
	// allowConversationAccess；能力按“旧版兼容”降级上报，不声称阻断。
	LegacySupportedVersion = "2026.4.15"
)

// versionPattern extracts a CalVer version from `openclaw --version`
// (for example "OpenClaw 2026.10.9 (8b18b55)").
var versionPattern = regexp.MustCompile(`\d{4}\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          productID,
		DisplayName: "OpenClaw",
		Lifecycle:   adapter.LifecycleScaffold,
		Version:     adapterVersion,
	}
}

// OpenClawHome resolves the OpenClaw state directory for a user home. When home
// is the current user's home, OPENCLAW_STATE_DIR is honored because OpenClaw
// itself uses it; this is third-party environment observation, not Axivow config.
func OpenClawHome(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if env := strings.TrimSpace(os.Getenv("OPENCLAW_STATE_DIR")); env != "" {
			return env
		}
	}
	return filepath.Join(home, ".openclaw")
}

// ConfigPath returns the OpenClaw JSON5 configuration path. OPENCLAW_CONFIG_PATH
// overrides the default file for the current user, matching OpenClaw's own
// configuration contract; it never supplies Axivow settings.
func ConfigPath(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if env := strings.TrimSpace(os.Getenv("OPENCLAW_CONFIG_PATH")); env != "" {
			return env
		}
	}
	return filepath.Join(OpenClawHome(home), "openclaw.json")
}

// WorkspacePath returns the default agent workspace for a user home.
func WorkspacePath(home string) string {
	return filepath.Join(OpenClawHome(home), "workspace")
}

// InstanceID is a stable identifier for the OpenClaw installation in the given
// user home. It never merges with other products or other homes.
func InstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "|openclaw"))
	return "openclaw-" + hex.EncodeToString(sum[:8])
}

// ResolveBinary returns the OpenClaw CLI path for a user home and a reason when
// it cannot be found.
func ResolveBinary(home string) (string, string) {
	return resolveOpenClawBinary(home)
}

// DetectVersion probes the installed OpenClaw version with a short timeout.
// A missing binary, timeout or unparsable output returns ("", reason) rather
// than a guessed value.
func DetectVersion(home string) (string, string) {
	path, reason := resolveOpenClawBinary(home)
	if path == "" {
		return "", reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := execpaths.VersionCommand(ctx, path, goruntime.GOOS).Output()
	if err != nil {
		return "", "无法执行 openclaw --version（未安装或不在 PATH）"
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	if line == "" {
		return "", "openclaw --version 输出为空"
	}
	return "", "openclaw --version 输出中没有版本号"
}

// resolveOpenClawBinary mirrors the per-home resolution used by other adapters
// so a machine service running as root can still find a user-local install.
func resolveOpenClawBinary(home string) (string, string) {
	return resolveOpenClawBinaryForOS(home, goruntime.GOOS)
}

// resolveOpenClawBinaryForOS 是 resolveOpenClawBinary 的可注入 goos 版本，测试
// 用合成目录覆盖 Windows 安装，不读取宿主机真实安装。
func resolveOpenClawBinaryForOS(home, goos string) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if path, err := exec.LookPath("openclaw"); err == nil && path != "" {
		return path, ""
	}
	for _, dir := range execpaths.BinDirs(home, goos) {
		for _, candidate := range execpaths.Candidates(dir, "openclaw", goos) {
			if execpaths.IsExecutable(candidate, goos) {
				return candidate, ""
			}
		}
	}
	return "", "未在 PATH 或用户目录中发现 OpenClaw CLI"
}

// versionState maps an OpenClaw version to a capability state. The verified
// full baseline and the verified legacy (2026.4.x) baseline are supported;
// versions between them are untested and stay unknown; versions below the
// legacy baseline or above the full baseline are never silently supported.
func versionState(version string) adapter.CapabilityState {
	switch {
	case version == "":
		return adapter.CapabilityUnknown
	case compareVersions(version, LegacySupportedVersion) < 0:
		return adapter.CapabilityUnsupported
	case compareVersions(version, LegacySupportedVersion) == 0:
		return adapter.CapabilitySupported
	case compareVersions(version, MinSupportedVersion) == 0:
		return adapter.CapabilitySupported
	case compareVersions(version, DenyVerifiedVersion) == 0:
		return adapter.CapabilitySupported
	case compareVersions(version, MinSupportedVersion) < 0:
		return adapter.CapabilityUnknown
	default:
		return adapter.CapabilityUnknown
	}
}

// compareVersions compares dotted numeric versions, ignoring any pre-release or
// build suffix. Missing components are treated as zero.
func compareVersions(a, b string) int {
	pa := numericParts(a)
	pb := numericParts(b)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var va, vb int
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		switch {
		case va < vb:
			return -1
		case va > vb:
			return 1
		}
	}
	return 0
}

func numericParts(version string) []int {
	core := version
	if i := strings.IndexAny(core, "-+"); i >= 0 {
		core = core[:i]
	}
	var out []int
	for _, field := range strings.Split(core, ".") {
		n := 0
		for _, r := range field {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}
