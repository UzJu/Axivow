package antigravity

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func userCLIPaths(home string) []execpaths.DesktopCandidate {
	paths := []execpaths.DesktopCandidate{{Path: filepath.Join(home, ".local", "bin", "agy")}}
	if runtime.GOOS == "windows" {
		paths = []execpaths.DesktopCandidate{{Path: filepath.Join(home, "AppData", "Local", "agy", "bin", "agy.exe")}}
		if current, err := os.UserHomeDir(); err == nil && samePath(home, current) && localPath(os.Getenv("LOCALAPPDATA")) {
			paths = append(paths, execpaths.DesktopCandidate{Path: filepath.Join(os.Getenv("LOCALAPPDATA"), "agy", "bin", "agy.exe")})
		}
	}
	return paths
}

func cliPaths(home string) []execpaths.DesktopCandidate {
	paths := userCLIPaths(home)
	if runtime.GOOS != "windows" {
		paths = append(paths, execpaths.DesktopCandidate{Path: "/usr/local/bin/agy"})
	}
	if runtime.GOOS == "darwin" {
		// The antigravity-cli Homebrew cask installs agy outside ~/.local/bin.
		paths = append(paths, execpaths.DesktopCandidate{Path: "/opt/homebrew/bin/agy"})
	}
	if current, err := os.UserHomeDir(); err == nil && samePath(home, current) {
		if path, err := exec.LookPath("agy"); err == nil {
			paths = append(paths, execpaths.DesktopCandidate{Path: path})
		}
	}
	return paths
}

func desktopPaths(home string) []execpaths.DesktopCandidate {
	return desktopPathsFor(runtime.GOOS, home)
}

// desktopPathsFor keeps per-OS candidate construction testable. Antigravity 2.x
// split the product into the Hub bundle ("Antigravity.app") and the IDE bundle
// ("Antigravity IDE.app"); both are desktop installations.
func desktopPathsFor(goos, home string) []execpaths.DesktopCandidate {
	switch goos {
	case "windows":
		return windowsDesktopPaths(home, execpaths.RegistryDesktop)
	case "darwin":
		return darwinDesktopPaths(home)
	default:
		return linuxDesktopPaths(home)
	}
}

func darwinDesktopPaths(home string) []execpaths.DesktopCandidate {
	var out []execpaths.DesktopCandidate
	for _, root := range []string{"/Applications", filepath.Join(home, "Applications")} {
		for _, bundle := range []string{"Antigravity.app", "Antigravity IDE.app"} {
			dir := filepath.Join(root, bundle, "Contents", "MacOS")
			for _, exe := range bundleExecutableNames(filepath.Join(root, bundle), strings.TrimSuffix(bundle, ".app")) {
				out = append(out, execpaths.DesktopCandidate{Path: filepath.Join(dir, exe)})
			}
		}
	}
	return out
}

// bundleExecutableNames prefers the bundle's declared CFBundleExecutable and
// keeps the historical binary name as a fallback, so a product rename inside
// the bundle does not turn an installed product into "not installed".
func bundleExecutableNames(bundle, fallback string) []string {
	name := execpaths.BundleExecutable(filepath.Join(bundle, "Contents", "Info.plist"))
	if !safeExecutableName(name) || name == fallback {
		return []string{fallback}
	}
	return []string{name, fallback}
}

func safeExecutableName(name string) bool {
	return name != "" && name != "." && name != ".." && len(name) <= 255 &&
		!strings.ContainsAny(name, "/\\:\x00")
}

func windowsDesktopPaths(home string, registryDesktop func(string, string, string) []execpaths.DesktopCandidate) []execpaths.DesktopCandidate {
	var out []execpaths.DesktopCandidate
	out = append(out, registryDesktop(home, "Antigravity IDE", "Antigravity IDE.exe")...)
	out = append(out, registryDesktop(home, "Antigravity", "Antigravity.exe")...)
	out = append(out, execpaths.DesktopCandidate{Path: filepath.Join(home, "AppData", "Local", "Programs", "Antigravity", "Antigravity.exe")})
	// The official IDE installer uses its win32DirName; updaters use the
	// hyphenated application name.
	for _, dir := range []string{"Antigravity IDE", "antigravity-ide"} {
		out = append(out, execpaths.DesktopCandidate{Path: filepath.Join(home, "AppData", "Local", "Programs", dir, "Antigravity IDE.exe")})
	}
	return out
}

func linuxDesktopPaths(home string) []execpaths.DesktopCandidate {
	paths := []execpaths.DesktopCandidate{
		// Hub bundles.
		{Path: "/opt/antigravity/antigravity"},
		{Path: "/opt/Antigravity/antigravity"},
		{Path: filepath.Join(home, "opt", "Antigravity-x64", "antigravity")},
		// IDE bundles (applicationName "antigravity-ide"); user scope uses the
		// hyphenated default directory because Chromium cannot exec from paths
		// containing spaces.
		{Path: filepath.Join(home, "opt", "Antigravity-IDE", "antigravity-ide")},
		{Path: filepath.Join(home, "opt", "Antigravity IDE", "antigravity-ide")},
		{Path: "/opt/antigravity-ide/antigravity-ide"},
		// Launcher shims created by installers.
		{Path: filepath.Join(home, ".local", "bin", "antigravity-ide")},
		{Path: filepath.Join(home, ".local", "bin", "antigravity")},
		{Path: "/usr/local/bin/antigravity-ide"},
		{Path: "/usr/local/bin/antigravity"},
	}
	for _, dir := range []string{filepath.Join(home, ".local", "share", "applications"), "/usr/share/applications"} {
		for _, name := range []string{"antigravity.desktop", "Antigravity.desktop", "antigravity-ide.desktop", "Antigravity IDE.desktop"} {
			data, err := fsread.ReadFileLimit(filepath.Join(dir, name), 64<<10)
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(data), "\n") {
				if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Exec="); ok {
					path := desktopExecPath(value)
					switch strings.ToLower(filepath.Base(path)) {
					case "antigravity", "antigravity-ide", "antigravity ide":
						paths = append(paths, execpaths.DesktopCandidate{Path: path})
					}
					break
				}
			}
		}
	}
	return paths
}

func desktopExecPath(value string) string {
	value = strings.TrimSpace(value)
	if tail, quoted := strings.CutPrefix(value, "\""); quoted {
		value, _, _ = strings.Cut(tail, "\"")
	} else {
		value, _, _ = strings.Cut(value, " ")
	}
	return value
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func probeCLI(ctx context.Context, home, path string) string {
	// A service must not execute code from another user's home or registry.
	current, err := os.UserHomeDir()
	if err != nil || !samePath(home, current) || execpaths.Privileged() ||
		(runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe")) {
		return ""
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "--version")
	cmd.WaitDelay = 200 * time.Millisecond
	var out versionOutput
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}

	for _, token := range strings.Fields(out.String()) {
		if version := agentruntime.VersionText(strings.TrimPrefix(token, "v")); version != "" {
			return version
		}
	}
	return ""
}

func desktopVersion(path, registryVersion string) (string, string) {
	dir := filepath.Dir(path)
	if data, err := fsread.ReadFileLimit(filepath.Join(dir, "version"), 4096); err == nil {
		if version := agentruntime.VersionText(strings.TrimSpace(string(data))); version != "" {
			return version, "desktop-version-file"
		}
	}
	if runtime.GOOS == "darwin" {
		if version := execpaths.BundleVersion(filepath.Join(filepath.Dir(dir), "Info.plist")); version != "" {
			return version, "info-plist"
		}
	}
	return agentruntime.VersionText(registryVersion), "uninstall-registry"
}

type versionOutput struct{ bytes.Buffer }

func (b *versionOutput) Write(p []byte) (int, error) {
	if len(p) > 4096-b.Len() {
		return 0, errors.New("agy version output exceeds 4 KiB")
	}
	return b.Buffer.Write(p)
}

// RunningVersion reads version evidence for a matched runtime executable.
func RunningVersion(ctx context.Context, home, path, surface string) string {
	path, _ = execpaths.CanonicalFile(path)
	if path == "" {
		return ""
	}
	if surface == "desktop" {
		version, _ := desktopVersion(path, "")
		return agentruntime.VersionText(version)
	}
	if surface == "cli" {
		version, _ := readCLIVersion(ctx, home, path, time.Now())
		return version
	}
	return ""
}
