-- +goose Up
-- runtime_events.id 是内部 UUID，StoredEvent.EventID 是产品事件 ID（text）。
-- 检测事实必须按产品事件 ID 关联，不能用内部主键做外键。
ALTER TABLE runtime_detection_facts
    DROP CONSTRAINT IF EXISTS runtime_detection_facts_raw_event_id_fkey,
    ALTER COLUMN raw_event_id TYPE text USING raw_event_id::text;
ALTER TABLE runtime_detection_edges
    DROP CONSTRAINT IF EXISTS runtime_detection_edges_evidence_event_id_fkey,
    ALTER COLUMN evidence_event_id TYPE text USING COALESCE(evidence_event_id::text, ''),
    ALTER COLUMN evidence_event_id SET DEFAULT '';

-- +goose Down
ALTER TABLE runtime_detection_edges
    ALTER COLUMN evidence_event_id DROP DEFAULT,
    ALTER COLUMN evidence_event_id TYPE uuid USING NULLIF(evidence_event_id,'')::uuid;
ALTER TABLE runtime_detection_facts
    ALTER COLUMN raw_event_id TYPE uuid USING raw_event_id::uuid;
