package packagejson

import (
	"os"
	"path/filepath"
	"testing"
)

func writeManifest(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestVersionFromNodeModulesAtWindowsNPMRoot(t *testing.T) {
	home := t.TempDir()
	writeManifest(t, filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "@qoder-ai", "qodercli", "package.json"), `{"version":"0.9.1"}`)
	version, path, reason := versionFromNodeModulesAt(home, "windows", "@qoder-ai/qodercli")
	if version != "0.9.1" {
		t.Fatalf("version = %q reason = %q path = %q", version, reason, path)
	}
}

func TestVersionFromNodeModulesAtWindowsNVMVersion(t *testing.T) {
	home := t.TempDir()
	writeManifest(t, filepath.Join(home, "AppData", "Roaming", "nvm", "v20.11.0", "node_modules", "cline", "package.json"), `{"version":"3.1.0"}`)
	version, _, reason := versionFromNodeModulesAt(home, "windows", "cline")
	if version != "3.1.0" {
		t.Fatalf("version = %q reason = %q", version, reason)
	}
}

func TestVersionFromNodeModulesDoesNotUseWindowsRootsOnUnix(t *testing.T) {
	home := t.TempDir()
	writeManifest(t, filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "cline", "package.json"), `{"version":"3.1.0"}`)
	if version, _, _ := versionFromNodeModulesAt(home, "linux", "cline"); version != "" {
		t.Fatalf("非 Windows 不应读取 Windows 根目录，得到 %q", version)
	}
}
