package procinspect

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestMatcherFor(t *testing.T) {
	cases := []struct {
		name    string
		product string
		proc    platform.Process
		want    bool
	}{
		{"claude executable", "claude-code", platform.Process{Executable: "/usr/local/bin/claude"}, true},
		{"claude name fallback", "claude-code", platform.Process{Name: "claude.exe"}, true},
		{"claude unrelated", "claude-code", platform.Process{Executable: "/usr/bin/python3"}, false},
		{"codex", "codex", platform.Process{Executable: "/usr/local/bin/codex"}, true},
		{"codex not claude", "codex", platform.Process{Executable: "/usr/local/bin/claude"}, false},
		{"cursor lowercase exact", "cursor", platform.Process{Executable: "/usr/local/bin/cursor"}, true},
		{"cursor app", "cursor", platform.Process{Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"}, true},
		{"cursor helper", "cursor", platform.Process{Name: "Cursor Helper (Renderer)"}, true},
		{"cursor agent", "cursor", platform.Process{Executable: "/usr/local/bin/cursor-agent"}, true},
		{"xcursorgen", "cursor", platform.Process{Executable: "/usr/bin/xcursorgen"}, false},
		{"cursor not claude", "cursor", platform.Process{Executable: "/usr/local/bin/claude"}, false},
		{"empty process", "cursor", platform.Process{}, false},
	}
	for _, c := range cases {
		match := MatcherFor(c.product)
		if match == nil {
			t.Fatalf("%s: matcher for %q is nil", c.name, c.product)
		}
		if got := match(c.proc); got != c.want {
			t.Fatalf("%s: match=%v, want %v", c.name, got, c.want)
		}
	}
	if MatcherFor("hermes") != nil {
		t.Fatal("未知产品不得返回默认匹配器")
	}
	if MatcherFor("") != nil {
		t.Fatal("空产品不得返回默认匹配器")
	}
}

func TestResolveProductPIDFollowsParentChain(t *testing.T) {
	procs := []platform.Process{
		{PID: 100, PPID: 200, Executable: "/opt/axivow/axivow-agent"},
		{PID: 200, PPID: 300, Executable: "/bin/zsh"},
		{PID: 300, PPID: 1, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
		{PID: 1, PPID: 0, Executable: "/sbin/launchd"},
	}
	pid, ok := ResolveProductPID("cursor", 100, staticEnumerator(procs))
	if !ok || pid != 300 {
		t.Fatalf("ResolveProductPID = (%d, %v)，期望 (300, true)", pid, ok)
	}
}

func TestResolveProductPIDMatchesStartProcess(t *testing.T) {
	procs := []platform.Process{{PID: 100, PPID: 1, Executable: "/usr/local/bin/codex"}}
	pid, ok := ResolveProductPID("codex", 100, staticEnumerator(procs))
	if !ok || pid != 100 {
		t.Fatalf("ResolveProductPID = (%d, %v)，期望 (100, true)", pid, ok)
	}
}

func TestResolveProductPIDMissReturnsFalse(t *testing.T) {
	procs := []platform.Process{
		{PID: 100, PPID: 200, Executable: "/opt/axivow/axivow-agent"},
		{PID: 200, PPID: 1, Executable: "/usr/bin/python3"},
		{PID: 1, PPID: 0, Executable: "/sbin/launchd"},
	}
	if pid, ok := ResolveProductPID("cursor", 100, staticEnumerator(procs)); ok || pid != 0 {
		t.Fatalf("ResolveProductPID = (%d, %v)，期望未命中", pid, ok)
	}
}

func TestResolveProductPIDUnknownProduct(t *testing.T) {
	procs := []platform.Process{{PID: 100, PPID: 1, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"}}
	if pid, ok := ResolveProductPID("hermes", 100, staticEnumerator(procs)); ok || pid != 0 {
		t.Fatalf("未知产品不得解析: (%d, %v)", pid, ok)
	}
}

func TestResolveProductPIDStopsAtDepthLimitAndCycles(t *testing.T) {
	procs := []platform.Process{
		{PID: 100, PPID: 101, Executable: "/opt/axivow/axivow-agent"},
		{PID: 101, PPID: 102, Executable: "/bin/sh"},
		{PID: 102, PPID: 103, Executable: "/bin/sh"},
		{PID: 103, PPID: 104, Executable: "/bin/sh"},
		{PID: 104, PPID: 105, Executable: "/bin/sh"},
		{PID: 105, PPID: 106, Executable: "/bin/sh"},
		{PID: 106, PPID: 107, Executable: "/bin/sh"},
		{PID: 107, PPID: 108, Executable: "/bin/sh"},
		{PID: 108, PPID: 109, Executable: "/bin/sh"},
		{PID: 109, PPID: 110, Executable: "/bin/sh"},
		{PID: 110, PPID: 0, Executable: "/Applications/Cursor.app/Contents/MacOS/Cursor"},
	}
	if pid, ok := ResolveProductPID("cursor", 100, staticEnumerator(procs)); ok || pid != 0 {
		t.Fatalf("超过 8 层不得继续解析: (%d, %v)", pid, ok)
	}
	cycle := []platform.Process{
		{PID: 100, PPID: 101, Executable: "/opt/axivow/axivow-agent"},
		{PID: 101, PPID: 100, Executable: "/bin/sh"},
	}
	if pid, ok := ResolveProductPID("cursor", 100, staticEnumerator(cycle)); ok || pid != 0 {
		t.Fatalf("PPID 循环必须终止: (%d, %v)", pid, ok)
	}
}

func TestResolveProductPIDEnumeratorError(t *testing.T) {
	enumerate := func(context.Context) ([]platform.Process, error) {
		return nil, errors.New("permission denied")
	}
	if pid, ok := ResolveProductPID("cursor", 100, enumerate); ok || pid != 0 {
		t.Fatalf("枚举失败不得返回 PID: (%d, %v)", pid, ok)
	}
}

func staticEnumerator(procs []platform.Process) func(context.Context) ([]platform.Process, error) {
	return func(context.Context) ([]platform.Process, error) { return procs, nil }
}
