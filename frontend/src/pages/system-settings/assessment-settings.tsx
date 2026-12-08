import { ReloadOutlined } from '@ant-design/icons';
import { getIntl, useAccess, useIntl } from '@umijs/max';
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
  SandboxTrigger,
  SkillAssessmentSettings,
  SkillAssessmentSettingsEnvelope,
  SkillAssessmentSettingsInput,
} from '@/services/axivow/assessment-settings';
import {
  getSkillAssessmentSettings,
  saveSkillAssessmentSettings,
} from '@/services/axivow/assessment-settings';

const errorMessage = (error: unknown) =>
  error instanceof Error
    ? error.message
    : getIntl().formatMessage({
        id: 'pages.settings.operationFailedRetry',
        defaultMessage: '操作失败，请稍后重试',
      });

const SEVERITY_OPTIONS: {
  value: string;
  id: string;
  defaultMessage: string;
}[] = [
  {
    value: 'critical',
    id: 'pages.settings.severityCritical',
    defaultMessage: '严重',
  },
  { value: 'high', id: 'pages.settings.severityHigh', defaultMessage: '高危' },
  {
    value: 'medium',
    id: 'pages.settings.severityMedium',
    defaultMessage: '中危',
  },
  { value: 'low', id: 'pages.settings.severityLow', defaultMessage: '低危' },
  { value: 'info', id: 'pages.settings.severityInfo', defaultMessage: '提示' },
];

const TRIGGER_OPTIONS: {
  value: SandboxTrigger;
  id: string;
  defaultMessage: string;
}[] = [
  {
    value: 'all',
    id: 'pages.settings.triggerAll',
    defaultMessage: '全量评估',
  },
  {
    value: 'risk_findings',
    id: 'pages.settings.triggerRiskFindings',
    defaultMessage: '仅存在风险的 Skill',
  },
];

function durationText(seconds: number) {
  if (!Number.isFinite(seconds) || seconds < 0) return '—';
  const intl = getIntl();
  const value = Math.round(seconds);
  if (value < 60)
    return intl.formatMessage(
      { id: 'pages.settings.durationSeconds', defaultMessage: '{value} 秒' },
      { value },
    );
  const minutes = Math.floor(value / 60);
  if (minutes < 60)
    return intl.formatMessage(
      { id: 'pages.settings.durationMinutes', defaultMessage: '{value} 分钟' },
      { value: minutes },
    );
  const hours = Math.floor(minutes / 60);
  return intl.formatMessage(
    {
      id: 'pages.settings.durationHours',
      defaultMessage: '{hours} 小时 {minutes} 分钟',
    },
    { hours, minutes: minutes % 60 },
  );
}

function QueueSummary({ queue }: { queue: SandboxQueue }) {
  const intl = useIntl();
  return (
    <Descriptions
      size="small"
      column={3}
      items={[
        {
          key: 'queued',
          label: intl.formatMessage({
            id: 'pages.settings.queueQueued',
            defaultMessage: '排队中',
          }),
          children: queue.queued,
        },
        {
          key: 'running',
          label: intl.formatMessage({
            id: 'pages.settings.queueRunning',
            defaultMessage: '运行中',
          }),
          children: queue.running,
        },
        {
          key: 'retry_wait',
          label: intl.formatMessage({
            id: 'pages.settings.queueRetryWait',
            defaultMessage: '等待重试',
          }),
          children: queue.retry_wait,
        },
        {
          key: 'deferred',
          label: intl.formatMessage({
            id: 'pages.settings.queueDeferred',
            defaultMessage: '推迟补建',
          }),
          children: queue.deferred,
        },
        {
          key: 'failed',
          label: intl.formatMessage({
            id: 'pages.settings.queueFailed',
            defaultMessage: '失败待排查',
          }),
          children: queue.failed,
        },
        {
          key: 'oldest',
          label: intl.formatMessage({
            id: 'pages.settings.queueOldest',
            defaultMessage: '最久排队',
          }),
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
  const intl = useIntl();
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
      setNotice(
        intl.formatMessage({
          id: 'pages.settings.assessmentSaved',
          defaultMessage: '技能评估设置已保存，对后续自动检测生效。',
        }),
      );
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
  const severityOptions = SEVERITY_OPTIONS.map((option) => ({
    value: option.value,
    label: intl.formatMessage({
      id: option.id,
      defaultMessage: option.defaultMessage,
    }),
  }));
  const triggerOptions = TRIGGER_OPTIONS.map((option) => ({
    value: option.value,
    label: intl.formatMessage({
      id: option.id,
      defaultMessage: option.defaultMessage,
    }),
  }));
  return (
    <div style={{ display: 'grid', gap: 16, maxWidth: 880 }}>
      {error && (
        <div role="alert">
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.settings.operationNotCompleted',
              defaultMessage: '操作未完成',
            })}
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
          {intl.formatMessage({
            id: 'pages.settings.assessmentReadOnly',
            defaultMessage:
              '当前账号只能查看评估设置，修改需要 assessments:run 权限。',
          })}
        </Typography.Text>
      )}
      <Card
        title={intl.formatMessage({
          id: 'pages.settings.assessmentCardTitle',
          defaultMessage: '自动检测与沙箱验证',
        })}
        loading={loading && !data}
        extra={
          <Button
            icon={<ReloadOutlined />}
            onClick={() => void load()}
            loading={loading}
            disabled={saving}
          >
            {intl.formatMessage({
              id: 'pages.settings.refresh',
              defaultMessage: '刷新',
            })}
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
              <strong>
                {intl.formatMessage({
                  id: 'pages.settings.assessmentSource',
                  defaultMessage: '生效来源',
                })}
              </strong>
              <div>
                {source === 'organization' ? (
                  <Tag color="blue">
                    {intl.formatMessage({
                      id: 'pages.settings.assessmentSourceOrg',
                      defaultMessage: '组织设置',
                    })}
                  </Tag>
                ) : (
                  <Tag>
                    {intl.formatMessage({
                      id: 'pages.settings.assessmentSourceDeploy',
                      defaultMessage: '部署默认',
                    })}
                  </Tag>
                )}
                {data?.settings.updated_at && (
                  <span style={{ marginLeft: 8 }}>
                    {intl.formatMessage(
                      {
                        id: 'pages.settings.assessmentUpdatedAt',
                        defaultMessage: '更新于 {time}',
                      },
                      {
                        time: new Date(data.settings.updated_at).toLocaleString(
                          'zh-CN',
                          { hour12: false },
                        ),
                      },
                    )}
                  </span>
                )}
              </div>
            </div>
          </div>

          <div>
            <Switch
              aria-label={intl.formatMessage({
                id: 'pages.settings.autoDetectAria',
                defaultMessage: '自动检测',
              })}
              checked={form?.auto_enabled ?? false}
              disabled={disabled}
              onChange={(checked) => update({ auto_enabled: checked })}
            />{' '}
            <strong>
              {intl.formatMessage({
                id: 'pages.settings.autoDetectTitle',
                defaultMessage: '自动检测新采集的 Skill',
              })}
            </strong>
            <p style={{ margin: '4px 0 0' }}>
              {intl.formatMessage({
                id: 'pages.settings.autoDetectDesc',
                defaultMessage:
                  '上传或发现新的 Skill 内容版本后，自动执行规则检查与 AI 分析。',
              })}
            </p>
          </div>

          <div>
            <Switch
              aria-label={intl.formatMessage({
                id: 'pages.settings.sandboxAria',
                defaultMessage: '沙箱验证',
              })}
              checked={form?.sandbox_enabled ?? false}
              disabled={disabled || (!configured && !form?.sandbox_enabled)}
              onChange={(checked) => update({ sandbox_enabled: checked })}
            />{' '}
            <strong>
              {intl.formatMessage({
                id: 'pages.settings.sandboxTitle',
                defaultMessage: '沙箱验证',
              })}
            </strong>
            <p style={{ margin: '4px 0 0' }}>
              {intl.formatMessage({
                id: 'pages.settings.sandboxDesc',
                defaultMessage:
                  '在隔离 Runner 中执行 Skill，采集工具调用、文件变更、外联尝试和 canary 命中证据。',
              })}
            </p>
            {!configured && (
              <Alert
                type="warning"
                showIcon
                title={intl.formatMessage({
                  id: 'pages.settings.sandboxNotConfigured',
                  defaultMessage: '沙箱 Runner 未配置，无法启用沙箱验证。',
                })}
                style={{ marginTop: 8 }}
              />
            )}
          </div>

          <div>
            <strong>
              {intl.formatMessage({
                id: 'pages.settings.triggerTitle',
                defaultMessage: '触发模式',
              })}
            </strong>
            <div style={{ marginTop: 6 }}>
              <Select<SandboxTrigger>
                aria-label={intl.formatMessage({
                  id: 'pages.settings.triggerAria',
                  defaultMessage: '沙箱触发模式',
                })}
                style={{ width: 260 }}
                value={form?.sandbox_trigger}
                disabled={disabled || !form?.sandbox_enabled}
                options={triggerOptions}
                onChange={(value) => update({ sandbox_trigger: value })}
              />
            </div>
          </div>

          <div>
            <strong>
              {intl.formatMessage({
                id: 'pages.settings.severityTitle',
                defaultMessage: '最低触发严重度',
              })}
            </strong>
            <div style={{ marginTop: 6 }}>
              <Select<string>
                aria-label={intl.formatMessage({
                  id: 'pages.settings.severityAria',
                  defaultMessage: '沙箱最低触发严重度',
                })}
                style={{ width: 260 }}
                value={form?.sandbox_min_severity}
                disabled={disabled || !form?.sandbox_enabled}
                options={severityOptions}
                onChange={(value) => update({ sandbox_min_severity: value })}
              />
            </div>
            <p style={{ margin: '4px 0 0' }}>
              {intl.formatMessage({
                id: 'pages.settings.severityHint',
                defaultMessage:
                  '选择“仅存在风险的 Skill”时，只有达到该严重度的发现才会触发沙箱。',
              })}
            </p>
          </div>

          <div>
            <strong>
              {intl.formatMessage({
                id: 'pages.settings.runnerTitle',
                defaultMessage: '沙箱 Runner',
              })}
            </strong>
            <div style={{ marginTop: 6 }}>
              <Tag color={configured ? 'success' : 'default'}>
                {configured
                  ? intl.formatMessage({
                      id: 'pages.settings.runnerConfigured',
                      defaultMessage: '已配置',
                    })
                  : intl.formatMessage({
                      id: 'pages.settings.runnerMissing',
                      defaultMessage: '未配置',
                    })}
              </Tag>
              {data?.sandbox.queue ? (
                <div style={{ marginTop: 12 }}>
                  <QueueSummary queue={data.sandbox.queue} />
                </div>
              ) : data?.sandbox.queue_error ? (
                <Alert
                  type="warning"
                  showIcon
                  title={intl.formatMessage({
                    id: 'pages.settings.queueUnavailable',
                    defaultMessage: '队列统计暂不可用，不影响设置读写。',
                  })}
                  style={{ marginTop: 8 }}
                />
              ) : (
                <p style={{ margin: '8px 0 0' }}>
                  {intl.formatMessage({
                    id: 'pages.settings.queueUnavailableShort',
                    defaultMessage: '队列统计暂不可用。',
                  })}
                </p>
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
              {intl.formatMessage({
                id: 'pages.settings.saveSettings',
                defaultMessage: '保存设置',
              })}
            </Button>
          </div>
        </div>
      </Card>
    </div>
  );
}
