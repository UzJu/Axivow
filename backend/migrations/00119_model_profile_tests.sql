-- +goose Up
-- +goose StatementBegin
-- 最近一次模型连通测试结果。模型目录是部署级配置，因此表不按组织分隔；
-- 只保存结果状态、耗时、token 计数和指纹，不保存提示词、响应正文或凭据。
CREATE TABLE IF NOT EXISTS model_profile_tests (
    profile_id         text        PRIMARY KEY,
    status             text        NOT NULL CHECK (status IN ('passed', 'failed')),
    latency_ms         bigint      NOT NULL DEFAULT 0,
    input_tokens       integer     NOT NULL DEFAULT 0,
    output_tokens      integer     NOT NULL DEFAULT 0,
    error_code         text        NOT NULL DEFAULT '',
    error_message      text        NOT NULL DEFAULT '',
    config_fingerprint text        NOT NULL,
    tested_at          timestamptz NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS model_profile_tests;
-- +goose StatementEnd
