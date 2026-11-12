import { ReloadOutlined } from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Empty,
  Flex,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { formatAlertTime, severityMeta } from '@/pages/runtime/alerts/model';
import {
  type DetectionFindingList,
  type DetectionFindingQuery,
  type DetectionMetadata,
  listDetectionFindings,
  type RuntimeDetectionFinding,
  triageDetectionFinding,
} from '@/services/axivow/detection';

export type DetectionFindingsFilters = {
  family?: string;
  verdict?: string;
  status?: string;
  coverage_state?: string;
  q?: string;
};

export type DetectionFindingsSummary = {
  findings: RuntimeDetectionFinding[];
  total?: number;
  hasMore: boolean;
  metadata?: DetectionMetadata;
};

type Props = {
  sessionId?: string;
  canRead?: boolean;
  canTriage?: boolean;
  title?: string;
  maxRows?: number;
  /** 全局模式：不按单会话过滤，支持筛选、分页与游标加载更多。 */
  global?: boolean;
  filters?: DetectionFindingsFilters;
  page?: number;
  pageSize?: number;
  onPageChange?: (page: number, pageSize: number) => void;
  /** 把当前加载结果交给页面统计；游标模式返回累计结果。 */
  onLoaded?: (summary: DetectionFindingsSummary) => void;
  /** 外层已有 SectionCard 时不再重复渲染卡片。 */
  bare?: boolean;
};

/** 颜色是前端展示层；枚举值与标签由后端 metadata 提供。 */
const verdictColors: Record<string, string> = {
  malicious: 'red',
  suspicious: 'orange',
  benign: 'green',
  undetermined: 'default',
};

const statusColors: Record<string, string> = {
  open: 'blue',
  needs_review: 'gold',
  confirmed: 'red',
  false_positive: 'default',
  insufficient_context: 'purple',
  conflict: 'volcano',
};

function optionLabel(
  options: { value: string; label: string }[] | undefined,
  value: string,
) {
  return options?.find((option) => option.value === value)?.label ?? value;
}

function evidenceCount(finding: RuntimeDetectionFinding) {
  return finding.evidence?.length ?? 0;
}

function coverageLabel(
  state: string | undefined,
  metadata?: DetectionMetadata,
) {
  if (!state) return '未上报';
  return optionLabel(metadata?.coverage_states, state);
}

/** 会话列用内部 Session UUID 下钻，与 trace 路由保持一致。 */
function SessionCell({ sessionId }: { sessionId?: string }) {
  if (!sessionId) {
    return <Typography.Text type="secondary">未关联</Typography.Text>;
  }
  return (
    <Tooltip title={sessionId}>
      <Link to={`/runtime/sessions/${encodeURIComponent(sessionId)}`}>
        {sessionId.slice(0, 8)}…
      </Link>
    </Tooltip>
  );
}

export default function DetectionFindings({
  sessionId,
  canRead = true,
  canTriage = false,
  title = 'AI 语义检测结论',
  maxRows,
  global = false,
  filters,
  page = 1,
  pageSize = 20,
  onPageChange,
  onLoaded,
  bare = false,
}: Props) {
  const { message } = App.useApp();
  const [items, setItems] = useState<RuntimeDetectionFinding[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [nextCursor, setNextCursor] = useState<string>();
  const [cursorMode, setCursorMode] = useState(false);
  const [total, setTotal] = useState<number>();
  const [metadata, setMetadata] = useState<DetectionMetadata>();
  const itemsRef = useRef<RuntimeDetectionFinding[]>([]);
  const nextCursorRef = useRef<string | undefined>(undefined);
  const requestId = useRef(0);

  const applyItems = useCallback((next: RuntimeDetectionFinding[]) => {
    itemsRef.current = next;
    setItems(next);
  }, []);

  const load = useCallback(
    async (append = false) => {
      if (!canRead || (!global && !sessionId)) {
        applyItems([]);
        return;
      }
      const id = ++requestId.current;
      setLoading(true);
      setError(undefined);
      try {
        const query: DetectionFindingQuery = global
          ? {
              ...filters,
              limit: pageSize,
              ...(append
                ? { cursor: nextCursorRef.current }
                : { offset: (page - 1) * pageSize }),
            }
          : { session_id: sessionId, limit: 200 };
        const result: DetectionFindingList = await listDetectionFindings(query);
        if (id !== requestId.current) return;
        const findings = result.findings ?? [];
        const next =
          typeof result.next_cursor === 'string' && result.next_cursor
            ? result.next_cursor
            : undefined;
        const nextItems = append
          ? [...itemsRef.current, ...findings]
          : findings;
        applyItems(nextItems);
        nextCursorRef.current = next;
        setNextCursor(next);
        setTotal(result.total);
        setMetadata(result.metadata);
        if (!append) setCursorMode(Boolean(next));
        onLoaded?.({
          findings: nextItems,
          total: result.total,
          hasMore: Boolean(next),
          metadata: result.metadata,
        });
      } catch (cause) {
        if (id !== requestId.current) return;
        setError(cause instanceof Error ? cause.message : '读取检测结论失败');
      } finally {
        if (id === requestId.current) setLoading(false);
      }
    },
    [applyItems, canRead, filters, global, onLoaded, page, pageSize, sessionId],
  );

  useEffect(() => {
    void load(false);
  }, [load]);

  const data = useMemo(
    () => (maxRows ? items.slice(0, maxRows) : items),
    [items, maxRows],
  );

  const triage = async (
    finding: RuntimeDetectionFinding,
    status: 'confirmed' | 'false_positive',
  ) => {
    try {
      const updated = await triageDetectionFinding(
        finding.detection_id,
        status,
      );
      applyItems(
        itemsRef.current.map((item) =>
          item.detection_id === updated.detection_id ? updated : item,
        ),
      );
      message.success(status === 'confirmed' ? '已标记确认' : '已标记误报');
    } catch (cause) {
      message.error(cause instanceof Error ? cause.message : '处置失败');
    }
  };

  if (!canRead) {
    return null;
  }

  if (!global && !sessionId) {
    return (
      <Card title={title} size="small">
        <Empty description="当前范围没有可用的运行时会话 ID" />
      </Card>
    );
  }

  const triageColumn = canTriage
    ? [
        {
          title: '处置',
          width: 100,
          render: (_: unknown, finding: RuntimeDetectionFinding) => (
            <Space size={0}>
              <Button
                type="link"
                size="small"
                disabled={finding.status === 'confirmed'}
                onClick={() => void triage(finding, 'confirmed')}
              >
                确认
              </Button>
              <Button
                type="link"
                size="small"
                disabled={finding.status === 'false_positive'}
                onClick={() => void triage(finding, 'false_positive')}
              >
                误报
              </Button>
            </Space>
          ),
        },
      ]
    : [];

  const nameColumn = {
    title: '检测名称',
    dataIndex: 'detection_name',
    width: 200,
    render: (_: unknown, finding: RuntimeDetectionFinding) => (
      <Flex vertical>
        <Typography.Text
          strong
          ellipsis={{
            tooltip:
              finding.detection_name || finding.family_label || finding.family,
          }}
        >
          {finding.detection_name || finding.family_label || finding.family}
        </Typography.Text>
        <Typography.Text type="secondary">
          {finding.family_label || finding.family}
        </Typography.Text>
      </Flex>
    ),
  };

  const verdictColumn = {
    title: '结论',
    dataIndex: 'verdict',
    width: 96,
    render: (value: string) => (
      <Tag color={verdictColors[value] ?? 'default'}>
        {optionLabel(metadata?.verdicts, value)}
      </Tag>
    ),
  };

  const statusColumn = {
    title: '状态',
    dataIndex: 'status',
    width: 120,
    render: (value: string) => (
      <Tag color={statusColors[value] ?? 'default'}>
        {optionLabel(metadata?.statuses, value)}
      </Tag>
    ),
  };

  const riskColumn = {
    title: '风险',
    dataIndex: 'risk_score',
    width: 80,
    render: (value: number, finding: RuntimeDetectionFinding) => (
      <Flex vertical>
        <Typography.Text strong>{value}</Typography.Text>
        <Typography.Text type="secondary">
          {Math.round((finding.confidence ?? 0) * 100)}%
        </Typography.Text>
      </Flex>
    ),
  };

  const coverageColumn = {
    title: '覆盖',
    width: 100,
    render: (_: unknown, finding: RuntimeDetectionFinding) => {
      const state = finding.coverage?.state;
      const missing = finding.coverage?.missing?.length ?? 0;
      return (
        <Tooltip
          title={
            missing > 0
              ? `缺失字段：${finding.coverage?.missing?.join('、')}`
              : '未上报缺失字段'
          }
        >
          <Tag
            color={state === 'complete' ? 'green' : state ? 'gold' : 'default'}
          >
            {coverageLabel(state, metadata)}
          </Tag>
        </Tooltip>
      );
    },
  };

  const recentColumn = {
    title: '最近',
    dataIndex: 'last_seen',
    width: 130,
    render: (value: string) => formatAlertTime(value),
  };

  const sessionColumn = {
    title: '会话',
    dataIndex: 'session_id',
    width: 100,
    render: (value: string) => <SessionCell sessionId={value} />,
  };

  const columns: ColumnsType<RuntimeDetectionFinding> = global
    ? [
        nameColumn,
        verdictColumn,
        {
          title: '严重度',
          dataIndex: 'severity',
          width: 80,
          render: (value: string) => {
            const meta = severityMeta(value);
            return <Tag color={meta.color}>{meta.label}</Tag>;
          },
        },
        statusColumn,
        riskColumn,
        coverageColumn,
        sessionColumn,
        recentColumn,
        ...triageColumn,
      ]
    : [
        nameColumn,
        verdictColumn,
        statusColumn,
        riskColumn,
        {
          title: '证据',
          width: 70,
          render: (_: unknown, finding: RuntimeDetectionFinding) =>
            `${evidenceCount(finding)} 条`,
        },
        recentColumn,
        ...triageColumn,
      ];

  // 后端未返回 total 时按当前页估算，保证仍可向前翻页。
  const fallbackTotal = (page - 1) * pageSize + items.length;
  const pagedTotal =
    total ?? fallbackTotal + (items.length >= pageSize ? pageSize : 0);

  const table = (
    <Table<RuntimeDetectionFinding>
      rowKey="detection_id"
      size="small"
      loading={loading}
      dataSource={data}
      scroll={global ? { x: 1060 } : undefined}
      tableLayout={global ? 'fixed' : undefined}
      pagination={
        global && !cursorMode
          ? {
              current: page,
              pageSize,
              total: pagedTotal,
              showSizeChanger: true,
              pageSizeOptions: [10, 20, 50],
              showTotal:
                total === undefined ? undefined : (value) => `共 ${value} 条`,
              onChange: (nextPage, nextSize) => {
                onPageChange?.(nextSize !== pageSize ? 1 : nextPage, nextSize);
              },
            }
          : false
      }
      locale={{
        emptyText: (
          <Empty
            description={
              global ? '没有符合筛选条件的检测结论。' : '尚无家族级检测结论'
            }
          />
        ),
      }}
      expandable={{
        expandedRowRender: (finding) => (
          <Flex vertical gap="small">
            {finding.summary ? (
              <Typography.Paragraph style={{ marginBottom: 0 }}>
                {finding.summary}
              </Typography.Paragraph>
            ) : null}
            {finding.rationale ? (
              <Typography.Paragraph
                type="secondary"
                style={{ marginBottom: 0 }}
              >
                {finding.rationale}
              </Typography.Paragraph>
            ) : null}
            <Space wrap>
              <Tag>家族：{finding.family_label || finding.family}</Tag>
              <Tag>
                覆盖：{coverageLabel(finding.coverage?.state, metadata)}
              </Tag>
              <Tag>置信度：{Math.round((finding.confidence ?? 0) * 100)}%</Tag>
              <Tag>版本：{finding.version}</Tag>
            </Space>
            {finding.coverage?.missing?.length ? (
              <Typography.Text type="warning">
                缺失字段：{finding.coverage.missing.join('、')}
              </Typography.Text>
            ) : null}
            {finding.coverage?.truncation_reasons?.length ? (
              <Typography.Text type="secondary">
                截断原因：{finding.coverage.truncation_reasons.join('、')}
              </Typography.Text>
            ) : null}
            {finding.evidence?.length ? (
              <div>
                <Typography.Text strong>原始证据</Typography.Text>
                <ul>
                  {finding.evidence.map((item) => (
                    <li key={`${item.event_id}-${item.quote}`}>
                      <Typography.Text code>{item.event_id}</Typography.Text>{' '}
                      <Typography.Text>{item.quote}</Typography.Text>{' '}
                      <Tag>{item.integrity}</Tag>
                    </li>
                  ))}
                </ul>
              </div>
            ) : (
              <Typography.Text type="secondary">
                没有可引用的原始证据
              </Typography.Text>
            )}
          </Flex>
        ),
      }}
      columns={columns}
    />
  );

  const body = (
    <>
      {error ? (
        <Alert
          type="error"
          showIcon
          title={error}
          style={{ marginBottom: 12 }}
          action={
            <Button size="small" onClick={() => void load(false)}>
              重试
            </Button>
          }
        />
      ) : null}
      {table}
      {global && cursorMode ? (
        <Flex justify="center" style={{ marginTop: 12 }}>
          <Button onClick={() => void load(true)} loading={loading}>
            {nextCursor ? '加载更多' : '已加载全部'}
          </Button>
        </Flex>
      ) : null}
    </>
  );

  if (bare) {
    return body;
  }

  return (
    <Card
      title={title}
      size="small"
      extra={
        <Button
          icon={<ReloadOutlined />}
          size="small"
          onClick={() => void load(false)}
        >
          刷新
        </Button>
      }
    >
      {body}
    </Card>
  );
}
