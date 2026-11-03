-- +goose Up
-- +goose StatementBegin
-- Incremental facets avoid re-scanning every memory projection on each
-- judgment. The state row also carries the first/last observed times so the
-- digest does not need MIN/MAX over the full projection table.
ALTER TABLE runtime_session_memory
    ADD COLUMN first_observed_at timestamptz,
    ADD COLUMN last_observed_at timestamptz;

CREATE TABLE runtime_session_memory_facets (
    organization_id uuid        NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    session_id      uuid        NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    facet_kind      text        NOT NULL CHECK (facet_kind IN ('event_kind', 'tool', 'path', 'host')),
    facet_value     text        NOT NULL,
    count           bigint      NOT NULL DEFAULT 0,
    PRIMARY KEY (organization_id, session_id, facet_kind, facet_value)
);

CREATE INDEX runtime_session_memory_facets_count_idx
    ON runtime_session_memory_facets (organization_id, session_id, facet_kind, count DESC);

-- Backfill existing projections once so sessions that predate this migration
-- keep their digest after the read path stops scanning the projection table.
INSERT INTO runtime_session_memory_facets
    (organization_id, session_id, facet_kind, facet_value, count)
SELECT organization_id, session_id, 'event_kind', event_kind, count(*)
FROM runtime_session_memory_events
WHERE event_kind <> ''
GROUP BY organization_id, session_id, event_kind
ON CONFLICT DO NOTHING;

INSERT INTO runtime_session_memory_facets
    (organization_id, session_id, facet_kind, facet_value, count)
SELECT organization_id, session_id, 'tool', tool_name, count(*)
FROM runtime_session_memory_events
WHERE tool_name <> ''
GROUP BY organization_id, session_id, tool_name
ON CONFLICT DO NOTHING;

INSERT INTO runtime_session_memory_facets
    (organization_id, session_id, facet_kind, facet_value, count)
SELECT organization_id, session_id, 'path', path_dir, count(*)
FROM runtime_session_memory_events
WHERE path_dir <> ''
GROUP BY organization_id, session_id, path_dir
ON CONFLICT DO NOTHING;

INSERT INTO runtime_session_memory_facets
    (organization_id, session_id, facet_kind, facet_value, count)
SELECT organization_id, session_id, 'host', url_host, count(*)
FROM runtime_session_memory_events
WHERE url_host <> ''
GROUP BY organization_id, session_id, url_host
ON CONFLICT DO NOTHING;

UPDATE runtime_session_memory m
SET first_observed_at = x.first_observed_at,
    last_observed_at = x.last_observed_at
FROM (
    SELECT session_id, MIN(observed_at) AS first_observed_at, MAX(observed_at) AS last_observed_at
    FROM runtime_session_memory_events
    GROUP BY session_id
) x
WHERE m.session_id = x.session_id;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS runtime_session_memory_facets_count_idx;
DROP TABLE IF EXISTS runtime_session_memory_facets;
ALTER TABLE runtime_session_memory
    DROP COLUMN IF EXISTS last_observed_at,
    DROP COLUMN IF EXISTS first_observed_at;
-- +goose StatementEnd
