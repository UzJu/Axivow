import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  ExclamationCircleOutlined,
  EyeOutlined,
  MinusCircleOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  StopOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Collapse,
  Descriptions,
  Drawer,
  Empty,
  Flex,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { ReactNode } from 'react';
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

/** 颜色与图标是前端展示层；枚举值与标签由后端 metadata 提供。 */
const verdictMeta: Record<string, { color?: string; icon: ReactNode }> = {
  malicious: { color: 'red', icon: <CloseCircleOutlined /> },
  suspicious: { color: 'orange', icon: <ExclamationCircleOutlined /> },
  benign: { color: 'green', icon: <CheckCircleOutlined /> },
  undetermined: { icon: <MinusCircleOutlined /> },
};

const statusMeta: Record<string, { color?: string; icon: ReactNode }> = {
  open: { color: 'blue', icon: <ClockCircleOutlined /> },
  needs_review: { color: 'gold', icon: <EyeOutlined /> },
  confirmed: { color: 'red', icon: <CheckCircleOutlined /> },
  false_positive: { icon: <StopOutlined /> },
  insufficient_context: {
    color: 'purple',
    icon: <QuestionCircleOutlined />,
  },
  conflict: { color: 'volcano', icon: <WarningOutlined /> },
};

function VerdictTag({
  value,
  metadata,
}: {
  value: string;
  metadata?: DetectionMetadata;
}) {
  const meta = verdictMeta[value];
  return (
    <Tag color={meta?.color} icon={meta?.icon}>
      {optionLabel(metadata?.verdicts, value)}
    </Tag>
  );
}

function StatusTag({
  value,
  metadata,
}: {
  value: string;
  metadata?: DetectionMetadata;
}) {
  const meta = statusMeta[value];
  return (
    <Tag color={meta?.color} icon={meta?.icon}>
      {optionLabel(metadata?.statuses, value)}
    </Tag>
  );
}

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

function coverageIcon(state?: string) {
  if (state === 'complete') return <CheckCircleOutlined />;
  if (state) return <ExclamationCircleOutlined />;
  return <QuestionCircleOutlined />;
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
  const [active, setActive] = useState<RuntimeDetectionFinding | null>(null);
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
      setActive((prev) =>
        prev?.detection_id === updated.detection_id ? updated : prev,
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
    render: (_: unknown, finding: RuntimeDetectionFinding) => {
      const name =
        finding.detection_name || finding.family_label || finding.family;
      return (
        <Flex vertical>
          <Tooltip title={name}>
            <Typography.Link
              ellipsis
              aria-label={`查看 ${name} 详情`}
              onClick={() => setActive(finding)}
            >
              {name}
            </Typography.Link>
          </Tooltip>
          <Typography.Text type="secondary">
            {finding.family_label || finding.family}
          </Typography.Text>
        </Flex>
      );
    },
  };

  const verdictColumn = {
    title: '结论',
    dataIndex: 'verdict',
    width: 96,
    render: (value: string) => <VerdictTag value={value} metadata={metadata} />,
  };

  const statusColumn = {
    title: '状态',
    dataIndex: 'status',
    width: 120,
    render: (value: string) => <StatusTag value={value} metadata={metadata} />,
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
            color={state === 'complete' ? 'green' : state ? 'gold' : undefined}
            icon={coverageIcon(state)}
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

  const detailColumn = {
    title: '详情',
    key: 'detail',
    width: 70,
    render: (_: unknown, finding: RuntimeDetectionFinding) => (
      <Button type="link" size="small" onClick={() => setActive(finding)}>
        详情
      </Button>
    ),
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
        detailColumn,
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
        detailColumn,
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
      scroll={global ? { x: 1130 } : undefined}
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
      <FindingDetailDrawer
        finding={active}
        metadata={metadata}
        canTriage={canTriage}
        onClose={() => setActive(null)}
        onTriage={(finding, status) => void triage(finding, status)}
      />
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

type FindingDetailDrawerProps = {
  finding: RuntimeDetectionFinding | null;
  metadata?: DetectionMetadata;
  canTriage: boolean;
  onClose: () => void;
  onTriage: (
    finding: RuntimeDetectionFinding,
    status: 'confirmed' | 'false_positive',
  ) => void;
};

/**
 * 检测结论详情抽屉：把长文本、覆盖缺口与原始证据从表格行中拆出，表格保
 * 持紧凑可扫读。证据按不可信内容展示，不执行也不作为 HTML 渲染。
 */
function FindingDetailDrawer({
  finding,
  metadata,
  canTriage,
  onClose,
  onTriage,
}: FindingDetailDrawerProps) {
  const { token } = theme.useToken();
  const missing = finding?.coverage?.missing ?? [];
  const truncation = finding?.coverage?.truncation_reasons ?? [];
  const missingContext = finding?.missing_context ?? [];
  const severity = finding ? severityMeta(finding.severity) : undefined;
  const name = finding
    ? finding.detection_name || finding.family_label || finding.family
    : '检测结论详情';

  return (
    <Drawer
      open={Boolean(finding)}
      onClose={onClose}
      size={680}
      destroyOnHidden
      title={
        finding ? (
          <Flex vertical gap={2}>
            <span style={{ fontSize: 16, fontWeight: 600 }}>{name}</span>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {finding.family_label || finding.family} · {finding.detection_id}
            </Typography.Text>
          </Flex>
        ) : (
          name
        )
      }
      footer={
        finding && canTriage ? (
          <Flex justify="flex-end" gap={8}>
            <Button
              disabled={finding.status === 'false_positive'}
              onClick={() => onTriage(finding, 'false_positive')}
            >
              标记误报
            </Button>
            <Button
              type="primary"
              disabled={finding.status === 'confirmed'}
              onClick={() => onTriage(finding, 'confirmed')}
            >
              确认结论
            </Button>
          </Flex>
        ) : null
      }
    >
      {finding ? (
        <Flex vertical gap={20}>
          <Flex gap={6} wrap align="center">
            <VerdictTag value={finding.verdict} metadata={metadata} />
            <Tag color={severity?.color} icon={<WarningOutlined />}>
              {severity?.label}
            </Tag>
            <StatusTag value={finding.status} metadata={metadata} />
          </Flex>

          <Descriptions
            size="small"
            bordered
            column={{ xs: 1, md: 2 }}
            items={[
              {
                key: 'risk',
                label: '风险分',
                children: `${finding.risk_score} / 100`,
              },
              {
                key: 'confidence',
                label: '模型置信度',
                children: `${Math.round((finding.confidence ?? 0) * 100)}%`,
              },
              {
                key: 'coverage',
                label: '覆盖',
                children: coverageLabel(finding.coverage?.state, metadata),
              },
              {
                key: 'version',
                label: '检测版本',
                children: `v${finding.version}`,
              },
              {
                key: 'first',
                label: '首次发现',
                children: formatAlertTime(finding.first_seen),
              },
              {
                key: 'last',
                label: '最近发现',
                children: formatAlertTime(finding.last_seen),
              },
              {
                key: 'session',
                label: '会话',
                span: 2,
                children: <SessionCell sessionId={finding.session_id} />,
              },
            ]}
          />

          {finding.summary ? (
            <div>
              <Typography.Text strong>研判摘要</Typography.Text>
              <Typography.Paragraph style={{ margin: '6px 0 0' }}>
                {finding.summary}
              </Typography.Paragraph>
            </div>
          ) : null}

          {finding.rationale ? (
            <div>
              <Typography.Text strong>判定理由</Typography.Text>
              <Typography.Paragraph
                type="secondary"
                style={{ margin: '6px 0 0' }}
              >
                {finding.rationale}
              </Typography.Paragraph>
            </div>
          ) : null}

          {missing.length || truncation.length || missingContext.length ? (
            <div>
              <Typography.Text strong>覆盖缺口</Typography.Text>
              <Flex vertical gap={8} style={{ marginTop: 8 }}>
                {missing.length ? (
                  <Collapse
                    size="small"
                    defaultActiveKey={
                      missing.length <= 8 ? ['missing'] : undefined
                    }
                    items={[
                      {
                        key: 'missing',
                        label: `缺失字段（${missing.length}）`,
                        children: (
                          <Flex gap={4} wrap>
                            {missing.map((field) => (
                              <Tag key={field} color="gold">
                                {field}
                              </Tag>
                            ))}
                          </Flex>
                        ),
                      },
                    ]}
                  />
                ) : null}
                {truncation.length ? (
                  <Flex gap={4} wrap align="center">
                    <Typography.Text type="secondary">
                      截断原因：
                    </Typography.Text>
                    {truncation.map((reason) => (
                      <Tag key={reason}>{reason}</Tag>
                    ))}
                  </Flex>
                ) : null}
                {missingContext.length ? (
                  <Flex gap={4} wrap align="center">
                    <Typography.Text type="secondary">
                      缺失上下文：
                    </Typography.Text>
                    {missingContext.map((item) => (
                      <Tag key={item} color="volcano">
                        {item}
                      </Tag>
                    ))}
                  </Flex>
                ) : null}
              </Flex>
            </div>
          ) : null}

          <div>
            <Typography.Text strong>原始证据</Typography.Text>
            <Typography.Paragraph
              type="secondary"
              style={{ margin: '2px 0 8px', fontSize: 12 }}
            >
              来自运行时事件的原始文本，属于不可信内容，仅用于核对。
            </Typography.Paragraph>
            {finding.evidence?.length ? (
              <Flex vertical gap={8}>
                {finding.evidence.map((item) => (
                  <Card
                    key={`${item.event_id}-${item.quote}`}
                    size="small"
                    variant="outlined"
                    styles={{ body: { padding: 12 } }}
                  >
                    <Flex vertical gap={6}>
                      <Flex justify="space-between" gap={8} wrap align="center">
                        <Typography.Text
                          code
                          copyable={{ text: item.event_id }}
                          style={{ fontSize: 12 }}
                        >
                          {item.event_id}
                        </Typography.Text>
                        <Tag>{item.integrity}</Tag>
                      </Flex>
                      <Typography.Paragraph
                        style={{
                          margin: 0,
                          fontFamily: token.fontFamilyCode,
                          fontSize: 12,
                          whiteSpace: 'pre-wrap',
                          wordBreak: 'break-word',
                        }}
                      >
                        {item.quote}
                      </Typography.Paragraph>
                    </Flex>
                  </Card>
                ))}
              </Flex>
            ) : (
              <Typography.Text type="secondary">
                没有可引用的原始证据。
              </Typography.Text>
            )}
          </div>
        </Flex>
      ) : null}
    </Drawer>
  );
}
