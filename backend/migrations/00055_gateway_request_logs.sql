-- +goose Up
-- Raw request/response capture for every proxied request. Content is sealed by
-- the Backend with the gateway KEK before it reaches this table.
CREATE TABLE IF NOT EXISTS gateway_request_logs (
    request_id  text PRIMARY KEY,
    captured_at timestamptz NOT NULL DEFAULT now(),
    content     bytea NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS gateway_request_logs;
