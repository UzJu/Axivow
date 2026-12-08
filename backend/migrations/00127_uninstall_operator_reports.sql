-- +goose Up
ALTER TABLE control_actions ADD COLUMN IF NOT EXISTS uninstall_token_hash text;
ALTER TABLE agent_installations ADD COLUMN IF NOT EXISTS last_heartbeat_at timestamptz;

-- Existing success rows have no independently attributed machine observation.
-- Keep their original result and append a correction to the immutable timeline.
WITH corrected AS (
    UPDATE control_actions
    SET status = 'partial', state_version = state_version + 1, updated_at = now(),
        result_evidence = COALESCE(result_evidence, '{}'::jsonb) || jsonb_build_object(
            'legacy_uninstall_status', status, 'cleanup_verification', 'unverified')
    WHERE type = 'uninstall' AND status IN ('verified', 'succeeded', 'completed')
    RETURNING organization_id, id, state_version, result_evidence
)
INSERT INTO control_action_events (organization_id, action_id, seq, event_type,
    from_status, to_status, actor_type, reason, payload)
SELECT organization_id, id, (SELECT COALESCE(MAX(seq), 0) + 1 FROM control_action_events WHERE action_id = corrected.id),
    'uninstall_legacy_reclassified', result_evidence->>'legacy_uninstall_status', 'partial', 'system',
    'uninstall_evidence_source_unverified', result_evidence || jsonb_build_object('state_version', state_version)
FROM corrected;

WITH corrected AS (
    UPDATE endpoints SET status = 'uninstall_unconfirmed' WHERE status = 'uninstalled'
    RETURNING organization_id, id
)
INSERT INTO audit_records (organization_id, actor_id, actor_type, action, target_type, target_id, request_id, result, diff)
SELECT organization_id, '', 'system', 'endpoint.uninstall_legacy_reclassified', 'endpoint', id::text, '', 'success',
    '{"old_status":"uninstalled","new_status":"uninstall_unconfirmed","reason":"uninstall_evidence_source_unverified"}'::jsonb
FROM corrected;

-- +goose Down
-- Intentionally retain the audited corrections and never restore credentials.
ALTER TABLE agent_installations DROP COLUMN last_heartbeat_at;
ALTER TABLE control_actions DROP COLUMN uninstall_token_hash;
