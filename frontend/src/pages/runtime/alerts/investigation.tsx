import { Link, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Flex,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import type { SessionTrace, TraceEvent } from '@/services/axivow/runtime';
import { getSessionEvent, getSessionTrace } from '@/services/axivow/runtime';
import {
  decisionActionLabel,
  executionStatusLabel,
  formatAlertTime,
  resultMeta,
  scopeValue,
  statusMeta,
} from './model';
import AlertRelatedSkills from './related-skills';

export default function AlertInvestigation({ alert }: { alert: RuntimeAlert }) {
  const intl = useIntl();
  const sessionId = scopeValue(alert.scope, 'runtime_session_id');
  const endpointId = scopeValue(alert.scope, 'endpoint_id');
  const [trace, setTrace] = useState<SessionTrace>();
  const [related, setRelated] = useState<RuntimeAlert[]>([]);
  const [relatedTotal, setRelatedTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [errors, setErrors] = useState<string[]>([]);
  const [retry, setRetry] = useState(0);
  const [event, setEvent] = useState<TraceEvent>();
  const [eventError, setEventError] = useState('');
  const [eventLoading, setEventLoading] = useState(false);
  const [eventId, setEventId] = useState('');

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setErrors([]);
    Promise.allSettled([
      sessionId ? getSessionTrace(sessionId) : Promise.resolve(undefined),
      endpointId
        ? listRuntimeAlerts({ endpoint_id: endpointId, limit: 20, offset: 0 })
        : Promise.resolve(undefined),
    ]).then(([session, alerts]) => {
      if (cancelled) return;
      const failures: string[] = [];
      if (session.status === 'fulfilled') setTrace(session.value);
      else
        failures.push(
          intl.formatMessage({
            id: 'pages.runtime.alerts.investigation.sessionLoadFailed',
            defaultMessage: '会话上下文加载失败',
          }),
        );
      if (alerts.status === 'fulfilled') {
        setRelated(
          (alerts.value?.items ?? []).filter(
            (item) => item.alert_id !== alert.alert_id,
          ),
        );
        setRelatedTotal(alerts.value?.total ?? 0);
      } else
        failures.push(
          intl.formatMessage({
            id: 'pages.runtime.alerts.investigation.relatedLoadFailed',
            defaultMessage: '同端点告警加载失败',
          }),
        );
      setErrors(failures);
      setLoading(false);
    });
    return () => {
      cancelled = true;
    };
  }, [sessionId, endpointId, alert.alert_id, retry, intl]);

  useEffect(() => {
    if (!eventId || !sessionId) return;
    let cancelled = false;
    setEvent(undefined);
    setEventError('');
    setEventLoading(true);
    getSessionEvent(sessionId, eventId)
      .then((data) => {
        if (!cancelled) setEvent(data);
      })
      .catch(() => {
        if (!cancelled)
          setEventError(
            intl.formatMessage({
              id: 'pages.runtime.alerts.investigation.eventLoadFailed',
              defaultMessage: '事件详情加载失败，可能已过保留期或无访问权限。',
            }),
          );
      })
      .finally(() => {
        if (!cancelled) setEventLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sessionId, eventId, retry, intl]);

  const evidenceIds = new Set(alert.evidence_event_ids ?? []);
  const evidenceEvents = (trace?.events ?? []).filter(
    (item) =>
      evidenceIds.has(item.event_id) &&
      item.native_event_name !== 'AxivowPolicyDecision',
  );
  const sourceEvent = [...evidenceEvents].sort((a, b) =>
    b.observed_at.localeCompare(a.observed_at),
  )[0];
  const eventCwd = sourceEvent?.normalized_fields?.cwd;
  return (
    <Flex vertical gap={16}>
      <Flex vertical gap={4}>
        <Typography.Title level={5} style={{ margin: 0 }}>
          {intl.formatMessage({
            id: 'pages.runtime.alerts.investigation.title',
            defaultMessage: '从告警还原执行上下文',
          })}
        </Typography.Title>
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.alerts.investigation.intro',
            defaultMessage:
              '证据事件与会话按内部会话 ID 关联；同端点告警仅用于排查，不代表存在因果关系。',
          })}
        </Typography.Text>
      </Flex>
      <AlertRelatedSkills alertId={alert.alert_id} />
      {errors.length > 0 && (
        <Alert
          type="warning"
          showIcon
          title={errors.join(
            intl.formatMessage({
              id: 'pages.runtime.alerts.investigation.joinSeparator',
              defaultMessage: '；',
            }),
          )}
          action={
            <Button onClick={() => setRetry((n) => n + 1)}>
              {intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {!sessionId && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.alerts.investigation.noSessionTitle',
            defaultMessage: '未关联内部会话',
          })}
          description={intl.formatMessage({
            id: 'pages.runtime.alerts.investigation.noSessionNote',
            defaultMessage:
              '该告警未上报内部会话 ID，无法加载执行链。原生会话 ID 不用于替代关联。',
          })}
        />
      )}
      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.investigation.environmentTitle',
          defaultMessage: '会话与命中环境',
        })}
        extra={
          sessionId ? (
            <Link to={`/runtime/sessions/${encodeURIComponent(sessionId)}`}>
              {intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.openSession',
                defaultMessage: '打开完整会话 →',
              })}
            </Link>
          ) : null
        }
      >
        {loading ? (
          <Typography.Text type="secondary" role="status">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.investigation.loading',
              defaultMessage: '正在加载关联数据…',
            })}
          </Typography.Text>
        ) : trace ? (
          <Descriptions
            column={{ xs: 1, sm: 2 }}
            size="small"
            items={[
              {
                key: 'source',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.environmentSource',
                  defaultMessage: '环境证据来源',
                }),
                span: 2,
                children: sourceEvent
                  ? `${sourceEvent.event_id} · ${formatAlertTime(sourceEvent.observed_at)}`
                  : intl.formatMessage({
                      id: 'pages.runtime.alerts.investigation.eventNotInWindow',
                      defaultMessage:
                        '当前会话窗口未包含命中观测事件，可通过下方证据引用单独读取',
                    }),
              },
              {
                key: 'cwd',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.cwdAtHit',
                  defaultMessage: '命中时工作目录',
                }),
                children:
                  typeof eventCwd === 'string'
                    ? eventCwd
                    : intl.formatMessage({
                        id: 'pages.runtime.alerts.investigation.evidenceNotProvided',
                        defaultMessage: '关联证据未提供',
                      }),
              },
              {
                key: 'version',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.productVersion',
                  defaultMessage: '产品版本',
                }),
                children:
                  sourceEvent?.product_version ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.investigation.evidenceNotProvided',
                    defaultMessage: '关联证据未提供',
                  }),
              },
              {
                key: 'surface',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.surface',
                  defaultMessage: '接入方式',
                }),
                children:
                  sourceEvent?.surface ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.investigation.evidenceNotProvided',
                    defaultMessage: '关联证据未提供',
                  }),
              },
              {
                key: 'user',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.executionUser',
                  defaultMessage: '执行用户',
                }),
                children:
                  trace.session.os_user_id ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.common.notReported',
                    defaultMessage: '未上报',
                  }),
              },
              {
                key: 'start',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.sessionStart',
                  defaultMessage: '会话开始',
                }),
                children: formatAlertTime(trace.session.started_at),
              },
              {
                key: 'end',
                label: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.lastEvent',
                  defaultMessage: '最近事件',
                }),
                children: formatAlertTime(trace.session.last_event_at),
              },
            ]}
          />
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.investigation.noEnvironment',
              defaultMessage: '暂无可用会话环境。',
            })}
          </Typography.Text>
        )}
      </Card>
      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.investigation.evidenceChainTitle',
          defaultMessage: '证据事件与执行链',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage({
              id: 'pages.runtime.alerts.investigation.sortedByTime',
              defaultMessage: '按观测时间排序',
            })}
          </Typography.Text>
        }
      >
        <Flex vertical gap={12}>
          <Space wrap size={[8, 8]}>
            {[...evidenceIds].map((id) => (
              <Button
                key={id}
                disabled={!sessionId}
                onClick={() => setEventId(id)}
              >
                {id}
              </Button>
            ))}
          </Space>
          {trace?.events_truncated && (
            <Alert
              type="warning"
              title={intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.investigation.eventsTruncated',
                  defaultMessage:
                    '当前仅展示 {shown} / {total} 条会话事件；证据引用可单独加载。',
                },
                {
                  shown: trace.events.length,
                  total:
                    trace.event_total ??
                    intl.formatMessage({
                      id: 'pages.runtime.alerts.common.unknown',
                      defaultMessage: '未知',
                    }),
                },
              )}
            />
          )}
          <Table<TraceEvent>
            rowKey="event_id"
            size="small"
            loading={loading}
            dataSource={[...(trace?.events ?? [])].sort((a, b) =>
              a.observed_at.localeCompare(b.observed_at),
            )}
            pagination={{ pageSize: 8, showSizeChanger: false }}
            scroll={{ x: 600 }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.time',
                  defaultMessage: '时间',
                }),
                key: 'time',
                width: 180,
                render: (_, item) => formatAlertTime(item.observed_at),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.event',
                  defaultMessage: '事件',
                }),
                key: 'name',
                render: (_, item) => (
                  <>
                    <Button
                      type="link"
                      onClick={() => setEventId(item.event_id)}
                    >
                      {item.native_event_name || item.event_id}
                    </Button>
                    {evidenceIds.has(item.event_id) && (
                      <Tag color="orange">
                        {intl.formatMessage({
                          id: 'pages.runtime.alerts.investigation.hitEvidence',
                          defaultMessage: '命中证据',
                        })}
                      </Tag>
                    )}
                  </>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.toolCallId',
                  defaultMessage: '工具调用 ID',
                }),
                dataIndex: 'native_tool_id',
                render: (value) =>
                  value ||
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.common.notReported',
                    defaultMessage: '未上报',
                  }),
              },
            ]}
            locale={{
              emptyText: intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.eventsEmpty',
                defaultMessage: '暂无可用事件，不能据此判断未发生操作。',
              }),
            }}
          />
          {eventId && (
            <Card
              size="small"
              type="inner"
              title={intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.eventDetailTitle',
                defaultMessage: '事件详情',
              })}
              extra={
                <Button size="small" onClick={() => setEventId('')}>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.investigation.collapse',
                    defaultMessage: '收起',
                  })}
                </Button>
              }
            >
              <Flex vertical gap={8}>
                <Typography.Text copyable>{eventId}</Typography.Text>
                {eventLoading ? (
                  <Typography.Text type="secondary" role="status">
                    {intl.formatMessage({
                      id: 'pages.runtime.alerts.investigation.eventLoading',
                      defaultMessage: '正在加载事件…',
                    })}
                  </Typography.Text>
                ) : null}
                {eventError && (
                  <Alert
                    type="warning"
                    title={eventError}
                    action={
                      <Button onClick={() => setRetry((n) => n + 1)}>
                        {intl.formatMessage({
                          id: 'pages.runtime.alerts.investigation.retry',
                          defaultMessage: '重试',
                        })}
                      </Button>
                    }
                  />
                )}
                {event ? (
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
                    {event.normalized_fields
                      ? JSON.stringify(event.normalized_fields, null, 2)
                      : intl.formatMessage({
                          id: 'pages.runtime.alerts.investigation.eventContentMissing',
                          defaultMessage:
                            '事件内容未返回，可能未采集或当前账号无敏感内容读取权限。',
                        })}
                  </Typography.Paragraph>
                ) : null}
              </Flex>
            </Card>
          )}
        </Flex>
      </Card>
      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.investigation.policyDecisionsTitle',
          defaultMessage: '关联策略决策',
        })}
      >
        <Table
          rowKey={(item) => item.id || `${item.event_id}-${item.action}`}
          size="small"
          loading={loading}
          dataSource={(trace?.policy_decisions ?? []).filter((item) =>
            evidenceIds.has(item.event_id),
          )}
          pagination={{ pageSize: 5, showSizeChanger: false }}
          scroll={{ x: 600 }}
          columns={[
            {
              title: intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.policyAction',
                defaultMessage: '策略动作',
              }),
              dataIndex: 'action',
              render: (value?: string) => (
                <span title={value || undefined}>
                  {decisionActionLabel(value)}
                </span>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.executionReceipt',
                defaultMessage: '执行回报',
              }),
              dataIndex: 'execution_status',
              render: (value?: string) => (
                <span title={value || undefined}>
                  {executionStatusLabel(value)}
                </span>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.detectorReason',
                defaultMessage: '检测器判定原文',
              }),
              dataIndex: 'reason',
              render: (value?: string) =>
                value ? (
                  <span
                    title={intl.formatMessage({
                      id: 'pages.runtime.alerts.investigation.detectorReasonHint',
                      defaultMessage: '检测器上报的原始英文原因',
                    })}
                  >
                    {value}
                  </span>
                ) : (
                  intl.formatMessage({
                    id: 'pages.runtime.alerts.common.notReported',
                    defaultMessage: '未上报',
                  })
                ),
            },
          ]}
          locale={{
            emptyText: intl.formatMessage({
              id: 'pages.runtime.alerts.investigation.policyEmpty',
              defaultMessage: '当前会话数据中没有匹配的策略决策。',
            }),
          }}
        />
      </Card>
      <Card
        size="small"
        title={intl.formatMessage({
          id: 'pages.runtime.alerts.investigation.relatedAlertsTitle',
          defaultMessage: '同端点告警',
        })}
        extra={
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {intl.formatMessage(
              {
                id: 'pages.runtime.alerts.investigation.relatedSummary',
                defaultMessage:
                  '端点共 {total} 条 · 展示最近 20 条中的其他告警',
              },
              { total: relatedTotal },
            )}
          </Typography.Text>
        }
      >
        {!endpointId ? (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.investigation.noEndpointId',
              defaultMessage: '未提供端点 ID，无法关联。',
            })}
          </Typography.Text>
        ) : (
          <Table
            rowKey="alert_id"
            size="small"
            loading={loading}
            dataSource={related}
            pagination={{ pageSize: 5, showSizeChanger: false }}
            scroll={{ x: 600 }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.detectionBasis',
                  defaultMessage: '检测依据',
                }),
                key: 'basis',
                render: (_, item) => item.detection?.basis_title || '—',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.executionConclusion',
                  defaultMessage: '执行结论',
                }),
                key: 'result',
                render: (_, item) => (
                  <Tag color={resultMeta(item).color}>
                    {resultMeta(item).label}
                  </Tag>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.status',
                  defaultMessage: '状态',
                }),
                dataIndex: 'status',
                render: (value) => statusMeta(value).label,
              },
              {
                title: intl.formatMessage({
                  id: 'pages.runtime.alerts.investigation.lastSeen',
                  defaultMessage: '最近出现',
                }),
                dataIndex: 'last_seen',
                render: formatAlertTime,
              },
            ]}
            locale={{
              emptyText: intl.formatMessage({
                id: 'pages.runtime.alerts.investigation.relatedEmpty',
                defaultMessage: '当前返回范围内暂无其他告警。',
              }),
            }}
          />
        )}
      </Card>
    </Flex>
  );
}
