-- +goose Up
-- +goose StatementBegin
-- constraints.ttl_seconds 已明确为“从 created_at 起算的有效期”，创建时就会落成
-- 绝对 expires_at。历史记录里 ttl_seconds 只被保存、没有形成有效期，这里按
-- 创建时刻回填或收紧 expires_at：
--   * 只补齐缺失的 expires_at，或把更晚的到期收紧到 created_at + TTL；
--   * 绝不延长本来就早于 created_at + TTL 的到期时间；
--   * 不从迁移执行时刻重新计时，避免旧记录被续期；
--   * 非整数、负数或超过 30 天的非法旧值保持原样，由授权层以
--     grant_ttl_invalid 拒绝使用并要求复核，不会被当成无限期。
UPDATE tool_grants
SET expires_at = created_at + make_interval(secs => (constraints ->> 'ttl_seconds')::double precision)
WHERE constraints ? 'ttl_seconds'
  AND (constraints ->> 'ttl_seconds') ~ '^[0-9]+$'
  AND (constraints ->> 'ttl_seconds')::bigint BETWEEN 1 AND 2592000
  AND (
      expires_at IS NULL
      OR expires_at > created_at + make_interval(secs => (constraints ->> 'ttl_seconds')::double precision)
  );
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
-- 回退应用不自动延长已到期授权，也不删除审计链：这里只停止回填，不修改
-- 任何既有 expires_at。需要续期时必须重新批准。
-- +goose StatementEnd
