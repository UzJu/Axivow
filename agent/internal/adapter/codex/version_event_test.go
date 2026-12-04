package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestSessionStartupRecordsVersionButResumeDoesNot(t *testing.T) {
	dir := t.TempDir()
	transcript := filepath.Join(dir, "rollout.jsonl")
	spool := filepath.Join(dir, "events.jsonl")
	contents, err := json.Marshal(map[string]any{
		"timestamp": time.Now().UTC(), "type": "session_meta",
		"payload": map[string]string{"id": "native-session", "cli_version": "0.174.0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, append(contents, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"startup", "resume"} {
		data, err := json.Marshal(map[string]string{
			"hook_event_name": "SessionStart", "source": source, "session_id": "native-session", "transcript_path": transcript,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runCodexHook(t, runtime.Policy{}, string(data), spool); err != nil {
			t.Fatal(err)
		}
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 2 || records[0].ProductVersion != "0.174.0" || records[0].VersionSource != "codex-session-meta" || records[1].ProductVersion != "" {
		t.Fatalf("startup/resume evidence: %+v", records)
	}
}
