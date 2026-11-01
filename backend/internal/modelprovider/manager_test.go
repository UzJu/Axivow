package modelprovider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerPublishesReloadsAndRejectsStaleOrEscapingSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.yaml")
	if err := os.WriteFile(path, []byte("revision: r1\nproviders: []\nprofiles: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	api, err := NewManager(path, Config{})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := NewManager(path, Config{})
	if err != nil {
		t.Fatal(err)
	}
	old, err := api.View()
	if err != nil {
		t.Fatal(err)
	}
	next, err := api.Save([]byte("revision: r2\nproviders: []\nprofiles: []\n"), old.ETag)
	if err != nil {
		t.Fatal(err)
	}
	if next.ETag == old.ETag || next.Revision != "r2" {
		t.Fatal("revision not updated")
	}
	current, err := worker.Current()
	if err != nil || current.View().Revision != "r2" {
		t.Fatal("worker did not reload")
	}
	if _, err := api.Save([]byte("revision: r3\nproviders: []\nprofiles: []\n"), old.ETag); err != ErrConfigConflict {
		t.Fatalf("stale write accepted: %v", err)
	}
	if _, err := api.Save([]byte("revision: r3\nsecret: plaintext\n"), next.ETag); err == nil {
		t.Fatal("unknown secret field accepted")
	}
	outside := filepath.Join(t.TempDir(), "key")
	_ = os.WriteFile(outside, []byte("real-secret"), 0600)
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	raw := `revision: r3
providers:
  - id: test
    protocol: anthropic
    base_url: https://example.com/v1
    secret_file: escape
profiles: []
`
	if _, err := api.Save([]byte(raw), next.ETag); err == nil {
		t.Fatal("secret symlink escape accepted")
	}
	view, _ := api.View()
	if strings.Contains(view.YAML, "real-secret") {
		t.Fatal("leaked secret")
	}
}
