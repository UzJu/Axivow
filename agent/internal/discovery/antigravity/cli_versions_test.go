package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHelperVersionEvidence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	path := userCLIPaths(home)[0].Path
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("MZ fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	// refreshCLIVersion probes the symlink-resolved path (macOS /var is a
	// symlink to /private/var), so compare against the physical path.
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	calls := 0
	probe := func(_ context.Context, gotHome, gotPath string) string {
		calls++
		if !samePath(gotHome, home) || !samePath(gotPath, physical) {
			t.Fatalf("probe received %q, %q", gotHome, gotPath)
		}
		return "1.5.25"
	}
	if err := refreshCLIVersion(ctx, home, true, probe); err == nil || calls != 0 {
		t.Fatalf("privileged refresh reached probe: calls=%d, err=%v", calls, err)
	}
	if err := refreshCLIVersion(ctx, t.TempDir(), false, probe); err == nil || calls != 0 {
		t.Fatalf("cross-user refresh reached probe: calls=%d, err=%v", calls, err)
	}
	if err := refreshCLIVersion(ctx, home, false, probe); err != nil || calls != 1 {
		t.Fatalf("refresh: calls=%d, err=%v", calls, err)
	}
	check := func(target string, now time.Time, version, reason string) {
		t.Helper()
		if got, why := readCLIVersion(ctx, home, target, now); got != version || why != reason {
			t.Fatalf("got %q / %q, want %q / %q", got, why, version, reason)
		}
	}
	now := time.Now()
	check(physical, now, "1.5.25", "")
	check(physical, now.Add(cliCacheAge+time.Second), "", "user_helper_cache_expired")
	check(physical, now.Add(-time.Second), "", "user_helper_cache_expired")
	check(physical+"-other", now, "", "user_helper_path_mismatch")
	var found bool
	for _, asset := range Discover(ctx, home, nil).Assets {
		if asset.Metadata["surface"] == "cli" && samePath(asset.SourcePath, physical) {
			found = asset.ProductVersion == "1.5.25" && asset.Metadata["version_source"] == "user-helper"
		}
	}
	if !found {
		t.Fatal("discovery did not project the helper version")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("MZ changed"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	check(physical, time.Now(), "", "user_helper_binary_mismatch")
}
