import { PartitionOutlined } from '@ant-design/icons';
import { getIntl, Link, useIntl } from '@umijs/max';
import {
  Button,
  Card,
  Col,
  Descriptions,
  Flex,
  Row,
  Space,
  Timeline,
  Typography,
} from 'antd';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { formatAlertTime } from './model';
import { buildAlertTimeline, timelineColor } from './timeline';
import type { AlertEvidenceState } from './use-alert-evidence';

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function clip(value: string, limit = 1200) {
  return value.length > limit
    ? `${value.slice(0, limit)}\n…${getIntl().formatMessage({
        id: 'pages.runtime.alerts.eventChain.clipped',
        defaultMessage: '（已截断）',
      })}`
    : value;
}

/**
 * 事件链：按用户任务 → 工具调用 → 工具返回或命中内容 → AI 研判 →
 * 后续动作与回执展示实际可关联事件，并把已观测的触发动作与模型推断风险分开。
 */
export default function AlertEventChain({
  alert,
  evidenceState,
  canReadJudgment,
  sessionHref,
  compact = false,
}: {
  alert: RuntimeAlert;
  evidenceState: AlertEvidenceState;
  canReadJudgment: boolean;
  sessionHref?: string;
  /** 概览内嵌时只渲染事件链，不重复触发动作与推断风险分区。 */
  compact?: boolean;
}) {
  const intl = useIntl();
  const {
    observation,
    evidence,
    conversation,
    conversationLoading,
    conversationFailed,
    eventsLoading,
    eventsFailed,
  } = evidenceState;

  const nodes = buildAlertTimeline({
    alert,
    observation,
    evidence,
    conversation,
    conversationLoading,
    conversationFailed,
    eventsLoading,
    eventsFailed,
    canReadJudgment,
  });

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
  const prompt = textValue(fields.prompt);
  const tool = textValue(fields.tool_name);
  const cwd = textValue(fields.cwd);
  const payload =
    command ||
    path ||
    prompt ||
    (Object.keys(input).length ? JSON.stringify(input, null, 2) : '');
  const isPromptEvent = alert.control_point === 'UserPromptSubmit';

  return (
    <Flex vertical gap={16}>
      <Card
        size="small"
        title={
          <Space size={6}>
            <PartitionOutlined />{' '}
            {intl.formatMessage({
              id: 'pages.runtime.alerts.eventChain.title',
              defaultMessage: '事件链',
            })}
          </Space>
        }
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.eventChain.missingNodeNote',
              defaultMessage: '缺失节点保留位置，不代表已发生或未发生',
            })}
          </Typography.Text>
        }
      >
        <Flex vertical gap={8}>
          <Timeline
            items={nodes.map((node) => ({
              key: node.key,
              color: timelineColor(node.state),
              content: (
                <Flex vertical gap={2}>
                  <Space size={8} wrap>
                    <Typography.Text strong>{node.label}</Typography.Text>
                    {node.time ? (
                      <Typography.Text
                        type="secondary"
                        style={{ fontSize: 12 }}
                      >
                        {formatAlertTime(node.time)}
                      </Typography.Text>
                    ) : null}
                  </Space>
                  <Typography.Text>{node.title}</Typography.Text>
                  {node.detail ? (
                    <Typography.Text type="secondary">
                      {node.detail}
                    </Typography.Text>
                  ) : null}
                  {node.source ? (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {intl.formatMessage(
                        {
                          id: 'pages.runtime.alerts.eventChain.relation',
                          defaultMessage: '关联：{source}',
                        },
                        {
                          source: `${node.source}${
                            node.toolUseId
                              ? ` · tool_use_id=${node.toolUseId}`
                              : ''
                          }`,
                        },
                      )}
                    </Typography.Text>
                  ) : null}
                </Flex>
              ),
            }))}
          />
          {sessionHref ? (
            <Link to={sessionHref}>
              <Button type="link" size="small">
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.eventChain.locateInSession',
                  defaultMessage: '在 Agent 会话中定位关联事件',
                })}
              </Button>
            </Link>
          ) : null}
        </Flex>
      </Card>

      {compact ? null : (
        <Row gutter={[16, 16]}>
          <Col xs={24} lg={12}>
            <Card
              size="small"
              title={intl.formatMessage({
                id: 'pages.runtime.alerts.eventChain.triggerAction',
                defaultMessage: '触发动作（已观测）',
              })}
            >
              <Descriptions
                size="small"
                column={1}
                items={[
                  {
                    key: 'control',
                    label: intl.formatMessage({
                      id: 'pages.runtime.alerts.eventChain.controlPoint',
                      defaultMessage: '控制点',
                    }),
                    children:
                      alert.control_point ||
                      intl.formatMessage({
                        id: 'pages.runtime.alerts.common.notReported',
                        defaultMessage: '未上报',
                      }),
                  },
                  {
                    key: 'tool',
                    label: intl.formatMessage({
                      id: 'pages.runtime.alerts.eventChain.toolInput',
                      defaultMessage: '工具 / 输入',
                    }),
                    children:
                      tool ||
                      (isPromptEvent
                        ? intl.formatMessage({
                            id: 'pages.runtime.alerts.eventChain.userInput',
                            defaultMessage: '用户输入',
                          })
                        : intl.formatMessage({
                            id: 'pages.runtime.alerts.eventChain.eventNotProvided',
                            defaultMessage: '关联事件未提供',
                          })),
                  },
                  {
                    key: 'payload',
                    label: command
                      ? intl.formatMessage({
                          id: 'pages.runtime.alerts.eventChain.hitCommand',
                          defaultMessage: '命中命令',
                        })
                      : path
                        ? intl.formatMessage({
                            id: 'pages.runtime.alerts.eventChain.target',
                            defaultMessage: '操作目标',
                          })
                        : intl.formatMessage({
                            id: 'pages.runtime.alerts.eventChain.payload',
                            defaultMessage: '操作内容',
                          }),
                    children: payload ? (
                      <Typography.Text code style={{ whiteSpace: 'pre-wrap' }}>
                        {clip(payload)}
                      </Typography.Text>
                    ) : (
                      intl.formatMessage({
                        id: 'pages.runtime.alerts.eventChain.eventNoPayload',
                        defaultMessage: '关联事件未提供可展示正文',
                      })
                    ),
                  },
                  {
                    key: 'cwd',
                    label: intl.formatMessage({
                      id: 'pages.runtime.alerts.eventChain.cwd',
                      defaultMessage: '工作目录',
                    }),
                    children:
                      cwd ||
                      intl.formatMessage({
                        id: 'pages.runtime.alerts.eventChain.eventNotProvided',
                        defaultMessage: '关联事件未提供',
                      }),
                  },
                  {
                    key: 'source',
                    label: intl.formatMessage({
                      id: 'pages.runtime.alerts.eventChain.evidenceSource',
                      defaultMessage: '证据来源',
                    }),
                    children: observation
                      ? `${observation.event_id} · ${formatAlertTime(observation.observed_at)}`
                      : intl.formatMessage({
                          id: 'pages.runtime.alerts.eventChain.notReadYet',
                          defaultMessage: '尚未读取',
                        }),
                  },
                ]}
              />
            </Card>
          </Col>

          <Col xs={24} lg={12}>
            <Card
              size="small"
              title={intl.formatMessage({
                id: 'pages.runtime.alerts.eventChain.inferredRisk',
                defaultMessage: 'AI 推断风险（模型结论）',
              })}
            >
              <Flex vertical gap={8}>
                <Typography.Paragraph style={{ margin: 0 }}>
                  {alert.detection?.explanation?.trim() ||
                    intl.formatMessage({
                      id: 'pages.runtime.alerts.eventChain.noExplanation',
                      defaultMessage:
                        '后端未提供检测解释；请结合会话与证据核对，不能据此推断已阻断。',
                    })}
                </Typography.Paragraph>
                {alert.reason ? (
                  <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
                    {intl.formatMessage(
                      {
                        id: 'pages.runtime.alerts.eventChain.rawReason',
                        defaultMessage: '检测原始判定：{reason}',
                      },
                      { reason: clip(alert.reason, 400) },
                    )}
                  </Typography.Paragraph>
                ) : null}
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.eventChain.factNote',
                    defaultMessage:
                      '文件内容中的可疑要求、模型推断的风险，与工具是否执行、是否有后续凭据读取或外传是不同事实；请在「证据与上下文」中逐项核查。',
                  })}
                </Typography.Text>
              </Flex>
            </Card>
          </Col>
        </Row>
      )}
    </Flex>
  );
}
