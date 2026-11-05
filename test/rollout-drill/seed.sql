-- 运行时检测灰度演练的合成数据（仅用于 e2e 测试库）。
--
-- 由 scripts/rollout-drill.sh 通过 psql -v 传入变量：
--   org_id, experiment_id,
--   endpoint_id, endpoint_hostname, session_id, native_session_id, agent_instance_id,
--   foreign_org_id, foreign_org_name,
--   foreign_endpoint_id, foreign_endpoint_hostname,
--   foreign_session_id, foreign_native_session_id, foreign_agent_instance_id
--
-- 所有行都带唯一 experiment_id；主组织数据用于质量/门禁断言，
-- 第二组织数据用于验证跨组织隔离（主组织 API 不得看到）。
-- 清理由脚本按 experiment_id 和本次生成的固定 ID 精确删除。

\set ON_ERROR_STOP on

BEGIN;

-- 第二组织只为本演练存在，结束时按 id + name 删除（级联清理其端点/会话）。
INSERT INTO organizations (id, name)
VALUES (:'foreign_org_id', :'foreign_org_name');

INSERT INTO endpoints (id, organization_id, hostname, os, architecture, status)
VALUES
    (:'endpoint_id', :'org_id', :'endpoint_hostname', 'darwin', 'arm64', 'registered'),
    (:'foreign_endpoint_id', :'foreign_org_id', :'foreign_endpoint_hostname', 'darwin', 'arm64', 'registered');

INSERT INTO agent_sessions
    (id, organization_id, endpoint_id, os_user_id, agent_instance_id,
     agent_product, native_session_id, session_id_source, status)
VALUES
    (:'session_id', :'org_id', :'endpoint_id', 'drill', :'agent_instance_id',
     'claude-code', :'native_session_id', 'native', 'active'),
    (:'foreign_session_id', :'foreign_org_id', :'foreign_endpoint_id', 'drill',
     :'foreign_agent_instance_id', 'claude-code', :'foreign_native_session_id',
     'native', 'active');

-- 每个 arm 2 条 finding：confirmed / false_positive 各 1。
-- 质量接口的 precision = confirmed / (confirmed + false_positive) = 0.5。
INSERT INTO runtime_detection_findings
    (detection_id, organization_id, session_id, family, verdict, status, severity,
     confidence, risk_score, detection_name, summary, rationale, dedup_key,
     evidence, missing_context, coverage, first_seen, last_seen,
     experiment_id, arm)
SELECT
    :'experiment_id' || '-' || v.arm || '-' || v.status,
    :'org_id',
    :'session_id',
    'prompt_injection',
    'suspicious',
    v.status,
    'high',
    0.90,
    70,
    'drill synthetic detection',
    'rollout drill synthetic finding',
    'rollout drill synthetic finding',
    :'experiment_id' || '-' || v.arm || '-' || v.status,
    '[]'::jsonb,
    '[]'::jsonb,
    '{}'::jsonb,
    now() - interval '1 hour',
    now(),
    :'experiment_id',
    v.arm
FROM (VALUES
    ('control_no_alert', 'confirmed'),
    ('control_no_alert', 'false_positive'),
    ('shadow',           'confirmed'),
    ('shadow',           'false_positive'),
    ('canary',           'confirmed'),
    ('canary',           'false_positive'),
    ('primary',          'confirmed'),
    ('primary',          'false_positive')
) AS v(arm, status);

-- 第二组织：同样 2 条 finding，用于验证主组织质量聚合不会混入。
INSERT INTO runtime_detection_findings
    (detection_id, organization_id, session_id, family, verdict, status, severity,
     confidence, risk_score, detection_name, summary, rationale, dedup_key,
     evidence, missing_context, coverage, first_seen, last_seen,
     experiment_id, arm)
SELECT
    :'experiment_id' || '-foreign-' || v.status,
    :'foreign_org_id',
    :'foreign_session_id',
    'prompt_injection',
    'suspicious',
    v.status,
    'high',
    0.90,
    70,
    'drill foreign synthetic detection',
    'rollout drill foreign synthetic finding',
    'rollout drill foreign synthetic finding',
    :'experiment_id' || '-foreign-' || v.status,
    '[]'::jsonb,
    '[]'::jsonb,
    '{}'::jsonb,
    now() - interval '1 hour',
    now(),
    :'experiment_id',
    'canary'
FROM (VALUES ('confirmed'), ('false_positive')) AS v(status);

-- control_no_alert 故意没有 alert 行；其它三个 arm 各 1 条。
-- shadow 的 alert 必须带 shadow=true，表示 count_only 影子记录。
INSERT INTO runtime_alerts
    (organization_id, dedup_key, severity, status, detection_name,
     aggregation_version, detection_key, shadow, peak_severity,
     first_detection_name, latest_detection_name, experiment_id, arm, scope,
     count, first_seen, last_seen, protection_id)
VALUES
    (:'org_id', :'experiment_id' || '-shadow-alert', 'high', 'open',
     'drill shadow detection', 2, :'experiment_id' || '-shadow-alert', true, 'high',
     'drill shadow detection', 'drill shadow detection', :'experiment_id', 'shadow',
     jsonb_build_object(
         'agent_product', 'claude-code',
         'endpoint_id', :'endpoint_id',
         'session_id', :'session_id',
         'runtime_session_id', :'session_id'
     ),
     1, now() - interval '1 hour', now(), 'runtime.ai-context'),
    (:'org_id', :'experiment_id' || '-canary-alert', 'high', 'open',
     'drill canary detection', 2, :'experiment_id' || '-canary-alert', false, 'high',
     'drill canary detection', 'drill canary detection', :'experiment_id', 'canary',
     jsonb_build_object(
         'agent_product', 'claude-code',
         'endpoint_id', :'endpoint_id',
         'session_id', :'session_id',
         'runtime_session_id', :'session_id'
     ),
     1, now() - interval '1 hour', now(), 'runtime.ai-context'),
    (:'org_id', :'experiment_id' || '-primary-alert', 'high', 'open',
     'drill primary detection', 2, :'experiment_id' || '-primary-alert', false, 'high',
     'drill primary detection', 'drill primary detection', :'experiment_id', 'primary',
     jsonb_build_object(
         'agent_product', 'claude-code',
         'endpoint_id', :'endpoint_id',
         'session_id', :'session_id',
         'runtime_session_id', :'session_id'
     ),
     1, now() - interval '1 hour', now(), 'runtime.ai-context'),
    (:'foreign_org_id', :'experiment_id' || '-foreign-alert', 'high', 'open',
     'drill foreign detection', 2, :'experiment_id' || '-foreign-alert', false, 'high',
     'drill foreign detection', 'drill foreign detection', :'experiment_id', 'canary',
     jsonb_build_object(
         'agent_product', 'claude-code',
         'endpoint_id', :'foreign_endpoint_id',
         'session_id', :'foreign_session_id',
         'runtime_session_id', :'foreign_session_id'
     ),
     1, now() - interval '1 hour', now(), 'runtime.ai-context');

COMMIT;
