package qoder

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
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// versionPattern extracts a semver-ish version from `<command> --version`.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// Adapter 是一个 Qoder CLI 变体的产品描述入口。
type Adapter struct {
	Variant Variant
}

// New 返回指定变体的 adapter。
func New(v Variant) *Adapter { return &Adapter{Variant: v} }

func (a *Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          a.Variant.ProductID,
		DisplayName: a.Variant.DisplayName,
		Lifecycle:   adapter.LifecyclePreview,
		Version:     adapterVersion,
	}
}

// ConfigDir resolves the Qoder configuration directory for one user home.
// explicit (YAML) wins; the product's own environment variable is honored only
// for the current user's home because Qoder itself uses it; otherwise the
// per-variant default directory under home applies.
func ConfigDir(home, explicit string, v Variant) string {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return filepath.Clean(explicit)
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		if env := strings.TrimSpace(os.Getenv(v.ConfigEnv)); env != "" {
			return filepath.Clean(env)
		}
	}
	return filepath.Join(home, v.ConfigDirName)
}

// SettingsPath returns the Qoder settings.json path inside a config directory.
func SettingsPath(configDir string) string {
	return filepath.Join(configDir, "settings.json")
}

// StatePath returns the Axivow-owned integration state file for this variant.
func StatePath(configDir string) string {
	return filepath.Join(configDir, "qoder-integration.json")
}

// InstanceID is a stable identifier for one variant installation in a user
// home. It never merges with the other Qoder variant or another product.
func InstanceID(home string, v Variant) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "|" + v.id()))
	return v.id() + "-" + hex.EncodeToString(sum[:8])
}

// DetectVersion probes one variant's CLI version with a short timeout. A
// missing binary or unparseable output returns ("", reason) rather than a
// guessed value.
func DetectVersion(home string, v Variant) (string, string) {
	path, reason := resolveBinary(home, v)
	return versionFromPath(path, reason, v)
}

// DetectVersionForHome is DetectVersion for an explicit user home. Other
// users' homes are not probed through the daemon's PATH.
func DetectVersionForHome(home string, v Variant) (string, string) {
	path, reason := BinaryPathForHome(home, v)
	return versionFromPath(path, reason, v)
}

// VersionFromPath 探测一个已解析的变体 CLI 路径。发现层已经在候选目录中找到
// 可执行文件时使用它，避免再次按 PATH/默认目录解析而丢失已解析路径。
func VersionFromPath(path string, v Variant) (string, string) {
	if strings.TrimSpace(path) == "" {
		return "", "未提供 " + v.id() + " CLI 路径"
	}
	return versionFromPath(path, "", v)
}

func versionFromPath(path, reason string, v Variant) (string, string) {
	return versionFromPathForOS(path, reason, v, goruntime.GOOS)
}

func versionFromPathForOS(path, reason string, v Variant, goos string) (string, string) {
	if path == "" {
		if reason == "" {
			reason = "未提供 " + v.id() + " CLI 路径"
		}
		return "", reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	out, err := versionCommand(ctx, path, goos).Output()
	if err != nil {
		return "", "无法执行 " + v.id() + " --version（未安装或不在 PATH）"
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if r := []rune(line); len(r) > versionMaxLen {
		line = string(r[:versionMaxLen])
	}
	if line == "" {
		return "", v.id() + " --version 输出为空"
	}
	return "", v.id() + " --version 输出中没有版本号"
}

// versionCommand 返回运行 `<cli> --version` 的命令。Windows 上 npm 全局安装
// 只提供 .cmd/.bat shim，直接 exec 会失败，必须经命令解释器执行。
func versionCommand(ctx context.Context, path, goos string) *exec.Cmd {
	if goos == "windows" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".cmd", ".bat":
			shell := os.Getenv("ComSpec")
			if strings.TrimSpace(shell) == "" {
				shell = "cmd.exe"
			}
			return exec.CommandContext(ctx, shell, "/c", path, "--version")
		}
	}
	return exec.CommandContext(ctx, path, "--version")
}

// BinaryPathForHome resolves one variant's CLI path for a user home. It is
// exported for discovery, which must report the same per-user install a machine
// service would execute.
func BinaryPathForHome(home string, v Variant) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if current, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Clean(current) {
		return resolveBinary(home, v)
	}
	// 其他用户的 home：不使用服务账户的 PATH，只查该用户目录与系统目录。
	return resolveInHome(home, v)
}

// BinaryPath is BinaryPathForHome for the current user's home.
func BinaryPath(home string, v Variant) (string, string) {
	return resolveBinary(home, v)
}

// resolveBinary finds one variant's CLI. A machine service running as root
// must also find a user-local install, so PATH resolution is followed by the
// usual per-user and system locations for each command name.
func resolveBinary(home string, v Variant) (string, string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	for _, name := range v.Commands {
		if path, err := exec.LookPath(name); err == nil && path != "" {
			return path, ""
		}
	}
	return resolveInHome(home, v)
}

// resolveInHome searches per-user and machine-wide install locations without
// consulting the current process PATH.
func resolveInHome(home string, v Variant) (string, string) {
	return resolveInHomeForOS(home, v, goruntime.GOOS)
}

func resolveInHomeForOS(home string, v Variant, goos string) (string, string) {
	// 产品专有的 <configDir>/entry 目录优先于共享的用户级/系统级 bin 目录。
	dirs := append([]string{filepath.Join(home, v.ConfigDirName, "entry")}, execpaths.BinDirs(home, goos)...)
	dirs = append(dirs, qoderBinDirs(home, goos)...)
	for _, dir := range dirs {
		for _, name := range v.Commands {
			for _, candidate := range execpaths.Candidates(dir, name, goos) {
				// Windows 的可执行文件没有 Unix 执行位；按扩展名与文件存在判定。
				if execpaths.IsExecutable(candidate, goos) {
					return candidate, ""
				}
			}
		}
	}
	return "", "未在 PATH 或用户目录中发现 " + v.id() + " CLI"
}

// qoderBinDirs 列出 Qoder 自己的安装位置；这些目录不属于共享 bin 目录列表。
func qoderBinDirs(home, goos string) []string {
	if goos != "windows" {
		return nil
	}
	return []string{
		filepath.Join(home, "AppData", "Local", "Programs", "qoder"),
		`C:\Program Files\Qoder`,
	}
}
