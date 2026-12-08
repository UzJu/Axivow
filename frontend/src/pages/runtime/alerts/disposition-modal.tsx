import { getIntl, useIntl } from '@umijs/max';
import {
  Alert as AntAlert,
  App,
  Descriptions,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import type {
  RuntimeAlert,
  RuntimeAlertStatus,
} from '@/services/axivow/alerts';
import { triageRuntimeAlert } from '@/services/axivow/alerts';
import { JudgmentTag } from './judgment-ui';
import {
  effectMeta,
  formatAlertTime,
  policyModeMeta,
  statusMeta,
  triageStatusOptions,
} from './model';

const { TextArea } = Input;

type TriageValues = {
  status: RuntimeAlertStatus;
  comment?: string;
};

function errorMessage(error: unknown) {
  const body = (error as { data?: { message?: string }; message?: string })
    ?.data?.message;
  if (body) return body;
  return error instanceof Error
    ? error.message
    : getIntl().formatMessage({
        id: 'pages.runtime.alerts.disposition.saveFailed',
        defaultMessage: '处置结论保存失败，请重试',
      });
}

/**
 * 记录处置结论。人工结论只更新告警状态与备注；AI 建议、策略动作和
 * 实际执行结果保持原样，不因人工结论被改写。
 */
export default function AlertDispositionModal({
  open,
  alert,
  canTriage,
  canReadJudgment,
  onCancel,
  onSaved,
}: {
  open: boolean;
  alert: RuntimeAlert | null;
  canTriage: boolean;
  canReadJudgment: boolean;
  onCancel: () => void;
  onSaved: (updated: RuntimeAlert) => void;
}) {
  const { message } = App.useApp();
  const intl = useIntl();
  const [form] = Form.useForm<TriageValues>();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const nextStatus = Form.useWatch('status', form);

  useEffect(() => {
    if (!open || !alert) return;
    form.setFieldsValue({
      status: alert.status as RuntimeAlertStatus,
      comment: '',
    });
    setError('');
  }, [open, alert, form]);

  const submit = async (values: TriageValues) => {
    if (!alert || !canTriage) return;
    setSaving(true);
    setError('');
    try {
      const comment = values.comment?.trim();
      const updated = await triageRuntimeAlert(alert.alert_id, {
        status: values.status,
        ...(comment ? { comment } : {}),
      });
      onSaved({ ...alert, ...updated });
      message.success(
        intl.formatMessage({
          id: 'pages.runtime.alerts.disposition.recorded',
          defaultMessage: '处置结论已记录',
        }),
      );
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  };

  const policy = alert ? policyModeMeta(alert) : null;
  const effect = effectMeta(alert?.effect_status);
  const status = statusMeta(alert?.status);
  const nextLabel =
    triageStatusOptions().find((option) => option.value === nextStatus)
      ?.label ?? nextStatus;

  return (
    <Modal
      open={open}
      title={intl.formatMessage({
        id: 'pages.runtime.alerts.disposition.title',
        defaultMessage: '记录处置结论',
      })}
      okText={intl.formatMessage({
        id: 'pages.runtime.alerts.disposition.save',
        defaultMessage: '保存处置结论',
      })}
      cancelText={intl.formatMessage({
        id: 'pages.runtime.alerts.disposition.cancel',
        defaultMessage: '取消',
      })}
      confirmLoading={saving}
      okButtonProps={{ disabled: !canTriage }}
      onOk={() => form.submit()}
      onCancel={onCancel}
      destroyOnHidden
      width={640}
    >
      {alert ? (
        <Space orientation="vertical" size={16} style={{ width: '100%' }}>
          <Descriptions
            size="small"
            bordered
            column={1}
            items={[
              {
                key: 'alert',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.disposition.alert',
                  defaultMessage: '告警',
                }),
                children: alert.detection?.display_title || alert.alert_id,
              },
              {
                key: 'current',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.disposition.currentStatus',
                  defaultMessage: '当前状态',
                }),
                children: (
                  <Tag color={status.color} variant="outlined">
                    {status.label}
                  </Tag>
                ),
              },
              {
                key: 'judgment',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.disposition.aiAdvice',
                  defaultMessage: 'AI 建议',
                }),
                children: canReadJudgment ? (
                  <Space size={4} wrap>
                    <JudgmentTag judgment={alert.judgment} showScore={false} />
                    {alert.judgment ? (
                      <Typography.Text type="secondary">
                        {intl.formatMessage(
                          {
                            id: 'pages.runtime.alerts.disposition.judgedAt',
                            defaultMessage: '研判于 {time}',
                          },
                          {
                            time: formatAlertTime(alert.judgment.created_at),
                          },
                        )}
                      </Typography.Text>
                    ) : null}
                  </Space>
                ) : (
                  <Typography.Text type="secondary">
                    {intl.formatMessage({
                      id: 'pages.runtime.alerts.disposition.noJudgmentPermission',
                      defaultMessage: '无权限查看（runtime:judgment_read）',
                    })}
                  </Typography.Text>
                ),
              },
              {
                key: 'response',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.disposition.actualResponse',
                  defaultMessage: '实际响应',
                }),
                children: (
                  <Space size={4} wrap>
                    <Tag variant="outlined">
                      {policy?.modeLabel} · {policy?.actionLabel}
                    </Tag>
                    <Tag color={effect.color}>{effect.label}</Tag>
                    <Typography.Text type="secondary">
                      {policy?.note}
                    </Typography.Text>
                  </Space>
                ),
              },
            ]}
          />

          <Form
            form={form}
            layout="vertical"
            onFinish={submit}
            disabled={!canTriage || saving}
          >
            <Form.Item
              name="status"
              label={intl.formatMessage({
                id: 'pages.runtime.alerts.disposition.conclusion',
                defaultMessage: '处置结论',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.runtime.alerts.disposition.conclusionRequired',
                    defaultMessage: '请选择处置结论',
                  }),
                },
              ]}
            >
              <Select options={triageStatusOptions()} />
            </Form.Item>
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.disposition.statusChange',
                  defaultMessage: '状态变更：{current}',
                },
                { current: status.label },
              )}
              {nextLabel && nextLabel !== status.label
                ? ` → ${nextLabel}`
                : intl.formatMessage({
                    id: 'pages.runtime.alerts.disposition.unchanged',
                    defaultMessage: '（不变）',
                  })}
            </Typography.Text>
            <Form.Item
              name="comment"
              label={intl.formatMessage({
                id: 'pages.runtime.alerts.disposition.comment',
                defaultMessage: '备注',
              })}
              style={{ marginTop: 12 }}
            >
              <TextArea
                rows={4}
                maxLength={4000}
                showCount
                placeholder={intl.formatMessage({
                  id: 'pages.runtime.alerts.disposition.commentPlaceholder',
                  defaultMessage: '记录判断依据、复核结论或后续动作',
                })}
              />
            </Form.Item>
            {error ? <AntAlert type="error" showIcon title={error} /> : null}
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.alerts.disposition.auditNote',
                defaultMessage: '人工结论与实际响应分别留痕，提交后写入审计。',
              })}
            </Typography.Text>
          </Form>
        </Space>
      ) : null}
    </Modal>
  );
}
