// Package codex 是 OpenAI Codex 的产品 adapter。它负责只读资产发现、能力报告，
// 以及在 $CODEX_HOME/hooks.json（用户级）或 /etc/codex/hooks.json（系统托管）
// 中增量安装/卸载带 `--managed-by axivow` 标记的 command hook（不写入
// trusted_hash，也不改写用户条目）。不读取 auth.json/sessions/history。
package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/discovery/packagejson"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	productID      = "codex"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64

	// ScopeUser 安装用户级 $CODEX_HOME/hooks.json，需要用户在 TUI 中信任一次。
	ScopeUser = "user"
	// ScopeSystem 由 root 机器服务安装 /etc/codex/hooks.json，Codex 视为
	// managed，无需用户信任。两种 scope 互斥，避免每个事件执行两次。
	ScopeSystem = "system"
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
	if version, _, _ := packagejson.VersionFromBinary(path, "@openai/codex"); version != "" {
		return version, ""
	}
	if data, err := fsread.ReadFileLimit(filepath.Join(filepath.Dir(path), "codex-package.json"), 64<<10); err == nil {
		var pkg struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			if version := agentruntime.VersionText(pkg.Version); version != "" {
				return version, ""
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := execpaths.VersionCommand(ctx, path, goruntime.GOOS).Output()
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

// BinaryAvailable reports whether the Codex CLI resolves for this user home
// without executing it. The helper's periodic ensure uses it as a cheap
// pre-install check so a matching hooks.json does not require spawning
// `codex --version` on every cycle.
func BinaryAvailable(home string) bool {
	path, _ := resolveCodexBinary(home)
	return path != ""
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
	dirs := append(execpaths.BinDirs(home, goruntime.GOOS), filepath.Join(home, ".codex", "bin"))
	if goruntime.GOOS == "windows" {
		dirs = append(dirs, execpaths.RegistryBinDirs(home)...)
	}
	for _, dir := range dirs {
		candidates = append(candidates, execpaths.Candidates(dir, "codex", goruntime.GOOS)...)
	}
	for _, root := range []string{".vscode", ".vscode-insiders", ".vscode-oss", ".cursor", ".windsurf", ".antigravity"} {
		if matches, err := filepath.Glob(filepath.Join(home, root, "extensions", "openai.chatgpt-*", "bin", "*", "codex*")); err == nil {
			sort.Strings(matches)
			for _, match := range matches {
				base := strings.ToLower(filepath.Base(match))
				if base == "codex.exe" || base == "codex" {
					candidates = append(candidates, match)
				}
			}
		}
	}
	for _, candidate := range candidates {
		if execpaths.IsExecutable(candidate, goruntime.GOOS) {
			return candidate, ""
		}
	}
	return "", "未在 PATH 或用户目录中发现 Codex CLI"
}

// Capabilities 已移至 capabilities.go：按版本、托管策略、信任与完整性逐事件
// 上报能力，避免 adapter.go 承担能力表职责。
