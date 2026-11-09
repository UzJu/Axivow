import { ReloadOutlined } from '@ant-design/icons';
import { useAccess } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Select,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import type {
  SandboxQueue,
  SkillAssessmentSettings,
  SkillAssessmentSettingsEnvelope,
  SkillAssessmentSettingsInput,
  SandboxTrigger,
} from '@/services/axivow/assessment-settings';
import {
  getSkillAssessmentSettings,
  saveSkillAssessmentSettings,
} from '@/services/axivow/assessment-settings';
import { severityLabels } from '../skills/detail/presentation';

const errorMessage = (error: unknown) =>
  error instanceof Error ? error.message : '操作失败，请稍后重试';

const SEVERITY_OPTIONS = ['critical', 'high', 'medium', 'low', 'info'].map(
  (value) => ({ value, label: severityLabels[value] ?? value }),
);

const TRIGGER_OPTIONS: { value: SandboxTrigger; label: string }[] = [
  { value: 'all', label: '全量评估' },
  { value: 'risk_findings', label: '仅存在风险的 Skill' },
];

function durationText(seconds: number) {
  if (!Number.isFinite(seconds) || seconds < 0) return '—';
  const value = Math.round(seconds);
  if (value < 60) return `${value} 秒`;
  const minutes = Math.floor(value / 60);
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  return `${hours} 小时 ${minutes % 60} 分钟`;
}

function QueueSummary({ queue }: { queue: SandboxQueue }) {
  return (
    <Descriptions
      size="small"
      column={3}
      items={[
        { key: 'queued', label: '排队中', children: queue.queued },
        { key: 'running', label: '运行中', children: queue.running },
        { key: 'retry_wait', label: '等待重试', children: queue.retry_wait },
        { key: 'deferred', label: '推迟补建', children: queue.deferred },
        { key: 'failed', label: '失败待排查', children: queue.failed },
        {
          key: 'oldest',
          label: '最久排队',
          children: durationText(queue.oldest_queued_seconds),
        },
      ]}
    />
  );
}

const toInput = (
  settings: SkillAssessmentSettings,
): SkillAssessmentSettingsInput => ({
  auto_enabled: settings.auto_enabled,
  sandbox_enabled: settings.sandbox_enabled,
  sandbox_trigger: settings.sandbox_trigger,
  sandbox_min_severity: settings.sandbox_min_severity,
});

export default function AssessmentSettings() {
  const access = useAccess();
  const [data, setData] = useState<SkillAssessmentSettingsEnvelope>();
  const [form, setForm] = useState<SkillAssessmentSettingsInput>();
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const apply = useCallback((next: SkillAssessmentSettingsEnvelope) => {
    setData(next);
    setForm(toInput(next.settings));
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      apply(await getSkillAssessmentSettings());
    } catch (loadError) {
      setError(errorMessage(loadError));
    } finally {
      setLoading(false);
    }
  }, [apply]);

  useEffect(() => {
    void load();
  }, [load]);

  const update = (patch: Partial<SkillAssessmentSettingsInput>) =>
    setForm((current) => (current ? { ...current, ...patch } : current));

  const save = async () => {
    if (!form) return;
    setSaving(true);
    setError('');
    setNotice('');
    try {
      const saved = await saveSkillAssessmentSettings(form);
      if (data) apply({ ...data, settings: saved });
      setNotice('技能评估设置已保存，对后续自动检测生效。');
    } catch (saveError) {
      setError(errorMessage(saveError));
    } finally {
      setSaving(false);
    }
  };

  const configured = data?.sandbox.configured ?? false;
  const editable = Boolean(data) && access.canRunAssessments;
  const disabled = !editable || loading || saving;
  const source = data?.settings.source;
  return (
    <div style={{ display: 'grid', gap: 16, maxWidth: 880 }}>
      {error && (
        <div role="alert">
          <Alert
            type="error"
            showIcon
            title="操作未完成"
            description={error}
          />
        </div>
      )}
      {notice && (
        <div role="status">
          <Alert type="success" showIcon title={notice} />
        </div>
      )}
      {data && !access.canRunAssessments && (
        <Typography.Text type="secondary">
          当前账号只能查看评估设置，修改需要 assessments:run 权限。
        </Typography.Text>
      )}
      <Card
        title="自动检测与沙箱验证"
        loading={loading && !data}
        extra={
          <Button
            icon={<ReloadOutlined />}
            onClick={() => void load()}
            loading={loading}
            disabled={saving}
          >
            刷新
          </Button>
        }
      >
        <div style={{ display: 'grid', gap: 16 }}>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 16,
              flexWrap: 'wrap',
            }}
          >
            <div>
              <strong>生效来源</strong>
              <div>
                {source === 'organization' ? (
                  <Tag color="blue">组织设置</Tag>
                ) : (
                  <Tag>部署默认</Tag>
                )}
                {data?.settings.updated_at && (
                  <span style={{ marginLeft: 8 }}>
                    更新于{' '}
                    {new Date(data.settings.updated_at).toLocaleString(
                      'zh-CN',
                      { hour12: false },
                    )}
                  </span>
                )}
              </div>
            </div>
          </div>

          <div>
            <Switch
              aria-label="自动检测"
              checked={form?.auto_enabled ?? false}
              disabled={disabled}
              onChange={(checked) => update({ auto_enabled: checked })}
            />{' '}
            <strong>自动检测新采集的 Skill</strong>
            <p style={{ margin: '4px 0 0' }}>
              上传或发现新的 Skill 内容版本后，自动执行规则检查与 AI 分析。
            </p>
          </div>

          <div>
            <Switch
              aria-label="沙箱验证"
              checked={form?.sandbox_enabled ?? false}
              disabled={disabled || (!configured && !form?.sandbox_enabled)}
              onChange={(checked) => update({ sandbox_enabled: checked })}
            />{' '}
            <strong>沙箱验证</strong>
            <p style={{ margin: '4px 0 0' }}>
              在隔离 Runner 中执行 Skill，采集工具调用、文件变更、外联尝试和
              canary 命中证据。
            </p>
            {!configured && (
              <Alert
                type="warning"
                showIcon
                title="沙箱 Runner 未配置，无法启用沙箱验证。"
                style={{ marginTop: 8 }}
              />
            )}
          </div>

          <div>
            <strong>触发模式</strong>
            <div style={{ marginTop: 6 }}>
              <Select<SandboxTrigger>
                aria-label="沙箱触发模式"
                style={{ width: 260 }}
                value={form?.sandbox_trigger}
                disabled={disabled || !form?.sandbox_enabled}
                options={TRIGGER_OPTIONS}
                onChange={(value) => update({ sandbox_trigger: value })}
              />
            </div>
          </div>

          <div>
            <strong>最低触发严重度</strong>
            <div style={{ marginTop: 6 }}>
              <Select<string>
                aria-label="沙箱最低触发严重度"
                style={{ width: 260 }}
                value={form?.sandbox_min_severity}
                disabled={disabled || !form?.sandbox_enabled}
                options={SEVERITY_OPTIONS}
                onChange={(value) => update({ sandbox_min_severity: value })}
              />
            </div>
            <p style={{ margin: '4px 0 0' }}>
              选择“仅存在风险的 Skill”时，只有达到该严重度的发现才会触发沙箱。
            </p>
          </div>

          <div>
            <strong>沙箱 Runner</strong>
            <div style={{ marginTop: 6 }}>
              <Tag color={configured ? 'success' : 'default'}>
                {configured ? '已配置' : '未配置'}
              </Tag>
              {data?.sandbox.queue ? (
                <div style={{ marginTop: 12 }}>
                  <QueueSummary queue={data.sandbox.queue} />
                </div>
              ) : data?.sandbox.queue_error ? (
                <Alert
                  type="warning"
                  showIcon
                  title="队列统计暂不可用，不影响设置读写。"
                  style={{ marginTop: 8 }}
                />
              ) : (
                <p style={{ margin: '8px 0 0' }}>队列统计暂不可用。</p>
              )}
            </div>
          </div>

          <div>
            <Button
              type="primary"
              loading={saving}
              disabled={!editable || loading}
              onClick={() => void save()}
            >
              保存设置
            </Button>
          </div>
        </div>
      </Card>
    </div>
  );
}
