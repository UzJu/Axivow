package cline

import (
	"os"
	"path/filepath"
	goruntime "runtime"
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
	// Windows 的 Documents 解析要求本机 Documents 或 OneDrive\Documents 已存在。
	if goruntime.GOOS == "windows" {
		if err := os.MkdirAll(filepath.Join(home, "Documents"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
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

// Cline 4.1.28 在 Linux 上的 Documents 解析（XDG / 回退）由
// discovery/cline.DocumentsDir 统一实现并在该包测试覆盖。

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
