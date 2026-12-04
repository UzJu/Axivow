-- +goose Up
-- +goose StatementBegin
-- Page-based session listing resolves activity at an as_of snapshot with a
-- correlated MAX(observed_at) per session, and counts risk/gap events with the
-- same observed_at bound. These focused indexes keep those lookups bounded.
CREATE INDEX IF NOT EXISTS runtime_events_session_observed_snapshot_idx
    ON runtime_events (organization_id, session_id, observed_at DESC);

-- new-count filters by started_at after a snapshot.
CREATE INDEX IF NOT EXISTS agent_sessions_org_started_idx
    ON agent_sessions (organization_id, started_at);

-- Risk aggregation joins policy decisions to events by event_id.
CREATE INDEX IF NOT EXISTS policy_decisions_org_event_idx
    ON policy_decisions (organization_id, event_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS policy_decisions_org_event_idx;
DROP INDEX IF EXISTS agent_sessions_org_started_idx;
DROP INDEX IF EXISTS runtime_events_session_observed_snapshot_idx;
-- +goose StatementEnd
