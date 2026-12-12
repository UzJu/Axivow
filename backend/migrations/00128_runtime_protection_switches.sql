-- +goose Up
-- 运行时防护配置收敛为两个客户开关：异步检测（async_enabled 已存在）与
-- 影子模式。影子开关只在异步检测开启时可设置；关闭异步检测时保留偏好。
ALTER TABLE runtime_judgment_settings
    ADD COLUMN IF NOT EXISTS shadow_enabled boolean NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS settings_version bigint NOT NULL DEFAULT 1;

-- 迁移既有组织时保留原有效行为：旧的 primary + shadow=false 表示真实发布，
-- 其余组合（含未配置）都是影子/不发布。旧 JSON 字段继续保留，供旧链路读取。
UPDATE runtime_judgment_settings
SET shadow_enabled = CASE
    WHEN shadow = false AND COALESCE(detection_plan->>'mode', 'shadow') = 'primary' THEN false
    ELSE true
END;

-- +goose Down
ALTER TABLE runtime_judgment_settings
    DROP COLUMN IF EXISTS settings_version,
    DROP COLUMN IF EXISTS shadow_enabled;
