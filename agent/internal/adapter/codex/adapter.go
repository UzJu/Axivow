// Package codex 是 OpenAI Codex 的产品 adapter。它负责只读资产发现、能力报告，
// 以及在 $CODEX_HOME/hooks.json 中增量安装/卸载带 `--managed-by axivow` 标记的
// command hook（不写入 trusted_hash，也不改写用户条目）。不读取
// auth.json/sessions/history。
package codex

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
)

const (
	productID      = "codex"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// versionPattern extracts a semver-ish version from `codex --version`.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          productID,
		DisplayName: "Codex",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     adapterVersion,
	}
}

// CodexHome returns the Codex configuration directory for a user home. When
// home is the current user's home, CODEX_HOME is honored because Codex itself
// uses it; this is third-party environment observation, not Axivow config.
func CodexHome(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
			return env
		}
	}
	return filepath.Join(home, ".codex")
}

// ConfigPath returns the Codex config.toml path for a user home.
func ConfigPath(home string) string {
	return filepath.Join(CodexHome(home), "config.toml")
}

// HooksPath returns the user-level hooks.json path for a user home. It is the
// only Codex configuration file Axivow installs into.
func HooksPath(home string) string {
	return filepath.Join(CodexHome(home), "hooks.json")
}

// RequirementsPaths returns the managed-policy files that can disable hooks for
// this OS, highest precedence first. A file that does not exist is skipped.
func RequirementsPaths() []string {
	if goruntime.GOOS == "windows" {
		// Codex reads %ProgramData%; reading the OS variable is platform path
		// resolution, not Axivow configuration.
		programData := strings.TrimSpace(os.Getenv("ProgramData"))
		if programData == "" {
			programData = `C:\ProgramData`
		}
		return []string{filepath.Join(programData, "OpenAI", "Codex", "requirements.toml")}
	}
	return []string{
		"/etc/codex/requirements.toml",
		"/etc/codex/managed_config.toml",
	}
}

// CodexInstanceID is a stable identifier for the Codex installation in the
// given user home. It never merges with Claude Code or Axivow installation IDs.
func CodexInstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "|codex"))
	return "codex-" + hex.EncodeToString(sum[:8])
}

// DetectVersion probes the installed Codex CLI version for a user home with a
// short timeout. A missing binary or timeout returns ("", reason) rather than a
// guessed value.
func DetectVersion(home string) (string, string) {
	path, reason := resolveCodexBinary(home)
	if path == "" {
		return "", reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", "无法执行 codex --version（未安装或不在 PATH）"
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	if line == "" {
		return "", "codex --version 输出为空"
	}
	return "", "codex --version 输出中没有版本号"
}

// resolveCodexBinary mirrors discovery's per-home resolution so a machine
// service running as root can still find a user-local Codex install.
func resolveCodexBinary(home string) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if path, err := exec.LookPath("codex"); err == nil && path != "" {
		return path, ""
	}
	candidates := []string{
		filepath.Join(home, ".local", "bin", "codex"),
		filepath.Join(home, ".npm-global", "bin", "codex"),
		filepath.Join(home, ".bun", "bin", "codex"),
		filepath.Join(home, ".codex", "bin", "codex"),
		"/opt/homebrew/bin/codex",
		"/usr/local/bin/codex",
		"/usr/bin/codex",
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, ""
		}
	}
	return "", "未在 PATH 或用户目录中发现 Codex CLI"
}

// Capabilities reports the honest state of this adapter for a user home: asset
// discovery is implemented; the Codex hook runtime is not integrated.
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion(home)
	state := adapter.CapabilitySupported
	if version == "" {
		state = adapter.CapabilityUnknown
	}
	return []adapter.Capability{
		{
			Name:           "codex.version",
			State:          state,
			Reason:         versionReason,
			ProductVersion: version,
			Surface:        "cli",
		},
		{
			Name:    "discovery:assets",
			State:   adapter.CapabilitySupported,
			Surface: "cli",
			Reason:  "只读发现 install、config.toml（MCP/模型端点/plugins/hooks）、Skills、AGENTS.md 与 legacy prompts",
			Actions: []string{"observe"},
		},
		{
			Name:    "hook:runtime",
			State:   adapter.CapabilityUnsupported,
			Surface: "cli",
			Reason:  "首期未接入 Codex hooks 运行时；不接收也不阻断 Codex 事件",
		},
		{
			Name:    "hook:install",
			State:   adapter.CapabilityUnsupported,
			Surface: "cli",
			Reason:  "不会修改 Codex hooks.json 或 config.toml",
		},
	}
}
