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
	if current, err := os.UserHomeDir(); err == nil && samePath(home, current) {
		if path, err := exec.LookPath("agy"); err == nil {
			paths = append(paths, execpaths.DesktopCandidate{Path: path})
		}
	}
	return paths
}

func desktopPaths(home string) []execpaths.DesktopCandidate {
	switch runtime.GOOS {
	case "windows":
		paths := execpaths.RegistryDesktop(home, "Antigravity", "Antigravity.exe")
		return append(paths, execpaths.DesktopCandidate{Path: filepath.Join(home, "AppData", "Local", "Programs", "antigravity", "Antigravity.exe")})
	case "darwin":
		name := filepath.Join("Antigravity.app", "Contents", "MacOS", "Antigravity")
		return []execpaths.DesktopCandidate{{Path: filepath.Join("/Applications", name)}, {Path: filepath.Join(home, "Applications", name)}}
	default:
		paths := []execpaths.DesktopCandidate{{Path: "/opt/antigravity/antigravity"}, {Path: "/opt/Antigravity/antigravity"}}
		for _, dir := range []string{filepath.Join(home, ".local", "share", "applications"), "/usr/share/applications"} {
			for _, name := range []string{"antigravity.desktop", "Antigravity.desktop"} {
				data, err := fsread.ReadFileLimit(filepath.Join(dir, name), 64<<10)
				if err != nil {
					continue
				}
				for _, line := range strings.Split(string(data), "\n") {
					if value, ok := strings.CutPrefix(strings.TrimSpace(line), "Exec="); ok {
						path := desktopExecPath(value)
						if strings.EqualFold(filepath.Base(path), "antigravity") {
							paths = append(paths, execpaths.DesktopCandidate{Path: path})
						}
						break
					}
				}
			}
		}
		return paths
	}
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
