package helper

import (
	"runtime"
	"testing"
)

// 审计 A05 回归：Windows 根相对/盘符相对/设备命名空间不能拼成 cwd 子路径冒充
// 已解析；POSIX 双斜线也不能折叠成 /x。

func TestClassifyWindowsPathForms(t *testing.T) {
	cases := map[string]windowsPathForm{
		`C:\work\a.txt`:      windowsPathAbsolute,
		`c:/work/a.txt`:      windowsPathAbsolute,
		`\\server\share\a`:   windowsPathAbsolute,
		`a.txt`:              windowsPathRelative,
		`.\a.txt`:            windowsPathRelative,
		`..\a.txt`:           windowsPathRelative,
		`\outside.txt`:       windowsPathUnsupported,
		`/outside.txt`:       windowsPathUnsupported,
		`C:outside.txt`:      windowsPathUnsupported,
		`\\?\C:\work\a.txt`:  windowsPathUnsupported,
		`\\.\PhysicalDrive0`: windowsPathUnsupported,
		`a*b.txt`:            windowsPathUnsupported,
		`CON`:                windowsPathUnsupported,
	}
	for path, want := range cases {
		if got := classifyWindowsPath(path); got != want {
			t.Fatalf("%q 分类 = %v，期望 %v", path, got, want)
		}
	}
}

// 根相对、盘符相对与设备路径必须让整次解析 unresolved，而不是报成 cwd 内对象。
func TestResolveToolPathsRejectsWindowsRootRelative(t *testing.T) {
	cwd := `C:\work\allowed`
	for _, path := range []string{
		`\work\outside.txt`,
		`/work/outside.txt`,
		`C:outside.txt`,
		`\\?\C:\work\outside.txt`,
		`\\.\PhysicalDrive0`,
	} {
		resolution := resolveToolPaths(pathStyleWindows, map[string]any{"file_path": path}, cwd)
		if resolution.State != pathResolutionUnresolved || len(resolution.Paths) != 0 {
			t.Fatalf("%q 应 unresolved，实际 %#v", path, resolution)
		}
		if resolution.Reason != "path_form_unsupported" {
			t.Fatalf("%q reason = %q", path, resolution.Reason)
		}
	}
}

// 普通相对路径与盘符绝对路径仍正常解析。
func TestResolveToolPathsStillResolvesSupportedWindowsForms(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires a native Windows filesystem")
	}
	cwd := t.TempDir()
	relative := resolveToolPaths(pathStyleWindows, map[string]any{"file_path": "a.txt"}, cwd)
	if relative.State != pathResolutionResolved || len(relative.Paths) != 1 {
		t.Fatalf("普通相对路径 = %#v", relative)
	}
	absolute := resolveToolPaths(pathStyleWindows, map[string]any{"file_path": cwd + `\a.txt`}, "")
	if absolute.State != pathResolutionResolved || len(absolute.Paths) != 1 {
		t.Fatalf("盘符绝对路径 = %#v", absolute)
	}
}

// POSIX 双斜线不能折叠成单斜线对象。
func TestResolveToolPathsRejectsPosixDoubleSlash(t *testing.T) {
	resolution := resolveToolPaths(pathStylePosix, map[string]any{"file_path": "//srv/secret"}, "")
	if resolution.State != pathResolutionUnresolved || len(resolution.Paths) != 0 {
		t.Fatalf("// 前缀应 unresolved: %#v", resolution)
	}
	ok := resolveToolPaths(pathStylePosix, map[string]any{"file_path": "/srv/secret"}, "")
	if ok.State != pathResolutionResolved || len(ok.Paths) != 1 {
		t.Fatalf("/srv/secret 应解析: %#v", ok)
	}
}
