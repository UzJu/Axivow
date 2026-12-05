package persist

// auditKindSQL classifies a gateway audit row from its stored event id and
// payload. It mirrors audit.Classify and the console's recordKind(): the data
// plane records requests with event_id == request_id, while body reads and
// control actions carry a dedicated action or event id prefix. Keep the three
// copies in sync when a new action or prefix is introduced.
//
// The expression is constant SQL text; caller values never enter it, so it can
// be embedded in WHERE and SELECT clauses with parameterized filters around it.
const auditKindSQL = `CASE
    WHEN lower(COALESCE(payload->>'action','')) IN ('request_log_read','trace_content_read') THEN 'body_read'
    WHEN lower(COALESCE(payload->>'action','')) LIKE 'gateway.%' THEN 'management'
    WHEN event_id LIKE 'trace-content:%' OR event_id LIKE 'reqlog:%' THEN 'body_read'
    WHEN event_id LIKE 'gateway.%' THEN 'management'
    WHEN COALESCE(payload->>'request_id','') <> '' AND payload->>'request_id' = event_id THEN 'request'
    WHEN lower(COALESCE(payload->>'action','')) = 'request_logged' THEN 'request'
    WHEN COALESCE(payload->>'action','') = ''
      AND (COALESCE(payload->>'model','') <> ''
        OR COALESCE(payload->>'protocol','') <> ''
        OR payload ? 'http_status'
        OR payload ? 'findings')
      THEN 'request'
    ELSE 'other'
  END`
