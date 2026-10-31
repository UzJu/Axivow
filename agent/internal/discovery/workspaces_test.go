package discovery

import (
	"os"
	"path/filepath"
	"testing"
)

func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path string, data string) {
	t.Helper()
	mkdirAll(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestScanProjectWorkspacesFindsProjectConfigs(t *testing.T) {
	root := t.TempDir()
	mkdirAll(t, filepath.Join(root, "proj-a", ".claude"))
	writeFile(t, filepath.Join(root, "proj-b", ".mcp.json"), "{}")
	writeFile(t, filepath.Join(root, "proj-d", "CLAUDE.md"), "# instructions")
	mkdirAll(t, filepath.Join(root, "app", "node_modules", "pkg", ".claude"))
	mkdirAll(t, filepath.Join(root, "deep", "a", "b", "c", "d", "e", ".claude"))

	got := ScanProjectWorkspaces([]string{root}, ProjectScanOptions{Depth: 3, MaxDirs: 1000})
	want := map[string]bool{
		filepath.Join(root, "proj-a"): true,
		filepath.Join(root, "proj-b"): true,
		filepath.Join(root, "proj-d"): true,
	}
	if len(got) != len(want) {
		t.Fatalf("workspaces = %v, want 3 project dirs", got)
	}
	for _, dir := range got {
		if !want[dir] {
			t.Fatalf("unexpected workspace %q", dir)
		}
	}
}

func TestScanProjectWorkspacesDisabled(t *testing.T) {
	root := t.TempDir()
	mkdirAll(t, filepath.Join(root, "proj", ".claude"))
	if got := ScanProjectWorkspaces([]string{root}, ProjectScanOptions{Depth: 0}); got != nil {
		t.Fatalf("depth 0 should disable scanning, got %v", got)
	}
}

func TestScanProjectWorkspacesSkipsHiddenAndMissingRoots(t *testing.T) {
	root := t.TempDir()
	mkdirAll(t, filepath.Join(root, ".cache", "proj", ".claude"))
	mkdirAll(t, filepath.Join(root, "visible", ".agents"))
	got := ScanProjectWorkspaces([]string{root, filepath.Join(root, "missing")}, ProjectScanOptions{Depth: 4, MaxDirs: 500})
	if len(got) != 1 || got[0] != filepath.Join(root, "visible") {
		t.Fatalf("workspaces = %v, want only the visible project", got)
	}
}
