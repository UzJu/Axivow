package postgres

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/internal/uninstallauth"
)

// ClaimLocalUninstallChallenge records only a challenge and its installation.
// Keep it for the installation lifetime: the request has no trusted issue time.
func (s *Store) ClaimLocalUninstallChallenge(ctx context.Context, org, endpoint, installation, tokenHash, nonce string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
INSERT INTO local_uninstall_challenges (installation_id, nonce)
SELECT a.installation_id, decode($5, 'hex')
FROM agent_installations a JOIN endpoints e ON e.id = a.endpoint_id
WHERE a.organization_id = $1 AND a.endpoint_id::text = $2 AND a.installation_id = $3
AND a.token_hash = $4 AND e.status NOT IN ('revoked','uninstalled')
FOR SHARE OF a, e
ON CONFLICT DO NOTHING`, org, endpoint, installation, tokenHash, nonce)
	return tag.RowsAffected() == 1, err
}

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
	if err := json.Unmarshal(event.NormalizedJSON, &fields); err != nil || !uninstallauth.ValidDenialReason(fields.Reason) {
		return nil
	}
	args, err := alertArgs(orgID, runtime.Alert{
		DedupKey:       name + ":" + event.InstallationID,
		ProtectionID:   "self-protection",
		DetectionName:  "本机卸载请求被拒绝",
		Severity:       "medium",
		Category:       "self_protection",
		ControlPoint:   "local_uninstall",
		DecisionAction: "deny",

		Reason:           "本机卸载请求被拒绝",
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
