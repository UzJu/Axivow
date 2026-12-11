package cline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestAdapterDescriptor(t *testing.T) {
	d := New().Descriptor()
	if d.ID != "cline" {
		t.Fatalf("ID = %q", d.ID)
	}
	if d.Lifecycle != adapter.LifecyclePreview {
		t.Fatalf("Lifecycle = %q", d.Lifecycle)
	}
	if d.Version != "0.1.0" {
		t.Fatalf("Version = %q", d.Version)
	}
	if d.DisplayName == "" {
		t.Fatal("DisplayName 不能为空")
	}
}

func TestInstanceIDIsStableAndProductScoped(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	id := InstanceID(homeA)
	if !strings.HasPrefix(id, "cline-") {
		t.Fatalf("InstanceID = %q，缺少 cline- 前缀", id)
	}
	if len(id) != len("cline-")+16 {
		t.Fatalf("InstanceID = %q，期望 cline- 加 16 位十六进制", id)
	}
	if id != InstanceID(homeA) {
		t.Fatal("同一 home 的 InstanceID 应稳定")
	}
	if id == InstanceID(homeB) {
		t.Fatal("不同 home 的 InstanceID 不应相同")
	}
	if id == "codex-"+id[len("cline-"):] {
		t.Fatal("InstanceID 不应与其他产品混同")
	}
}

func TestHooksDirFollowsDocuments(t *testing.T) {
	home := t.TempDir()
	documents, err := Documents(home)
	if err != nil {
		t.Fatalf("Documents: %v", err)
	}
	dir, err := HooksDir(home)
	if err != nil {
		t.Fatalf("HooksDir: %v", err)
	}
	if want := filepath.Join(documents, "Cline", "Hooks"); dir != want {
		t.Fatalf("HooksDir = %q，期望 %q", dir, want)
	}
}

// Cline 4.1.28 在 Linux 上通过 xdg-user-dir 语义解析 Documents：未配置时
// 返回 $HOME，Hook 目录为 $HOME/Cline/Hooks（2026-12-11 真实客户端实测）。
func TestDocumentsLinuxUsesXDGDocumentsDir(t *testing.T) {
	home := t.TempDir()
	got, err := documentsFor(home, "linux", isDir)
	if err != nil {
		t.Fatalf("documentsFor: %v", err)
	}
	if got != home {
		t.Fatalf("未配置 user-dirs 时应使用 $HOME，得到 %q", got)
	}

	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "# written by xdg-user-dirs-update\nXDG_DOCUMENTS_DIR=\"$HOME/Documents\"\n"
	if err := os.WriteFile(filepath.Join(home, ".config", "user-dirs.dirs"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = documentsFor(home, "linux", isDir)
	if err != nil {
		t.Fatalf("documentsFor: %v", err)
	}
	if want := filepath.Join(home, "Documents"); got != want {
		t.Fatalf("配置 XDG_DOCUMENTS_DIR 后 = %q，期望 %q", got, want)
	}
}

func TestDocumentsLinuxFallsBackWhenXDGInvalid(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
		t.Fatal(err)
	}
	content := "XDG_DOCUMENTS_DIR=\"relative/Docs\"\n"
	if err := os.WriteFile(filepath.Join(home, ".config", "user-dirs.dirs"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := documentsFor(home, "linux", isDir)
	if err != nil {
		t.Fatalf("documentsFor: %v", err)
	}
	if got != home {
		t.Fatalf("非法 XDG_DOCUMENTS_DIR 应回退 $HOME，得到 %q", got)
	}
}

func TestDocumentsDarwinUsesHomeDocuments(t *testing.T) {
	home := t.TempDir()
	got, err := documentsFor(home, "darwin", isDir)
	if err != nil {
		t.Fatalf("documentsFor: %v", err)
	}
	if want := filepath.Join(home, "Documents"); got != want {
		t.Fatalf("macOS Documents = %q，期望 %q", got, want)
	}
}

func TestDocumentsWindowsPrefersLocalThenOneDrive(t *testing.T) {
	home := t.TempDir()
	isDir := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	}

	if _, err := documentsFor(home, "windows", isDir); err == nil {
		t.Fatal("Windows 下两个 Documents 都不存在时应返回错误")
	}

	oneDrive := filepath.Join(home, "OneDrive", "Documents")
	if err := os.MkdirAll(oneDrive, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := documentsFor(home, "windows", isDir)
	if err != nil {
		t.Fatalf("documentsFor: %v", err)
	}
	if got != oneDrive {
		t.Fatalf("应优先使用 OneDrive Documents，得到 %q", got)
	}

	local := filepath.Join(home, "Documents")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = documentsFor(home, "windows", isDir)
	if err != nil {
		t.Fatalf("documentsFor: %v", err)
	}
	if got != local {
		t.Fatalf("本地 Documents 存在时应优先使用它，得到 %q", got)
	}
}

func TestManagedHookEventsAreTheWiredSix(t *testing.T) {
	want := []string{"TaskStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "TaskComplete", "TaskCancel"}
	got := ManagedHookEvents()
	if len(got) != len(want) {
		t.Fatalf("ManagedHookEvents = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ManagedHookEvents[%d] = %q，期望 %q", i, got[i], want[i])
		}
	}
	// 调用方修改返回值不能污染包内状态。
	got[0] = "mutated"
	if ManagedHookEvents()[0] != "TaskStart" {
		t.Fatal("ManagedHookEvents 必须返回副本")
	}
}

func TestDetectVersionReadsVSCodeExtensionDir(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.26")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	version, reason := DetectVersion(home)
	if version != "4.1.26" {
		t.Fatalf("DetectVersion = %q/%q，期望 4.1.26", version, reason)
	}
}

func TestDetectVersionUnknownWhenExtensionMissing(t *testing.T) {
	home := t.TempDir()
	version, reason := DetectVersion(home)
	if version != "" || reason == "" {
		t.Fatalf("DetectVersion = %q/%q，期望空版本并带原因", version, reason)
	}
}

func TestCapabilitiesMinimalIsHonest(t *testing.T) {
	home := t.TempDir()
	byName := map[string]adapter.Capability{}
	for _, capability := range Capabilities(home) {
		byName[capability.Name] = capability
	}
	if _, ok := byName["cline.version"]; !ok {
		t.Fatal("缺少 cline.version")
	}
	if got := byName["hook:runtime"]; got.State != adapter.CapabilityUnknown || got.Reason == "" {
		t.Fatalf("hook:runtime 在收到事件前应 unknown 并带原因，得到 %+v", got)
	}
}
