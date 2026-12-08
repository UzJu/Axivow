//go:build linux || darwin

package claudecode

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestUnixLiveClaudeHook(t *testing.T) {
	const session = "live-launch-fixture"
	switch os.Getenv("AXIVOW_LAUNCH_FIXTURE") {
	case "hook":
		payload, _ := json.Marshal(HookEvent{HookEventName: "SessionStart", SessionID: session, Source: os.Getenv("AXIVOW_LAUNCH_ORIGIN")})
		if err := HandleHook(bytes.NewReader(payload), io.Discard, runtime.PolicyBundle{}, os.Getenv("AXIVOW_LAUNCH_SPOOL"), "fixture"); err != nil {
			t.Fatal(err)
		}
		return
	case "parent":
		if replacement := os.Getenv("AXIVOW_LAUNCH_REPLACEMENT"); replacement != "" {
			path, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, path+".retired"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(os.Getenv("AXIVOW_LAUNCH_HELPER"), "-test.run=^TestUnixLiveClaudeHook$")
		cmd.Env = append(os.Environ(), "AXIVOW_LAUNCH_FIXTURE=hook")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("hook: %v, %s", err, out)
		}
		return
	}
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	install := func(key string) string {
		t.Helper()
		dir := filepath.Join(root, key, "claude", "versions")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "2.1.329")
		if err := os.WriteFile(path, exe, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a, b, replaced := install("first"), install("second"), install("replaced")
	run := func(path, origin, replacement string) *runtime.LaunchImage {
		t.Helper()
		spool := filepath.Join(t.TempDir(), "hook.jsonl")
		cmd := exec.Command(path, "-test.run=^TestUnixLiveClaudeHook$")
		cmd.Env = append(os.Environ(), "AXIVOW_LAUNCH_FIXTURE=parent", "AXIVOW_LAUNCH_HELPER="+helper,
			"AXIVOW_LAUNCH_ORIGIN="+origin, "AXIVOW_LAUNCH_SPOOL="+spool, "AXIVOW_LAUNCH_REPLACEMENT="+replacement)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("parent: %v, %s", err, out)
		}
		events, _, err := runtime.ReadEventRecords(spool, 0)
		if err != nil || len(events) != 1 {
			t.Fatalf("events: %+v %v", events, err)
		}
		event := events[0]
		if event.ProductVersion != "" || event.NativeSessionID != session || event.NativeEventName != "SessionStart" {
			t.Fatalf("bad session evidence: %+v", event)
		}
		return event.LaunchImage
	}
	first, second, resume := run(a, "startup", ""), run(b, "startup", ""), run(a, "resume", "")
	for i, image := range []*runtime.LaunchImage{first, second, resume} {
		want := []string{a, b, a}[i]
		if image == nil || image.Path != want || image.ReleaseHint != "2.1.329" || image.ObservedAt.IsZero() || image.Size != int64(len(exe)) || image.Source != unixLaunchSource {
			t.Fatalf("case %d path %s: %+v", i, want, image)
		}
		t.Logf("case %d path=%s launch=%s source=%s", i, image.Path, image.InstanceID, image.Source)
	}
	if first.InstanceID == second.InstanceID || first.InstanceID == resume.InstanceID || second.InstanceID == resume.InstanceID {
		t.Fatal("launch IDs collided")
	}
	if got := run(replaced, "resume", install("same-bytes-replacement")); got != nil {
		t.Fatalf("replacement reported evidence: %+v", got)
	}
}
