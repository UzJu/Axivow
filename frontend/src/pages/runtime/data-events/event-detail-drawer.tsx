import {
  CopyOutlined,
  EyeInvisibleOutlined,
  EyeOutlined,
  LinkOutlined,
  QuestionCircleOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { Link, useIntl, useModel } from '@umijs/max';
import type { DescriptionsProps } from 'antd';
import {
  App,
  Button,
  Descriptions,
  Drawer,
  Flex,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useRef, useState } from 'react';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import type { SensitiveExcerpt } from '@/services/ant-design-pro/api';
import type { SensitiveSpan } from '@/services/axivow/sensitive-events';
import {
  revealSensitiveOriginal,
  type SensitiveRevealResponse,
} from '@/services/axivow/sensitive-reveal';
import {
  categoryColor,
  categoryLabel,
  collectionSource,
  eventName,
  eventSeverity,
  formatTime,
  RedactedText,
  riskColor,
  type SensitiveEventView,
  severityLabel,
  shortId,
  spanSummary,
} from './shared';

type EvidenceRow = {
  key: string;
  category?: string;
  field: string;
  count: number;
  spans?: SensitiveSpan[];
  excerpt?: SensitiveExcerpt;
};

function buildEvidence(event: SensitiveEventView): EvidenceRow[] {
  const excerptByField = new Map(
    event.excerpts.map((excerpt) => [excerpt.field, excerpt]),
  );
  const rows: EvidenceRow[] = event.detections.map((detection, index) => ({
    key: `detection-${index}-${detection.field}-${detection.category}`,
    category: detection.category,
    field: detection.field,
    count: detection.count || 1,
    spans: detection.spans,
    excerpt: excerptByField.get(detection.field),
  }));
  const detectionFields = new Set(rows.map((row) => row.field));
  event.excerpts.forEach((excerpt, index) => {
    if (detectionFields.has(excerpt.field)) return;
    rows.push({
      key: `excerpt-${index}-${excerpt.field}`,
      field: excerpt.field,
      count: 0,
      excerpt,
    });
  });
  return rows;
}

function revealKey(field: string, category: string) {
  return `${field}\u0000${category}`;
}

function CategoryTag({ category }: { category?: string }) {
  if (!category) {
    return <Typography.Text type="secondary">—</Typography.Text>;
  }
  return (
    <Tooltip title={category}>
      <Tag color={categoryColor(category)}>{categoryLabel(category)}</Tag>
    </Tooltip>
  );
}

function EventDetailBody({ event }: { event: SensitiveEventView }) {
  const intl = useIntl();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const canReveal =
    initialState?.currentUser?.permissions?.includes('dlp:reveal') ?? false;
  const [revealed, setRevealed] = useState<
    Record<string, SensitiveRevealResponse>
  >({});
  const [revealingKey, setRevealingKey] = useState<string | null>(null);
  const [noSample, setNoSample] = useState(false);
  const hideTimers = useRef<Record<string, ReturnType<typeof setTimeout>>>({});

  useEffect(() => {
    const timers = hideTimers.current;
    return () => {
      for (const timer of Object.values(timers)) clearTimeout(timer);
    };
  }, []);

  const clearRevealTimer = (key: string) => {
    const timer = hideTimers.current[key];
    if (timer) {
      clearTimeout(timer);
      delete hideTimers.current[key];
    }
  };

  const hideRevealed = (key: string) => {
    clearRevealTimer(key);
    setRevealed((prev) => {
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const copy = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.runtime.dataEvents.detail.copied',
            defaultMessage: '已复制{label}',
          },
          { label },
        ),
      );
    } catch {
      message.error(
        intl.formatMessage({
          id: 'pages.runtime.dataEvents.detail.copyFailed',
          defaultMessage: '复制失败，请手动选择文本',
        }),
      );
    }
  };

  const reveal = async (field: string, category: string) => {
    const key = revealKey(field, category);
    if (revealed[key]) {
      hideRevealed(key);
      return;
    }
    setRevealingKey(key);
    try {
      const result = await revealSensitiveOriginal(
        event.event_id,
        field,
        category,
      );
      setRevealed((prev) => ({ ...prev, [key]: result }));
      clearRevealTimer(key);
      // 原文只在内存中短暂展示，60 秒后自动隐藏。
      hideTimers.current[key] = setTimeout(() => {
        setRevealed((prev) => {
          const next = { ...prev };
          delete next[key];
          return next;
        });
        delete hideTimers.current[key];
      }, 60_000);
    } catch (err) {
      // 统一错误提示由 requestErrorConfig 处理；409 表示该事件没有原文样本，
      // 在证据区给出开启入口，避免只看到一条无法执行的报错。
      const status = (err as { response?: { status?: number } })?.response
        ?.status;
      if (status === 409) setNoSample(true);
    } finally {
      setRevealingKey(null);
    }
  };

  const evidenceRows = buildEvidence(event);
  const attributionItems = [
    {
      key: 'time',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.observedAt',
        defaultMessage: '观测时间',
      }),
      children: formatTime(event.observed_at),
    },
    {
      key: 'endpoint',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.endpoint',
        defaultMessage: '终端',
      }),
      children: event.endpoint_id ? (
        <Flex vertical gap={2}>
          <Typography.Text>
            {event.hostname ||
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.unnamedEndpoint',
                defaultMessage: '未命名终端',
              })}
          </Typography.Text>
          <Typography.Text type="secondary">
            {endpointOwnerText(event.endpoint_owner)
              ? intl.formatMessage(
                  {
                    id: 'component.endpointIdentity.owner',
                    defaultMessage: '归属：{owner}',
                  },
                  { owner: endpointOwnerText(event.endpoint_owner) },
                )
              : intl.formatMessage({
                  id: 'component.endpointIdentity.unregistered',
                  defaultMessage: '归属：未登记',
                })}
          </Typography.Text>
          <Typography.Text type="secondary">
            ID {shortId(event.endpoint_id)}
          </Typography.Text>
        </Flex>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.unassignedEndpoint',
            defaultMessage: '未归属终端（网关或旧版 Agent）',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'agent',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.agent',
        defaultMessage: 'Agent',
      }),
      children: event.agent_product || (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.common.notReported',
            defaultMessage: '未上报',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'user',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.user',
        defaultMessage: '用户',
      }),
      children: event.user_id ? (
        <Typography.Text>{event.user_id}</Typography.Text>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.userNotReported',
            defaultMessage: '事件未上报用户身份',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'session',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.session',
        defaultMessage: '会话',
      }),
      children: event.session_id ? (
        <Typography.Text
          code
          copyable={{
            text: event.session_id,
            tooltips: [
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copySessionId',
                defaultMessage: '复制会话 ID',
              }),
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copiedShort',
                defaultMessage: '已复制',
              }),
            ],
          }}
        >
          {event.session_id}
        </Typography.Text>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.common.notReported',
            defaultMessage: '未上报',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'source',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.collectionSource',
        defaultMessage: '采集来源',
      }),
      children: collectionSource(event.native_event_name, event.agent_product),
    },
  ] satisfies NonNullable<DescriptionsProps['items']>;

  const evidenceColumns: ColumnsType<EvidenceRow> = [
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.category',
        defaultMessage: '分类',
      }),
      key: 'category',
      width: 100,
      render: (_, row) => <CategoryTag category={row.category} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.field',
        defaultMessage: '字段 / 位置',
      }),
      key: 'field',
      width: 168,
      render: (_, row) => (
        <Flex vertical gap={2}>
          {row.field ? (
            <Typography.Text code>{row.field}</Typography.Text>
          ) : (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.unknownField',
                defaultMessage: '未知字段',
              })}
            </Typography.Text>
          )}
          {row.field ? (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {row.spans?.length
                ? spanSummary(row.spans)
                : intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.fieldNameOnly',
                    defaultMessage: '仅字段名',
                  })}
            </Typography.Text>
          ) : null}
        </Flex>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.hitCount',
        defaultMessage: '命中次数',
      }),
      key: 'count',
      width: 76,
      render: (_, row) =>
        row.count ? (
          <Typography.Text style={{ fontVariantNumeric: 'tabular-nums' }}>
            {intl.formatMessage(
              {
                id: 'pages.runtime.dataEvents.detail.spans',
                defaultMessage: '{count} 处',
              },
              { count: row.count },
            )}
          </Typography.Text>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.redactedExcerpt',
        defaultMessage: '脱敏片段',
      }),
      key: 'excerpt',
      render: (_, row) => {
        const key = row.category ? revealKey(row.field, row.category) : '';
        const original = key ? revealed[key] : undefined;
        return (
          <Flex vertical gap={6}>
            {row.excerpt ? (
              <Flex gap={6} align="flex-start">
                <Typography.Paragraph
                  ellipsis={{ rows: 2 }}
                  style={{ marginBottom: 0, minWidth: 0 }}
                >
                  <RedactedText
                    text={row.excerpt.text.replace(/\s+/g, ' ').trim()}
                    product={event.agent_product}
                    inline
                  />
                </Typography.Paragraph>
                <Tooltip
                  title={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.copyExcerpt',
                    defaultMessage: '复制片段',
                  })}
                >
                  <Button
                    type="text"
                    size="small"
                    icon={<CopyOutlined />}
                    aria-label={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.detail.copyExcerpt',
                      defaultMessage: '复制片段',
                    })}
                    onClick={() =>
                      copy(
                        row.excerpt?.text ?? '',
                        intl.formatMessage({
                          id: 'pages.runtime.dataEvents.detail.excerptLabel',
                          defaultMessage: '片段',
                        }),
                      )
                    }
                  />
                </Tooltip>
              </Flex>
            ) : (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.hitPositionOnly',
                  defaultMessage: '仅上报命中位置',
                })}
              </Typography.Text>
            )}
            {original ? (
              <div className="ev-original">
                <Flex gap={6} align="center" wrap>
                  <Tag color="gold">
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.detail.originalSample',
                      defaultMessage: '脱敏前样本',
                    })}
                  </Tag>
                  {original.truncated ? (
                    <Typography.Text type="secondary">
                      {intl.formatMessage({
                        id: 'pages.runtime.dataEvents.detail.sampleTruncated',
                        defaultMessage: '样本已截断',
                      })}
                    </Typography.Text>
                  ) : null}
                  <Typography.Text type="secondary">
                    <SafetyCertificateOutlined />{' '}
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.detail.auditRecorded',
                      defaultMessage: '已记录审计',
                    })}
                  </Typography.Text>
                  <Button
                    type="text"
                    size="small"
                    icon={<CopyOutlined />}
                    aria-label={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.detail.copyOriginal',
                      defaultMessage: '复制原文',
                    })}
                    onClick={() =>
                      copy(
                        original.value,
                        intl.formatMessage({
                          id: 'pages.runtime.dataEvents.detail.originalLabel',
                          defaultMessage: '原文',
                        }),
                      )
                    }
                  />
                  <Button
                    type="text"
                    size="small"
                    icon={<EyeInvisibleOutlined />}
                    aria-label={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.detail.hideOriginal',
                      defaultMessage: '隐藏原文',
                    })}
                    onClick={() => hideRevealed(key)}
                  />
                </Flex>
                <Typography.Paragraph
                  style={{ whiteSpace: 'pre-wrap', marginBottom: 0 }}
                >
                  {original.value}
                </Typography.Paragraph>
              </div>
            ) : null}
          </Flex>
        );
      },
    },
  ];

  if (canReveal) {
    evidenceColumns.push({
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.original',
        defaultMessage: '原文',
      }),
      key: 'reveal',
      width: 56,
      render: (_, row) => {
        if (!row.category || !row.field) return null;
        const key = revealKey(row.field, row.category);
        const shown = Boolean(revealed[key]);
        return (
          <Tooltip
            title={
              shown
                ? intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.hideOriginal',
                    defaultMessage: '隐藏原文',
                  })
                : intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.revealOriginal',
                    defaultMessage: '查看原文（已记录审计）',
                  })
            }
          >
            <Button
              type="text"
              size="small"
              icon={shown ? <EyeInvisibleOutlined /> : <EyeOutlined />}
              loading={revealingKey === key}
              aria-label={intl.formatMessage(
                {
                  id: 'pages.runtime.dataEvents.detail.revealOriginalAria',
                  defaultMessage: '查看 {category} 的原文',
                },
                { category: row.category },
              )}
              onClick={() => reveal(row.field, row.category as string)}
            />
          </Tooltip>
        );
      },
    });
  }

  const actionItems = [
    {
      key: 'scrubbed',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.scrubbed',
        defaultMessage: '上报脱敏',
      }),
      children:
        typeof event.scrubbed === 'boolean' ? (
          <Tag color={event.scrubbed ? 'green' : 'default'}>
            {event.scrubbed
              ? intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.scrubbedReported',
                  defaultMessage: '端点已脱敏上报',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.notScrubbed',
                  defaultMessage: '未标记脱敏',
                })}
          </Tag>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.common.notReported',
              defaultMessage: '未上报',
            })}
          </Typography.Text>
        ),
    },
    {
      key: 'applied',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.applied',
        defaultMessage: '改写执行',
      }),
      children:
        typeof event.applied === 'boolean' ? (
          <Tag color={event.applied ? 'blue' : 'default'}>
            {event.applied
              ? intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.appliedDone',
                  defaultMessage: '已执行改写',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.appliedNotExecuted',
                  defaultMessage: '仅检测，未执行改写',
                })}
          </Tag>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.common.notReported',
              defaultMessage: '未上报',
            })}
          </Typography.Text>
        ),
    },
  ] satisfies NonNullable<DescriptionsProps['items']>;

  const metaItems = [
    {
      key: 'native',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.nativeEvent',
        defaultMessage: '原生事件',
      }),
      children: (
        <Typography.Text code>{event.native_event_name}</Typography.Text>
      ),
    },
    {
      key: 'event-id',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.eventId',
        defaultMessage: '事件 ID',
      }),
      children: (
        <Typography.Text
          code
          copyable={{
            text: event.event_id,
            tooltips: [
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copyEventId',
                defaultMessage: '复制事件 ID',
              }),
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copiedShort',
                defaultMessage: '已复制',
              }),
            ],
          }}
        >
          {event.event_id}
        </Typography.Text>
      ),
    },
    ...(event.asset_id
      ? [
          {
            key: 'asset',
            label: intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.relatedAsset',
              defaultMessage: '关联资产',
            }),
            children: <Typography.Text code>{event.asset_id}</Typography.Text>,
          },
        ]
      : []),
    ...(event.tool_name
      ? [
          {
            key: 'tool',
            label: intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.tool',
              defaultMessage: '工具',
            }),
            children: event.tool_name,
          },
        ]
      : []),
    ...(event.tool_input_skill
      ? [
          {
            key: 'skill',
            label: 'Skill',
            children: event.tool_input_skill,
          },
        ]
      : []),
  ] satisfies NonNullable<DescriptionsProps['items']>;

  return (
    <Flex vertical gap={20}>
      <Flex vertical gap={8}>
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.attributionTitle',
            defaultMessage: '事件归属',
          })}
        </Typography.Text>
        <Descriptions
          bordered
          size="small"
          column={1}
          items={attributionItems}
        />
      </Flex>

      <Flex vertical gap={8}>
        <Flex justify="space-between" align="baseline" gap={12} wrap>
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.hitEvidenceTitle',
              defaultMessage: '命中证据',
            })}
          </Typography.Text>
          <Typography.Text type="secondary">
            {event.detections.length
              ? intl.formatMessage(
                  {
                    id: 'pages.runtime.dataEvents.detail.fieldHits',
                    defaultMessage: '{count} 条字段级命中',
                  },
                  { count: event.detections.length },
                )
              : intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.noFieldHits',
                  defaultMessage: '无字段级命中',
                })}
            {event.excerpts.length
              ? ` · ${intl.formatMessage(
                  {
                    id: 'pages.runtime.dataEvents.detail.redactedContexts',
                    defaultMessage: '{count} 段脱敏上下文',
                  },
                  { count: event.excerpts.length },
                )}`
              : ''}
          </Typography.Text>
        </Flex>
        {evidenceRows.length ? (
          <Table<EvidenceRow>
            rowKey="key"
            size="small"
            columns={evidenceColumns}
            dataSource={evidenceRows}
            pagination={false}
            scroll={{ x: 640 }}
          />
        ) : (
          <Flex vertical gap={6}>
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.legacyCategoriesOnly',
                defaultMessage: '旧版 Agent 仅上报分类，没有字段级坐标与片段。',
              })}
            </Typography.Text>
            <Space size={[4, 4]} wrap>
              {event.categories.map((category) => (
                <CategoryTag key={category} category={category} />
              ))}
            </Space>
          </Flex>
        )}
        {noSample ? (
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'pages.runtime.dataEvents.detail.noSample',
                defaultMessage:
                  '该命中没有上报原文样本：到 {link} 开启“采集命中原文样本”并发布策略。该设置只对之后的新事件生效，历史命中无法补采。',
              },
              {
                link: (
                  <Link to="/protection/sensitive-data">
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.detail.sensitiveProtection',
                      defaultMessage: '敏感信息防护',
                    })}
                  </Link>
                ),
              },
            )}
          </Typography.Text>
        ) : null}
      </Flex>

      <Flex vertical gap={8}>
        <Flex gap={4} align="center">
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.policyActionTitle',
              defaultMessage: '策略动作与执行结果',
            })}
          </Typography.Text>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.policyActionTooltip',
              defaultMessage:
                '敏感数据命中本身不代表已外发或已阻断，这里只反映端点上报的脱敏与改写标记。',
            })}
          >
            <QuestionCircleOutlined
              aria-label={intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.policyActionAria',
                defaultMessage: '策略动作说明',
              })}
              style={{ color: 'var(--ant-color-text-tertiary)' }}
            />
          </Tooltip>
        </Flex>
        <Descriptions size="small" column={1} items={actionItems} />
      </Flex>

      <Flex vertical gap={8}>
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.metadataTitle',
            defaultMessage: '事件元数据',
          })}
        </Typography.Text>
        <Descriptions size="small" column={1} items={metaItems} />
      </Flex>

      {canReveal ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.revealNote',
            defaultMessage:
              '原文仅在策略留存样本且账号具备 dlp:reveal 权限时可见；每次查看均记录审计，并在 60 秒后自动隐藏。',
          })}
        </Typography.Text>
      ) : null}
    </Flex>
  );
}

/** 单条敏感事件抽屉：归属、命中证据与处理状态。 */
export default function EventDetailDrawer({
  event,
  onClose,
}: {
  event: SensitiveEventView | null;
  onClose: () => void;
}) {
  const intl = useIntl();
  const friendly = event ? eventName(event.native_event_name) : '';
  const mapped = event ? friendly !== event.native_event_name : false;
  const level = event?.categories.length
    ? eventSeverity(event.categories)
    : null;
  const sessionLink = event?.session_id
    ? `/runtime/sessions/${encodeURIComponent(event.session_id)}?event=${encodeURIComponent(event.event_id)}`
    : null;

  return (
    <Drawer
      open={Boolean(event)}
      size={760}
      onClose={onClose}
      styles={{ body: { padding: 24 } }}
      title={
        event ? (
          <Flex vertical gap={6}>
            <Flex gap={8} wrap align="baseline">
              <Typography.Text strong style={{ fontSize: 16 }}>
                {mapped ? friendly : event.native_event_name}
              </Typography.Text>
              {mapped ? (
                <Typography.Text type="secondary" code>
                  {event.native_event_name}
                </Typography.Text>
              ) : null}
            </Flex>
            <Flex gap={6} wrap align="center">
              {event.categories.length ? (
                event.categories.map((category) => (
                  <CategoryTag key={category} category={category} />
                ))
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.categoryNotReported',
                    defaultMessage: '分类未上报',
                  })}
                </Tag>
              )}
              {level ? (
                <Tag color={riskColor(event.categories)}>
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.dataEvents.detail.riskTag',
                      defaultMessage: '风险 {level}',
                    },
                    { level: severityLabel[level] },
                  )}
                </Tag>
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.riskNotReported',
                    defaultMessage: '风险未上报',
                  })}
                </Tag>
              )}
              <Typography.Text type="secondary">
                {formatTime(event.observed_at)}
              </Typography.Text>
            </Flex>
          </Flex>
        ) : null
      }
      extra={
        event ? (
          sessionLink ? (
            <Button size="small" icon={<LinkOutlined />} href={sessionLink}>
              {intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.viewSession',
                defaultMessage: '查看关联会话',
              })}
            </Button>
          ) : (
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.noSessionTooltip',
                defaultMessage: '该事件未上报会话 ID',
              })}
            >
              <Button size="small" icon={<LinkOutlined />} disabled>
                {intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.viewSession',
                  defaultMessage: '查看关联会话',
                })}
              </Button>
            </Tooltip>
          )
        ) : null
      }
    >
      {event ? <EventDetailBody key={event.event_id} event={event} /> : null}
    </Drawer>
  );
}
