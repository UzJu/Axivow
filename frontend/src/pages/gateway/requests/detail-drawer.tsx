import { ReloadOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import type { DescriptionsProps, TableColumnsType } from 'antd';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Flex,
  Space,
  Spin,
  Table,
  Tabs,
  Tag,
  Typography,
  theme,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import {
  type GatewayAudit,
  type GatewayFindingSummary,
  type GatewayRequestLog,
  type GatewayRequestLogMetadata,
  getRequestLog,
  getRequestLogMetadata,
  listRelatedEvents,
} from '@/services/axivow/gateway';
import {
  apiErrorText,
  DecisionTag,
  StatusTag,
  useGatewayStyles,
} from '../shared';
import {
  actionLabel,
  bodyReadTarget,
  describeRawLogFailure,
  findingActionColor,
  formatDateTime,
  formatDuration,
  isInspectionIncomplete,
  type RawLogFailure,
  recordKind,
  recordKindLabel,
} from './model';

type BodyStatus = 'idle' | 'loading' | 'ready' | 'empty' | 'error';
type RelatedStatus = 'idle' | 'loading' | 'ready' | 'error';
type MetaStatus = 'idle' | 'loading' | 'ready' | 'error';

function actorText(row: GatewayAudit): string {
  if (row.actor_name) return row.actor_name;
  if (row.actor_id) return row.actor_id;
  if (row.actor_type === 'system') {
    return getIntl().formatMessage({
      id: 'pages.gateway.requests.detail.systemActor',
      defaultMessage: '系统',
    });
  }
  return '—';
}

function rawLogLabel(code: string | undefined, fallback: string): string {
  return code ? `${fallback}（${code}）` : fallback;
}

export function RequestDetailDrawer(props: {
  record: GatewayAudit | null;
  onClose: () => void;
  onOpenRecord: (record: GatewayAudit) => void;
  onSearchRequestId: (record: GatewayAudit, requestId: string) => void;
  onOpenObservability: () => void;
  onOpenAudit: () => void;
}) {
  const intl = useIntl();
  const { modal } = App.useApp();
  const { token } = theme.useToken();
  const { styles } = useGatewayStyles();
  const { record } = props;
  const [tab, setTab] = useState('overview');
  const [bodyStatus, setBodyStatus] = useState<BodyStatus>('idle');
  const [body, setBody] = useState<GatewayRequestLog | null>(null);
  const [bodyError, setBodyError] = useState<RawLogFailure | null>(null);
  const [relatedStatus, setRelatedStatus] = useState<RelatedStatus>('idle');
  const [related, setRelated] = useState<GatewayAudit[]>([]);
  const [relatedError, setRelatedError] = useState('');
  const [metaStatus, setMetaStatus] = useState<MetaStatus>('idle');
  const [meta, setMeta] = useState<GatewayRequestLogMetadata | null>(null);

  const recordID = record?.event_id ?? '';
  const kind = record ? recordKind(record) : 'other';
  const isRequest = kind === 'request';
  const target = record ? bodyReadTarget(record) : '';
  const mainID = record?.request_id || record?.event_id || '';

  useEffect(() => {
    setTab('overview');
    setBodyStatus('idle');
    setBody(null);
    setBodyError(null);
    setRelatedStatus('idle');
    setRelated([]);
    setRelatedError('');
    setMetaStatus('idle');
    setMeta(null);
  }, [recordID]);

  // 打开抽屉即预判正文可用性：元数据接口不返回原文、不写正文读取审计。
  const loadMeta = useCallback(async () => {
    if (!isRequest || !target) {
      setMeta(null);
      setMetaStatus('idle');
      return;
    }
    setMetaStatus('loading');
    try {
      setMeta(await getRequestLogMetadata(target));
      setMetaStatus('ready');
    } catch {
      // 元数据是辅助信息；失败时保留原有的正文读取流程，不据此判定不可读。
      setMeta(null);
      setMetaStatus('error');
    }
  }, [isRequest, target]);

  useEffect(() => {
    if (!recordID) return;
    void loadMeta();
  }, [recordID, loadMeta]);

  const loadBody = useCallback(async () => {
    if (!target) {
      setBodyStatus('empty');
      return;
    }
    setBodyStatus('loading');
    setBodyError(null);
    try {
      const value = await getRequestLog(target);
      setBody(value ?? null);
      setBodyStatus(value?.request || value?.response ? 'ready' : 'empty');
    } catch (err: unknown) {
      setBodyError(describeRawLogFailure(err));
      setBodyStatus('error');
    }
  }, [target]);

  const confirmBody = () => {
    if (!record) return;
    modal.confirm({
      title: intl.formatMessage({
        id: 'pages.gateway.requests.revealConfirmTitle',
        defaultMessage: '查看原始请求与响应？',
      }),
      content: intl.formatMessage({
        id: 'pages.gateway.requests.revealConfirmContent',
        defaultMessage:
          '原文包含实际发送的 Header 与正文，可能包含凭证或个人信息。确认后读取，本次读取会写入审计记录。',
      }),
      okText: intl.formatMessage({
        id: 'pages.gateway.requests.viewRaw',
        defaultMessage: '查看原文',
      }),
      cancelText: intl.formatMessage({
        id: 'pages.gateway.apps.cancel',
        defaultMessage: '取消',
      }),
      onOk: () => loadBody(),
    });
  };

  const loadRelated = useCallback(async () => {
    if (!record || !target) {
      setRelatedStatus('ready');
      return;
    }
    setRelatedStatus('loading');
    setRelatedError('');
    try {
      // 服务端按权威 Request ID 关联（请求自身、正文读取与派生事件）。
      const res = await listRelatedEvents(target, { limit: 100 });
      const items = (res.items ?? [])
        .filter((item) => item.event_id !== record.event_id)
        .sort(
          (a, b) =>
            new Date(b.occurred_at).getTime() -
            new Date(a.occurred_at).getTime(),
        );
      setRelated(items);
      setRelatedStatus('ready');
    } catch (err: unknown) {
      setRelatedError(
        apiErrorText(
          err,
          intl.formatMessage({
            id: 'pages.gateway.requests.relatedLoadFailed',
            defaultMessage: '关联事件加载失败',
          }),
        ),
      );
      setRelatedStatus('error');
    }
  }, [intl, record, target]);

  useEffect(() => {
    if (tab !== 'related' || relatedStatus !== 'idle') return;
    void loadRelated();
  }, [tab, relatedStatus, loadRelated]);

  if (!record) {
    return (
      <Drawer open={false} onClose={props.onClose} size={760} destroyOnHidden />
    );
  }

  const overviewItems: NonNullable<DescriptionsProps['items']> = [
    {
      key: 'time',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.col.time',
        defaultMessage: '时间',
      }),
      children: formatDateTime(record.occurred_at),
    },
    {
      key: 'kind',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.recordKind',
        defaultMessage: '记录类型',
      }),
      children: <Tag>{recordKindLabel(kind)}</Tag>,
    },
    {
      key: 'action',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.eventType',
        defaultMessage: '事件类型',
      }),
      children: (
        <Space size={8} wrap>
          <span>{actionLabel(record.action)}</span>
          {record.action && actionLabel(record.action) !== record.action ? (
            <Typography.Text type="secondary" className={styles.mono}>
              {record.action}
            </Typography.Text>
          ) : null}
        </Space>
      ),
    },
    {
      key: 'identity',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.col.appKey',
        defaultMessage: '应用 / Key',
      }),
      children: (
        <Space size={12} wrap>
          <span>{record.app_id || '—'}</span>
          {record.key_id ? (
            <Typography.Text className={styles.mono}>
              Key {record.key_id}
            </Typography.Text>
          ) : null}
          {!record.app_id && !record.key_id ? (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.gateway.requests.detail.unreported',
                defaultMessage: '未上报',
              })}
            </Typography.Text>
          ) : null}
        </Space>
      ),
    },
  ];

  if (isRequest || record.model) {
    overviewItems.push({
      key: 'model',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.col.model',
        defaultMessage: '模型',
      }),
      children: record.model || (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.gateway.requests.detail.unreported',
            defaultMessage: '未上报',
          })}
        </Typography.Text>
      ),
    });
  }
  if (isRequest || record.protocol) {
    overviewItems.push({
      key: 'protocol',
      label: intl.formatMessage({
        id: 'pages.gateway.apps.col.protocol',
        defaultMessage: '协议',
      }),
      children: record.protocol || '—',
    });
  }
  if (record.route_id) {
    overviewItems.push({
      key: 'route',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.route',
        defaultMessage: '路由',
      }),
      children: <span className={styles.mono}>{record.route_id}</span>,
    });
  }
  if (record.provider) {
    overviewItems.push({
      key: 'provider',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.provider',
        defaultMessage: '上游',
      }),
      children: <span className={styles.mono}>{record.provider}</span>,
    });
  }
  if (isRequest) {
    overviewItems.push(
      {
        key: 'http',
        label: intl.formatMessage({
          id: 'pages.gateway.requests.detail.httpResult',
          defaultMessage: 'HTTP 结果',
        }),
        children:
          record.http_status == null ? (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.gateway.requests.detail.httpUnrecorded',
                defaultMessage: '未记录',
              })}
            </Typography.Text>
          ) : (
            <StatusTag status={String(record.http_status)} />
          ),
      },
      {
        key: 'decision',
        label: intl.formatMessage({
          id: 'pages.gateway.requests.detail.securityDecision',
          defaultMessage: '安全决策',
        }),
        children: <DecisionTag decision={record.decision} />,
      },
      {
        key: 'stream',
        label: intl.formatMessage({
          id: 'pages.gateway.requests.col.stream',
          defaultMessage: '流式',
        }),
        children:
          record.stream == null
            ? '—'
            : record.stream
              ? intl.formatMessage({
                  id: 'pages.gateway.requests.yes',
                  defaultMessage: '是',
                })
              : intl.formatMessage({
                  id: 'pages.gateway.requests.no',
                  defaultMessage: '否',
                }),
      },
      {
        key: 'latency',
        label: intl.formatMessage({
          id: 'pages.gateway.requests.detail.totalLatency',
          defaultMessage: '总延迟',
        }),
        children: (
          <span className={styles.num}>
            {formatDuration(record.latency_ms)}
          </span>
        ),
      },
      {
        key: 'ttft',
        label: 'TTFT',
        children: (
          <span className={styles.num}>
            {record.ttft_ms ? formatDuration(record.ttft_ms) : '—'}
          </span>
        ),
      },
    );
  }
  if (!isRequest && record.decision) {
    overviewItems.push({
      key: 'decision',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.securityDecision',
        defaultMessage: '安全决策',
      }),
      children: <DecisionTag decision={record.decision} />,
    });
  }
  if (record.actor_type || record.actor_id || record.actor_name) {
    overviewItems.push({
      key: 'actor',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.actor',
        defaultMessage: '操作者',
      }),
      children: (
        <Space size={8} wrap>
          <span>{actorText(record)}</span>
          {record.actor_type ? (
            <Typography.Text type="secondary" className={styles.mono}>
              {record.actor_type}
            </Typography.Text>
          ) : null}
        </Space>
      ),
    });
  }
  if (!isRequest && record.request_id) {
    overviewItems.push({
      key: 'target',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.targetRequest',
        defaultMessage: '目标 Request ID',
      }),
      children: (
        <Typography.Text
          className={styles.mono}
          copyable={{
            text: record.request_id,
            tooltips: ['复制 Request ID', '已复制'],
          }}
        >
          {record.request_id}
        </Typography.Text>
      ),
    });
  }
  overviewItems.push({
    key: 'event',
    label: intl.formatMessage({
      id: 'pages.gateway.requests.detail.eventId',
      defaultMessage: '事件 ID',
    }),
    children: (
      <Typography.Text
        className={styles.mono}
        copyable={{
          text: record.event_id,
          tooltips: ['复制事件 ID', '已复制'],
        }}
      >
        {record.event_id}
      </Typography.Text>
    ),
  });

  const findingColumns: TableColumnsType<GatewayFindingSummary> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.rule',
        defaultMessage: '规则',
      }),
      key: 'rule',
      render: (_, item) => (
        <span className={styles.mono}>
          {item.rule_id || item.detector || '—'}
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.detector',
        defaultMessage: '检测器',
      }),
      dataIndex: 'detector',
      width: 150,
      render: (value?: string) => (
        <span className={styles.mono}>{value || '—'}</span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.findingAction',
        defaultMessage: '动作',
      }),
      dataIndex: 'action',
      width: 110,
      render: (value?: string) => (
        <Tag color={findingActionColor(value)}>{actionLabel(value)}</Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.fieldPath',
        defaultMessage: '命中字段',
      }),
      dataIndex: 'field_path',
      render: (value?: string) => (
        <span className={styles.mono}>{value || '—'}</span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.hitCount',
        defaultMessage: '命中处数',
      }),
      dataIndex: 'count',
      width: 90,
      render: (value?: number) => (
        <span className={styles.num}>{value ?? '—'}</span>
      ),
    },
  ];

  const findings = record.findings ?? [];
  const detectionPane = (
    <Flex vertical gap={12}>
      <Descriptions
        column={1}
        size="small"
        colon={false}
        styles={{ label: { width: 132, color: token.colorTextTertiary } }}
        items={[
          {
            key: 'action',
            label: intl.formatMessage({
              id: 'pages.gateway.requests.detail.detectionAction',
              defaultMessage: '检测动作',
            }),
            children: (
              <Space size={8} wrap>
                <span>{actionLabel(record.action)}</span>
                {record.action &&
                actionLabel(record.action) !== record.action ? (
                  <Typography.Text type="secondary" className={styles.mono}>
                    {record.action}
                  </Typography.Text>
                ) : null}
                {isInspectionIncomplete(record.action) ? (
                  <Tag color="orange">
                    {intl.formatMessage({
                      id: 'pages.gateway.requests.detail.incomplete',
                      defaultMessage: '检测未完成',
                    })}
                  </Tag>
                ) : null}
              </Space>
            ),
          },
        ]}
      />
      {findings.length > 0 ? (
        <Table<GatewayFindingSummary>
          rowKey={(_, index) => String(index)}
          size="small"
          columns={findingColumns}
          dataSource={findings}
          pagination={false}
          scroll={{ x: 'max-content' }}
        />
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.gateway.requests.detail.noFindingsHint',
            defaultMessage:
              '本次请求没有命中规则记录；未上报或未检查的字段不能据此判断为安全。',
          })}
        </Typography.Text>
      )}
    </Flex>
  );

  const bodyPane = (() => {
    if (bodyStatus === 'idle') {
      if (metaStatus === 'loading') {
        return (
          <Space size={8}>
            <Spin size="small" />
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.gateway.requests.detail.bodyChecking',
                defaultMessage: '正在检查正文可用性…',
              })}
            </Typography.Text>
          </Space>
        );
      }
      if (metaStatus === 'ready' && meta) {
        if (meta.state !== 'available') {
          const title = {
            expired: {
              id: 'pages.gateway.requests.detail.bodyStateExpiredTitle',
              defaultMessage: '正文已过保留期',
            },
            not_captured: {
              id: 'pages.gateway.requests.detail.bodyStateNotCapturedTitle',
              defaultMessage: '未采集到正文',
            },
            not_found: {
              id: 'pages.gateway.requests.detail.bodyStateNotFoundTitle',
              defaultMessage: '没有该请求的正文记录',
            },
          }[meta.state];
          const description =
            meta.state === 'expired'
              ? intl.formatMessage(
                  {
                    id: 'pages.gateway.requests.detail.bodyStateExpiredDescription',
                    defaultMessage:
                      '该请求早于 {days} 天的正文保留期，原文已清理；审计与 Trace 仍可查询。',
                  },
                  { days: meta.retention_days },
                )
              : meta.state === 'not_captured'
                ? intl.formatMessage({
                    id: 'pages.gateway.requests.detail.bodyStateNotCapturedDescription',
                    defaultMessage:
                      '该请求仍在保留期内，但 Gateway 没有存储到正文；可能是采集上报未成功。',
                  })
                : intl.formatMessage({
                    id: 'pages.gateway.requests.detail.bodyStateNotFoundDescription',
                    defaultMessage:
                      '没有找到与该 Request ID 对应的请求，可能并非经由 AI Gateway 的请求。',
                  });
          return (
            <Flex vertical gap={8}>
              <Typography.Text strong>
                {intl.formatMessage(title)}
              </Typography.Text>
              <Typography.Text type="secondary">{description}</Typography.Text>
              <Space size={8} wrap>
                <Button size="small" onClick={props.onOpenObservability}>
                  {intl.formatMessage({
                    id: 'pages.gateway.requests.related.openObservability',
                    defaultMessage: '在可观测中查看',
                  })}
                </Button>
                <Button size="small" onClick={props.onOpenAudit}>
                  {intl.formatMessage({
                    id: 'pages.gateway.requests.related.openAudit',
                    defaultMessage: '在审计日志中查看',
                  })}
                </Button>
              </Space>
            </Flex>
          );
        }
        if (!meta.readable) {
          return (
            <Flex vertical gap={8}>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.gateway.requests.detail.bodyStateUnreadableTitle',
                  defaultMessage: '正文暂不可读',
                })}
              </Typography.Text>
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.gateway.requests.detail.bodyStateUnreadableDescription',
                  defaultMessage:
                    '正文已加密存储，但网关解密密钥未配置；配置 gateway.kek_file 后重新读取。',
                })}
              </Typography.Text>
            </Flex>
          );
        }
      }
      return (
        <Space size={12} wrap>
          <Button type="primary" onClick={confirmBody}>
            {intl.formatMessage({
              id: 'pages.gateway.requests.viewRaw',
              defaultMessage: '查看原文',
            })}
          </Button>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.gateway.requests.detail.bodyHint',
              defaultMessage:
                '正文按需读取；原文可能包含凭证或个人信息，读取会写入审计记录。',
            })}
          </Typography.Text>
        </Space>
      );
    }
    if (bodyStatus === 'loading') {
      return (
        <Space size={8}>
          <Spin size="small" />
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.gateway.requests.loading',
              defaultMessage: '加载中…',
            })}
          </Typography.Text>
        </Space>
      );
    }
    if (bodyStatus === 'error' && bodyError) {
      if (bodyError.kind === 'forbidden') {
        return (
          <Alert
            type="warning"
            showIcon
            title={rawLogLabel(bodyError.code, bodyError.message)}
            description={intl.formatMessage({
              id: 'pages.gateway.requests.rawLogForbiddenDescription',
              defaultMessage:
                '原始 Header 与正文属于敏感数据，当前账号没有查看权限。',
            })}
          />
        );
      }
      if (bodyError.kind === 'expired') {
        return (
          <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
            <Typography.Text strong>{bodyError.message}</Typography.Text>
            {bodyError.code ? `（${bodyError.code}）` : ''}{' '}
            {intl.formatMessage({
              id: 'pages.gateway.requests.bodyExpiredDescription',
              defaultMessage:
                '该请求早于正文保留期，原文已清理；审计与 Trace 仍可查询。',
            })}
          </Typography.Paragraph>
        );
      }
      if (bodyError.kind === 'not_captured') {
        return (
          <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
            <Typography.Text strong>{bodyError.message}</Typography.Text>
            {bodyError.code ? `（${bodyError.code}）` : ''}{' '}
            {intl.formatMessage({
              id: 'pages.gateway.requests.bodyNotCapturedDescription',
              defaultMessage:
                '该请求仍在保留期内，但 Gateway 没有存储到正文；可能是采集上报未成功。',
            })}
          </Typography.Paragraph>
        );
      }
      if (bodyError.kind === 'missing') {
        return (
          <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
            <Typography.Text strong>{bodyError.message}</Typography.Text>
            {bodyError.code ? `（${bodyError.code}）` : ''}{' '}
            {intl.formatMessage({
              id: 'pages.gateway.requests.bodyMissingDescription',
              defaultMessage:
                '没有找到与该 Request ID 对应的请求，可能并非经由 AI Gateway 的请求。',
            })}
          </Typography.Paragraph>
        );
      }
      if (bodyError.kind === 'disabled') {
        return (
          <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
            <Typography.Text strong>{bodyError.message}</Typography.Text>
            {bodyError.code ? `（${bodyError.code}）` : ''}{' '}
            {intl.formatMessage({
              id: 'pages.gateway.requests.bodyDisabledDescription',
              defaultMessage:
                'Gateway 未配置正文存储或加密密钥，当前无法读取正文。',
            })}
          </Typography.Paragraph>
        );
      }
      return (
        <Alert
          type="error"
          showIcon
          title={bodyError.message}
          description={bodyError.code}
          action={
            <Button size="small" icon={<ReloadOutlined />} onClick={loadBody}>
              {intl.formatMessage({
                id: 'pages.gateway.apps.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      );
    }
    if (bodyStatus === 'empty' || !body) {
      return (
        <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
          {intl.formatMessage({
            id: 'pages.gateway.requests.bodyEmptyDescription',
            defaultMessage: '该请求没有可用的正文内容（未采集或已过保留期）。',
          })}
        </Typography.Paragraph>
      );
    }
    return (
      <Flex vertical gap={12}>
        {body.truncated ? (
          <Tag color="orange">
            {intl.formatMessage({
              id: 'pages.gateway.requests.truncatedBody',
              defaultMessage: '正文超过单条上限，已截断',
            })}
          </Tag>
        ) : null}
        {body.request ? (
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage({
                id: 'pages.gateway.requests.requestRaw',
                defaultMessage: '请求（原样）',
              })}
            </Typography.Text>
            <pre
              style={{
                margin: '6px 0 0',
                padding: 12,
                background: token.colorFillQuaternary,
                borderRadius: token.borderRadius,
                fontSize: 12,
                lineHeight: '20px',
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-all',
                maxHeight: 320,
                overflow: 'auto',
              }}
            >
              {body.request}
            </pre>
          </div>
        ) : null}
        {body.response ? (
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage({
                id: 'pages.gateway.requests.responseRaw',
                defaultMessage: '响应（原样）',
              })}
            </Typography.Text>
            <pre
              style={{
                margin: '6px 0 0',
                padding: 12,
                background: token.colorFillQuaternary,
                borderRadius: token.borderRadius,
                fontSize: 12,
                lineHeight: '20px',
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-all',
                maxHeight: 320,
                overflow: 'auto',
              }}
            >
              {body.response}
            </pre>
          </div>
        ) : null}
      </Flex>
    );
  })();

  const relatedColumns: TableColumnsType<GatewayAudit> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.eventType',
        defaultMessage: '事件类型',
      }),
      key: 'type',
      render: (_, row) => (
        <Space size={6} wrap>
          <Tag>{recordKindLabel(recordKind(row))}</Tag>
          <span>{actionLabel(row.action)}</span>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.col.time',
        defaultMessage: '时间',
      }),
      dataIndex: 'occurred_at',
      width: 170,
      render: (value?: string) => (
        <span className={styles.num}>{formatDateTime(value)}</span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.source',
        defaultMessage: '来源',
      }),
      key: 'actor',
      width: 130,
      render: (_, row) => actorText(row),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.requests.detail.eventId',
        defaultMessage: '事件 ID',
      }),
      key: 'event',
      render: (_, row) => (
        <Typography.Text
          className={styles.mono}
          copyable={{
            text: row.event_id,
            tooltips: ['复制事件 ID', '已复制'],
          }}
          onClick={(event) => event.stopPropagation()}
        >
          {row.event_id}
        </Typography.Text>
      ),
    },
  ];

  const relatedPane = (() => {
    if (!target) {
      return (
        <Flex vertical gap={12}>
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.gateway.requests.related.noTarget',
              defaultMessage: '该记录没有可关联的 Request ID。',
            })}
          </Typography.Text>
          <Button onClick={props.onOpenAudit}>
            {intl.formatMessage({
              id: 'pages.gateway.requests.related.openAudit',
              defaultMessage: '在审计日志中查看',
            })}
          </Button>
        </Flex>
      );
    }
    if (relatedStatus === 'loading') {
      return (
        <Space size={8}>
          <Spin size="small" />
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.gateway.requests.loading',
              defaultMessage: '加载中…',
            })}
          </Typography.Text>
        </Space>
      );
    }
    if (relatedStatus === 'error') {
      return (
        <Alert
          type="error"
          showIcon
          title={relatedError}
          action={
            <Button
              size="small"
              icon={<ReloadOutlined />}
              onClick={loadRelated}
            >
              {intl.formatMessage({
                id: 'pages.gateway.apps.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      );
    }
    return (
      <Flex vertical gap={12}>
        {related.length > 0 ? (
          <Table<GatewayAudit>
            rowKey="event_id"
            size="small"
            columns={relatedColumns}
            dataSource={related}
            pagination={false}
            scroll={{ x: 'max-content' }}
            onRow={(row) => ({
              onClick: () => props.onOpenRecord(row),
              style: { cursor: 'pointer' },
            })}
          />
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.gateway.requests.related.empty',
              defaultMessage:
                '没有找到与该 Request ID 关联的正文读取或管理事件。',
            })}
          </Typography.Text>
        )}
        <Space size={8} wrap>
          <Button
            size="small"
            onClick={() => props.onSearchRequestId(record, target)}
          >
            {intl.formatMessage({
              id: 'pages.gateway.requests.related.search',
              defaultMessage: '用此 Request ID 搜索',
            })}
          </Button>
          <Button size="small" onClick={props.onOpenObservability}>
            {intl.formatMessage({
              id: 'pages.gateway.requests.related.openObservability',
              defaultMessage: '在可观测中查看',
            })}
          </Button>
        </Space>
      </Flex>
    );
  })();

  const tabs = [
    {
      key: 'overview',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.overview',
        defaultMessage: '概览',
      }),
      children: (
        <Descriptions
          column={1}
          size="small"
          colon={false}
          styles={{ label: { width: 132, color: token.colorTextTertiary } }}
          items={overviewItems}
        />
      ),
    },
  ];
  if (isRequest) {
    tabs.push({
      key: 'detection',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.securityDetection',
        defaultMessage: '安全检测',
      }),
      children: detectionPane,
    });
    tabs.push({
      key: 'body',
      label: intl.formatMessage({
        id: 'pages.gateway.requests.detail.requestResponse',
        defaultMessage: '请求与响应',
      }),
      children: bodyPane,
    });
  }
  tabs.push({
    key: 'related',
    label: intl.formatMessage({
      id: 'pages.gateway.requests.detail.relatedEvents',
      defaultMessage: '关联事件',
    }),
    children: relatedPane,
  });

  const mainIDLabel = record.request_id
    ? intl.formatMessage({
        id: 'pages.gateway.requests.detail.requestId',
        defaultMessage: 'Request ID',
      })
    : intl.formatMessage({
        id: 'pages.gateway.requests.detail.eventId',
        defaultMessage: '事件 ID',
      });

  return (
    <Drawer
      open
      onClose={props.onClose}
      size={760}
      destroyOnHidden
      title={
        <div>
          <Flex align="center" gap={8} wrap>
            <Typography.Text strong style={{ fontSize: 16 }}>
              {isRequest
                ? intl.formatMessage({
                    id: 'pages.gateway.requests.detailTitle',
                    defaultMessage: '请求详情',
                  })
                : intl.formatMessage({
                    id: 'pages.gateway.requests.detail.recordTitle',
                    defaultMessage: '记录详情',
                  })}
            </Typography.Text>
            <Tag>{recordKindLabel(kind)}</Tag>
            {record.model ? (
              <Typography.Text className={styles.mono}>
                {record.model}
              </Typography.Text>
            ) : null}
            {record.http_status != null ? (
              <StatusTag status={String(record.http_status)} />
            ) : null}
            <DecisionTag decision={record.decision} />
            {isRequest ? (
              <Typography.Text className={styles.num}>
                {formatDuration(record.latency_ms)}
              </Typography.Text>
            ) : null}
          </Flex>
          <Flex align="center" gap={8} wrap style={{ marginTop: 4 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {mainIDLabel}
            </Typography.Text>
            <Typography.Text
              className={styles.mono}
              copyable={{
                text: mainID,
                tooltips: ['复制 ID', '已复制'],
              }}
            >
              {mainID || '—'}
            </Typography.Text>
            {record.request_id && record.event_id !== record.request_id ? (
              <>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {intl.formatMessage({
                    id: 'pages.gateway.requests.detail.eventId',
                    defaultMessage: '事件 ID',
                  })}
                </Typography.Text>
                <Typography.Text
                  className={styles.mono}
                  copyable={{
                    text: record.event_id,
                    tooltips: ['复制事件 ID', '已复制'],
                  }}
                >
                  {record.event_id}
                </Typography.Text>
              </>
            ) : null}
          </Flex>
        </div>
      }
    >
      <Tabs activeKey={tab} onChange={setTab} items={tabs} />
    </Drawer>
  );
}
