package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/internal/uninstallauth"
)

const UninstallDenialAddress = "127.0.0.1:40331"
const UninstallDenialRoute = "/uninstall-denials"
const UninstallDenialFile = "uninstall-denials.jsonl"
const uninstallDenialPrefix = "local-uninstall-"

type UninstallDenial struct {
	ID        string `json:"event_id"`
	Reason    string `json:"reason"`
	Operation string `json:"operation"`
}

func (d UninstallDenial) Valid() bool {
	id, ok := strings.CutPrefix(d.ID, uninstallDenialPrefix)
	decoded, err := hex.DecodeString(id)
	if !ok || err != nil || len(decoded) != 16 || !uninstallauth.ValidOperation(d.Operation) {
		return false
	}
	switch d.Reason {
	case "os_admin_required", "authorization_unavailable", "credentials_missing", "cancelled", "credentials_denied", "invalid_authorization":
		return true
	}
	return false
}

func (d UninstallDenial) Record() EventRecord {
	return EventRecord{EventID: d.ID, NativeEventName: "AxivowLocalUninstallDenied", Surface: "cli", ObservedAt: time.Now().UTC(), Fields: map[string]any{"reason": d.Reason, "operation": d.Operation}}
}

// The loopback acknowledgment is best-effort. Keep the same ID in the fallback
// when possible so a stale or impersonated loopback listener cannot lose it.
func ReportUninstallDenial(ctx context.Context, fallback, reason, operation string) error {
	return reportUninstallDenial(ctx, "http://"+UninstallDenialAddress+UninstallDenialRoute, fallback, reason, operation)
}

func reportUninstallDenial(ctx context.Context, endpoint, fallback, reason, operation string) error {
	var id [16]byte
	rand.Read(id[:])
	denial := UninstallDenial{ID: uninstallDenialPrefix + hex.EncodeToString(id[:]), Reason: reason, Operation: operation}
	if !denial.Valid() {
		return errors.New("invalid uninstall denial")
	}
	body, _ := json.Marshal(denial)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, ipcErr := client.Do(req)
	if ipcErr == nil {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			ipcErr = errors.New("daemon did not accept uninstall denial")
		}
	}
	if fallback != "" {
		if err := AppendEventRecord(filepath.Clean(fallback), denial.Record()); err == nil {
			return nil
		} else if ipcErr != nil {
			return errors.Join(ipcErr, err)
		}
	}
	return ipcErr
}
