package app

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/config"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestUninstallDenialDaemonIngressAndOldConfig(t *testing.T) {
	a := &App{logger: slog.New(slog.DiscardHandler), config: config.Config{State: config.StateConfig{IdentityDir: t.TempDir()}}}
	path := filepath.Join(a.config.IdentityDirPath(), agentruntime.UninstallDenialFile)
	if !slices.Contains(a.eventSpoolPaths(), path) {
		t.Fatal("old config without a manual glob must collect machine denials")
	}
	body := []byte(`{"event_id":"local-uninstall-00112233445566778899aabbccddeeff","reason":"os_admin_required","operation":"purge"}`)
	call := func(handler http.Handler, body []byte) int {
		request := httptest.NewRequest(http.MethodPost, "http://"+agentruntime.UninstallDenialAddress+agentruntime.UninstallDenialRoute, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	handler := a.uninstallDenialHandler(agentruntime.UninstallDenialAddress, path)
	if code := call(handler, body); code != http.StatusNoContent {
		t.Fatalf("ingress status %d", code)
	}
	batch, err := agentruntime.ReadEventBatch(path, agentruntime.EventCursor{}, 1<<20)
	if err != nil || batch == nil || len(batch.Records) != 1 || batch.Records[0].Fields["reason"] != "os_admin_required" {
		t.Fatalf("protected buffer=%v, err=%v", batch, err)
	}
	if code := call(handler, []byte(`{"password":"fixture-do-not-store"}`)); code != http.StatusBadRequest {
		t.Fatalf("unexpected payload status %d", code)
	}
	if err := os.Mkdir(path+".obstacle", 0700); err != nil {
		t.Fatal(err)
	}
	blocked := a.uninstallDenialHandler(agentruntime.UninstallDenialAddress, path+".obstacle")
	if code := call(blocked, body); code != http.StatusServiceUnavailable {
		t.Fatalf("write failure status %d", code)
	}
}
