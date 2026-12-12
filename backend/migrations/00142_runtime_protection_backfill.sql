-- +goose Up
-- 已存在但从未保存过运行时研判设置的组织沿用旧有效行为（异步与影子均
-- 关闭），避免升级后突然开始异步检测或扩大模型外发。迁移之后新建的组织
-- 没有设置行，按产品默认值（异步开、影子开、不授权模型外发）运行。
INSERT INTO runtime_judgment_settings (organization_id, async_enabled, shadow_enabled, settings_version)
SELECT o.id, false, false, 1
FROM organizations o
WHERE NOT EXISTS (
    SELECT 1 FROM runtime_judgment_settings s WHERE s.organization_id = o.id
);

-- +goose Down
-- 回滚只移除本迁移插入的“全关”默认行；已有组织保存过的设置不删除。
DELETE FROM runtime_judgment_settings
WHERE async_enabled = false
  AND shadow_enabled = false
  AND settings_version = 1
  AND enabled = false
  AND risk_block_threshold = 0;
