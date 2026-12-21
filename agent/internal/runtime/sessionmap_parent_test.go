package runtime

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// A same-session client restart within the 30-second reuse window must not
// reuse the previous client: the hook parent PID changes, so RecordHookSessionPID
// drops the cached client and background resolution re-enumerates immediately.
func TestFreshClientCacheBoundToHookParentPID(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	const sessionID = "sess-parent-rebind"
	parentPID := 9100
	restoreParent := SetHookParentPIDForTest(func() int { return parentPID })
	defer restoreParent()

	var calls int32
	restoreEnum := SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		calls++
		if calls == 1 {
			return []platform.Process{
				testProc(4200, 4190, "axivow-agent"),
				testProc(4190, 4180, "sh"),
				testProc(4180, 4170, "codex"),
			}, nil
		}
		return []platform.Process{
			testProc(4400, 4390, "axivow-agent"),
			testProc(4390, 5180, "sh"),
			testProc(5180, 5170, "codex"),
		}, nil
	})
	defer restoreEnum()

	ctx := context.Background()
	if err := RecordHookSessionPID(spool, sessionID, ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	if err := ResolveSessionClientPIDContextFrom(ctx, spool, sessionID, ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	first, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || first.ClientPID != 4180 || first.HookParentPID != parentPID ||
		first.ClientHookParentPID != parentPID {
		t.Fatalf("首次解析异常: calls=%d rec=%+v", calls, first)
	}

	// Same client, same parent, new hook PID within reuse window: no enumeration.
	if err := RecordHookSessionPID(spool, sessionID, ProductCodex, 4300); err != nil {
		t.Fatal(err)
	}
	if err := ResolveSessionClientPIDContextFrom(ctx, spool, sessionID, ProductCodex, 4300); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("同客户端复用不应枚举，实际 %d 次", calls)
	}

	// New client instance, same session, within 30 seconds: parent changes.
	parentPID = 9200
	if err := RecordHookSessionPID(spool, sessionID, ProductCodex, 4400); err != nil {
		t.Fatal(err)
	}
	bound, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if bound.EffectivePIDKind() != PIDKindHook || bound.PID != 4400 || bound.ClientPID != 0 ||
		bound.HookParentPID != 9200 {
		t.Fatalf("父进程变化后应立即丢弃旧 client 缓存: %+v", bound)
	}
	if err := ResolveSessionClientPIDContextFrom(ctx, spool, sessionID, ProductCodex, 4400); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("新客户端实例应立即重新解析，实际 %d 次", calls)
	}
	resolved, err := LoadSessionPID(filepath.Dir(spool), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.ClientPID != 5180 || resolved.EffectivePIDKind() != PIDKindClient ||
		resolved.HookParentPID != 9200 || resolved.ClientHookParentPID != 9200 {
		t.Fatalf("新客户端解析结果异常: %+v", resolved)
	}
}
