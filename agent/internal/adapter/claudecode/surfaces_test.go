package claudecode

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
)

func TestInstalledSurfacesReadsVersions(t *testing.T) {
	home := t.TempDir()
	writeTestFile(t, filepath.Join(home, "Applications", "Claude.app", "Contents", "Info.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.anthropic.claudefordesktop</string>
<key>CFBundleShortVersionString</key><string>18.0.0</string>
</dict></plist>`)
	writeTestFile(t, filepath.Join(home, "Library", "Application Support", "Claude-3p", "claude-code", "2.1.300", "hash", "claude.app", "Contents", "MacOS", "claude"), "binary")
	writeTestFile(t, filepath.Join(home, ".vscode", "extensions", "anthropic.claude-code-2.1.299", "package.json"), `{"version":"2.1.299"}`)

	if goruntime.GOOS != "windows" {
		writeTestFile(t, filepath.Join(home, ".local", "bin", "claude"), "#!/bin/sh\necho '9.9.9 (Claude Code)'\n")
		if err := os.Chmod(filepath.Join(home, ".local", "bin", "claude"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	surfaces := installedSurfaces(home, []string{filepath.Join(home, "Applications", "Claude.app")})
	byName := make(map[string]SurfaceInstall, len(surfaces))
	for _, surface := range surfaces {
		byName[surface.Surface] = surface
	}
	if goruntime.GOOS != "windows" {
		if got := byName["cli"].Version; got != "9.9.9" {
			t.Fatalf("cli 版本 = %q", got)
		}
	}
	if got := byName["desktop"].Version; got != "2.1.300" {
		t.Fatalf("desktop 版本 = %q", got)
	}
	if got := byName["vs-code"].Version; got != "2.1.299" {
		t.Fatalf("vs-code 版本 = %q", got)
	}
}

func TestDesktopVersionFallsBackToPackageJSON(t *testing.T) {
	bundle := t.TempDir()
	writeTestFile(t, filepath.Join(bundle, "Contents", "Info.plist"), "bplist00binary")
	writeTestFile(t, filepath.Join(bundle, "Contents", "Resources", "app", "package.json"), `{"version":"2.1.300"}`)
	version, source := DesktopVersionFromPath(bundle)
	if version != "2.1.300" || source != "app_package_json" {
		t.Fatalf("version=%q source=%q", version, source)
	}
}

func TestDesktopVersionUnknownIsEmpty(t *testing.T) {
	version, source := DesktopVersionFromPath(t.TempDir())
	if version != "" || source != "unknown" {
		t.Fatalf("version=%q source=%q", version, source)
	}
}

func TestCapabilitiesForInstallsSeparatesSurfaces(t *testing.T) {
	home := t.TempDir()
	installs := []SurfaceInstall{
		{Surface: "cli", Version: "2.1.300"},
		{Surface: "desktop", Version: "2.1.286"},
	}
	caps := capabilitiesForInstalls(filepath.Join(home, "settings.json"), installs, filepath.Join(home, ".axivow"))
	surfacesByHook := map[string]bool{}
	keys := map[string]bool{}
	for _, capability := range caps {
		key := capability.Name + "\x00" + capability.Surface
		if keys[key] {
			t.Fatalf("重复能力 %s/%s", capability.Name, capability.Surface)
		}
		keys[key] = true
		if capability.Name == "hook:UserPromptSubmit" {
			surfacesByHook[capability.Surface] = true
		}
	}
	if !surfacesByHook["cli"] || !surfacesByHook["desktop"] {
		t.Fatalf("Hook 能力未按表面分别上报: %+v", surfacesByHook)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
