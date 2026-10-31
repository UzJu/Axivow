package workbuddy

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestDataRootsIncludesBothDistributions(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	mkdir(t, filepath.Join(home, ".workbuddy-ai"))
	got := DataRoots(home)
	want := []string{filepath.Join(home, ".workbuddy"), filepath.Join(home, ".workbuddy-ai")}
	if !slices.Equal(got, want) {
		t.Fatalf("DataRoots = %v, want %v", got, want)
	}
}

func TestSettingsPathsAppendsSettingsJSON(t *testing.T) {
	home := t.TempDir()
	got := SettingsPaths(home)
	if got[0] != filepath.Join(home, ".workbuddy", "settings.json") {
		t.Fatalf("unexpected settings path: %v", got)
	}
}

func TestDetectVersionReadsGenieVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "product.json")
	if err := os.WriteFile(path, []byte(`{"genieVersion":"5.9.3"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readGenieVersion(path); got != "5.9.3" {
		t.Fatalf("version = %q, want 5.9.3", got)
	}
}

func TestDescriptorReportsWorkBuddyPreview(t *testing.T) {
	got := New().Descriptor()
	if got.ID != ProductID || got.DisplayName != "WorkBuddy" || got.Lifecycle != adapter.LifecyclePreview || got.Version != AdapterVersion {
		t.Fatalf("unexpected descriptor: %+v", got)
	}
}

func TestInstanceIDIsStableAndDistinctPerHome(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	mkdir(t, filepath.Join(homeA, ".workbuddy"))
	first := InstanceID(homeA)
	if second := InstanceID(homeA); second != first {
		t.Fatalf("InstanceID 不稳定: %q != %q", first, second)
	}
	if other := InstanceID(homeB); other == first {
		t.Fatalf("不同 home 不应得到相同 InstanceID: %q", other)
	}
	if len(first) <= len("workbuddy-") || first[:len("workbuddy-")] != "workbuddy-" {
		t.Fatalf("InstanceID 前缀错误: %q", first)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
}
