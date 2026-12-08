package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestAntigravityRefusesConflictingHookKeys(t *testing.T) {
	home := t.TempDir()
	a := &Antigravity{}
	path := a.Paths(home, "").SettingsPath
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	opts := InstallOptions{Home: home, ExePath: filepath.Join(home, "agent.exe"), AxivowConfigPath: filepath.Join(home, "config.yml"), Hooks: HookSettings{Enabled: true}}
	for _, original := range []string{
		`{"orca-status":{"Stop":[{"command":"keep this"}]},"orca-status":{}}`,
		`{"axivow-agent":{"Stop":[{"type":"command","command":"another user's command"}]}}`,
	} {
		if err := os.WriteFile(path, []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
		if err := a.Install(opts); err == nil {
			t.Fatal("install accepted a conflicting hook")
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != original {
			t.Fatalf("existing configuration changed: %q, %v", got, err)
		}
	}
}

func TestAntigravityManagedHookLifecycle(t *testing.T) {
	home := t.TempDir()
	a := &Antigravity{}
	paths := a.Paths(home, "")
	if err := os.MkdirAll(filepath.Dir(paths.SettingsPath), 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"orca-status":{"Stop":[{"command":"user tool"}]}}`)
	if err := os.WriteFile(paths.SettingsPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	opts := InstallOptions{Home: home, ExePath: filepath.Join(home, "agent.exe"), AxivowConfigPath: filepath.Join(home, "config.yml"), Hooks: HookSettings{Enabled: true}}
	for range 2 {
		if err := a.Install(opts); err != nil {
			t.Fatal(err)
		}
	}
	backups, _ := filepath.Glob(paths.SettingsPath + ".axivow.*.bak")
	if len(backups) != 1 {
		t.Fatalf("backups = %v", backups)
	}
	if err := a.Uninstall(UninstallOptions{Home: home}); err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(paths.SettingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, current); err != nil || !bytes.Equal(compact.Bytes(), original) {
		t.Fatalf("foreign hook changed: %s", current)
	}

	spool := filepath.Join(home, "events.jsonl")
	var result bytes.Buffer
	payload := `{"hookEventName":"PreToolUse","conversationId":"session-1","transcriptPath":"/home/u/.gemini/antigravity-cli/transcript.jsonl","productVersion":"1.5.25","toolCall":{"id":"call-1","name":"run_command"}}`
	if err := a.HandleHook(strings.NewReader(payload), &result, nil, spool, a.InstanceID(home)); err != nil {
		t.Fatal(err)
	}
	events, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil || len(events) != 1 || events[0].Surface != "cli" || events[0].VersionSource != "antigravity-hook" ||
		events[0].NativeToolID != "call-1" || !strings.Contains(result.String(), `"allow"`) {
		t.Fatalf("events=%+v, decision=%s, err=%v", events, result.String(), err)
	}
}
