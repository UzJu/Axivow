-- +goose Up
-- 同步研判可以使用独立的模型 Profile：异步深检与同步轻量判定共享同一
-- 组织设置，但可以绑定不同的模型（例如低输出上限、独立并发槽）。空值
-- 回退到 profile_id，保持既有部署行为不变。
ALTER TABLE runtime_judgment_settings ADD COLUMN IF NOT EXISTS sync_profile_id text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE runtime_judgment_settings DROP COLUMN IF EXISTS sync_profile_id;
