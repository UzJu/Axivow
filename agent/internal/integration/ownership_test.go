package integration

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
)

type chownCall struct {
	path string
	uid  int
	gid  int
}

func TestInstallOwnershipRestoresCapturedAndHomeOwners(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 所有权由 ACL 管理")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(dir, "hooks.json")
	fresh := filepath.Join(dir, "new.json")
	for _, path := range []string{settings, fresh} {
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	homeOwner := managedOwner{uid: 501, gid: 20}
	original := managedOwner{uid: 777, gid: 888}
	o := NewInstallOwnership(home)
	o.enabled = true
	o.statOwner = func(path string) (managedOwner, bool) {
		switch filepath.Clean(path) {
		case filepath.Clean(home):
			return homeOwner, true
		case filepath.Clean(settings):
			return original, true
		default:
			return homeOwner, true
		}
	}
	var calls []chownCall
	o.chown = func(path string, uid, gid int) error {
		calls = append(calls, chownCall{path: filepath.Clean(path), uid: uid, gid: gid})
		return nil
	}

	managed := []string{settings, dir}
	o.Capture(managed...)
	// Install 后 fresh 是新建文件；settings 被 root 读改写但原本属于用户。
	if fixes := o.Restore(append(managed, fresh)...); len(fixes) != 0 {
		t.Fatalf("Restore 失败: %v", fixes)
	}

	if got := chownFor(calls, settings); got != original {
		t.Fatalf("settings 属主 = %+v, want 原属主 %+v", got, original)
	}
	if got := chownFor(calls, fresh); got != homeOwner {
		t.Fatalf("新建文件属主 = %+v, want home 属主 %+v", got, homeOwner)
	}
	if got := chownFor(calls, dir); got != homeOwner {
		t.Fatalf("目录属主 = %+v, want home 属主 %+v", got, homeOwner)
	}
	if got := chownFor(calls, home); got != (managedOwner{}) {
		t.Fatalf("不得 chown home 本身: %+v", got)
	}
}

func TestInstallOwnershipOnlyTouchesManagedPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 所有权由 ACL 管理")
	}
	home := t.TempDir()
	outside := filepath.Join(t.TempDir(), "foreign.json")
	if err := os.WriteFile(outside, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	insideDir := filepath.Join(home, ".cursor")
	if err := os.MkdirAll(insideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(insideDir, "hooks.json")
	if err := os.WriteFile(inside, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	o := NewInstallOwnership(home)
	o.enabled = true
	o.statOwner = func(string) (managedOwner, bool) { return managedOwner{uid: 1, gid: 2}, true }
	var calls []chownCall
	o.chown = func(path string, uid, gid int) error {
		calls = append(calls, chownCall{path: filepath.Clean(path), uid: uid, gid: gid})
		return nil
	}
	o.Capture(inside, outside)
	o.Restore(inside, outside)
	if got := chownFor(calls, outside); got != (managedOwner{}) {
		t.Fatalf("home 外路径不得被 chown: %+v", calls)
	}
	if got := chownFor(calls, inside); got.uid != 1 || got.gid != 2 {
		t.Fatalf("home 内路径未被 chown: %+v", calls)
	}
}

func TestInstallOwnershipReportsChownFailures(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".hermes", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := NewInstallOwnership(home)
	o.enabled = true
	o.statOwner = func(string) (managedOwner, bool) { return managedOwner{uid: 10, gid: 11}, true }
	o.chown = func(string, int, int) error { return errors.New("operation not permitted") }

	o.Capture(path)
	fixes := o.Restore(path)
	if len(fixes) == 0 {
		t.Fatal("chown 失败必须返回给安装报告")
	}
}

func TestInstallOwnershipDisabledIsNoop(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "x.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := NewInstallOwnership(home)
	o.enabled = false
	called := false
	o.chown = func(string, int, int) error { called = true; return nil }
	o.Capture(path)
	if fixes := o.Restore(path); len(fixes) != 0 {
		t.Fatalf("未启用时不应失败: %v", fixes)
	}
	if called {
		t.Fatal("未启用时不应调用 chown")
	}
}

func TestManagedInstallPathsIncludeSettingsAndStateDirs(t *testing.T) {
	home := t.TempDir()
	paths := InstallPaths{
		SettingsPath:     filepath.Join(home, ".codex", "hooks.json"),
		ProductStatePath: filepath.Join(home, ".axivow", "codex-integration.json"),
	}
	got := ManagedInstallPaths(mustAdapter(t, "codex"), InstallOptions{Home: home}, paths)
	want := map[string]bool{
		filepath.Join(home, ".codex", "hooks.json"):              true,
		filepath.Join(home, ".codex"):                            true,
		filepath.Join(home, ".axivow", "codex-integration.json"): true,
		filepath.Join(home, ".axivow"):                           true,
	}
	seen := map[string]bool{}
	for _, path := range got {
		seen[filepath.Clean(path)] = true
	}
	for path := range want {
		if !seen[path] {
			t.Fatalf("ManagedInstallPaths 缺少 %s: %v", path, got)
		}
	}
	if seen[filepath.Clean(home)] {
		t.Fatal("不得把 home 本身列入 managed paths")
	}
}

// mustAdapter returns a registered built-in adapter for a product ID.
func mustAdapter(t *testing.T, id string) Adapter {
	t.Helper()
	agentAdapter, ok := DefaultAdapters().Get(adapter.ProductID(id))
	if !ok {
		t.Fatalf("未注册 %s adapter", id)
	}
	return agentAdapter
}

func chownFor(calls []chownCall, path string) managedOwner {
	path = filepath.Clean(path)
	for _, call := range calls {
		if call.path == path {
			return managedOwner{uid: call.uid, gid: call.gid}
		}
	}
	return managedOwner{}
}

// TestClaudeModsTreeRecursiveOwnership 覆盖 Claude Mods 插件树：树内每个文件/
// 目录都要恢复属主，共享的 ~/.claude/skills 不得被 chown。
func TestClaudeModsTreeRecursiveOwnership(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 所有权由 ACL 管理")
	}
	home := t.TempDir()
	skills := filepath.Join(home, ".claude", "skills")
	tree := claudecode.ModsPluginDir(filepath.Join(home, ".claude"))
	nested := filepath.Join(tree, "lib")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	pluginJSON := filepath.Join(tree, "plugin.json")
	nestedJS := filepath.Join(nested, "index.js")
	keep := filepath.Join(skills, "keep.txt")
	for path, body := range map[string]string{
		pluginJSON: "{}",
		nestedJS:   "export default 1;",
		keep:       "user skill",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	homeOwner := managedOwner{uid: 501, gid: 20}
	original := managedOwner{uid: 777, gid: 888}
	o := NewInstallOwnership(home)
	o.enabled = true
	o.statOwner = func(path string) (managedOwner, bool) {
		switch filepath.Clean(path) {
		case filepath.Clean(home):
			return homeOwner, true
		case filepath.Clean(nestedJS):
			return original, true
		default:
			return homeOwner, true
		}
	}
	var calls []chownCall
	o.chown = func(path string, uid, gid int) error {
		calls = append(calls, chownCall{path: filepath.Clean(path), uid: uid, gid: gid})
		return nil
	}

	o.CaptureTree(tree)
	fresh := filepath.Join(nested, "new.js")
	if err := os.WriteFile(fresh, []byte("export default 2;"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fixes := o.Restore(tree); len(fixes) != 0 {
		t.Fatalf("Restore tree 失败: %v", fixes)
	}

	for _, path := range []string{tree, pluginJSON, nested, nestedJS, fresh} {
		if got := chownFor(calls, path); got == (managedOwner{}) {
			t.Fatalf("插件树路径未被 chown: %s (%v)", path, calls)
		}
	}
	if got := chownFor(calls, nestedJS); got != original {
		t.Fatalf("已存在文件应恢复原属主: %+v, want %+v", got, original)
	}
	if got := chownFor(calls, fresh); got != homeOwner {
		t.Fatalf("新文件应归 home 属主: %+v, want %+v", got, homeOwner)
	}
	if got := chownFor(calls, skills); got != (managedOwner{}) {
		t.Fatalf("不得 chown ~/.claude/skills: %+v", got)
	}
	if got := chownFor(calls, keep); got != (managedOwner{}) {
		t.Fatalf("不得 chown skills 下用户文件: %+v", got)
	}
}

func TestClaudeModsManagedPathsExcludeSharedClaudeDirs(t *testing.T) {
	home := t.TempDir()
	paths := InstallPaths{
		SettingsPath:     filepath.Join(home, ".claude", "settings.json"),
		ProductStatePath: filepath.Join(home, ".axivow", "mods-bridge.json"),
	}
	got := ManagedInstallPaths(mustAdapter(t, "claude-code"), InstallOptions{Home: home}, paths)
	seen := map[string]bool{}
	for _, path := range got {
		seen[filepath.Clean(path)] = true
	}
	pluginDir := filepath.Clean(claudecode.ModsPluginDir(filepath.Join(home, ".claude")))
	if !seen[pluginDir] {
		t.Fatalf("ManagedInstallPaths 缺少 Mods 插件目录 %s: %v", pluginDir, got)
	}
	for _, banned := range []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".claude", "skills"),
	} {
		if seen[filepath.Clean(banned)] {
			t.Fatalf("不得把共享目录列入 managed paths: %s (%v)", banned, got)
		}
	}
}

// TestInstallOwnershipRepairsHistoricalRootOwner 验证本次安装前已被写成 root
// 的 managed 文件会改为 home 属主，从而修复既有坏状态。
func TestInstallOwnershipRepairsHistoricalRootOwner(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := NewInstallOwnership(home)
	o.enabled = true
	o.statOwner = func(p string) (managedOwner, bool) {
		if filepath.Clean(p) == filepath.Clean(home) {
			return managedOwner{uid: 501, gid: 20}, true
		}
		return managedOwner{uid: 0, gid: 0}, true
	}
	var calls []chownCall
	o.chown = func(p string, uid, gid int) error {
		calls = append(calls, chownCall{path: filepath.Clean(p), uid: uid, gid: gid})
		return nil
	}
	o.Capture(path)
	o.Restore(path)
	if got := chownFor(calls, path); got != (managedOwner{uid: 501, gid: 20}) {
		t.Fatalf("历史 root 文件应修复为 home 属主: %+v", got)
	}
}

// TestInstallOwnershipKeepsUserOwner 验证原本属于用户的文件仍恢复其原属主。
func TestInstallOwnershipKeepsUserOwner(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".hermes", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := NewInstallOwnership(home)
	o.enabled = true
	o.statOwner = func(p string) (managedOwner, bool) {
		if filepath.Clean(p) == filepath.Clean(home) {
			return managedOwner{uid: 501, gid: 20}, true
		}
		return managedOwner{uid: 777, gid: 888}, true
	}
	var calls []chownCall
	o.chown = func(p string, uid, gid int) error {
		calls = append(calls, chownCall{path: filepath.Clean(p), uid: uid, gid: gid})
		return nil
	}
	o.Capture(path)
	o.Restore(path)
	if got := chownFor(calls, path); got != (managedOwner{uid: 777, gid: 888}) {
		t.Fatalf("用户文件应保持原属主: %+v", got)
	}
}

// TestInstallOwnershipChownsAxivowBackups 验证只匹配 <settings>.axivow.*.bak
// 的备份，其他 .bak 或无关文件不受影响。
func TestInstallOwnershipChownsAxivowBackups(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".cursor", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := NewInstallOwnership(home)
	o.enabled = true
	homeOwner := managedOwner{uid: 501, gid: 20}
	o.statOwner = func(string) (managedOwner, bool) { return homeOwner, true }
	var calls []chownCall
	o.chown = func(p string, uid, gid int) error {
		calls = append(calls, chownCall{path: filepath.Clean(p), uid: uid, gid: gid})
		return nil
	}

	o.Capture(path)
	backup := path + ".axivow.20260101T000000.000000000.bak"
	otherBak := path + ".bak"
	unrelated := filepath.Join(filepath.Dir(path), "other.json.axivow.20260101T000000.000000000.bak")
	for _, p := range []string{backup, otherBak, unrelated} {
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if fixes := o.Restore(path); len(fixes) != 0 {
		t.Fatalf("Restore 失败: %v", fixes)
	}
	if got := chownFor(calls, backup); got != homeOwner {
		t.Fatalf("Axivow 备份应归 home 属主: %+v (%v)", got, calls)
	}
	if got := chownFor(calls, otherBak); got != (managedOwner{}) {
		t.Fatalf("普通 .bak 不得被 chown: %+v", got)
	}
	if got := chownFor(calls, unrelated); got != (managedOwner{}) {
		t.Fatalf("无关备份不得被 chown: %+v", got)
	}
}

// TestInstallOwnershipSkipsSymlinks 验证符号链接本身及其目标都不会被 chown，
// 也不会通过符号链接目录递归到 home 之外。
func TestInstallOwnershipSkipsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 符号链接与 ACL 行为不同")
	}
	home := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(outside, "target")
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideChild := filepath.Join(outsideDir, "child.txt")
	if err := os.WriteFile(outsideChild, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}

	qoder := filepath.Join(home, ".qoder")
	if err := os.MkdirAll(qoder, 0o700); err != nil {
		t.Fatal(err)
	}
	regular := filepath.Join(qoder, "settings.json")
	if err := os.WriteFile(regular, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(qoder, "link.json")
	linkDir := filepath.Join(qoder, "linkdir")
	if err := os.Symlink(secret, linkFile); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, linkDir); err != nil {
		t.Fatal(err)
	}

	tree := claudecode.ModsPluginDir(filepath.Join(home, ".claude"))
	if err := os.MkdirAll(tree, 0o700); err != nil {
		t.Fatal(err)
	}
	plugin := filepath.Join(tree, "plugin.json")
	if err := os.WriteFile(plugin, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	treeLink := filepath.Join(tree, "link.json")
	treeLinkDir := filepath.Join(tree, "linkdir")
	if err := os.Symlink(secret, treeLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, treeLinkDir); err != nil {
		t.Fatal(err)
	}

	homeOwner := managedOwner{uid: 501, gid: 20}
	o := NewInstallOwnership(home)
	o.enabled = true
	o.statOwner = func(string) (managedOwner, bool) { return homeOwner, true }
	var calls []chownCall
	o.chown = func(p string, uid, gid int) error {
		calls = append(calls, chownCall{path: filepath.Clean(p), uid: uid, gid: gid})
		return nil
	}

	for _, p := range []string{linkFile, linkDir, treeLink, treeLinkDir} {
		if o.managedPath(p) {
			t.Fatalf("符号链接不应被视为 managed path: %s", p)
		}
	}
	if !o.managedPath(regular) || !o.managedPath(plugin) {
		t.Fatal("正常受管文件应通过 managedPath")
	}
	// 父目录是符号链接时，解析后已离开 home。
	symlinkParent := filepath.Join(home, ".cursor-link")
	if err := os.Symlink(outsideDir, symlinkParent); err != nil {
		t.Fatal(err)
	}
	if o.managedPath(filepath.Join(symlinkParent, "hooks.json")) {
		t.Fatal("父目录符号链接指向 home 外时不得视为 managed path")
	}

	o.Capture(regular, linkFile, linkDir)
	o.CaptureTree(tree)
	if fixes := o.Restore(regular, linkFile, linkDir, tree); len(fixes) != 0 {
		t.Fatalf("Restore 失败: %v", fixes)
	}

	if got := chownFor(calls, regular); got != homeOwner {
		t.Fatalf("正常文件应归 home 属主: %+v", got)
	}
	if got := chownFor(calls, plugin); got != homeOwner {
		t.Fatalf("插件树内正常文件应归 home 属主: %+v", got)
	}
	for _, p := range []string{linkFile, linkDir, treeLink, treeLinkDir, secret, outsideChild} {
		if got := chownFor(calls, p); got != (managedOwner{}) {
			t.Fatalf("符号链接或外部目标不得被 chown: %s -> %+v (%v)", p, got, calls)
		}
	}
}
