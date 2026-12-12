package cline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// testOptions 隔离宿主机：禁用 PATH/系统模块/Applications 探测并使用固定的
// darwin 路径规则，避免读到虚拟机上的真实 Cline 安装。
func testOptions(home string, workspaces ...string) Options {
	return Options{
		Home:             home,
		Workspaces:       workspaces,
		GOOS:             "darwin",
		lookPath:         func(string) (string, error) { return "", exec.ErrNotFound },
		appDirs:          []string{filepath.Join(home, "Applications")},
		moduleCandidates: []string{},
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func findAsset(assets []inventory.Asset, key string) (inventory.Asset, bool) {
	for _, a := range assets {
		if a.SourceKey == key {
			return a, true
		}
	}
	return inventory.Asset{}, false
}

func snapshotJSON(t *testing.T, snap inventory.Snapshot) string {
	t.Helper()
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestDiscoverMissingEverythingIsComplete(t *testing.T) {
	home := t.TempDir()
	snap := discoverWith(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("空 home 属于成功的空发现")
	}
	if snap.SourceScope != "cline" || snap.AgentProduct != "cline" {
		t.Fatalf("快照产品范围错误: %+v", snap)
	}
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetAgent {
			t.Fatalf("无安装证据时不应产生 agent 资产: %+v", a)
		}
	}
}

func TestDiscoverClineHomeIsUsageEvidenceOnly(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".cline", "data", "globalState.json"), `{"hooksEnabled":true}`, 0o600)

	snap := discoverWith(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("读取 ~/.cline 目录信息不应使快照不完整")
	}
	a, ok := findAsset(snap.Assets, "cline:activity:"+shortFingerprint(home))
	if !ok {
		t.Fatalf("~/.cline 存在时应记录活动证据: %+v", snap.Assets)
	}
	if a.Metadata["evidence"] != "usage" {
		t.Fatalf("~/.cline 只能作为使用证据: %+v", a.Metadata)
	}
	if a.Metadata["install_evidence"] != false {
		t.Fatalf("~/.cline 不能被标记为安装证据: %+v", a.Metadata)
	}
	if a.ProductVersion != "" {
		t.Fatalf("~/.cline 不提供版本: %q", a.ProductVersion)
	}
	if _, ok := findAsset(snap.Assets, "cline:install:cli:"+shortFingerprint(home)); ok {
		t.Fatal("~/.cline 存在不应产生 CLI 安装资产")
	}
}

func TestDiscoverAssetIDIsUUIDCompatibleAndProductScoped(t *testing.T) {
	uuidHex := regexp.MustCompile(`^[0-9a-f]{32}$`)
	key := "cline:hook:workspace-clinerules:abcd1234:PreToolUse"
	a := newProductAsset(inventory.AssetHook, key)
	if !uuidHex.MatchString(a.AssetID) {
		t.Fatalf("asset ID 必须是 32 位十六进制: %q", a.AssetID)
	}
	sum := sha256.Sum256([]byte("cline\x00" + string(inventory.AssetHook) + "\x00" + key))
	if want := hex.EncodeToString(sum[:16]); a.AssetID != want {
		t.Fatalf("asset ID = %q, want %q", a.AssetID, want)
	}
	if a.SourceScope != "cline" || !strings.HasPrefix(a.SourceKey, "cline:") {
		t.Fatalf("资产命名空间错误: scope=%q key=%q", a.SourceScope, a.SourceKey)
	}
	other := newProductAsset(inventory.AssetHook, "cline:hook:workspace-clinerules:abcd1234:PostToolUse")
	if other.AssetID == a.AssetID {
		t.Fatal("不同 source key 不应得到相同 asset ID")
	}
}

// TestDiscoverRulesOnlyHasNoInstallSurface 验证只有 prompt/rule 资产时不产生任何
// AssetAgent：这台实机没有扩展、CLI、app 与 ~/.cline，不得伪造安装表面。
func TestDiscoverRulesOnlyHasNoInstallSurface(t *testing.T) {
	home := t.TempDir()
	workspace := t.TempDir()
	writeFile(t, filepath.Join(workspace, ".clinerules", "rules.md"), "always review\n", 0o600)
	writeFile(t, filepath.Join(workspace, "AGENTS.md"), "# agents\n", 0o600)

	snap := discoverWith(context.Background(), testOptions(home, workspace))
	if !snap.Complete {
		t.Fatalf("仅规则文件的扫描应完整: %+v", snap.Scopes)
	}
	foundRule := false
	for _, a := range snap.Assets {
		if strings.HasPrefix(a.SourceKey, "cline:rules:workspace:") {
			foundRule = true
		}
		if a.AssetType == inventory.AssetAgent {
			t.Fatalf("没有安装证据时不得产生 agent 资产: %+v", a)
		}
	}
	if !foundRule {
		t.Fatalf("应记录 workspace 规则资产: %+v", snap.Assets)
	}
}

func TestDiscoverMultiHomeDoesNotCollide(t *testing.T) {
	homeA := t.TempDir()
	homeB := t.TempDir()
	for _, home := range []string{homeA, homeB} {
		writeFile(t, filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.26", "package.json"),
			`{"version":"4.1.26"}`, 0o600)
		writeFile(t, filepath.Join(home, ".cline", "data", "globalState.json"), `{}`, 0o600)
	}
	a, ok := findAsset(discoverWith(context.Background(), testOptions(homeA)).Assets, "cline:install:vscode:code:"+shortFingerprint(homeA))
	if !ok {
		t.Fatal("homeA 缺少扩展安装资产")
	}
	b, ok := findAsset(discoverWith(context.Background(), testOptions(homeB)).Assets, "cline:install:vscode:code:"+shortFingerprint(homeB))
	if !ok {
		t.Fatal("homeB 缺少扩展安装资产")
	}
	if a.AssetID == b.AssetID {
		t.Fatal("不同 home 的同名扩展不应共享 AssetID")
	}
	actA, _ := findAsset(discoverWith(context.Background(), testOptions(homeA)).Assets, "cline:activity:"+shortFingerprint(homeA))
	actB, _ := findAsset(discoverWith(context.Background(), testOptions(homeB)).Assets, "cline:activity:"+shortFingerprint(homeB))
	if actA.AssetID == actB.AssetID {
		t.Fatal("不同 home 的活动证据不应共享 AssetID")
	}
}

func TestDiscoverRespectsCanceledContext(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".cline", "data", "globalState.json"), `{}`, 0o600)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	snap := discoverWith(ctx, testOptions(home))
	if snap.Complete {
		t.Fatal("context 已取消时扫描不应报告完整")
	}
}

func TestDiscoverSnapshotMetadata(t *testing.T) {
	home := t.TempDir()
	snap := discoverWith(context.Background(), testOptions(home))
	if !strings.HasPrefix(snap.ScanID, "cline-") {
		t.Fatalf("ScanID = %q", snap.ScanID)
	}
	if snap.ObservedAt.IsZero() || time.Since(snap.ObservedAt) > time.Minute {
		t.Fatalf("ObservedAt = %v", snap.ObservedAt)
	}
}

func scopeByKey(snap inventory.Snapshot, key string) (inventory.ScopeResult, bool) {
	for _, s := range snap.Scopes {
		if s.ScopeKey == key {
			return s, true
		}
	}
	return inventory.ScopeResult{}, false
}

func TestDiscoverScopeOutcomesWithoutProductEvidence(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.GOOS = "windows"
	snap := discoverWith(context.Background(), opts)

	desktop, ok := scopeByKey(snap, "cline-desktop")
	if !ok {
		t.Fatal("非 darwin 应产生 cline-desktop scope")
	}
	if desktop.Outcome != inventory.ScopeOutcomeNotApplicable {
		t.Fatalf("未安装 cline 时 desktop outcome = %q, want not_applicable", desktop.Outcome)
	}
	documents, ok := scopeByKey(snap, "cline-documents")
	if !ok {
		t.Fatal("Windows 无 Documents 目录时应产生 cline-documents scope")
	}
	if documents.Outcome != inventory.ScopeOutcomeNotApplicable {
		t.Fatalf("未安装 cline 时 documents outcome = %q, want not_applicable", documents.Outcome)
	}
}

func TestDiscoverScopeOutcomesWithInstallEvidence(t *testing.T) {
	home := t.TempDir()
	// 真实的扩展安装证据同样满足 hasEvidence，验证安装路径（而非仅 ~/.cline
	// 使用证据）也能把平台限制与 Documents 缺口区分开。
	writeFile(t, filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.26", "package.json"),
		`{"version":"4.1.26"}`, 0o600)
	opts := testOptions(home)
	opts.GOOS = "windows"
	snap := discoverWith(context.Background(), opts)

	if !hasAgentInstallEvidence(snap.Assets) {
		t.Fatalf("扩展安装应产生 cline: 前缀的 agent 资产: %+v", snap.Assets)
	}
	desktop, ok := scopeByKey(snap, "cline-desktop")
	if !ok {
		t.Fatal("非 darwin 应产生 cline-desktop scope")
	}
	if desktop.Outcome != inventory.ScopeOutcomeUnsupported {
		t.Fatalf("有安装证据但平台不支持时 desktop outcome = %q, want unsupported", desktop.Outcome)
	}
	documents, ok := scopeByKey(snap, "cline-documents")
	if !ok {
		t.Fatal("Windows 无 Documents 目录时应产生 cline-documents scope")
	}
	if documents.Outcome != inventory.ScopeOutcomePartial {
		t.Fatalf("有安装证据但定位不到 Documents 时 outcome = %q, want partial", documents.Outcome)
	}
}

// hasAgentInstallEvidence 复述 discoverWith 的 hasEvidence 判据，用于断言测试
// 输入确实构造出了安装证据，避免用例空转。
func hasAgentInstallEvidence(assets []inventory.Asset) bool {
	for _, a := range assets {
		if a.AssetType == inventory.AssetAgent && strings.HasPrefix(a.SourceKey, "cline:install:") {
			return true
		}
	}
	return false
}

func TestDiscoverScopeOutcomesWithUsageEvidence(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".cline", "data", "globalState.json"), `{"hooksEnabled":true}`, 0o600)
	opts := testOptions(home)
	opts.GOOS = "windows"
	snap := discoverWith(context.Background(), opts)

	desktop, ok := scopeByKey(snap, "cline-desktop")
	if !ok {
		t.Fatal("非 darwin 应产生 cline-desktop scope")
	}
	if desktop.Outcome != inventory.ScopeOutcomeUnsupported {
		t.Fatalf("产品在用但平台不支持时 desktop outcome = %q, want unsupported", desktop.Outcome)
	}
	documents, ok := scopeByKey(snap, "cline-documents")
	if !ok {
		t.Fatal("Windows 无 Documents 目录时应产生 cline-documents scope")
	}
	if documents.Outcome != inventory.ScopeOutcomePartial {
		t.Fatalf("产品在用但定位不到 Documents 时 outcome = %q, want partial", documents.Outcome)
	}
}

// TestDocumentsDirLinuxFollowsXDG 断言 Linux 按目标用户 user-dirs.dirs 的
// XDG_DOCUMENTS_DIR 解析 Documents 目录，未配置或相对路径时回退 $HOME：
// 2026-12-11 Cline 4.1.28 实测全局 Hook 目录是 $HOME/Cline/Hooks。
func TestDocumentsDirLinuxFollowsXDG(t *testing.T) {
	setXDGUserDir(t, true)
	home := t.TempDir()
	got, ok := DocumentsDir(home, "linux")
	if !ok || got != home {
		t.Fatalf("未配置 XDG_DOCUMENTS_DIR 时应回退 $HOME，得到 %q/%v", got, ok)
	}

	writeFile(t, filepath.Join(home, ".config", "user-dirs.dirs"),
		"# xdg-user-dirs\nXDG_DOCUMENTS_DIR=\"$HOME/Documents\"\n", 0o600)
	got, ok = DocumentsDir(home, "linux")
	if !ok || got != filepath.Join(home, "Documents") {
		t.Fatalf("配置 XDG_DOCUMENTS_DIR 后 = %q/%v", got, ok)
	}

	writeFile(t, filepath.Join(home, ".config", "user-dirs.dirs"),
		"XDG_DOCUMENTS_DIR=\"relative/Docs\"\n", 0o600)
	got, ok = DocumentsDir(home, "linux")
	if !ok || got != home {
		t.Fatalf("非法 XDG_DOCUMENTS_DIR 应回退 $HOME，得到 %q/%v", got, ok)
	}
}

// TestDocumentsDirLinuxFallsBackWithoutXdgUserDir 断言 xdg-user-dir 不可用时
// 与 Cline getDocumentsPath() 一致回退 ~/Documents，而不是 $HOME。
func TestDocumentsDirLinuxFallsBackWithoutXdgUserDir(t *testing.T) {
	setXDGUserDir(t, false)
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".config", "user-dirs.dirs"),
		"XDG_DOCUMENTS_DIR=\"$HOME/Documents\"\n", 0o600)
	got, ok := DocumentsDir(home, "linux")
	if !ok || got != filepath.Join(home, "Documents") {
		t.Fatalf("xdg-user-dir 不可用时应回退 ~/Documents，得到 %q/%v", got, ok)
	}
}

func setXDGUserDir(t *testing.T, available bool) {
	t.Helper()
	previous := xdgUserDirLookup
	xdgUserDirLookup = func() bool { return available }
	t.Cleanup(func() { xdgUserDirLookup = previous })
}
