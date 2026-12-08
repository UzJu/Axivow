import { AuditOutlined, EditOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Flex,
  Space,
  Tag,
  Typography,
} from 'antd';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { JudgmentTag, recommendedActionLabel } from './judgment-ui';
import {
  effectMeta,
  formatAlertTime,
  policyModeMeta,
  statusMeta,
} from './model';

/**
 * 处置记录：AI 建议、人工结论、实际响应动作与回执分别留痕。
 * 后端只保留最近一次人工处置结论，页面不伪造历史记录。
 */
export default function AlertDispositionRecord({
  alert,
  canTriage,
  canReadJudgment,
  onRecord,
}: {
  alert: RuntimeAlert;
  canTriage: boolean;
  canReadJudgment: boolean;
  onRecord: () => void;
}) {
  const intl = useIntl();
  const status = statusMeta(alert.status);
  const policy = policyModeMeta(alert);
  const effect = effectMeta(alert.effect_status);
  const judgment = alert.judgment;

  const aiAdvice = !canReadJudgment ? (
    <Typography.Text type="secondary">
      {intl.formatMessage({
        id: 'pages.runtime.alerts.dispositionRecord.noJudgmentPermission',
        defaultMessage: '无权限查看 AI 研判（runtime:judgment_read）。',
      })}
    </Typography.Text>
  ) : judgment ? (
    <Flex vertical gap={4}>
      <Space size={4} wrap>
        <JudgmentTag judgment={judgment} />
        {judgment.recommended_action ? (
          <Tag variant="outlined">
            {recommendedActionLabel(judgment.recommended_action)}
          </Tag>
        ) : null}
        {judgment.shadow ? (
          <Tag color="purple">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.dispositionRecord.shadow',
              defaultMessage: '影子',
            })}
          </Tag>
        ) : null}
      </Space>
      <Typography.Text type="secondary">
        {intl.formatMessage(
          {
            id: 'pages.runtime.alerts.dispositionRecord.judgedAtNote',
            defaultMessage:
              '研判时间 {time}；模型建议不替代策略决定与人工结论。',
          },
          { time: formatAlertTime(judgment.created_at) },
        )}
      </Typography.Text>
    </Flex>
  ) : (
    <Typography.Text type="secondary">
      {intl.formatMessage({
        id: 'pages.runtime.alerts.dispositionRecord.noJudgment',
        defaultMessage: '尚未生成 AI 研判；未研判不代表没有风险。',
      })}
    </Typography.Text>
  );

  return (
    <Flex vertical gap={16}>
      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.dispositionRecord.currentStatus',
          defaultMessage: '当前处置状态',
        })}
        extra={
          <Tag color={status.color} variant="outlined">
            {status.label}
          </Tag>
        }
      >
        <Flex vertical gap={12}>
          <Descriptions
            size="small"
            column={{ xs: 1, sm: 2 }}
            items={[
              {
                key: 'assignee',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.dispositionRecord.assignee',
                  defaultMessage: '负责人',
                }),
                children:
                  alert.assignee_id ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.dispositionRecord.unassigned',
                    defaultMessage: '未分配',
                  }),
              },
              {
                key: 'updated',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.dispositionRecord.updatedAt',
                  defaultMessage: '告警最近更新',
                }),
                children: formatAlertTime(alert.updated_at),
              },
              {
                key: 'comment',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.dispositionRecord.latestComment',
                  defaultMessage: '最近人工备注',
                }),
                span: 2,
                children:
                  alert.comment ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.dispositionRecord.noComment',
                    defaultMessage: '暂无处置备注',
                  }),
              },
            ]}
          />
          {!canTriage ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'pages.runtime.alerts.dispositionRecord.missingTriagePermission',
                defaultMessage: '当前账号缺少 runtime:triage 权限',
              })}
              description={intl.formatMessage({
                id: 'pages.runtime.alerts.dispositionRecord.triagePermissionNote',
                defaultMessage: '仅可查看告警与证据，不能记录处置结论。',
              })}
            />
          ) : (
            <Button
              type="primary"
              icon={<EditOutlined />}
              style={{ alignSelf: 'flex-start' }}
              onClick={onRecord}
            >
              {intl.formatMessage({
                id: 'pages.runtime.alerts.dispositionRecord.record',
                defaultMessage: '记录处置结论',
              })}
            </Button>
          )}
        </Flex>
      </Card>

      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.dispositionRecord.trailTitle',
          defaultMessage: '三方留痕',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.dispositionRecord.trailNote',
              defaultMessage: '建议、结论与实际响应分别记录',
            })}
          </Typography.Text>
        }
      >
        <Flex vertical gap={12}>
          <Descriptions
            size="small"
            bordered
            column={1}
            items={[
              {
                key: 'ai',
                label: (
                  <Space size={4}>
                    <AuditOutlined />{' '}
                    {intl.formatMessage({
                      id: 'pages.runtime.alerts.dispositionRecord.aiAdvice',
                      defaultMessage: 'AI 建议',
                    })}
                  </Space>
                ),
                children: aiAdvice,
              },
              {
                key: 'human',
                label: (
                  <Space size={4}>
                    <EditOutlined />{' '}
                    {intl.formatMessage({
                      id: 'pages.runtime.alerts.dispositionRecord.humanConclusion',
                      defaultMessage: '人工结论',
                    })}
                  </Space>
                ),
                children: (
                  <Flex vertical gap={4}>
                    <Space size={4} wrap>
                      <Tag color={status.color} variant="outlined">
                        {status.label}
                      </Tag>
                      {alert.assignee_id ? (
                        <Typography.Text type="secondary">
                          {intl.formatMessage(
                            {
                              id: 'pages.runtime.alerts.dispositionRecord.assigneeLabel',
                              defaultMessage: '负责人 {assignee}',
                            },
                            { assignee: alert.assignee_id },
                          )}
                        </Typography.Text>
                      ) : null}
                    </Space>
                    <Typography.Text type="secondary">
                      {alert.comment ||
                        intl.formatMessage({
                          id: 'pages.runtime.alerts.dispositionRecord.noHumanComment',
                          defaultMessage: '尚未记录人工备注。',
                        })}
                    </Typography.Text>
                  </Flex>
                ),
              },
              {
                key: 'effect',
                label: (
                  <Space size={4}>
                    <AuditOutlined />{' '}
                    {intl.formatMessage({
                      id: 'pages.runtime.alerts.dispositionRecord.actualEffect',
                      defaultMessage: '实际响应动作与回执',
                    })}
                  </Space>
                ),
                children: (
                  <Flex vertical gap={4}>
                    <Space size={4} wrap>
                      <Tag
                        color={
                          policy.tone === 'success'
                            ? 'green'
                            : policy.tone === 'warning'
                              ? 'gold'
                              : 'default'
                        }
                      >
                        {policy.modeLabel}
                      </Tag>
                      <Tag variant="outlined">{policy.actionLabel}</Tag>
                      <Tag color={effect.color}>{effect.label}</Tag>
                    </Space>
                    <Typography.Text type="secondary">
                      {policy.note}
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.alerts.dispositionRecord.effectDetail',
                          defaultMessage:
                            '控制点 {controlPoint} · 策略版本 {policyVersion} · 端点回执 {receipt}',
                        },
                        {
                          controlPoint:
                            alert.control_point ||
                            intl.formatMessage({
                              id: 'pages.runtime.alerts.common.notReported',
                              defaultMessage: '未上报',
                            }),
                          policyVersion:
                            alert.policy_version ||
                            intl.formatMessage({
                              id: 'pages.runtime.alerts.common.notReported',
                              defaultMessage: '未上报',
                            }),
                          receipt: effect.label,
                        },
                      )}
                    </Typography.Text>
                  </Flex>
                ),
              },
            ]}
          />
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.dispositionRecord.auditNote',
              defaultMessage:
                '提交人工结论后，状态与备注写入告警并进入审计；AI 建议、实际执行结果不会被人工结论覆盖。后端当前只保留最近一次人工备注。',
            })}
          </Typography.Text>
        </Flex>
      </Card>
    </Flex>
  );
}
