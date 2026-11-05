-- +goose Up
CREATE TABLE IF NOT EXISTS gateway_traces (
    id            text NOT NULL,
    session_id    text NOT NULL DEFAULT '',
    app_id        text NOT NULL DEFAULT '',
    model         text NOT NULL DEFAULT '',
    status        text NOT NULL DEFAULT '',
    started_at    timestamptz NOT NULL,
    latency_ms    integer NOT NULL DEFAULT 0,
    ttft_ms       integer NOT NULL DEFAULT 0,
    input_tokens  integer NOT NULL DEFAULT 0,
    output_tokens integer NOT NULL DEFAULT 0,
    spans         jsonb NOT NULL DEFAULT '[]',
    PRIMARY KEY (id, started_at)
) PARTITION BY RANGE (started_at);

CREATE TABLE IF NOT EXISTS gateway_traces_default PARTITION OF gateway_traces DEFAULT;
CREATE INDEX IF NOT EXISTS gateway_traces_time_idx ON gateway_traces (started_at DESC);
CREATE INDEX IF NOT EXISTS gateway_traces_app_idx ON gateway_traces (app_id, started_at DESC);

CREATE TABLE IF NOT EXISTS gateway_trace_content (
    trace_id   text NOT NULL,
    created_at timestamptz NOT NULL,
    content    bytea NOT NULL,
    PRIMARY KEY (trace_id, created_at)
) PARTITION BY RANGE (created_at);
CREATE TABLE IF NOT EXISTS gateway_trace_content_default PARTITION OF gateway_trace_content DEFAULT;

CREATE TABLE IF NOT EXISTS gateway_rollup_hour (
    bucket    timestamptz NOT NULL,
    app_id    text NOT NULL DEFAULT '',
    model     text NOT NULL DEFAULT '',
    requests  bigint NOT NULL DEFAULT 0,
    blocked   bigint NOT NULL DEFAULT 0,
    tokens    bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (bucket, app_id, model)
);

-- Creates a daily partition when it does not exist. Called by the retention job.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION gateway_create_trace_partition(day date) RETURNS void AS $$
BEGIN
    EXECUTE format('CREATE TABLE IF NOT EXISTS gateway_traces_%s PARTITION OF gateway_traces FOR VALUES FROM (%L) TO (%L)',
        to_char(day, 'YYYYMMDD'), day, day + 1);
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd
