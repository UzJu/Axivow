package packagejson

import (
	"os"
	"path/filepath"
	"runtime"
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
	writeManifest(t, filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "@qoder-ai", "qodercli", "package.json"), `{"name":"@qoder-ai/qodercli","version":"0.9.1"}`)
	version, path, reason := versionFromNodeModulesAt(home, "windows", "@qoder-ai/qodercli")
	if version != "0.9.1" {
		t.Fatalf("version = %q reason = %q path = %q", version, reason, path)
	}
}

func TestVersionFromNodeModulesAtWindowsNVMVersion(t *testing.T) {
	home := t.TempDir()
	writeManifest(t, filepath.Join(home, "AppData", "Roaming", "nvm", "v20.11.0", "node_modules", "cline", "package.json"), `{"name":"cline","version":"3.1.0"}`)
	version, _, reason := versionFromNodeModulesAt(home, "windows", "cline")
	if version != "3.1.0" {
		t.Fatalf("version = %q reason = %q", version, reason)
	}
}

func TestDirFromBinaryResolvesSymlinkedEntry(t *testing.T) {
	home := t.TempDir()
	pkg := filepath.Join(home, ".npm-global", "lib", "node_modules", "openclaw")
	writeManifest(t, filepath.Join(pkg, "package.json"), `{"version":"2026.12.3"}`)
	entry := filepath.Join(pkg, "openclaw.mjs")
	if err := os.WriteFile(entry, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".npm-global", "bin", "openclaw")
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(entry, bin); err != nil {
		if runtime.GOOS == "windows" {
			// 普通 Windows 用户默认没有 SeCreateSymbolicLinkPrivilege。
			t.Skipf("当前用户无法创建符号链接: %v", err)
		}
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(pkg)
	if err != nil {
		t.Fatal(err)
	}
	dir, reason := DirFromBinary(bin)
	if dir != want {
		t.Fatalf("dir = %q reason = %q, want %q", dir, reason, want)
	}
}

func TestDirFromNodeModulesAtWindowsNPMRoot(t *testing.T) {
	home := t.TempDir()
	pkg := filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "openclaw")
	writeManifest(t, filepath.Join(pkg, "package.json"), `{"version":"2026.12.3"}`)
	dir, reason := dirFromNodeModulesAt(home, "windows", "openclaw")
	if dir != pkg {
		t.Fatalf("dir = %q reason = %q, want %q", dir, reason, pkg)
	}
}

func TestVersionFromNodeModulesDoesNotUseWindowsRootsOnUnix(t *testing.T) {
	home := t.TempDir()
	writeManifest(t, filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "cline", "package.json"), `{"name":"cline","version":"3.1.0"}`)
	if version, _, _ := versionFromNodeModulesAt(home, "linux", "cline"); version != "" {
		t.Fatalf("非 Windows 不应读取 Windows 根目录，得到 %q", version)
	}
}

func TestVersionFromBinaryRejectsUnrelatedManifest(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "bin", "codex")
	writeManifest(t, binary, "fixture")
	manifest := filepath.Join(dir, "package.json")
	writeManifest(t, manifest, `{"name":"unrelated","version":"9.9.9"}`)
	if version, _, _ := VersionFromBinary(binary, "@openai/codex"); version != "" {
		t.Fatal(version)
	}
	writeManifest(t, manifest, `{"name":"@openai/codex","version":"0.174.0"}`)
	if version, _, _ := VersionFromBinary(binary, "@openai/codex"); version != "0.174.0" {
		t.Fatal(version)
	}
}
