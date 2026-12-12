import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Descriptions,
  Drawer,
  Flex,
  Space,
  Switch,
  Tag,
  Typography,
  theme,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import {
  pairingConfidenceLabel,
  surfaceLabel,
  traceKindLabel,
  traceStatusLabel,
} from '@/components/SessionTrace/labels';
import { productDisplayName } from './adapters';
import { useWorkbenchStyles } from './styles';
import type { EventSource, EvidenceSelection } from './types';
import {
  COLLECTION_META,
  decisionActionLabel,
  formatDateTime,
  jsonPreview,
  maskPayload,
  receiptColor,
  receiptLabel,
  SEVERITY_META,
  severityLabel,
  shortId,
} from './utils';

type Props = {
  selection: EvidenceSelection | null;
  onClose: () => void;
};

function eventOf(selection: EvidenceSelection | null): EventSource | undefined {
  if (!selection) return undefined;
  return selection.event;
}

function titleOf(selection: EvidenceSelection | null): string {
  const intl = getIntl();
  if (!selection) {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.evidence.title',
      defaultMessage: '证据详情',
    });
  }
  switch (selection.type) {
    case 'item':
      return selection.item.title;
    case 'event':
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.evidence.title.event',
          defaultMessage: '原始事件 · {name}',
        },
        { name: selection.event.nativeEventName },
      );
    case 'judgment':
      return selection.judgment.title;
    case 'node':
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.evidence.title.node',
          defaultMessage: '执行节点 · {label}',
        },
        { label: selection.node.data.label },
      );
    case 'span':
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.evidence.title.span',
          defaultMessage: '执行区间 · {name}',
        },
        { name: selection.span.name },
      );
  }
}

function statusTag(status?: string) {
  const intl = getIntl();
  if (!status) return null;
  const color =
    status === 'ok'
      ? 'green'
      : status === 'blocked'
        ? 'red'
        : status === 'error'
          ? 'red'
          : status === 'pending'
            ? 'orange'
            : status === 'running'
              ? 'blue'
              : 'default';
  const label =
    status === 'ok'
      ? intl.formatMessage({
          id: 'pages.runtime.sessions.evidence.status.ok',
          defaultMessage: '完成',
        })
      : status === 'blocked'
        ? intl.formatMessage({
            id: 'pages.runtime.sessions.evidence.status.blocked',
            defaultMessage: '已阻断',
          })
        : status === 'error'
          ? intl.formatMessage({
              id: 'pages.runtime.sessions.evidence.status.error',
              defaultMessage: '失败',
            })
          : status === 'pending'
            ? intl.formatMessage({
                id: 'pages.runtime.sessions.evidence.status.pending',
                defaultMessage: '待回执',
              })
            : status === 'running'
              ? intl.formatMessage({
                  id: 'pages.runtime.sessions.evidence.status.running',
                  defaultMessage: '进行中',
                })
              : traceStatusLabel(status);
  return <Tag color={color}>{label}</Tag>;
}

/** 统一证据抽屉：回放节点、执行图节点、瀑布区间和原始事件共用。 */
export default function EvidenceDrawer({ selection, onClose }: Props) {
  const intl = useIntl();
  const { styles } = useWorkbenchStyles();
  const { token } = theme.useToken();
  const [showRaw, setShowRaw] = useState(false);
  const event = eventOf(selection);

  useEffect(() => {
    setShowRaw(false);
  }, [selection]);

  const safePayload = useMemo(
    () => (showRaw ? event?.payload : maskPayload(event?.payload ?? {})),
    [event, showRaw],
  );

  const item = selection?.type === 'item' ? selection.item : undefined;
  const judgment =
    selection?.type === 'judgment' ? selection.judgment : undefined;
  const node = selection?.type === 'node' ? selection.node : undefined;
  const span = selection?.type === 'span' ? selection.span : undefined;
  const decision = item?.decision ?? judgment?.decision;
  const receipt = item?.receipt ?? judgment?.receipt;

  return (
    <Drawer
      title={titleOf(selection)}
      open={Boolean(selection)}
      onClose={onClose}
      size={560}
      destroyOnHidden
    >
      {selection ? (
        <Flex vertical gap={16}>
          <Descriptions
            size="small"
            bordered
            column={1}
            items={[
              {
                key: 'kind',
                label: intl.formatMessage({
                  id: 'pages.runtime.sessions.evidence.kind',
                  defaultMessage: '证据类型',
                }),
                children:
                  selection.type === 'item'
                    ? intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.kind.item',
                        defaultMessage: '回放行为节点',
                      })
                    : selection.type === 'event'
                      ? intl.formatMessage({
                          id: 'pages.runtime.sessions.evidence.kind.event',
                          defaultMessage: '原始事件',
                        })
                      : selection.type === 'judgment'
                        ? intl.formatMessage({
                            id: 'pages.runtime.sessions.evidence.kind.judgment',
                            defaultMessage: 'AI 研判',
                          })
                        : selection.type === 'node'
                          ? intl.formatMessage(
                              {
                                id: 'pages.runtime.sessions.evidence.kind.node',
                                defaultMessage: '执行图节点 · {kind}',
                              },
                              { kind: traceKindLabel(selection.node.data.kind) },
                            )
                          : intl.formatMessage(
                              {
                                id: 'pages.runtime.sessions.evidence.kind.span',
                                defaultMessage: '执行区间 · {kind}',
                              },
                              { kind: traceKindLabel(selection.span.kind) },
                            ),
              },
              ...(item
                ? [
                    ...(item.status
                      ? [
                          {
                            key: 'status',
                            label: intl.formatMessage({
                              id: 'pages.runtime.sessions.evidence.result',
                              defaultMessage: '执行结果',
                            }),
                            children: statusTag(item.status),
                          },
                        ]
                      : []),
                    {
                      key: 'target',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.target',
                        defaultMessage: '目标',
                      }),
                      children: item.target ?? '—',
                    },
                  ]
                : []),
              ...(judgment
                ? [
                    {
                      key: 'severity',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.severity',
                        defaultMessage: '风险等级',
                      }),
                      children: (
                        <Tag color={SEVERITY_META[judgment.severity].color}>
                          {severityLabel(judgment.severity)}
                        </Tag>
                      ),
                    },
                    {
                      key: 'summary',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.judgmentSummary',
                        defaultMessage: '研判摘要',
                      }),
                      children: judgment.summary,
                    },
                  ]
                : []),
              ...(node
                ? [
                    {
                      key: 'nodeStatus',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.nodeStatus',
                        defaultMessage: '节点状态',
                      }),
                      children:
                        node.data.status === 'observed'
                          ? intl.formatMessage({
                              id: 'pages.runtime.sessions.evidence.nodeStatus.observed',
                              defaultMessage: '已观测',
                            })
                          : traceStatusLabel(node.data.status),
                    },
                    ...(node.data.kind === 'tool'
                      ? [
                          {
                            key: 'pairing',
                            label: intl.formatMessage({
                              id: 'pages.runtime.sessions.evidence.pairing',
                              defaultMessage: '配对置信度',
                            }),
                            children: pairingConfidenceLabel(
                              node.data.pairingConfidence,
                            ),
                          },
                        ]
                      : []),
                    {
                      key: 'duration',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.duration',
                        defaultMessage: '耗时',
                      }),
                      children:
                        node.data.durationMs == null
                          ? '—'
                          : `${node.data.durationMs}ms`,
                    },
                  ]
                : []),
              ...(span
                ? [
                    {
                      key: 'spanStatus',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.spanStatus',
                        defaultMessage: '区间状态',
                      }),
                      children: traceStatusLabel(span.status),
                    },
                    {
                      key: 'spanStart',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.start',
                        defaultMessage: '开始',
                      }),
                      children: formatDateTime(span.started_at),
                    },
                    {
                      key: 'spanEnd',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.end',
                        defaultMessage: '结束',
                      }),
                      children: span.ended_at
                        ? formatDateTime(span.ended_at)
                        : '—',
                    },
                  ]
                : []),
              ...(event
                ? [
                    {
                      key: 'observed',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.observedAt',
                        defaultMessage: '观测时间',
                      }),
                      children: formatDateTime(event.observedAt),
                    },
                    {
                      key: 'product',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.eventSource',
                        defaultMessage: '事件来源',
                      }),
                      children: `${productDisplayName(event.product)} · ${surfaceLabel(event.surface)}`,
                    },
                    {
                      key: 'native',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.nativeEvent',
                        defaultMessage: '原生事件',
                      }),
                      children: (
                        <Space size={6} wrap>
                          <span className={styles.mono}>
                            {event.nativeEventName}
                          </span>
                          <Tag
                            color={
                              event.recognized
                                ? 'green'
                                : COLLECTION_META.unrecognized.color
                            }
                          >
                            {event.recognized
                              ? intl.formatMessage({
                                  id: 'pages.runtime.sessions.evidence.recognized',
                                  defaultMessage: '已识别',
                                })
                              : intl.formatMessage({
                                  id: 'pages.runtime.sessions.evidence.unrecognized',
                                  defaultMessage: '尚未识别',
                                })}
                          </Tag>
                        </Space>
                      ),
                    },
                    {
                      key: 'eventId',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.evidence.eventId',
                        defaultMessage: '事件 ID / 序号',
                      }),
                      children: (
                        <span className={styles.mono}>
                          {event.eventId} · #{event.sequence}
                        </span>
                      ),
                    },
                  ]
                : []),
            ]}
          />

          {decision || receipt ? (
            <div>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.evidence.dispositionChain',
                  defaultMessage: '处置链',
                })}
              </Typography.Text>
              <div style={{ marginTop: 8 }}>
                <Space
                  orientation="vertical"
                  size={8}
                  style={{ width: '100%' }}
                >
                  {decision ? (
                    <Space size={6} wrap>
                      <SafetyCertificateOutlined />
                      <Typography.Text>
                        {intl.formatMessage(
                          {
                            id: 'pages.runtime.sessions.evidence.systemDecision',
                            defaultMessage: '系统决策 · {action}',
                          },
                          { action: decisionActionLabel(decision.action) },
                        )}
                      </Typography.Text>
                      <Tag>{decision.ruleId}</Tag>
                      <Typography.Text type="secondary">
                        {decision.detail}
                      </Typography.Text>
                    </Space>
                  ) : null}
                  {receipt ? (
                    <Space size={6} wrap>
                      {receipt.state === 'confirmed' ? (
                        <CheckCircleOutlined
                          style={{ color: token.colorSuccess }}
                        />
                      ) : receipt.state === 'pending' ? (
                        <ClockCircleOutlined
                          style={{ color: token.colorWarning }}
                        />
                      ) : (
                        <CloseCircleOutlined />
                      )}
                      <Typography.Text>
                        {intl.formatMessage(
                          {
                            id: 'pages.runtime.sessions.evidence.executionReceipt',
                            defaultMessage: '执行回执 · {receipt}',
                          },
                          { receipt: receiptLabel(receipt) },
                        )}
                      </Typography.Text>
                      <Tag color={receiptColor(receipt.state)}>
                        {receipt.state === 'confirmed'
                          ? intl.formatMessage({
                              id: 'pages.runtime.sessions.evidence.receipt.confirmed',
                              defaultMessage: '已确认',
                            })
                          : receipt.state === 'pending'
                            ? intl.formatMessage({
                                id: 'pages.runtime.sessions.evidence.receipt.pending',
                                defaultMessage: '待确认',
                              })
                            : intl.formatMessage({
                                id: 'pages.runtime.sessions.evidence.receipt.notRequired',
                                defaultMessage: '无需回执',
                              })}
                      </Tag>
                      <Typography.Text type="secondary">
                        {receipt.detail}
                      </Typography.Text>
                    </Space>
                  ) : null}
                </Space>
              </div>
            </div>
          ) : null}

          {item?.args ? (
            <div>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.evidence.callArgs',
                  defaultMessage: '调用参数',
                })}
              </Typography.Text>
              <pre className={styles.drawerJson}>
                {jsonPreview(maskPayload(item.args))}
              </pre>
            </div>
          ) : null}

          {item?.result ? (
            <div>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.evidence.resultValue',
                  defaultMessage: '返回值',
                })}
              </Typography.Text>
              <pre className={styles.drawerJson}>{item.result}</pre>
            </div>
          ) : null}

          {node?.data.attributes ? (
            <div>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.evidence.nodeAttributes',
                  defaultMessage: '节点属性',
                })}
              </Typography.Text>
              <pre className={styles.drawerJson}>
                {jsonPreview(maskPayload(node.data.attributes))}
              </pre>
            </div>
          ) : null}

          {span?.attributes ? (
            <div>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.evidence.spanAttributes',
                  defaultMessage: '区间属性',
                })}
              </Typography.Text>
              <pre className={styles.drawerJson}>
                {jsonPreview(maskPayload(span.attributes))}
              </pre>
            </div>
          ) : null}

          {event ? (
            <div>
              <Flex align="center" justify="space-between" gap={12}>
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.evidence.rawEvent',
                    defaultMessage: '原始事件',
                  })}
                </Typography.Text>
                <Space size={6}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {intl.formatMessage({
                      id: 'pages.runtime.sessions.evidence.maskedByDefault',
                      defaultMessage: '默认脱敏',
                    })}
                  </Typography.Text>
                  <Switch
                    size="small"
                    checked={showRaw}
                    onChange={setShowRaw}
                    checkedChildren={intl.formatMessage({
                      id: 'pages.runtime.sessions.evidence.raw',
                      defaultMessage: '原文',
                    })}
                    unCheckedChildren={intl.formatMessage({
                      id: 'pages.runtime.sessions.evidence.masked',
                      defaultMessage: '脱敏',
                    })}
                  />
                </Space>
              </Flex>
              <pre className={styles.drawerJson}>
                {jsonPreview(safePayload)}
              </pre>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.sessions.evidence.rawNote',
                    defaultMessage:
                      '事件 {id} · 敏感字段仅在本地原型中切换显示，真实环境需按权限与审计策略控制。',
                  },
                  { id: shortId(event.eventId) },
                )}
              </Typography.Text>
            </div>
          ) : (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessions.evidence.noLinkedEvent',
                defaultMessage: '该节点没有关联的原始事件',
              })}
            </Typography.Text>
          )}
        </Flex>
      ) : null}
    </Drawer>
  );
}
