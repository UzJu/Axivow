import { BarChartOutlined } from '@ant-design/icons';
import { Column, Line, Pie } from '@ant-design/plots';
import { useIntl } from '@umijs/max';
import type { TableColumnsType } from 'antd';
import { Col, Row, Space, Table, Tag, Typography, theme } from 'antd';
import { useMemo } from 'react';
import type {
  GatewayModelUsage,
  GatewaySeriesPoint,
} from '@/services/axivow/gateway';
import { useThemeMode } from '@/theme';
import { EmptyState, formatCount, SectionCard } from '../shared';
import {
  axisLabel,
  buildRequestsUrl,
  buildTrend,
  clampBucket,
  formatShare,
  type RangeKey,
  rangeLabel,
  type TrendPoint,
  type UsageTotals,
} from './helpers';
import { MetricCard } from './metric-card';
import { useUsageStyles } from './styles';

type ChartClickEvent = {
  data?: { data?: TrendPoint };
};

type ChartLike = {
  on: (event: string, handler: (event: ChartClickEvent) => void) => void;
};

export function UsagePanel(props: {
  usage: UsageTotals;
  series: GatewaySeriesPoint[];
  models: GatewayModelUsage[];
  range: RangeKey;
  appId: string;
  model: string;
  keyId: string;
  provider: string;
  from: Date;
  to: Date;
  onNavigate: (url: string) => void;
}) {
  const intl = useIntl();
  const { styles } = useUsageStyles();
  const { token } = theme.useToken();
  const { mode } = useThemeMode();
  const chartTheme =
    mode === 'dark'
      ? ({ type: 'classicDark' } as const)
      : ({ type: 'classic' } as const);

  const withDate = props.range === '7d';
  const points = useMemo(
    () => buildTrend(props.from, props.to, props.series, withDate),
    [props.from, props.to, props.series, withDate],
  );
  const peakPoint = points.reduce<TrendPoint | null>(
    (best, point) => (!best || point.requests > best.requests ? point : best),
    null,
  );
  const totalTokens = props.models.reduce((sum, item) => sum + item.tokens, 0);
  const range = rangeLabel(props.range);
  const scopeFilters = [
    props.appId,
    props.model,
    props.keyId
      ? intl.formatMessage(
          {
            id: 'pages.gateway.usage.filterKey',
            defaultMessage: 'Key {value}',
          },
          { value: props.keyId },
        )
      : '',
    props.provider
      ? intl.formatMessage(
          {
            id: 'pages.gateway.usage.filterProvider',
            defaultMessage: '上游 {value}',
          },
          { value: props.provider },
        )
      : '',
  ].filter((value): value is string => Boolean(value));
  const scopeText =
    scopeFilters.join(' · ') ||
    intl.formatMessage({
      id: 'pages.gateway.usage.allScopes',
      defaultMessage: '全部应用、模型、Key 与上游',
    });
  const chartColors = [
    token.colorPrimary,
    token.purple,
    token.cyan,
    token.gold,
    token.magenta,
    token.green,
  ];
  const unknownModel = intl.formatMessage({
    id: 'pages.gateway.usage.unknownModel',
    defaultMessage: '未知模型',
  });
  const modelPie = props.models
    .filter((item) => item.tokens > 0)
    .map((item) => ({
      type:
        item.model === 'unknown' ? unknownModel : item.model || unknownModel,
      value: item.tokens,
    }));

  const openBucket = (point: TrendPoint) => {
    const { from, to } = clampBucket(point.bucket, props.from, props.to);
    props.onNavigate(buildRequestsUrl({ from, to }));
  };

  const columns: TableColumnsType<GatewayModelUsage> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.usage.modelTable.model',
        defaultMessage: '模型',
      }),
      dataIndex: 'model',
      width: 150,
      ellipsis: true,
      render: (value?: string) => (
        <span className={styles.mono} title={value}>
          {value === 'unknown'
            ? intl.formatMessage({
                id: 'pages.gateway.usage.unknownModel',
                defaultMessage: '未知模型',
              })
            : value || '—'}
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.usage.modelTable.requests',
        defaultMessage: '请求数',
      }),
      dataIndex: 'requests',
      width: 76,
      align: 'right',
      sorter: (a, b) => a.requests - b.requests,
      render: (value: number) => formatCount(value),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.usage.modelTable.tokens',
        defaultMessage: 'Token 用量',
      }),
      dataIndex: 'tokens',
      width: 100,
      align: 'right',
      defaultSortOrder: 'descend',
      sorter: (a, b) => a.tokens - b.tokens,
      render: (value: number, row) => (
        <div>
          <div>{formatCount(value)}</div>
          <div className={styles.muted}>
            {formatShare(row.tokens, totalTokens)}
          </div>
        </div>
      ),
    },
  ];

  return (
    <Row gutter={[16, 16]}>
      <Col xs={24} md={12}>
        <MetricCard
          title={intl.formatMessage(
            {
              id: 'pages.gateway.usage.requestsLabel',
              defaultMessage: '请求数（{range}）',
            },
            { range },
          )}
          value={props.usage.requests}
          foot={intl.formatMessage(
            {
              id: 'pages.gateway.usage.requestsFoot',
              defaultMessage: '{scope} · 按经过网关的 trace 聚合',
            },
            {
              scope: scopeText,
            },
          )}
        />
      </Col>
      <Col xs={24} md={12}>
        <MetricCard
          title={intl.formatMessage(
            {
              id: 'pages.gateway.usage.tokensLabel',
              defaultMessage: 'Token 用量（{range}）',
            },
            { range },
          )}
          value={props.usage.tokens}
          foot={intl.formatMessage(
            {
              id: 'pages.gateway.usage.tokensSplitFoot',
              defaultMessage:
                '输入 {input} · 输出 {output} · 上游未回传用量时不计入',
            },
            {
              input: formatCount(props.usage.input_tokens),
              output: formatCount(props.usage.output_tokens),
            },
          )}
        />
      </Col>

      <Col xs={24} xl={14}>
        <SectionCard
          title={intl.formatMessage({
            id: 'pages.gateway.usage.trendTitle',
            defaultMessage: '请求趋势',
          })}
          description={intl.formatMessage({
            id: 'pages.gateway.usage.trendDescription',
            defaultMessage:
              '按小时聚合，仅统计经过网关的请求；横轴按本地时区显示，无 trace 的时间桶记为 0。',
          })}
          extra={
            <Space size={4} wrap>
              {scopeFilters.length > 0 ? (
                scopeFilters.map((value) => <Tag key={value}>{value}</Tag>)
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.gateway.usage.allScopes',
                    defaultMessage: '全部应用、模型、Key 与上游',
                  })}
                </Tag>
              )}
            </Space>
          }
        >
          {points.length === 0 ? (
            <EmptyState
              title={intl.formatMessage({
                id: 'pages.gateway.usage.noRequestsTitle',
                defaultMessage: '暂无请求数据',
              })}
              description={intl.formatMessage({
                id: 'pages.gateway.usage.noRequestsDescription',
                defaultMessage: '所选时间范围内没有经过网关的请求。',
              })}
              icon={<BarChartOutlined />}
            />
          ) : (
            <>
              <Column
                data={points}
                xField="bucket"
                yField="requests"
                height={280}
                theme={chartTheme}
                axis={{
                  x: {
                    labelFormatter: (value: string) =>
                      axisLabel(value, withDate),
                    labelAutoHide: true,
                    labelAutoRotate: false,
                    tickCount: 8,
                    labelFill: token.colorTextTertiary,
                    lineStroke: token.colorBorderSecondary,
                    tickStroke: token.colorBorderSecondary,
                  },
                  y: {
                    labelFormatter: (value: number) => formatCount(value),
                    labelFill: token.colorTextTertiary,
                    gridStroke: token.colorBorderSecondary,
                    lineStroke: token.colorBorderSecondary,
                    tickStroke: token.colorBorderSecondary,
                  },
                }}
                style={{
                  fill: token.colorPrimary,
                  radiusTopLeft: 2,
                  radiusTopRight: 2,
                }}
                tooltip={{
                  title: 'intervalLabel',
                  items: [
                    {
                      field: 'requests',
                      name: intl.formatMessage({
                        id: 'pages.gateway.usage.trend.requests',
                        defaultMessage: '请求数（次）',
                      }),
                    },
                    {
                      field: 'blocked',
                      name: intl.formatMessage({
                        id: 'pages.gateway.usage.trend.blocked',
                        defaultMessage: '策略阻断（次）',
                      }),
                    },
                    {
                      field: 'tokens',
                      name: intl.formatMessage({
                        id: 'pages.gateway.usage.trend.tokens',
                        defaultMessage: 'Token 用量',
                      }),
                    },
                  ],
                }}
                onReady={(ready) => {
                  const chart = ready.chart as unknown as ChartLike;
                  chart.on('element:click', (event) => {
                    const point = event?.data?.data;
                    if (point?.bucket) openBucket(point);
                  });
                }}
              />
              <div className={styles.subChartTitle}>
                {intl.formatMessage({
                  id: 'pages.gateway.usage.tokenTrendTitle',
                  defaultMessage: 'Token 趋势',
                })}
              </div>
              <Line
                data={points}
                xField="bucket"
                yField="tokens"
                height={130}
                theme={chartTheme}
                axis={{
                  x: {
                    labelFormatter: (value: string) =>
                      axisLabel(value, withDate),
                    labelAutoHide: true,
                    labelAutoRotate: false,
                    tickCount: 8,
                    labelFill: token.colorTextTertiary,
                    lineStroke: token.colorBorderSecondary,
                    tickStroke: token.colorBorderSecondary,
                  },
                  y: {
                    labelFormatter: (value: number) => formatCount(value),
                    labelFill: token.colorTextTertiary,
                    gridStroke: token.colorBorderSecondary,
                    lineStroke: token.colorBorderSecondary,
                    tickStroke: token.colorBorderSecondary,
                  },
                }}
                style={{ stroke: token.purple, lineWidth: 2 }}
                tooltip={{
                  title: 'intervalLabel',
                  items: [
                    {
                      field: 'tokens',
                      name: intl.formatMessage({
                        id: 'pages.gateway.usage.trend.tokens',
                        defaultMessage: 'Token 用量',
                      }),
                    },
                  ],
                }}
              />
              <div className={styles.chartFoot}>
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.gateway.usage.trendClickHint',
                    defaultMessage:
                      '点击时间桶查看该时段的请求记录；趋势来自 trace 聚合，请求记录来自审计事件，条目可能不同。',
                  })}
                </Typography.Text>
                {peakPoint && peakPoint.requests > 0 ? (
                  <Typography.Text type="secondary">
                    {intl.formatMessage(
                      {
                        id: 'pages.gateway.usage.peakWithTime',
                        defaultMessage: '峰值 {peak} 次 / 小时 · {interval}',
                      },
                      {
                        peak: formatCount(peakPoint.requests),
                        interval: peakPoint.intervalLabel,
                      },
                    )}
                  </Typography.Text>
                ) : null}
              </div>
            </>
          )}
        </SectionCard>
      </Col>

      <Col xs={24} xl={10}>
        <SectionCard
          title={intl.formatMessage({
            id: 'pages.gateway.usage.byModelTitle',
            defaultMessage: '按模型分布',
          })}
          description={intl.formatMessage({
            id: 'pages.gateway.usage.byModelDescription',
            defaultMessage:
              'Token 用量按所选时间范围聚合；点击模型行按模型名搜索请求记录。',
          })}
          extra={
            <Tag>
              {props.model ||
                intl.formatMessage({
                  id: 'pages.gateway.usage.allModels',
                  defaultMessage: '全部模型',
                })}
            </Tag>
          }
        >
          {modelPie.length > 0 ? (
            <div className={styles.pieBlock}>
              <Pie
                data={modelPie}
                angleField="value"
                colorField="type"
                innerRadius={0.62}
                height={170}
                theme={chartTheme}
                scale={{ color: { range: chartColors } }}
                label={false}
                legend={{ color: { position: 'bottom', title: false } }}
                tooltip={{
                  items: [
                    {
                      field: 'value',
                      name: intl.formatMessage({
                        id: 'pages.gateway.usage.trend.tokens',
                        defaultMessage: 'Token 用量',
                      }),
                    },
                  ],
                }}
              />
            </div>
          ) : null}
          <Table<GatewayModelUsage>
            rowKey="model"
            size="small"
            className={styles.modelTable}
            columns={columns}
            dataSource={props.models}
            pagination={false}
            style={{ marginTop: modelPie.length > 0 ? 8 : 0 }}
            locale={{
              emptyText: (
                <EmptyState
                  title={intl.formatMessage({
                    id: 'pages.gateway.usage.noModelUsageTitle',
                    defaultMessage: '暂无模型用量',
                  })}
                  description={intl.formatMessage({
                    id: 'pages.gateway.usage.noModelUsageDescription',
                    defaultMessage:
                      '所选时间范围内没有按模型聚合的 Token 数据。',
                  })}
                />
              ),
            }}
            onRow={(row) =>
              row.model && row.model !== 'unknown'
                ? {
                    style: { cursor: 'pointer' },
                    onClick: () =>
                      props.onNavigate(
                        buildRequestsUrl({
                          from: props.from.toISOString(),
                          to: props.to.toISOString(),
                          q: row.model,
                        }),
                      ),
                  }
                : {}
            }
          />
          <Typography.Text
            type="secondary"
            style={{ display: 'block', marginTop: 4, fontSize: 12 }}
          >
            {intl.formatMessage({
              id: 'pages.gateway.usage.modelTable.limitHint',
              defaultMessage: '仅显示 Token 用量前 12 的模型。',
            })}
          </Typography.Text>
        </SectionCard>
      </Col>
    </Row>
  );
}
