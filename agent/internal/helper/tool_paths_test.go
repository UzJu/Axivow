package helper

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testPathStyle() string {
	if runtime.GOOS == "windows" {
		return pathStyleWindows
	}
	return pathStylePosix
}

// 带符号链接的临时目录树：
//
//	root/real/project/a.txt
//	root/link -> root/real      （link/project/a.txt 与 real/project/a.txt 同一对象）
func symlinkFixture(t *testing.T) (root, realDir, linkPath string) {
	t.Helper()
	root = physicalTestTempDir(t)
	realDir = filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(realDir, "project"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "project", "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath = filepath.Join(root, "link")
	if err := os.Symlink(realDir, linkPath); err != nil {
		t.Skipf("本环境无法建立符号链接，符号链接用例未验证: %v", err)
	}
	return root, realDir, linkPath
}

func TestResolveToolPathsAbsoluteAndRelative(t *testing.T) {
	root := physicalTestTempDir(t)
	abs := filepath.Join(root, "a.txt")
	if err := os.WriteFile(abs, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	style := testPathStyle()

	absolute := resolveToolPaths(style, map[string]any{"file_path": abs}, "")
	if absolute.State != pathResolutionResolved || len(absolute.Paths) != 1 || absolute.Paths[0] != abs {
		t.Fatalf("绝对路径解析 = %#v", absolute)
	}

	// 相对路径只基于可信 cwd 解析。
	relative := resolveToolPaths(style, map[string]any{"file_path": "a.txt"}, root)
	if relative.State != pathResolutionResolved || len(relative.Paths) != 1 || relative.Paths[0] != abs {
		t.Fatalf("相对路径 + cwd 解析 = %#v", relative)
	}

	// 没有 cwd 时不得填成 helper 自己的 cwd。
	missingCWD := resolveToolPaths(style, map[string]any{"file_path": "a.txt"}, "")
	if missingCWD.State != pathResolutionUnresolved || len(missingCWD.Paths) != 0 {
		t.Fatalf("缺少 cwd 必须 unresolved 且不携带路径: %#v", missingCWD)
	}
	if missingCWD.Reason != "cwd_unknown" {
		t.Fatalf("reason = %q", missingCWD.Reason)
	}

	// cwd 本身不是绝对路径时同样不可信。
	badCWD := resolveToolPaths(style, map[string]any{"file_path": "a.txt"}, "relative/dir")
	if badCWD.State != pathResolutionUnresolved {
		t.Fatalf("相对 cwd 必须 unresolved: %#v", badCWD)
	}
}

// 已存在对象解析符号链接；解析后的目标不再指向链接路径。
func TestResolveToolPathsResolvesSymlink(t *testing.T) {
	_, realDir, linkPath := symlinkFixture(t)
	style := testPathStyle()
	input := map[string]any{"file_path": filepath.Join(linkPath, "project", "a.txt")}
	resolution := resolveToolPaths(style, input, "")
	if resolution.State != pathResolutionResolved || len(resolution.Paths) != 1 {
		t.Fatalf("符号链接解析 = %#v", resolution)
	}
	want := filepath.Join(realDir, "project", "a.txt")
	if resolution.Paths[0] != want {
		t.Fatalf("解析结果 = %q，期望 %q", resolution.Paths[0], want)
	}
	if strings.Contains(resolution.Paths[0], linkPath) {
		t.Fatalf("解析结果仍含链接路径: %q", resolution.Paths[0])
	}
}

// 父目录是符号链接时，`..` 必须按真实目录解析，不能被词法 Clean 骗过。
func TestResolveToolPathsDotDotThroughSymlink(t *testing.T) {
	_, realDir, linkPath := symlinkFixture(t)
	style := testPathStyle()
	// link/project/.. 实际是 real/project/.. == real，而不是 root/link/..
	input := map[string]any{"file_path": filepath.Join(linkPath, "project", "..", "b.txt")}
	resolution := resolveToolPaths(style, input, "")
	if resolution.State != pathResolutionResolved || len(resolution.Paths) != 1 {
		t.Fatalf("`..` 解析 = %#v", resolution)
	}
	want := filepath.Join(realDir, "b.txt")
	if resolution.Paths[0] != want {
		t.Fatalf("`..` 解析结果 = %q，期望 %q", resolution.Paths[0], want)
	}
}

// 不存在的写入目标解析最近存在的父目录后追加未创建部分。
func TestResolveToolPathsNewObjectUsesExistingParent(t *testing.T) {
	root := physicalTestTempDir(t)
	style := testPathStyle()
	newFile := filepath.Join(root, "sub", "created.txt")
	resolution := resolveToolPaths(style, map[string]any{"file_path": newFile}, "")
	if resolution.State != pathResolutionResolved || len(resolution.Paths) != 1 {
		t.Fatalf("新对象解析 = %#v", resolution)
	}
	if resolution.Paths[0] != newFile {
		t.Fatalf("新对象解析结果 = %q，期望 %q", resolution.Paths[0], newFile)
	}
}

// 通配、NUL、设备命名空间不展开、不转换，显式标记不可解析。
func TestResolveToolPathsRejectsUnsupportedForms(t *testing.T) {
	style := testPathStyle()
	root := physicalTestTempDir(t)
	inputs := [][]string{
		{filepath.Join(root, "*")},
		{filepath.Join(root, "a?b")},
		{filepath.Join(root, "a") + "\x00b"},
		{"~/secrets/id_rsa"},
		{"~"},
	}
	if style == pathStyleWindows {
		inputs = append(inputs, []string{`\\?\C:\work\a.txt`}, []string{`\\.\PhysicalDrive0`})
	}
	for _, paths := range inputs {
		input := map[string]any{"file_path": paths[0]}
		resolution := resolveToolPaths(style, input, "")
		if resolution.State != pathResolutionUnresolved || len(resolution.Paths) != 0 {
			t.Fatalf("不支持的路径形式 %q 应 unresolved: %#v", paths[0], resolution)
		}
	}
}

// 多个目标中任一不可解析，整次解析不可用；不能只上报已解析的那一项。
func TestResolveToolPathsAnyFailureMakesWholeRequestUnresolved(t *testing.T) {
	root := physicalTestTempDir(t)
	good := filepath.Join(root, "a.txt")
	if err := os.WriteFile(good, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolution := resolveToolPaths(testPathStyle(), map[string]any{"paths": []any{good, "relative.txt"}}, "")
	if resolution.State != pathResolutionUnresolved || len(resolution.Paths) != 0 {
		t.Fatalf("混合路径必须整次 unresolved: %#v", resolution)
	}
}

// 只从产品已知的路径参数取目标，不扫描命令与正文。
func TestResolveToolPathsIgnoresCommandText(t *testing.T) {
	resolution := resolveToolPaths(testPathStyle(), map[string]any{
		"command": "cat /etc/shadow",
		"content": "/etc/shadow",
	}, "")
	if len(resolution.Paths) != 0 {
		t.Fatalf("命令/正文不得被当作目标路径: %#v", resolution)
	}
}

// 事件信封里的 cwd 才可信；工具参数里的 cwd 不参与解析基准。
func TestEventCWDExtraction(t *testing.T) {
	if got := eventCWD(map[string]any{"cwd": "/work"}); got != "/work" {
		t.Fatalf("cwd = %q", got)
	}
	if got := eventCWD(map[string]any{"event": map[string]any{"cwd": "/work2"}}); got != "/work2" {
		t.Fatalf("nested cwd = %q", got)
	}
	if got := eventCWD(map[string]any{"tool_input": map[string]any{"cwd": "/nope"}}); got != "" {
		t.Fatalf("工具参数里的 cwd 不得作为基准: %q", got)
	}
}

func physicalTestTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
