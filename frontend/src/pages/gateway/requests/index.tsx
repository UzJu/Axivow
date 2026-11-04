import {
  ProfileOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import type { TableColumnsType } from 'antd';
import {
  Alert,
  App,
  Button,
  DatePicker,
  Descriptions,
  Drawer,
  Input,
  Pagination,
  Select,
  Table,
  Tag,
  Typography,
  theme,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  type GatewayAudit,
  type GatewayRequestLog,
  getRequestLog,
  listAudit,
} from '@/services/axivow/gateway';
import {
  DecisionTag,
  EmptyState,
  formatDuration,
  formatTime,
  PageHeader,
  SectionCard,
  StatusTag,
  useGatewayStyles,
} from '../shared';

const MAX_PAGE = 200;
const DEFAULT_PAGE_SIZE = 50;
const HOUR_MS = 60 * 60 * 1000;

type AuditFinding = {
  rule_id?: string;
  detector?: string;
  field_path?: string;
  action?: string;
  count?: number;
};

// 后端 audit.Event 实际返回这些字段，共享类型尚未声明，这里按真实响应补充。
type AuditRow = GatewayAudit & {
  request_id?: string;
  protocol?: string;
  findings?: AuditFinding[];
};

type RangeKey = '1h' | '24h' | '7d';

type AppliedRange = {
  label: string;
  from?: string;
  to?: string;
};

const PRESETS: { value: RangeKey; label: string; spanMs: number }[] = [
  { value: '1h', label: '最近 1 小时', spanMs: HOUR_MS },
  { value: '24h', label: '最近 24 小时', spanMs: 24 * HOUR_MS },
  { value: '7d', label: '最近 7 天', spanMs: 7 * 24 * HOUR_MS },
];

const DECISION_OPTIONS = [
  { value: '', label: '全部决策' },
  { value: 'allow', label: '放行' },
  { value: 'redact', label: '脱敏' },
  { value: 'alert', label: '告警' },
  { value: 'block', label: '阻断' },
  { value: 'observe', label: '仅记录' },
];

function presetRange(key: RangeKey): AppliedRange {
  const preset = PRESETS.find((item) => item.value === key) ?? PRESETS[1];
  return {
    label: preset.label,
    // 预置范围只传 from，to 交给后端取当前时刻。
    from: new Date(Date.now() - preset.spanMs).toISOString(),
  };
}

function findingLabels(findings?: AuditFinding[]): string[] {
  const labels = new Set<string>();
  for (const finding of findings ?? []) {
    if (finding.rule_id) labels.add(finding.rule_id);
    else if (finding.detector) labels.add(finding.detector);
  }
  return [...labels];
}

function findingActionColor(action?: string): string {
  switch ((action || '').toLowerCase()) {
    case 'block':
    case 'blocked':
      return 'red';
    case 'redact':
      return 'blue';
    case 'alert':
      return 'orange';
    case 'allow':
    case 'pass':
      return 'green';
    default:
      return 'default';
  }
}

function formatDateTime(value?: string): string {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString('zh-CN', { hour12: false });
}

export default function GatewayRequestsPage() {
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const { styles } = useGatewayStyles();

  const [rows, setRows] = useState<AuditRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const [hasMore, setHasMore] = useState(false);
  const [decision, setDecision] = useState('');
  const [rangeKey, setRangeKey] = useState<RangeKey>('24h');
  const [customRange, setCustomRange] = useState<AppliedRange | null>(null);
  const [locateValue, setLocateValue] = useState<Dayjs | null>(null);
  const [range, setRange] = useState<AppliedRange>(() => presetRange('24h'));
  const [search, setSearch] = useState('');
  const [detail, setDetail] = useState<AuditRow | null>(null);
  const [rawLog, setRawLog] = useState<GatewayRequestLog | null>(null);
  const [rawLogLoading, setRawLogLoading] = useState(false);

  useEffect(() => {
    if (!detail) {
      setRawLog(null);
      return;
    }
    let alive = true;
    setRawLogLoading(true);
    void getRequestLog(detail.event_id).then((value) => {
      if (alive) {
        setRawLog(value);
        setRawLogLoading(false);
      }
    });
    return () => {
      alive = false;
    };
  }, [detail]);

  const runQuery = useCallback(
    async (
      nextPage: number,
      nextPageSize: number,
      nextRange: AppliedRange,
      nextDecision: string,
    ) => {
      setLoading(true);
      setError('');
      try {
        const res = await listAudit({
          decision: nextDecision || undefined,
          from: nextRange.from,
          to: nextRange.to,
          limit: nextPageSize,
          offset: (nextPage - 1) * nextPageSize,
        });
        setRows((res.items ?? []) as AuditRow[]);
        setHasMore(Boolean(res.has_more));
        setPage(nextPage);
        setPageSize(nextPageSize);
        setRange(nextRange);
      } catch (err) {
        setRows([]);
        setHasMore(false);
        setError(err instanceof Error ? err.message : '加载失败');
      } finally {
        setLoading(false);
      }
    },
    [],
  );

  useEffect(() => {
    void runQuery(1, DEFAULT_PAGE_SIZE, presetRange('24h'), '');
  }, [runQuery]);

  const refresh = () => {
    void runQuery(page, pageSize, range, decision);
  };

  const changeRange = (value: RangeKey) => {
    const next = presetRange(value);
    setRangeKey(value);
    setCustomRange(null);
    setLocateValue(null);
    void runQuery(1, pageSize, next, decision);
  };

  const changeDecision = (value: string) => {
    setDecision(value);
    void runQuery(1, pageSize, range, value);
  };

  const locate = (value: Dayjs | null) => {
    setLocateValue(value);
    if (!value) return;
    const next: AppliedRange = {
      label: `${value.format('YYYY-MM-DD HH:mm')} 前后 1 小时`,
      from: new Date(value.valueOf() - HOUR_MS).toISOString(),
      to: new Date(value.valueOf() + HOUR_MS).toISOString(),
    };
    setCustomRange(next);
    void runQuery(1, pageSize, next, decision);
  };

  const changePage = (nextPage: number, nextPageSize: number) => {
    if (nextPageSize !== pageSize) {
      void runQuery(1, nextPageSize, range, decision);
      return;
    }
    if (nextPage > MAX_PAGE) {
      message.warning('最多浏览前 200 页，请缩小时间范围或增加筛选');
      return;
    }
    void runQuery(nextPage, nextPageSize, range, decision);
  };

  const filteredRows = useMemo(() => {
    const query = search.trim().toLowerCase();
    if (!query) return rows;
    return rows.filter((row) =>
      [row.event_id, row.app_id, row.model].some((value) =>
        (value ?? '').toLowerCase().includes(query),
      ),
    );
  }, [rows, search]);

  const exportJSON = () => {
    if (filteredRows.length === 0) {
      message.warning('当前没有可导出的请求记录');
      return;
    }
    const blob = new Blob([JSON.stringify(filteredRows, null, 2)], {
      type: 'application/json',
    });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `gateway-requests-${dayjs().format('YYYYMMDD-HHmmss')}.json`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  };

  const columns: TableColumnsType<AuditRow> = [
    {
      title: '时间',
      dataIndex: 'occurred_at',
      width: 100,
      render: (value?: string) => (
        <span className={styles.num}>{formatTime(value)}</span>
      ),
    },
    {
      title: '应用 / Key',
      key: 'app',
      render: (_, row) => (
        <div>
          <div style={{ fontWeight: 600 }}>{row.app_id || '—'}</div>
          <div className={`${styles.mono} ${styles.muted}`}>{row.event_id}</div>
        </div>
      ),
    },
    {
      title: '模型',
      dataIndex: 'model',
      render: (value?: string) => value || '—',
    },
    {
      title: '决策',
      dataIndex: 'decision',
      width: 90,
      render: (value?: string) => <DecisionTag decision={value} />,
    },
    {
      title: '命中规则',
      key: 'findings',
      render: (_, row) => {
        const labels = findingLabels(row.findings);
        return labels.length > 0 ? (
          <span className={styles.mono}>{labels.join(', ')}</span>
        ) : (
          '—'
        );
      },
    },
    {
      title: '状态码',
      dataIndex: 'http_status',
      width: 90,
      render: (value?: number) => (
        <StatusTag status={value == null ? undefined : String(value)} />
      ),
    },
    {
      title: '总延迟',
      dataIndex: 'latency_ms',
      width: 100,
      render: (value?: number) => (
        <span className={styles.num}>{formatDuration(value)}</span>
      ),
    },
    {
      title: 'TTFT',
      dataIndex: 'ttft_ms',
      width: 90,
      render: (value?: number) => (
        <span className={styles.num}>
          {value ? formatDuration(value) : '—'}
        </span>
      ),
    },
    {
      title: '流式',
      dataIndex: 'stream',
      width: 70,
      render: (value?: boolean) => (value ? '是' : '否'),
    },
    {
      title: '协议',
      dataIndex: 'protocol',
      width: 90,
      render: (value?: string) => value || '—',
    },
    {
      title: '操作',
      key: 'action',
      width: 80,
      render: (_, row) => (
        <Button
          type="link"
          size="small"
          onClick={(event) => {
            event.stopPropagation();
            setDetail(row);
          }}
        >
          详情
        </Button>
      ),
    },
  ];

  const emptyText = search.trim() ? (
    <EmptyState
      title="没有匹配的请求"
      description="调整搜索关键词后重试。"
      icon={<ProfileOutlined />}
    />
  ) : (
    <EmptyState
      title="暂无请求记录"
      description="当前时间范围内没有经过 Gateway 的请求。"
      icon={<ProfileOutlined />}
    />
  );

  const timeRangeValue = customRange ? undefined : rangeKey;
  const truncatedNote = hasMore
    ? page >= MAX_PAGE
      ? '已达 200 页上限，请缩小范围'
      : '结果可能被截断，请缩小范围或增加筛选'
    : null;

  return (
    <div className={styles.page}>
      <PageHeader
        title="请求记录"
        description="只记录实际经过 Gateway 的请求与安全决策；不包含端点 Agent 的本地观测。"
        actions={
          <>
            <Button
              icon={<ReloadOutlined />}
              onClick={refresh}
              loading={loading}
            >
              刷新
            </Button>
            <Button onClick={exportJSON}>导出</Button>
          </>
        }
      />

      <div className={styles.toolbar}>
        <Select
          value={timeRangeValue}
          placeholder={customRange ? '自定义时间范围' : undefined}
          options={PRESETS.map(({ value, label }) => ({ value, label }))}
          style={{ width: 150 }}
          onChange={changeRange}
        />
        <Select
          value={decision}
          options={DECISION_OPTIONS}
          style={{ width: 150 }}
          onChange={changeDecision}
        />
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: token.colorTextTertiary }} />}
          placeholder="搜索 event id / 应用 / 模型"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
          style={{ width: 260 }}
        />
        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <span style={{ fontSize: 12, color: token.colorTextTertiary }}>
            定位时间
          </span>
          <DatePicker
            showTime={{ format: 'HH:mm' }}
            format="YYYY-MM-DD HH:mm"
            value={locateValue}
            onChange={locate}
            placeholder="选择时刻"
            style={{ width: 190 }}
          />
        </div>
      </div>

      {error ? <Alert type="error" showIcon title={error} /> : null}

      <div className={styles.queryNote}>
        <span>查询 {range.label}</span>
        <span>|</span>
        <span>已加载 {rows.length} 条</span>
        {search.trim() ? (
          <>
            <span>|</span>
            <span>筛选后 {filteredRows.length} 条</span>
          </>
        ) : null}
        <span>|</span>
        <span>{hasMore ? '还有更多' : '已到末尾'}</span>
        {truncatedNote ? <Tag color="orange">{truncatedNote}</Tag> : null}
        <span className={styles.spacer} />
        <span>审计元数据按平台配置保留</span>
      </div>

      <SectionCard noPadding>
        <Table<AuditRow>
          rowKey="event_id"
          size="medium"
          loading={loading}
          dataSource={filteredRows}
          columns={columns}
          pagination={false}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText }}
          onRow={(row) => ({
            onClick: () => setDetail(row),
            style: { cursor: 'pointer' },
          })}
        />
        <div className={styles.pager}>
          <span className={styles.pagerTotal}>
            已加载 {rows.length} 条 · 点击一行查看检测详情
          </span>
          <Pagination
            current={page}
            pageSize={pageSize}
            total={page * pageSize + (hasMore && page < MAX_PAGE ? 1 : 0)}
            pageSizeOptions={[50, 100, 200]}
            size="small"
            showSizeChanger
            showQuickJumper
            onChange={changePage}
          />
        </div>
        <div className={styles.pagerNote}>
          最多浏览前 200 页（10,000 条）；更早数据请缩小时间范围或按 event id
          精确查询。
        </div>
      </SectionCard>

      <Drawer
        title={
          <div>
            <div style={{ fontSize: 16, fontWeight: 600 }}>请求详情</div>
            <div
              className={styles.mono}
              style={{ color: token.colorTextTertiary, marginTop: 2 }}
            >
              {detail?.request_id || detail?.event_id || '—'}
            </div>
          </div>
        }
        open={detail !== null}
        onClose={() => setDetail(null)}
        size={760}
        destroyOnHidden
      >
        {detail ? (
          <>
            <div style={{ marginBottom: 22 }}>
              <Typography.Text
                strong
                style={{ display: 'block', marginBottom: 10 }}
              >
                概览
              </Typography.Text>
              <Descriptions
                column={1}
                size="small"
                colon={false}
                styles={{
                  label: { width: 132, color: token.colorTextTertiary },
                }}
                items={[
                  { key: 'app', label: '应用', children: detail.app_id || '—' },
                  {
                    key: 'model',
                    label: '模型',
                    children: detail.model || '—',
                  },
                  {
                    key: 'decision',
                    label: '决策',
                    children: <DecisionTag decision={detail.decision} />,
                  },
                  {
                    key: 'findings',
                    label: '命中规则',
                    children: (
                      <span className={styles.mono}>
                        {findingLabels(detail.findings).join(', ') || '—'}
                      </span>
                    ),
                  },
                  {
                    key: 'http_status',
                    label: '状态码',
                    children: (
                      <StatusTag
                        status={
                          detail.http_status == null
                            ? undefined
                            : String(detail.http_status)
                        }
                      />
                    ),
                  },
                  {
                    key: 'latency',
                    label: '总延迟 / TTFT',
                    children: `${formatDuration(detail.latency_ms)} / ${formatDuration(detail.ttft_ms)}`,
                  },
                  {
                    key: 'stream',
                    label: '流式',
                    children: detail.stream ? '是' : '否',
                  },
                  {
                    key: 'protocol',
                    label: '协议',
                    children: detail.protocol || '—',
                  },
                  {
                    key: 'occurred_at',
                    label: '时间',
                    children: formatDateTime(detail.occurred_at),
                  },
                ]}
              />
            </div>
            <div style={{ marginBottom: 22 }}>
              <Typography.Text
                strong
                style={{ display: 'block', marginBottom: 10 }}
              >
                检测详情
              </Typography.Text>
              {detail.findings && detail.findings.length > 0 ? (
                detail.findings.map((finding) => (
                  <div
                    key={
                      [
                        finding.rule_id,
                        finding.detector,
                        finding.field_path,
                        finding.action,
                      ]
                        .filter(Boolean)
                        .join('|') || 'finding'
                    }
                    style={{
                      border: `1px solid ${token.colorSplit}`,
                      borderRadius: token.borderRadius,
                      padding: '10px 12px',
                      marginBottom: 8,
                    }}
                  >
                    <div
                      style={{
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        gap: 8,
                      }}
                    >
                      <span className={styles.mono}>
                        {finding.rule_id || finding.detector || '—'}
                      </span>
                      <Tag color={findingActionColor(finding.action)}>
                        {finding.action || '—'}
                      </Tag>
                    </div>
                    <div className={styles.muted} style={{ marginTop: 4 }}>
                      {finding.field_path || '—'}
                      {finding.count != null
                        ? ` · 命中 ${finding.count} 处`
                        : ''}
                    </div>
                  </div>
                ))
              ) : (
                <Typography.Text type="secondary">无命中规则</Typography.Text>
              )}
            </div>
            <div>
              <Typography.Text
                strong
                style={{ display: 'block', marginBottom: 10 }}
              >
                原始请求与响应
              </Typography.Text>
              {rawLogLoading ? (
                <Typography.Text type="secondary">加载中…</Typography.Text>
              ) : rawLog && (rawLog.request || rawLog.response) ? (
                <>
                  {rawLog.truncated ? (
                    <Tag color="orange" style={{ marginBottom: 8 }}>
                      正文超过单条上限，已截断
                    </Tag>
                  ) : null}
                  {rawLog.request ? (
                    <div style={{ marginBottom: 12 }}>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        请求（原样）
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
                        {rawLog.request}
                      </pre>
                    </div>
                  ) : null}
                  {rawLog.response ? (
                    <div>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        响应（原样）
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
                        {rawLog.response}
                      </pre>
                    </div>
                  ) : null}
                </>
              ) : (
                <Typography.Text type="secondary">
                  该请求没有原始记录（Gateway 未开启 body 捕获，或记录已过保留期）。
                </Typography.Text>
              )}
            </div>
          </>
        ) : null}
      </Drawer>
    </div>
  );
}
