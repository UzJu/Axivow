//go:build linux || darwin

package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNativeClaudeCandidatesKeepLocationsAndHashCurrentFile(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "share", "claude", "versions")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "a-real-path")
	if err := os.WriteFile(binary, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, filepath.Join(dir, "2.1.329")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2.1.330"), []byte("b"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "2.1.328"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(content string) {
		t.Helper()
		assets, complete := discoverNativeClaude(context.Background(), home, "test")
		if complete || len(assets) != 2 {
			t.Fatalf("want two candidates and a rejected FIFO: %v, %v", assets, complete)
		}
		want := sha256.Sum256([]byte(content))
		if assets[0].SourcePath != binary || assets[0].ProductVersion != "" || assets[0].Metadata["claude_native_sha256"] != hex.EncodeToString(want[:]) ||
			assets[0].AssetID == assets[1].AssetID || assets[1].Metadata["claude_native_release_hint"] != "2.1.330" {
			t.Fatalf("incorrect candidate observations: %+v", assets)
		}
	}
	// macOS temporary directories can have symlink components.
	canonical, err := filepath.EvalSymlinks(binary)
	if err != nil {
		t.Fatal(err)
	}
	binary = canonical
	check("a")
	replacement := filepath.Join(home, "replacement")
	if err := os.WriteFile(replacement, []byte("z"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, binary); err != nil {
		t.Fatal(err)
	}
	check("z")
}
