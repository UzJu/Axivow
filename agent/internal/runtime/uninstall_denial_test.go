package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallDenialFallbackWhenDaemonUnavailable(t *testing.T) {
	received := make(chan UninstallDenial, 1)
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var denial UninstallDenial
		if json.NewDecoder(r.Body).Decode(&denial) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- denial
		w.WriteHeader(http.StatusNoContent)
	}))
	defer daemon.Close()
	path := filepath.Join(t.TempDir(), ".axivow", UninstallDenialFile)
	if err := reportUninstallDenial(context.Background(), daemon.URL, path, "credentials_denied", "purge"); err != nil {
		t.Fatal(err)
	}
	first := <-received
	daemon.Close()
	if err := reportUninstallDenial(context.Background(), daemon.URL, path, "os_admin_required", "uninstall"); err != nil {
		t.Fatal(err)
	}
	batch, err := ReadUninstallDenialFallback(path, EventCursor{}, 1<<20)
	if err != nil || batch == nil || len(batch.Records) != 2 {
		t.Fatalf("cached denials=%v, err=%v", batch, err)
	}
	if batch.Records[0].EventID != first.ID || batch.Records[1].Fields["reason"] != "os_admin_required" {
		t.Fatal("expected matching ID across copies and stored offline denial")
	}
	again, err := ReadUninstallDenialFallback(path, batch.Cursor(), 1<<20)
	if err != nil || len(again.Records) != 0 {
		t.Fatalf("same cursor should not reread denials: %v, %v", again, err)
	}
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := reportUninstallDenial(context.Background(), daemon.URL, filepath.Join(blocker, UninstallDenialFile), "credentials_missing", "purge"); err == nil {
		t.Fatal("failed write and failed daemon both disappeared")
	}
	if _, err := ReadUninstallDenialFallback(filepath.Join(blocker, ".axivow", UninstallDenialFile), EventCursor{}, 1<<20); err == nil {
		t.Fatal("failed read was not reported")
	}
}
