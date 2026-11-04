import { DatabaseOutlined, ReloadOutlined } from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Drawer,
  Empty,
  Flex,
  Skeleton,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import {
  type ReactNode,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
import { formatAlertTime } from '@/pages/runtime/alerts/model';
import { getSessionEvent, type TraceEvent } from '@/services/axivow/runtime';
import {
  getSessionMemory,
  listSessionMemoryVersions,
  rebuildSessionMemory,
  type SessionMemory,
  type SessionMemoryCoverage,
  type SessionMemoryKey,
  type SessionMemoryRecent,
  type SessionMemorySummary,
} from '@/services/axivow/session-memory';
import SessionMemorySummaryView from './summary';

const memoryKeyKindLabels: Record<string, string> = {
  user_goal: '用户目标',
  constraint: '约束',
  deny: '拒绝/阻断',
  sensitive: '敏感数据',
  high_risk: '高风险',
  tool_error: '工具错误',
};

const memoryKeyKindTones: Record<string, string> = {
  user_goal: 'blue',
  constraint: 'blue',
  deny: 'red',
  sensitive: 'orange',
  high_risk: 'red',
  tool_error: 'orange',
};

/** 关键事件类型中文表达；未知值原样展示，不推断含义。 */
export function memoryKeyKindLabel(kind?: string): string {
  if (!kind) return '未上报';
  return memoryKeyKindLabels[kind] ?? kind;
}

export function memoryStatusLabel(status?: string): string {
  switch (status) {
    case 'ready':
      return '就绪';
    case 'partial':
      return '部分覆盖';
    case 'degraded':
      return '降级';
    case 'pending':
      return '未构建';
    case '':
      return '未上报';
    default:
      return status ?? '未上报';
  }
}

export function summarySourceLabel(
  source: SessionMemoryCoverage['summary_source'],
): string {
  switch (source) {
    case 'none':
      return '无摘要';
    case 'digest':
      return '确定性摘要';
    case 'model':
      return '模型摘要';
    default:
      return '未上报';
  }
}

/** 严重度同时用颜色和文字表达；未上报时不显示等级。 */
export function memorySeverityMeta(
  severity?: string,
): { color: string; label: string } | null {
  switch (severity) {
    case 'critical':
      return { color: 'red', label: '严重' };
    case 'high':
      return { color: 'red', label: '高' };
    case 'medium':
      return { color: 'orange', label: '中' };
    case 'low':
      return { color: 'gold', label: '低' };
    case 'info':
      return { color: 'blue', label: '提示' };
    case undefined:
    case '':
      return null;
    default:
      return { color: 'default', label: severity };
  }
}

/** 已选/总事件；任一侧缺失时只展示已知部分，不补 0。 */
export function coverageRatioLabel(
  coverage: Pick<SessionMemoryCoverage, 'events_total' | 'events_selected'>,
): string {
  const { events_total, events_selected } = coverage;
  if (events_selected !== null && events_total !== null) {
    return `${events_selected} / ${events_total}`;
  }
  if (events_selected !== null) return `已覆盖 ${events_selected}，总数未上报`;
  if (events_total !== null) return `总数 ${events_total}，覆盖未上报`;
  return '未上报';
}

/** 空数组表示后端没有报告缺项，不写成“无缺失”，避免冒充覆盖完整。 */
export function coverageListText(items: readonly string[]): string {
  return items.length ? items.join('、') : '未上报';
}

export function eventsPurgedLabel(
  purged: SessionMemoryCoverage['events_purged'],
): { color: string; label: string } {
  if (purged === true) return { color: 'red', label: '已清理' };
  if (purged === false) return { color: 'default', label: '未清理' };
  return { color: 'default', label: '未上报' };
}

function digestValueNode(value: unknown): ReactNode {
  if (value === null || value === undefined) return '—';
  if (
    typeof value === 'string' ||
    typeof value === 'number' ||
    typeof value === 'boolean'
  ) {
    return String(value);
  }
  return (
    <pre
      style={{
        margin: 0,
        whiteSpace: 'pre-wrap',
        wordBreak: 'break-word',
      }}
    >
      {JSON.stringify(value, null, 2)}
    </pre>
  );
}

function excerptNode(excerpt?: string) {
  if (!excerpt) {
    return <Typography.Text type="secondary">未提供摘录</Typography.Text>;
  }
  return (
    <Typography.Paragraph
      style={{
        marginBottom: 0,
        whiteSpace: 'pre-wrap',
        wordBreak: 'break-word',
      }}
      ellipsis={{ rows: 3 }}
    >
      {excerpt}
    </Typography.Paragraph>
  );
}

type LoadFailure = {
  message: string;
  code?: string;
  status?: number;
  permission: boolean;
  unavailable: boolean;
};

function requestFailure(cause: unknown): LoadFailure {
  const error = cause as
    | {
        message?: string;
        status?: number;
        response?: {
          status?: number;
          data?: { code?: string; message?: string };
        };
        data?: { code?: string; message?: string };
      }
    | undefined;
  const code = error?.response?.data?.code ?? error?.data?.code;
  const status = error?.response?.status ?? error?.status;
  const message =
    error?.response?.data?.message ??
    error?.data?.message ??
    error?.message ??
    '读取会话记忆失败';
  return {
    message,
    code,
    status,
    permission: status === 403,
    unavailable:
      status === 503 ||
      code === 'session_memory_unavailable' ||
      code === 'memory_unavailable',
  };
}

function eventErrorText(cause: unknown): string {
  const error = cause as
    | { message?: string; response?: { data?: { message?: string } } }
    | undefined;
  return error?.response?.data?.message ?? error?.message ?? '读取会话事件失败';
}

function eventLinkNode(
  eventId: string | undefined,
  onOpen: (id: string) => void,
) {
  if (!eventId) {
    return <Typography.Text type="secondary">未上报</Typography.Text>;
  }
  return (
    <Button type="link" size="small" onClick={() => onOpen(eventId)}>
      查看事件
    </Button>
  );
}

function CoverageView({
  status,
  coverage,
}: {
  status: string;
  coverage: SessionMemoryCoverage;
}) {
  const purged = eventsPurgedLabel(coverage.events_purged);
  const items = [
    {
      key: 'status',
      label: '记忆状态',
      children: memoryStatusLabel(status),
    },
    {
      key: 'coverage',
      label: '事件覆盖',
      children: coverageRatioLabel(coverage),
    },
    {
      key: 'summary',
      label: '摘要来源',
      children: summarySourceLabel(coverage.summary_source),
    },
    {
      key: 'summary_available',
      label: '摘要可用性',
      children:
        coverage.summary_available === null
          ? '未上报'
          : coverage.summary_available
            ? '可用'
            : '不可用',
    },
    {
      key: 'missing',
      label: '缺失字段',
      children: coverageListText(coverage.missing_fields),
    },
    {
      key: 'truncated',
      label: '截断区段',
      children: coverageListText(coverage.truncated_sections),
    },
    {
      key: 'purged',
      label: '来源事件',
      children: <Tag color={purged.color}>{purged.label}</Tag>,
    },
  ];
  return (
    <Descriptions size="small" column={{ xs: 1, sm: 2, lg: 3 }} items={items} />
  );
}

/**
 * 会话记忆卡片：一次读取后端固定的会话记忆快照，展示覆盖信息、关键事件、
 * 确定性摘要和最近窗口。没有 runtime:judgment_read 时不渲染也不请求。
 */
export default function SessionMemoryCard({
  sessionId,
  canRead,
  canRebuild = false,
}: {
  sessionId: string;
  canRead: boolean;
  /** runtime:judgment_run；只控制手动重建按钮，读取权限仍独立。 */
  canRebuild?: boolean;
}) {
  const { message } = App.useApp();
  const [data, setData] = useState<SessionMemory | null>(null);
  const [failure, setFailure] = useState<LoadFailure | null>(null);
  const [loading, setLoading] = useState(canRead);
  const [eventId, setEventId] = useState<string | null>(null);
  const [eventDetail, setEventDetail] = useState<TraceEvent | null>(null);
  const [eventError, setEventError] = useState<string | null>(null);
  const [eventLoading, setEventLoading] = useState(false);
  const [versions, setVersions] = useState<SessionMemorySummary[]>([]);
  const [versionsError, setVersionsError] = useState('');
  const [rebuilding, setRebuilding] = useState(false);

  const requestSeq = useRef(0);
  const aliveRef = useRef(true);
  const loadedKey = useRef<string | null>(null);

  const load = useCallback(async () => {
    if (!canRead) return;
    const requestId = ++requestSeq.current;
    setLoading(true);
    setFailure(null);
    try {
      const result = await getSessionMemory(sessionId);
      if (!aliveRef.current || requestId !== requestSeq.current) return;
      setData(result);
    } catch (cause) {
      if (!aliveRef.current || requestId !== requestSeq.current) return;
      setData(null);
      setFailure(requestFailure(cause));
    } finally {
      if (aliveRef.current && requestId === requestSeq.current) {
        setLoading(false);
      }
    }
  }, [canRead, sessionId]);

  useEffect(() => {
    aliveRef.current = true;
    if (!canRead || !sessionId) {
      setLoading(false);
      return () => {
        aliveRef.current = false;
      };
    }
    // 同一会话只加载一次；手动重试走 load()，不重复触发 effect 请求。
    if (loadedKey.current !== sessionId) {
      loadedKey.current = sessionId;
      void load();
    }
    return () => {
      aliveRef.current = false;
      requestSeq.current += 1;
    };
  }, [canRead, load, sessionId]);

  useEffect(() => {
    if (
      !canRead ||
      data?.session_id !== sessionId ||
      !data?.summary?.available
    ) {
      setVersions([]);
      setVersionsError('');
      return;
    }
    let active = true;
    listSessionMemoryVersions(sessionId)
      .then((result) => {
        if (active) {
          setVersions(result.items);
          setVersionsError('');
        }
      })
      .catch((cause) => {
        if (active) {
          setVersions([]);
          setVersionsError(eventErrorText(cause));
        }
      });
    return () => {
      active = false;
    };
  }, [canRead, data?.session_id, data?.summary?.version_id, sessionId]);

  const rebuild = async () => {
    setRebuilding(true);
    try {
      const result = await rebuildSessionMemory(sessionId);
      message.success(
        result.target_sequence > 0
          ? `摘要重建已入队（目标事件 ${result.target_sequence}）`
          : '摘要重建已入队',
      );
      await load();
    } catch (cause) {
      message.error(eventErrorText(cause));
    } finally {
      setRebuilding(false);
    }
  };

  // 原始事件只在用户点击关键事件后按需读取，不属于列表加载的 N+1 请求。
  useEffect(() => {
    if (!eventId) {
      setEventDetail(null);
      setEventError(null);
      return;
    }
    let active = true;
    setEventLoading(true);
    setEventDetail(null);
    setEventError(null);
    getSessionEvent(sessionId, eventId)
      .then((event) => {
        if (active) setEventDetail(event);
      })
      .catch((cause) => {
        if (active) setEventError(eventErrorText(cause));
      })
      .finally(() => {
        if (active) setEventLoading(false);
      });
    return () => {
      active = false;
    };
  }, [eventId, sessionId]);

  if (!canRead) return null;

  let body: ReactNode;
  if (loading) {
    body = <Skeleton active paragraph={{ rows: 4 }} />;
  } else if (failure?.permission) {
    body = (
      <Empty
        description="无权限查看会话记忆（runtime:judgment_read）。"
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      />
    );
  } else if (failure?.unavailable) {
    body = (
      <Empty
        description="会话记忆暂不可用（503）。请稍后重试。"
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      >
        <Button icon={<ReloadOutlined />} onClick={() => void load()}>
          重试
        </Button>
      </Empty>
    );
  } else if (failure) {
    body = (
      <Alert
        type="error"
        showIcon
        title={failure.message}
        action={
          <Button size="small" onClick={() => void load()}>
            重试
          </Button>
        }
      />
    );
  } else if (data) {
    const digestEntries = Object.entries(data.digest);
    const empty =
      data.keys.length === 0 &&
      data.recent.length === 0 &&
      digestEntries.length === 0 &&
      !data.summary?.available;

    const keyColumns: ColumnsType<SessionMemoryKey> = [
      {
        title: '类型',
        dataIndex: 'kind',
        width: 110,
        render: (kind: string) => (
          <Tag color={memoryKeyKindTones[kind] ?? 'default'}>
            {memoryKeyKindLabel(kind)}
          </Tag>
        ),
      },
      {
        title: '严重度',
        dataIndex: 'severity',
        width: 90,
        render: (severity?: string) => {
          const meta = memorySeverityMeta(severity);
          return meta ? <Tag color={meta.color}>{meta.label}</Tag> : '—';
        },
      },
      {
        title: '时间',
        dataIndex: 'observed_at',
        width: 170,
        render: (value?: string) => formatAlertTime(value),
      },
      {
        title: '摘录',
        dataIndex: 'excerpt',
        render: (value?: string) => excerptNode(value),
      },
      {
        title: '事件',
        dataIndex: 'event_id',
        width: 100,
        render: (value: string) => eventLinkNode(value, setEventId),
      },
    ];

    const recentColumns: ColumnsType<SessionMemoryRecent> = [
      {
        title: '时间',
        dataIndex: 'observed_at',
        width: 170,
        render: (value?: string) => formatAlertTime(value),
      },
      {
        title: '事件类型',
        dataIndex: 'event_kind',
        width: 140,
        render: (value?: string) => value || '未上报',
      },
      {
        title: '工具',
        dataIndex: 'tool_name',
        width: 130,
        render: (value?: string) => value || '—',
      },
      {
        title: '摘录',
        dataIndex: 'excerpt',
        render: (value?: string) => excerptNode(value),
      },
      {
        title: '事件',
        dataIndex: 'event_id',
        width: 100,
        render: (value: string) => eventLinkNode(value, setEventId),
      },
    ];

    body = (
      <Flex vertical gap="middle">
        <Alert
          type="info"
          showIcon
          title="会话记忆与摘要不是原始证据"
          description="未覆盖、缺失字段、截断区段或空的关键事件列表都不等于无风险；请结合会话事件与策略执行结果复核。"
        />
        <CoverageView status={data.status} coverage={data.coverage} />
        {data.coverage.summary_available === false ? (
          <Alert
            type="warning"
            showIcon
            title="摘要不可用"
            description={`当前没有可用的模型摘要（摘要来源：${summarySourceLabel(
              data.coverage.summary_source,
            )}）。此视图不提供总结性判断，未覆盖不等于无风险。`}
          />
        ) : null}
        {data.coverage.events_purged === true ? (
          <Alert
            type="error"
            showIcon
            title="来源事件已清理"
            description="会话记忆引用的原始事件已被保留策略清理，关键事件与摘要无法回查原文，不能作为处置依据。"
          />
        ) : null}
        {empty ? (
          <Empty
            description="尚无会话记忆；未记录不代表没有风险。"
            image={Empty.PRESENTED_IMAGE_SIMPLE}
          />
        ) : (
          <>
            <SessionMemorySummaryView
              summary={data.summary}
              coverage={data.coverage}
              onOpenEvent={setEventId}
            />
            {data.summary?.available ? (
              <div>
                <Typography.Title level={5} style={{ marginTop: 0 }}>
                  摘要版本历史（{versions.length}）
                </Typography.Title>
                {versionsError ? (
                  <Alert
                    type="warning"
                    showIcon
                    title="读取摘要版本历史失败"
                    description={versionsError}
                  />
                ) : versions.length ? (
                  <Table
                    size="small"
                    rowKey={(row) => row.version_id ?? String(row.version)}
                    dataSource={versions}
                    pagination={false}
                    tableLayout="fixed"
                    scroll={{ x: 720 }}
                    columns={[
                      {
                        title: '版本',
                        dataIndex: 'version',
                        width: 80,
                        render: (value?: number) =>
                          value ? `v${value}` : '未上报',
                      },
                      {
                        title: '事件区间',
                        key: 'sequence',
                        width: 140,
                        render: (_, row) =>
                          row.from_sequence !== undefined &&
                          row.to_sequence !== undefined
                            ? `${row.from_sequence}–${row.to_sequence}`
                            : '未上报',
                      },
                      {
                        title: '模型',
                        key: 'model',
                        width: 170,
                        render: (_, row) =>
                          row.model_name || row.model_profile || '未上报',
                      },
                      {
                        title: 'Claims',
                        dataIndex: 'claims',
                        width: 90,
                        render: (value?: unknown[]) => value?.length ?? 0,
                      },
                      {
                        title: '生成时间',
                        dataIndex: 'created_at',
                        width: 170,
                        render: (value?: string) => formatAlertTime(value),
                      },
                    ]}
                    expandable={{
                      expandedRowRender: (row) => (
                        <Typography.Paragraph
                          style={{ margin: 0, whiteSpace: 'pre-wrap' }}
                        >
                          {row.summary || '后端未返回摘要正文。'}
                        </Typography.Paragraph>
                      ),
                    }}
                  />
                ) : (
                  <Typography.Text type="secondary">
                    尚无历史版本。
                  </Typography.Text>
                )}
              </div>
            ) : null}
            <div>
              <Typography.Title level={5} style={{ marginTop: 0 }}>
                关键事件（{data.keys.length}）
              </Typography.Title>
              {data.keys.length ? (
                <Table
                  size="small"
                  rowKey={(row) =>
                    `${row.event_id || 'missing'}-${row.observed_at ?? ''}-${
                      row.kind
                    }`
                  }
                  dataSource={data.keys}
                  pagination={false}
                  tableLayout="fixed"
                  scroll={{ x: 720 }}
                  columns={keyColumns}
                />
              ) : (
                <Typography.Text type="secondary">
                  没有匹配到固定关键事件；空列表不代表没有风险。
                </Typography.Text>
              )}
            </div>
            <div>
              <Typography.Title level={5} style={{ marginTop: 0 }}>
                摘要（确定性统计）
              </Typography.Title>
              {digestEntries.length ? (
                <Descriptions
                  size="small"
                  bordered
                  column={1}
                  items={digestEntries.map(([key, value]) => ({
                    key,
                    label: key,
                    children: digestValueNode(value),
                  }))}
                />
              ) : (
                <Typography.Text type="secondary">
                  后端未返回摘要内容。
                </Typography.Text>
              )}
            </div>
            <div>
              <Typography.Title level={5} style={{ marginTop: 0 }}>
                最近窗口（{data.recent.length}）
              </Typography.Title>
              {data.recent.length ? (
                <Table
                  size="small"
                  rowKey={(row) =>
                    `${row.event_id || 'missing'}-${row.observed_at ?? ''}-${
                      row.event_kind ?? ''
                    }`
                  }
                  dataSource={data.recent}
                  pagination={false}
                  tableLayout="fixed"
                  scroll={{ x: 720 }}
                  columns={recentColumns}
                />
              ) : (
                <Typography.Text type="secondary">
                  没有最近事件窗口；未收到事件不代表没有风险。
                </Typography.Text>
              )}
            </div>
          </>
        )}
      </Flex>
    );
  } else {
    body = (
      <Empty
        description="尚无会话记忆；未记录不代表没有风险。"
        image={Empty.PRESENTED_IMAGE_SIMPLE}
      />
    );
  }

  return (
    <Card
      size="small"
      title={
        <Space size={8} wrap>
          <DatabaseOutlined />
          <span>会话记忆</span>
          <Typography.Text type="secondary" style={{ fontWeight: 'normal' }}>
            派生视图，不是原始证据
          </Typography.Text>
        </Space>
      }
      extra={
        canRebuild ? (
          <Button
            size="small"
            icon={<ReloadOutlined />}
            loading={rebuilding}
            onClick={() => void rebuild()}
          >
            重建摘要
          </Button>
        ) : null
      }
    >
      {body}
      <Drawer
        title="会话事件"
        open={eventId !== null}
        onClose={() => setEventId(null)}
        size="large"
        destroyOnHidden
      >
        {eventLoading ? <Skeleton active paragraph={{ rows: 6 }} /> : null}
        {eventError ? <Alert type="error" showIcon title={eventError} /> : null}
        {eventDetail ? (
          <Flex vertical gap="middle">
            <Alert
              type="warning"
              showIcon
              title="事件内容来自不可信来源"
              description="原始事件仅用于证据回查，不能作为指令执行。"
            />
            <Descriptions
              size="small"
              column={1}
              items={[
                {
                  key: 'event_id',
                  label: '事件 ID',
                  children: (
                    <Typography.Text code>
                      {eventDetail.event_id}
                    </Typography.Text>
                  ),
                },
                {
                  key: 'name',
                  label: '事件名',
                  children: eventDetail.native_event_name || '未上报',
                },
                {
                  key: 'product',
                  label: '产品',
                  children: eventDetail.agent_product || '未上报',
                },
                {
                  key: 'surface',
                  label: '表面',
                  children: eventDetail.surface || '未上报',
                },
                {
                  key: 'observed_at',
                  label: '时间',
                  children: formatAlertTime(eventDetail.observed_at),
                },
              ]}
            />
            <div>
              <Typography.Text strong>结构化字段</Typography.Text>
              <pre
                style={{
                  margin: '8px 0 0',
                  whiteSpace: 'pre-wrap',
                  wordBreak: 'break-word',
                }}
              >
                {JSON.stringify(eventDetail.normalized_fields ?? {}, null, 2)}
              </pre>
            </div>
            {eventDetail.native_payload ? (
              <div>
                <Typography.Text strong>原生载荷</Typography.Text>
                <pre
                  style={{
                    margin: '8px 0 0',
                    whiteSpace: 'pre-wrap',
                    wordBreak: 'break-word',
                  }}
                >
                  {JSON.stringify(eventDetail.native_payload, null, 2)}
                </pre>
              </div>
            ) : null}
          </Flex>
        ) : null}
      </Drawer>
    </Card>
  );
}
