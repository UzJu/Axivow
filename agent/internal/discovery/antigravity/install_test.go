package antigravity

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func writeAppBundle(t *testing.T, root, bundle, executable, version string) string {
	t.Helper()
	app := filepath.Join(root, bundle)
	macos := filepath.Join(app, "Contents", "MacOS")
	if err := os.MkdirAll(macos, 0o755); err != nil {
		t.Fatal(err)
	}
	if executable != "" {
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>%s</string>
<key>CFBundleShortVersionString</key><string>%s</string>
</dict></plist>`, executable, version)
		if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(macos, executable), []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return app
}

func candidatePaths(paths []execpaths.DesktopCandidate) []string {
	out := make([]string, 0, len(paths))
	for _, candidate := range paths {
		out = append(out, candidate.Path)
	}
	return out
}

// The official Antigravity IDE 2.10.0 bundle declares
// CFBundleExecutable=Electron, so detection must follow the plist instead of
// a hardcoded product binary name.
func TestDarwinDesktopPathsIncludeAntigravityIDE(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "Applications")
	app := writeAppBundle(t, root, "Antigravity IDE.app", "Electron", "2.0.1")
	paths := candidatePaths(darwinDesktopPaths(home))
	want := filepath.Join(app, "Contents", "MacOS", "Electron")
	if !slicesContain(paths, want) {
		t.Fatalf("IDE bundle executable missing from candidates: %v", paths)
	}
	hub := filepath.Join(root, "Antigravity.app", "Contents", "MacOS", "Antigravity")
	if !slicesContain(paths, hub) {
		t.Fatalf("hub fallback missing from candidates: %v", paths)
	}
}

func TestDarwinDesktopPathsFallbackWithoutInfoPlist(t *testing.T) {
	home := t.TempDir()
	app := writeAppBundle(t, filepath.Join(home, "Applications"), "Antigravity IDE.app", "", "")
	paths := candidatePaths(darwinDesktopPaths(home))
	want := filepath.Join(app, "Contents", "MacOS", "Antigravity IDE")
	if !slicesContain(paths, want) {
		t.Fatalf("fallback executable missing from candidates: %v", paths)
	}
}

func TestLinuxDesktopPathsIncludeVerifiedLayout(t *testing.T) {
	home := t.TempDir()
	desktopDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(desktopDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entry := "[Desktop Entry]\nName=Antigravity IDE\nExec=\"/home/u/opt/Antigravity IDE/antigravity-ide\" --no-sandbox\n"
	if err := os.WriteFile(filepath.Join(desktopDir, "antigravity-ide.desktop"), []byte(entry), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := candidatePaths(linuxDesktopPaths(home))
	for _, want := range []string{
		filepath.Join(home, "opt", "Antigravity-IDE", "antigravity-ide"),
		filepath.Join(home, "opt", "Antigravity IDE", "antigravity-ide"),
		filepath.Join(home, ".local", "bin", "antigravity-ide"),
		"/opt/antigravity-ide/antigravity-ide",
		"/home/u/opt/Antigravity IDE/antigravity-ide",
	} {
		if !slicesContain(paths, want) {
			t.Fatalf("candidate %q missing: %v", want, paths)
		}
	}
}

func TestWindowsDesktopPathsIncludeAntigravityIDE(t *testing.T) {
	home := filepath.Join("C:", "Users", "tester")
	registered := map[string]string{}
	paths := windowsDesktopPaths(home, func(h, name, exe string) []execpaths.DesktopCandidate {
		registered[name] = exe
		return []execpaths.DesktopCandidate{{Path: filepath.Join("C:", "Program Files", name, exe)}}
	})
	if registered["Antigravity IDE"] != "Antigravity IDE.exe" || registered["Antigravity"] != "Antigravity.exe" {
		t.Fatalf("unexpected registry lookups: %v", registered)
	}
	for _, want := range []string{
		filepath.Join(home, "AppData", "Local", "Programs", "Antigravity IDE", "Antigravity IDE.exe"),
		filepath.Join(home, "AppData", "Local", "Programs", "antigravity-ide", "Antigravity IDE.exe"),
		filepath.Join(home, "AppData", "Local", "Programs", "Antigravity", "Antigravity.exe"),
	} {
		if !slicesContain(candidatePaths(paths), want) {
			t.Fatalf("candidate %q missing: %v", want, candidatePaths(paths))
		}
	}
}

func TestDarwinCLIPathsIncludeHomebrew(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Homebrew cask path is macOS-only")
	}
	if paths := candidatePaths(cliPaths(t.TempDir())); !slicesContain(paths, "/opt/homebrew/bin/agy") {
		t.Fatalf("Homebrew agy candidate missing: %v", paths)
	}
}

func TestDiscoverRecognizesAntigravityIDEInstallation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("app bundle layout is macOS-only")
	}
	home := t.TempDir()
	app := writeAppBundle(t, filepath.Join(home, "Applications"), "Antigravity IDE.app", "Electron", "2.0.1")
	skill := filepath.Join(home, ".gemini", "antigravity-ide", "builtin", "skills", "ide-skill", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("# IDE skill"), 0o600); err != nil {
		t.Fatal(err)
	}

	snap := Discover(context.Background(), home, nil)
	var install *inventory.Asset
	skillFound := false
	for i := range snap.Assets {
		asset := &snap.Assets[i]
		if asset.AssetType == inventory.AssetAgent && asset.Metadata["surface"] == "desktop" {
			if asset.Metadata["reason"] == "not_installed" {
				t.Fatalf("desktop surface reported not installed despite %s", app)
			}
			install = asset
		}
		if asset.AssetType == inventory.AssetSkill && strings.Contains(filepath.ToSlash(asset.SourcePath), "/antigravity-ide/") {
			skillFound = true
		}
	}
	if install == nil {
		t.Fatalf("no desktop installation asset: %+v", snap.Assets)
	}
	if install.ProductVersion != "2.0.1" {
		t.Fatalf("version = %q, want 2.0.1 (source %v)", install.ProductVersion, install.Metadata["version_source"])
	}
	if !skillFound {
		t.Fatalf("antigravity-ide data root was not scanned: %+v", snap.Assets)
	}
}

func slicesContain(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
