import { ArrowRightOutlined, FileSearchOutlined } from '@ant-design/icons';
import { Link, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Collapse,
  Descriptions,
  Flex,
  Space,
  Tag,
  Typography,
} from 'antd';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import AlertConversation from './alert-conversation';
import AlertDetections from './alert-detections';
import { evidenceTagColor, isSessionLevelAlert } from './execution-evidence';
import AlertInvestigation from './investigation';
import AlertJudgment from './judgment';
import { formatAlertTime } from './model';
import type { AlertEvidenceState } from './use-alert-evidence';

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

/**
 * 证据与上下文：会话对话、检测历史、完整研判记录和执行链读取入口。
 * 与首屏重复的结论不在这里再完整复述一次。
 */
export default function AlertEvidenceContext({
  alert,
  canReadJudgment,
  canRunJudgment,
  canTriage,
  evidenceState,
  sessionHref,
  toolUseId,
  judgmentRunNonce = 0,
  onReview,
}: {
  alert: RuntimeAlert;
  canReadJudgment: boolean;
  canRunJudgment: boolean;
  canTriage: boolean;
  evidenceState: AlertEvidenceState;
  sessionHref?: string;
  toolUseId?: string;
  /** 从首屏点击「发起 AI 研判」时递增，触发一次研判轮询。 */
  judgmentRunNonce?: number;
  onReview: () => void;
}) {
  const intl = useIntl();
  const {
    observation,
    evidence,
    eventsLoading,
    eventsFailed,
    traceLoading,
    traceFailed,
    retry,
  } = evidenceState;
  const fields = observation?.normalized_fields ?? {};
  const input =
    fields.tool_input && typeof fields.tool_input === 'object'
      ? (fields.tool_input as Record<string, unknown>)
      : {};
  const command = textValue(input.command) || textValue(fields.command);
  const path =
    textValue(input.file_path) ||
    textValue(input.path) ||
    textValue(fields.file_path);
  const tool = textValue(fields.tool_name);
  const cwd = textValue(fields.cwd);
  const sessionLevel = isSessionLevelAlert(alert);
  const controlPointText =
    alert.control_point ||
    (sessionLevel
      ? intl.formatMessage({
          id: 'pages.runtime.alerts.evidenceContext.sessionLevelNotApplicable',
          defaultMessage: '不适用（会话级研判）',
        })
      : intl.formatMessage({
          id: 'pages.runtime.alerts.evidenceContext.notProvided',
          defaultMessage: '—',
        }));

  return (
    <Flex vertical gap={16}>
      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.evidenceContext.observedTitle',
          defaultMessage: '已观测证据',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {observation
              ? intl.formatMessage({
                  id: 'pages.runtime.alerts.evidenceContext.fromReference',
                  defaultMessage: '来自证据事件引用',
                })
              : alert.evidence_event_ids?.length
                ? intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.notReadYet',
                    defaultMessage: '尚未读取',
                  })
                : '—'}
          </Typography.Text>
        }
      >
        <Flex vertical gap={12}>
          {eventsLoading ? (
            <Typography.Text type="secondary" role="status">
              {intl.formatMessage({
                id: 'pages.runtime.alerts.evidenceContext.eventsLoading',
                defaultMessage: '正在读取证据事件…',
              })}
            </Typography.Text>
          ) : eventsFailed > 0 ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.evidenceContext.eventsFailed',
                  defaultMessage: '{count} 条证据事件读取失败',
                },
                { count: eventsFailed },
              )}
              description={intl.formatMessage({
                id: 'pages.runtime.alerts.evidenceContext.eventsFailedNote',
                defaultMessage: '读取失败不能当作未采集；执行结果仍保持未知。',
              })}
              action={
                <Button size="small" onClick={retry}>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.retry',
                    defaultMessage: '重试',
                  })}
                </Button>
              }
            />
          ) : null}
          <Descriptions
            size="small"
            column={{ xs: 1, sm: 2 }}
            items={[
              {
                key: 'tool',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.evidenceContext.tool',
                  defaultMessage: '工具',
                }),
                children:
                  tool ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.notProvided',
                    defaultMessage: '—',
                  }),
              },
              {
                key: 'control',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.evidenceContext.controlPoint',
                  defaultMessage: '控制点',
                }),
                children: controlPointText,
              },
              {
                key: 'target',
                label: command
                  ? intl.formatMessage({
                      id: 'pages.runtime.alerts.evidenceContext.command',
                      defaultMessage: '命令',
                    })
                  : intl.formatMessage({
                      id: 'pages.runtime.alerts.evidenceContext.target',
                      defaultMessage: '目标',
                    }),
                children:
                  command ||
                  path ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.notProvided',
                    defaultMessage: '—',
                  }),
                span: 2,
              },
              {
                key: 'cwd',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.evidenceContext.cwd',
                  defaultMessage: '工作目录',
                }),
                children:
                  cwd ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.notProvided',
                    defaultMessage: '—',
                  }),
              },
              {
                key: 'event',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.evidenceContext.observedEvent',
                  defaultMessage: '观测事件',
                }),
                children: observation
                  ? `${observation.event_id} · ${formatAlertTime(observation.observed_at)}`
                  : intl.formatMessage({
                      id: 'pages.runtime.alerts.evidenceContext.notProvided',
                      defaultMessage: '—',
                    }),
              },
              {
                key: 'result',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.evidenceContext.toolResult',
                  defaultMessage: '工具返回',
                }),
                children: (
                  <Space size={4} wrap>
                    <Tag color={evidenceTagColor(evidence?.tone ?? 'default')}>
                      {evidence?.label ??
                        intl.formatMessage({
                          id: 'pages.runtime.alerts.evidenceContext.notReadYet',
                          defaultMessage: '尚未读取',
                        })}
                    </Tag>
                    {traceLoading ? (
                      <Tag color="blue">
                        {intl.formatMessage({
                          id: 'pages.runtime.alerts.evidenceContext.reading',
                          defaultMessage: '读取中',
                        })}
                      </Tag>
                    ) : null}
                    {traceFailed ? (
                      <Tag color="orange">
                        {intl.formatMessage({
                          id: 'pages.runtime.alerts.evidenceContext.readFailed',
                          defaultMessage: '读取失败',
                        })}
                      </Tag>
                    ) : null}
                  </Space>
                ),
              },
              ...(toolUseId
                ? [
                    {
                      key: 'tool-use',
                      label: intl.formatMessage({
                        id: 'pages.runtime.alerts.evidenceContext.relatedId',
                        defaultMessage: '关联标识',
                      }),
                      children: (
                        <Typography.Text code copyable={{ text: toolUseId }}>
                          tool_use_id={toolUseId}
                        </Typography.Text>
                      ),
                    },
                  ]
                : []),
            ]}
          />
          {evidence?.resultEvent ? (
            <Card
              size="small"
              type="inner"
              title={intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.evidenceContext.resultTitle',
                  defaultMessage: '工具返回 · {eventId}',
                },
                { eventId: evidence.resultEvent.event_id },
              )}
            >
              <Typography.Paragraph
                style={{
                  margin: 0,
                  maxHeight: 420,
                  overflow: 'auto',
                  whiteSpace: 'pre-wrap',
                  fontFamily: 'monospace',
                  fontSize: 13,
                }}
              >
                {evidence.resultText ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.resultRestricted',
                    defaultMessage:
                      '已采集工具结束事件，但当前账号无权查看返回内容。',
                  })}
              </Typography.Paragraph>
            </Card>
          ) : evidence && evidence.kind !== 'not_applicable' ? (
            <Card size="small" type="inner">
              <Flex align="center" justify="space-between" gap={12} wrap>
                <Flex vertical gap={2}>
                  {evidence.label !== '—' ? (
                    <Typography.Text strong>{evidence.label}</Typography.Text>
                  ) : null}
                  <Typography.Text type="secondary">
                    {evidence.description}
                  </Typography.Text>
                </Flex>
                {evidence.kind !== 'no_tool_id' ? (
                  <Button size="small" onClick={onReview} loading={traceLoading}>
                    {intl.formatMessage({
                      id: 'pages.runtime.alerts.evidenceContext.reviewExecution',
                      defaultMessage: '核查执行结果',
                    })}
                  </Button>
                ) : null}
              </Flex>
            </Card>
          ) : null}
          {sessionHref ? (
            <Link to={sessionHref}>
              <Button type="link" size="small" icon={<ArrowRightOutlined />}>
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.evidenceContext.openSession',
                  defaultMessage: '打开 Agent 会话',
                })}
              </Button>
            </Link>
          ) : null}
        </Flex>
      </Card>

      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.evidenceContext.conversationTitle',
          defaultMessage: '会话对话',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.evidenceContext.conversationNote',
              defaultMessage: '按需加载 · 正文受 runtime:read_sensitive 控制',
            })}
          </Typography.Text>
        }
      >
        <AlertConversation alert={alert} />
      </Card>

      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.evidenceContext.detectionHistoryTitle',
          defaultMessage: '检测历史',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.evidenceContext.detectionHistoryNote',
              defaultMessage: '不可变检测实例',
            })}
          </Typography.Text>
        }
      >
        <AlertDetections alert={alert} />
      </Card>

      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.evidenceContext.judgmentRecordTitle',
          defaultMessage: '完整 AI 研判记录',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.evidenceContext.judgmentRecordNote',
              defaultMessage: '结论、证据、上下文覆盖与人工确认',
            })}
          </Typography.Text>
        }
      >
        <Collapse
          size="small"
          defaultActiveKey={['judgment']}
          items={[
            {
              key: 'judgment',
              label: intl.formatMessage({
                id: 'pages.runtime.alerts.evidenceContext.expandJudgment',
                defaultMessage: '展开 AI 研判详情',
              }),
              children: canReadJudgment ? (
                <AlertJudgment
                  alert={alert}
                  canRead={canReadJudgment}
                  canRun={canRunJudgment}
                  canTriage={canTriage}
                  runNonce={judgmentRunNonce}
                />
              ) : (
                <Alert
                  type="warning"
                  showIcon
                  title={intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.noJudgmentPermission',
                    defaultMessage: '无权限查看 AI 研判',
                  })}
                  description={intl.formatMessage({
                    id: 'pages.runtime.alerts.evidenceContext.noJudgmentPermissionNote',
                    defaultMessage: '当前账号缺少 runtime:judgment_read 权限。',
                  })}
                />
              ),
            },
          ]}
        />
      </Card>

      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.evidenceContext.environmentTitle',
          defaultMessage: '环境与会话关联',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.evidenceContext.environmentNote',
              defaultMessage: '证据事件、工作目录与关联 Skill',
            })}
          </Typography.Text>
        }
      >
        <AlertInvestigation alert={alert} />
      </Card>

      <Space align="start" size={6}>
        <FileSearchOutlined
          style={{ color: 'var(--ant-color-text-tertiary, #8c8c8c)' }}
        />
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.alerts.evidenceContext.footerNote',
            defaultMessage:
              '证据按后端脱敏投影展示；缺失字段以 — 表示，不推断执行成功。',
          })}
        </Typography.Text>
      </Space>
    </Flex>
  );
}
