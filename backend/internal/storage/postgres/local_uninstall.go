package postgres

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// The event spool is writable by the local user. This alert records a report
// of denial, using the endpoint identity from the authenticated stream.
func recordLocalUninstallDenial(ctx context.Context, tx pgx.Tx, orgID string, event runtime.Event) error {
	const name = "AxivowLocalUninstallDenied"
	if event.NativeEventName != name || event.Surface != "cli" || event.NativeSessionID != "" {
		return nil
	}
	suffix, ok := strings.CutPrefix(event.EventID, "local-uninstall-")
	if !ok || len(suffix) != 32 {
		return nil
	}
	if _, err := hex.DecodeString(suffix); err != nil {
		return nil
	}
	var fields struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(event.NormalizedJSON, &fields); err != nil || fields.Reason != "os_admin_required" {
		return nil
	}
	args, err := alertArgs(orgID, runtime.Alert{
		DedupKey:         name + ":" + event.InstallationID,
		ProtectionID:     "self-protection",
		DetectionName:    "本机卸载请求被拒绝",
		Severity:         "medium",
		Category:         "self_protection",
		ControlPoint:     "local_uninstall",
		DecisionAction:   "deny",
		Reason:           "端点用户事件报告机器级卸载缺少系统管理员权限",
		FirstSeen:        event.ObservedAt,
		LastSeen:         event.ObservedAt,
		EvidenceEventIDs: []string{event.EventID},
		Scope:            runtime.AlertScope{EndpointID: event.EndpointID},
	})
	if err != nil {
		return err
	}
	// Ingest calls this only for the first insertion, in the same transaction.
	_, err = tx.Exec(ctx, alertUpsertSQL, args...)
	return err
}
