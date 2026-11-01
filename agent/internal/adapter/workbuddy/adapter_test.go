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

func TestInstanceIDStableAcrossInstallState(t *testing.T) {
	home := t.TempDir()
	baseline := InstanceID(home)
	mkdir(t, filepath.Join(home, ".workbuddy"))
	if got := InstanceID(home); got != baseline {
		t.Fatalf("仅安装 .workbuddy 后 InstanceID 变化: %q != %q", got, baseline)
	}
	mkdir(t, filepath.Join(home, ".workbuddy-ai"))
	if got := InstanceID(home); got != baseline {
		t.Fatalf("两个根都存在后 InstanceID 变化: %q != %q", got, baseline)
	}
}

func TestInstanceIDEmptyHomeUsesUserHome(t *testing.T) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := InstanceID(""), InstanceID(userHome); got != want {
		t.Fatalf("InstanceID(\"\") = %q, 期望 %q", got, want)
	}
}

func TestExistingSettingsPathsReturnsBothRoots(t *testing.T) {
	home := t.TempDir()
	mkdir(t, filepath.Join(home, ".workbuddy"))
	mkdir(t, filepath.Join(home, ".workbuddy-ai"))
	got := ExistingSettingsPaths(home)
	want := []string{
		filepath.Join(home, ".workbuddy", "settings.json"),
		filepath.Join(home, ".workbuddy-ai", "settings.json"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ExistingSettingsPaths = %v, want %v", got, want)
	}
}

func TestReadGenieVersionMissingOrInvalid(t *testing.T) {
	dir := t.TempDir()
	if got := readGenieVersion(filepath.Join(dir, "missing.json")); got != "" {
		t.Fatalf("文件缺失应返回空串，得到 %q", got)
	}
	invalid := filepath.Join(dir, "invalid.json")
	if err := os.WriteFile(invalid, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readGenieVersion(invalid); got != "" {
		t.Fatalf("非法 JSON 应返回空串，得到 %q", got)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
}
