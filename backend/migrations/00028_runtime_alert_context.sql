-- +goose Up
-- 告警上下文：告警不仅是“某规则命中过”，还要能回答哪个控制点、规则自身
-- 严重度、观察/拦截模式、命中原因和脱敏证据。字段只保存 Agent 决策事件中
-- 有界的投影，不保存命令/提示原文；旧行使用空值，界面按“未上报”显示。
ALTER TABLE runtime_alerts
    ADD COLUMN category        text  NOT NULL DEFAULT '',
    ADD COLUMN control_point   text  NOT NULL DEFAULT '',
    ADD COLUMN decision_action text  NOT NULL DEFAULT '',
    ADD COLUMN rule_severity   text  NOT NULL DEFAULT '',
    ADD COLUMN rule_mode       text  NOT NULL DEFAULT '',
    ADD COLUMN reason          text  NOT NULL DEFAULT '',
    ADD COLUMN evidence        jsonb NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE runtime_alerts
    DROP COLUMN IF EXISTS evidence,
    DROP COLUMN IF EXISTS reason,
    DROP COLUMN IF EXISTS rule_mode,
    DROP COLUMN IF EXISTS rule_severity,
    DROP COLUMN IF EXISTS decision_action,
    DROP COLUMN IF EXISTS control_point,
    DROP COLUMN IF EXISTS category;
