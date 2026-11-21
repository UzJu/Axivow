package helper

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Codex 压测发现的 S3 回归：路径身份必须逐字节稳定。

// 去空白会改变文件身份：末尾 U+00A0 是文件名的一部分，不能在解析前被删掉。
func TestResolveToolPathsPreservesUnicodeWhitespace(t *testing.T) {
	root := physicalTestTempDir(t)
	style := testPathStyle()
	approved := filepath.Join(root, "approved.txt")
	if err := os.WriteFile(approved, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// Windows 文件名允许尾随 NBSP，但能否创建取决于文件系统；不能创建时
		// 用未创建的目标验证「未被去空白」这一半即可。
		_ = os.WriteFile(approved+" ", []byte("other"), 0o600)
	}
	resolution := resolveToolPaths(style, map[string]any{"file_path": approved + " "}, "")
	if resolution.State != pathResolutionResolved || len(resolution.Paths) != 1 {
		t.Fatalf("解析结果 = %#v", resolution)
	}
	if !strings.HasSuffix(resolution.Paths[0], " ") {
		t.Fatalf("解析结果丢失了尾随 NBSP，文件身份被改变: %q", resolution.Paths[0])
	}
	if resolution.Paths[0] == approved {
		t.Fatalf("带 NBSP 的路径不得折叠成 approved.txt: %q", resolution.Paths[0])
	}

	// 前导空白是文件名的一部分：相对路径按 cwd 解析后必须与无空白路径不同。
	leading := resolveToolPaths(style, map[string]any{"paths": []any{" file.txt"}}, root)
	if leading.State != pathResolutionResolved || len(leading.Paths) != 1 {
		t.Fatalf("前导空白相对路径解析 = %#v", leading)
	}
	plain := resolveToolPaths(style, map[string]any{"paths": []any{"file.txt"}}, root)
	if plain.State != pathResolutionResolved || len(plain.Paths) != 1 {
		t.Fatalf("普通相对路径解析 = %#v", plain)
	}
	if leading.Paths[0] == plain.Paths[0] {
		t.Fatalf("前导空白的路径不得与无空白路径合并: %q", leading.Paths[0])
	}
	if !strings.HasSuffix(leading.Paths[0], string(filepath.Separator)+" file.txt") {
		t.Fatalf("前导空白未被保留: %q", leading.Paths[0])
	}
}

// cwd 本身也是路径身份：尾随 NBSP 的目录不能因为去空白被解析成另一个目录。
func TestResolveToolPathsPreservesCWDIdentity(t *testing.T) {
	root := physicalTestTempDir(t)
	style := testPathStyle()
	cwd := root + " "
	_ = os.MkdirAll(cwd, 0o755)
	resolution := resolveToolPaths(style, map[string]any{"file_path": "secret.txt"}, cwd)
	if resolution.State != pathResolutionResolved || len(resolution.Paths) != 1 {
		t.Fatalf("带 NBSP 的 cwd 解析 = %#v", resolution)
	}
	if !strings.Contains(resolution.Paths[0], " ") {
		t.Fatalf("cwd 的 NBSP 被去掉，解析到了另一个目录: %q", resolution.Paths[0])
	}
	plain := resolveToolPaths(style, map[string]any{"file_path": "secret.txt"}, root)
	if plain.State == pathResolutionResolved && len(plain.Paths) == 1 && plain.Paths[0] == resolution.Paths[0] {
		t.Fatalf("不同 cwd 不得解析到同一路径: %q", resolution.Paths[0])
	}
}

// 链接目录后的 `..` 必须由文件系统解析，不能被 filepath.Join 提前折叠。
// POSIX 才能建立符号链接；Windows 无权限时跳过并明确未验证。
func TestResolveToolPathsSymlinkParentIdentity(t *testing.T) {
	root := physicalTestTempDir(t)
	approved := filepath.Join(root, "approved")
	private := filepath.Join(root, "private")
	if err := os.MkdirAll(filepath.Join(private, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(approved, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(private, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(approved, "link")
	if !makeDirLink(t, link, filepath.Join(private, "child")) {
		t.Skip("本环境无法建立符号链接或目录联接，链接父目录用例未验证")
	}
	// Windows 目录联接在本机不被 EvalSymlinks 解析成目标路径，且 `..` 紧跟
	// 重解析点的形式无法 Lstat；这种环境无法验证链接语义，明确跳过而不是
	// 断言一个未经验证的结果。
	if resolvedLink, err := filepath.EvalSymlinks(link); err != nil || resolvedLink == link {
		t.Skip("本环境的重解析点不被 EvalSymlinks 解析，链接父目录用例未验证")
	}
	// 真实目标：/private/child/.. = /private → /private/secret.txt
	resolution := resolveToolPaths(testPathStyle(), map[string]any{"file_path": link + "/../secret.txt"}, "")
	if resolution.State != pathResolutionResolved || len(resolution.Paths) != 1 {
		t.Fatalf("解析结果 = %#v", resolution)
	}
	if resolution.Paths[0] != secret {
		t.Fatalf("链接后的 `..` 解析结果 = %q，期望 %q（不得折叠成 approved/secret.txt）",
			resolution.Paths[0], secret)
	}
}

// makeDirLink 建立目录链接：优先 os.Symlink；Windows 无权限时退回目录联接
// （mklink /J），它同样是被文件系统解析的重解析点。
func makeDirLink(t *testing.T, link, target string) bool {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return true
	}
	if runtime.GOOS != "windows" {
		return false
	}
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, target)
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}
