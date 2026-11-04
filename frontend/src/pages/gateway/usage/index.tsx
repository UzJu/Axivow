import { BarChartOutlined, ReloadOutlined } from '@ant-design/icons';
import { Area } from '@ant-design/plots';
import { Button, Col, Row, Select, Space, Spin, Tabs, Tag } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import {
  type GatewayModelUsage,
  type GatewaySeriesPoint,
  getUsage,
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

function HealthPanel(props: { usage: Usage }) {
  const { styles } = useUsageStyles();
  const coverageRows: { label: string; reason: string }[] = [
    { label: '请求检测覆盖', reason: '后端未提供请求检测覆盖统计接口' },
    { label: '响应检测覆盖', reason: '后端未提供响应检测覆盖统计接口' },
    {
      label: '未检查项（多模态 / 超限 / WebSocket / 解析失败）',
      reason: '网关未上报未检查原因明细',
    },
    { label: '策略版本', reason: '后端未提供策略版本与加载状态' },
    { label: '配置新鲜度', reason: '后端未提供配置同步时间' },
  ];

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <SectionCard
        title="延迟"
        description="平均 TTFT 来自网关的 24 小时聚合；分位延迟尚未采集。"
      >
        <Row gutter={[16, 16]}>
          <Col xs={24} md={8}>
            <StatCard
              label="平均 TTFT（仅流式）"
              value={formatDuration(props.usage.ttft_ms)}
              foot="最近 24 小时聚合"
            />
          </Col>
          <Col xs={12} md={8}>
            <StatCard
              label="P50 延迟"
              value="—"
              foot={
                <>
                  <Tag>未采集</Tag>后端未提供延迟分位接口
                </>
              }
            />
          </Col>
          <Col xs={12} md={8}>
            <StatCard
              label="P95 / P99 延迟"
              value="—"
              foot={
                <>
                  <Tag>未采集</Tag>后端未提供延迟分位接口
                </>
              }
            />
          </Col>
        </Row>
        <div className={styles.note}>
          P50 / P95 延迟分解未采集：当前接口只返回平均
          TTFT，未区分网关开销、上游首包与流式生成。
        </div>
      </SectionCard>

      <SectionCard
        title="检测覆盖"
        description="已检查、跳过与未检查必须分开计数；后端尚未提供覆盖接口，以下指标均未采集。"
        extra={<Tag color="orange">未检查不等于安全</Tag>}
      >
        {coverageRows.map((row) => (
          <div key={row.label} className={styles.healthRow}>
            <span className={styles.healthLabel}>{row.label}</span>
            <span className={styles.healthValue}>
              <span className={styles.muted}>{row.reason}</span>
              <Tag>未采集</Tag>
            </span>
          </div>
        ))}
      </SectionCard>

      <SectionCard title="流水线健康" description="审计、检测与配置同步。">
        <EmptyState
          title="未提供健康检查接口"
          description="后端尚未暴露审计队列、检测超时、熔断与配置同步状态接口，因此不展示健康曲线。"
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
    ])
      .then(([u, s, m]) => {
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

  const notConnected = usage.requests === 0 && series.length === 0;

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
              children: <HealthPanel usage={usage} />,
            },
          ]}
        />
      )}
    </div>
  );
}
