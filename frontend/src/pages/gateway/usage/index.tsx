import { BarChartOutlined, ReloadOutlined } from '@ant-design/icons';
import { Area } from '@ant-design/plots';
import { Button, Col, Row, Select, Space, Spin, Tabs, Tag } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import {
  type GatewayModelUsage,
  type GatewaySeriesPoint,
  type GatewayUsageHealth,
  getUsage,
  getUsageHealth,
  getUsageModels,
  getUsageSeries,
} from '@/services/axivow/gateway';
import {
  EmptyState,
  formatCount,
  formatDuration,
  PageHeader,
  SectionCard,
  StatCard,
  useGatewayStyles,
} from '../shared';
import { barColor, useUsageStyles } from './styles';

type Usage = {
  requests: number;
  tokens: number;
  ttft_ms: number;
  blocked: number;
};
type RangeKey = '1h' | '24h' | '7d';

const EMPTY_USAGE: Usage = { requests: 0, tokens: 0, ttft_ms: 0, blocked: 0 };

const RANGE_OPTIONS: { label: string; value: RangeKey }[] = [
  { label: '最近 1 小时', value: '1h' },
  { label: '最近 24 小时', value: '24h' },
  { label: '最近 7 天', value: '7d' },
];

const RANGE_HOURS: Record<RangeKey, number> = { '1h': 1, '24h': 24, '7d': 168 };

function UsagePanel(props: {
  usage: Usage;
  series: GatewaySeriesPoint[];
  models: GatewayModelUsage[];
}) {
  const { styles } = useUsageStyles();
  const { styles: gw } = useGatewayStyles();
  const blockRate =
    props.usage.requests > 0
      ? `${((props.usage.blocked / props.usage.requests) * 100).toFixed(2)}%`
      : '—';
  const maxTokens = props.models[0]?.tokens ?? 0;
  const peak = props.series.reduce(
    (max, point) => Math.max(max, point.requests),
    0,
  );

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <div className={gw.statGrid}>
        <StatCard
          label="请求数（24h）"
          value={formatCount(props.usage.requests)}
          foot="最近 24 小时聚合"
        />
        <StatCard
          label="Token 用量（24h）"
          value={formatCount(props.usage.tokens)}
          foot="最近 24 小时聚合"
        />
        <StatCard
          label="平均 TTFT（仅流式）"
          value={formatDuration(props.usage.ttft_ms)}
          foot="仅统计流式请求"
        />
        <StatCard
          label="阻断率（24h）"
          value={blockRate}
          foot={`${formatCount(props.usage.blocked)} 次 / ${formatCount(props.usage.requests)} 请求`}
        />
      </div>

      <Row gutter={[16, 16]}>
        <Col xs={24} xl={12}>
          <SectionCard
            title="请求量"
            description="按小时聚合，仅统计经过网关的请求。"
            extra={<Tag color="blue">全部应用</Tag>}
          >
            {props.series.length === 0 ? (
              <EmptyState
                title="暂无请求数据"
                description="所选时间范围内没有经过网关的请求。"
              />
            ) : (
              <>
                <Area
                  data={props.series}
                  xField="bucket"
                  yField="requests"
                  height={260}
                  axis={{
                    x: {
                      labelFormatter: (v: string) => v.slice(11, 16),
                      labelAutoHide: true,
                      tickCount: 8,
                    },
                    y: { labelFormatter: (v: number) => formatCount(v) },
                  }}
                  style={{
                    fill: 'linear-gradient(-90deg, rgba(22,119,255,0.24) 0%, rgba(22,119,255,0.02) 100%)',
                  }}
                  line={{ style: { stroke: '#1677ff', lineWidth: 2 } }}
                />
                <div className={styles.legend}>
                  <span>
                    <i
                      className={styles.legendDot}
                      style={{ background: '#1677ff' }}
                    />
                    请求数
                  </span>
                  {peak > 0 ? (
                    <span className={styles.legendMuted}>
                      峰值 {formatCount(peak)} / 小时
                    </span>
                  ) : null}
                </div>
              </>
            )}
          </SectionCard>
        </Col>
        <Col xs={24} xl={12}>
          <SectionCard
            title="按模型分布"
            description="Token 用量，按所选时间范围聚合。"
          >
            {props.models.length === 0 ? (
              <EmptyState
                title="暂无模型用量"
                description="所选时间范围内没有按模型聚合的 Token 数据。"
              />
            ) : (
              <div className={styles.bars}>
                {props.models.map((m, index) => {
                  const width =
                    maxTokens > 0
                      ? Math.max(
                          (m.tokens / maxTokens) * 100,
                          m.tokens > 0 ? 2 : 0,
                        )
                      : 0;
                  return (
                    <div key={m.model} className={styles.barRow}>
                      <span className={styles.barName} title={m.model}>
                        {m.model === 'unknown' ? '未知模型' : m.model}
                      </span>
                      <div className={styles.barTrack}>
                        <div
                          className={styles.barFill}
                          style={{
                            width: `${width}%`,
                            background: barColor(index),
                          }}
                        />
                      </div>
                      <span className={styles.barValue}>
                        {formatCount(m.tokens)} tokens ·{' '}
                        {formatCount(m.requests)} 请求
                      </span>
                    </div>
                  );
                })}
              </div>
            )}
          </SectionCard>
        </Col>
      </Row>
    </Space>
  );
}

function formatRate(value?: number): string {
  if (value == null || Number.isNaN(value)) return '—';
  const percent = value <= 1 ? value * 100 : value;
  return `${percent.toFixed(2)}%`;
}

function formatShare(part: number, total: number): string {
  if (!total || part == null || Number.isNaN(part)) return '—';
  return `${((part / total) * 100).toFixed(2)}%`;
}

function HealthPanel(props: { health: GatewayUsageHealth | null }) {
  const { styles } = useUsageStyles();
  const { styles: gw } = useGatewayStyles();
  const health = props.health;

  if (!health || health.requests === 0) {
    return (
      <SectionCard>
        <EmptyState
          title="暂无健康数据"
          description="所选时间范围内没有可用的延迟、覆盖或流水线统计；后端返回空数据时不做估算填充。"
        />
      </SectionCard>
    );
  }

  const coverageRows = [
    {
      label: '已检查（inspected）',
      value: health.coverage.inspected,
      share: formatShare(health.coverage.inspected, health.requests),
    },
    {
      label: '未检查（unchecked）',
      value: health.coverage.unchecked,
      share: formatShare(health.coverage.unchecked, health.requests),
    },
    {
      label: '解析失败事件（parse_failed）',
      value: health.coverage.parse_failed,
      share: '',
    },
    {
      label: '超限跳过事件（skipped_large）',
      value: health.coverage.skipped_large,
      share: '',
    },
  ];
  const pipelineRows = [
    { label: '策略阻断（blocked）', value: health.pipeline.blocked },
    { label: '上游 5xx（errors）', value: health.pipeline.errors },
  ];

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <div className={gw.statGrid}>
        <StatCard
          label="请求成功率"
          value={formatRate(health.success_rate)}
          foot={`2xx/3xx 占比 · ${formatCount(health.requests)} 请求`}
        />
        <StatCard
          label="P50 延迟"
          value={formatDuration(health.p50_ms)}
          foot="基于 trace spans 推导"
        />
        <StatCard
          label="P95 延迟"
          value={formatDuration(health.p95_ms)}
          foot="基于 trace spans 推导"
        />
        <StatCard
          label="P99 延迟"
          value={formatDuration(health.p99_ms)}
          foot="基于 trace spans 推导"
        />
      </div>

      <SectionCard
        title="延迟分解"
        description="检测、上游首包与流式生成的平均耗时。"
      >
        <Row gutter={[16, 16]}>
          <Col xs={24} md={8}>
            <StatCard
              label="检测平均耗时（inspect）"
              value={formatDuration(health.latency.inspect_avg_ms)}
              foot="inspect span 平均"
            />
          </Col>
          <Col xs={24} md={8}>
            <StatCard
              label="上游平均耗时（upstream）"
              value={formatDuration(health.latency.upstream_avg_ms)}
              foot="upstream span 平均"
            />
          </Col>
          <Col xs={24} md={8}>
            <StatCard
              label="流式生成平均耗时（stream）"
              value={formatDuration(health.latency.stream_avg_ms)}
              foot="stream span 平均"
            />
          </Col>
        </Row>
        <div className={styles.note}>
          延迟分位与耗时分解基于 trace spans 推导，非精确分解；缺少对应 span
          的请求不计入该项平均值。
        </div>
      </SectionCard>

      <SectionCard
        title="检测覆盖"
        description="已检查、未检查与未检查原因分开计数；未检查不等于安全。"
        extra={<Tag color="orange">以是否包含 inspect span 推导</Tag>}
      >
        {coverageRows.map((row) => (
          <div key={row.label} className={styles.healthRow}>
            <span className={styles.healthLabel}>{row.label}</span>
            <span className={styles.healthValue}>
              {formatCount(row.value)}
              <span className={styles.muted}>{row.share}</span>
            </span>
          </div>
        ))}
        <div className={styles.note}>
          覆盖统计以 trace 是否包含 inspect span
          推导；parse_failed / skipped_large 来自网关审计事件计数，与 trace
          覆盖口径不同，不能直接相加。
        </div>
      </SectionCard>

      <SectionCard title="流水线" description="策略阻断与上游错误计数。">
        {pipelineRows.map((row) => (
          <div key={row.label} className={styles.healthRow}>
            <span className={styles.healthLabel}>{row.label}</span>
            <span className={styles.healthValue}>
              {formatCount(row.value)}
            </span>
          </div>
        ))}
        <div className={styles.note}>
          blocked 为状态为 blocked 的请求数；errors
          为上游 5xx 响应数，口径以后端统计为准。
        </div>
      </SectionCard>

      <SectionCard title="成本与风险评分" description="暂无可信数据源。">
        <EmptyState
          title="暂无成本与风险评分数据"
          description="后端未提供成本或风险评分数据源；这里不做估算、推断或示例填充。"
        />
      </SectionCard>
    </Space>
  );
}

export default function GatewayUsagePage() {
  const { styles: gw } = useGatewayStyles();
  const { styles } = useUsageStyles();
  const [range, setRange] = useState<RangeKey>('24h');
  const [reload, setReload] = useState(0);
  const [loaded, setLoaded] = useState(false);
  const [loading, setLoading] = useState(true);
  const [usage, setUsage] = useState<Usage>(EMPTY_USAGE);
  const [series, setSeries] = useState<GatewaySeriesPoint[]>([]);
  const [models, setModels] = useState<GatewayModelUsage[]>([]);
  const [health, setHealth] = useState<GatewayUsageHealth | null>(null);

  const from = useMemo(
    () => new Date(Date.now() - RANGE_HOURS[range] * 3_600_000).toISOString(),
    [range],
  );

  useEffect(() => {
    let alive = true;
    setLoading(true);
    Promise.allSettled([
      getUsage(),
      getUsageSeries({ from }),
      getUsageModels({ from }),
      getUsageHealth({ from }),
    ])
      .then(([u, s, m, h]) => {
        if (!alive) return;
        setUsage(
          u.status === 'fulfilled'
            ? {
                requests: u.value.requests ?? 0,
                tokens: u.value.tokens ?? 0,
                ttft_ms: u.value.ttft_ms ?? 0,
                blocked: u.value.blocked ?? 0,
              }
            : EMPTY_USAGE,
        );
        setSeries(
          s.status === 'fulfilled'
            ? [...(s.value.items ?? [])].sort((a, b) =>
                a.bucket.localeCompare(b.bucket),
              )
            : [],
        );
        setModels(
          m.status === 'fulfilled'
            ? [...(m.value.items ?? [])].sort((a, b) => b.tokens - a.tokens)
            : [],
        );
        setHealth(h.status === 'fulfilled' ? h.value : null);
      })
      .finally(() => {
        if (!alive) return;
        setLoading(false);
        setLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, [from, reload]);

  const notConnected =
    usage.requests === 0 &&
    series.length === 0 &&
    (health?.requests ?? 0) === 0;

  return (
    <div className={gw.page}>
      <PageHeader
        title="用量与健康"
        description="请求量、Token 与延迟，以及延迟分解、检测覆盖和流水线健康。"
        actions={
          <Space>
            <Select<RangeKey>
              value={range}
              onChange={(value) => setRange(value)}
              options={RANGE_OPTIONS}
              style={{ width: 140 }}
            />
            <Button
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={() => setReload((n) => n + 1)}
            >
              刷新
            </Button>
          </Space>
        }
      />

      {!loaded ? (
        <SectionCard>
          <div className={styles.loading}>
            <Spin />
          </div>
        </SectionCard>
      ) : notConnected ? (
        <SectionCard>
          <EmptyState
            title="Gateway 未接入，暂无数据"
            description="没有请求经过网关，因此没有用量、覆盖或流水线数据。"
            icon={<BarChartOutlined />}
          />
        </SectionCard>
      ) : (
        <Tabs
          size="small"
          items={[
            {
              key: 'usage',
              label: '用量',
              children: (
                <UsagePanel usage={usage} series={series} models={models} />
              ),
            },
            {
              key: 'health',
              label: '健康与覆盖',
              children: <HealthPanel health={health} />,
            },
          ]}
        />
      )}
    </div>
  );
}
