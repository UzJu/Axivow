import { Bar, Pie } from '@ant-design/plots';
import { useIntl } from '@umijs/max';
import type { TableColumnsType } from 'antd';
import {
  Col,
  Descriptions,
  Row,
  Space,
  Table,
  Tag,
  Typography,
  theme,
} from 'antd';
import { useMemo } from 'react';
import type {
  GatewayPolicyStatus,
  GatewaySeriesPoint,
  GatewayUsageHealth,
} from '@/services/axivow/gateway';
import { useThemeMode } from '@/theme';
import {
  EmptyState,
  formatCount,
  formatDuration,
  SectionCard,
} from '../shared';
import {
  buildRequestsUrl,
  formatDateTime,
  formatInterval,
  formatRate,
  formatShare,
  HOUR_MS,
  latestTrafficBucket,
  type UsageTotals,
} from './helpers';
import { MetricCard } from './metric-card';
import { useUsageStyles } from './styles';

type CoverageRow = {
  key: string;
  item: string;
  count: number;
  share: string;
  basis: string;
};

export function HealthPanel(props: {
  health: GatewayUsageHealth | null;
  usage: UsageTotals;
  series: GatewaySeriesPoint[];
  policy: GatewayPolicyStatus | null;
  policyError?: string;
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
  const health = props.health;
  const requests = health?.requests ?? 0;
  const hasRequests = requests > 0;
  const errors = health?.pipeline.errors ?? 0;
  const blocked = health?.pipeline.blocked ?? 0;
  const heartbeat = health?.heartbeat ?? null;
  const ttft = health?.ttft_ms ?? props.usage.ttft_ms;
  const ttftSamples = health?.ttft_samples ?? props.usage.ttft_samples;
  const lastTraffic = useMemo(
    () => latestTrafficBucket(props.series),
    [props.series],
  );
  const windowFrom = props.from.toISOString();
  const windowTo = props.to.toISOString();

  const httpErrorLabel = intl.formatMessage({
    id: 'pages.gateway.usage.chart.httpError',
    defaultMessage: 'HTTP 错误',
  });
  const blockLabel = intl.formatMessage({
    id: 'pages.gateway.usage.chart.blocks',
    defaultMessage: '策略阻断',
  });
  const otherLabel = intl.formatMessage({
    id: 'pages.gateway.usage.chart.other',
    defaultMessage: '其他（成功或 4xx）',
  });
  const otherResults = Math.max(requests - errors - blocked, 0);
  const resultPie = [
    { type: httpErrorLabel, value: errors },
    { type: blockLabel, value: blocked },
    { type: otherLabel, value: otherResults },
  ].filter((item) => item.value > 0);
  const hitChartLabel = intl.formatMessage({
    id: 'pages.gateway.usage.chart.hit',
    defaultMessage: '检测命中',
  });
  const noHitChartLabel = intl.formatMessage({
    id: 'pages.gateway.usage.chart.noHit',
    defaultMessage: '未命中',
  });
  const uncheckedChartLabel = intl.formatMessage({
    id: 'pages.gateway.usage.chart.unchecked',
    defaultMessage: '未检测',
  });
  const coveragePie = [
    {
      type: hitChartLabel,
      value: health?.coverage.hit ?? 0,
    },
    { type: noHitChartLabel, value: health?.coverage.no_hit ?? 0 },
    { type: uncheckedChartLabel, value: health?.coverage.unchecked ?? 0 },
  ].filter((item) => item.value > 0);
  const spanData = [
    {
      name: intl.formatMessage({
        id: 'pages.gateway.usage.chart.inspectSpan',
        defaultMessage: '检测（inspect）',
      }),
      value: health?.latency.inspect_avg_ms ?? 0,
    },
    {
      name: intl.formatMessage({
        id: 'pages.gateway.usage.chart.upstreamSpan',
        defaultMessage: '上游（upstream）',
      }),
      value: health?.latency.upstream_avg_ms ?? 0,
    },
    {
      name: intl.formatMessage({
        id: 'pages.gateway.usage.chart.streamSpan',
        defaultMessage: '流式（stream）',
      }),
      value: health?.latency.stream_avg_ms ?? 0,
    },
  ].filter((item) => item.value > 0);

  const coverageRows: CoverageRow[] = [
    {
      key: 'inspected',
      item: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.inspected',
        defaultMessage: '已检测（含 inspect span）',
      }),
      count: health?.coverage.inspected ?? 0,
      share: formatShare(health?.coverage.inspected ?? 0, requests),
      basis: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.traceBasis',
        defaultMessage: 'trace 口径',
      }),
    },
    {
      key: 'hit',
      item: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.hit',
        defaultMessage: '检测命中（findings 非空）',
      }),
      count: health?.coverage.hit ?? 0,
      share: formatShare(health?.coverage.hit ?? 0, requests),
      basis: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.traceBasis',
        defaultMessage: 'trace 口径',
      }),
    },
    {
      key: 'no_hit',
      item: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.noHit',
        defaultMessage: '检测未命中',
      }),
      count: health?.coverage.no_hit ?? 0,
      share: formatShare(health?.coverage.no_hit ?? 0, requests),
      basis: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.traceBasis',
        defaultMessage: 'trace 口径',
      }),
    },
    {
      key: 'unchecked',
      item: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.unchecked',
        defaultMessage: '未检测（覆盖缺失）',
      }),
      count: health?.coverage.unchecked ?? 0,
      share: formatShare(health?.coverage.unchecked ?? 0, requests),
      basis: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.traceBasis',
        defaultMessage: 'trace 口径',
      }),
    },
    {
      key: 'parse_failed',
      item: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.parseFailed',
        defaultMessage: '解析失败事件',
      }),
      count: health?.coverage.parse_failed ?? 0,
      share: '—',
      basis: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.auditBasis',
        defaultMessage: '审计事件口径',
      }),
    },
    {
      key: 'skipped_large',
      item: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.skippedLarge',
        defaultMessage: '超限跳过事件',
      }),
      count: health?.coverage.skipped_large ?? 0,
      share: '—',
      basis: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.auditBasis',
        defaultMessage: '审计事件口径',
      }),
    },
  ];

  const coverageColumns: TableColumnsType<CoverageRow> = [
    {
      title: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.item',
        defaultMessage: '项',
      }),
      dataIndex: 'item',
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.count',
        defaultMessage: '数量',
      }),
      dataIndex: 'count',
      width: 90,
      align: 'right',
      render: (value: number) => formatCount(value),
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.share',
        defaultMessage: '占请求数',
      }),
      dataIndex: 'share',
      width: 96,
      align: 'right',
    },
    {
      title: intl.formatMessage({
        id: 'pages.gateway.usage.coverage.basis',
        defaultMessage: '口径',
      }),
      dataIndex: 'basis',
      width: 112,
    },
  ];

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <SectionCard
        title={intl.formatMessage({
          id: 'pages.gateway.usage.requestResultsTitle',
          defaultMessage: '请求结果',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.usage.requestResultsDescription',
          defaultMessage:
            '按所选时间范围内的 trace 统计；HTTP 错误与安全决策分开计数，比例使用同一请求总数。',
        })}
      >
        {!hasRequests ? (
          <EmptyState
            title={intl.formatMessage({
              id: 'pages.gateway.usage.noRequestResultsTitle',
              defaultMessage: '暂无请求结果数据',
            })}
            description={intl.formatMessage({
              id: 'pages.gateway.usage.noRequestResultsDescription',
              defaultMessage:
                '所选时间范围内没有可统计的 trace；接口返回空数据时不做估算填充。',
            })}
          />
        ) : (
          <Row gutter={[16, 16]} align="middle">
            <Col xs={24} xl={16}>
              <Row gutter={[16, 16]}>
                <Col xs={24} sm={12}>
                  <MetricCard
                    title={intl.formatMessage({
                      id: 'pages.gateway.usage.totalRequests',
                      defaultMessage: '请求总数',
                    })}
                    value={formatCount(requests)}
                    foot={intl.formatMessage({
                      id: 'pages.gateway.usage.totalRequestsFoot',
                      defaultMessage: '全部应用 · 同一时间范围',
                    })}
                  />
                </Col>
                <Col xs={24} sm={12}>
                  <MetricCard
                    title={intl.formatMessage({
                      id: 'pages.gateway.usage.successResponse',
                      defaultMessage: '成功响应（2xx/3xx）',
                    })}
                    value={formatRate(health?.success_rate)}
                    foot={intl.formatMessage(
                      {
                        id: 'pages.gateway.usage.successResponseFoot',
                        defaultMessage: '基于 {requests} 条 trace',
                      },
                      { requests: formatCount(requests) },
                    )}
                  />
                </Col>
                <Col xs={24} sm={12}>
                  <MetricCard
                    title={intl.formatMessage({
                      id: 'pages.gateway.usage.httpErrors',
                      defaultMessage: 'HTTP 错误（5xx）',
                    })}
                    value={formatCount(errors)}
                    foot={
                      <Space size={8} wrap>
                        <span>
                          {intl.formatMessage(
                            {
                              id: 'pages.gateway.usage.resultShare',
                              defaultMessage:
                                '{share} · {count} 次 / {requests} 条请求',
                            },
                            {
                              share: formatShare(errors, requests),
                              count: formatCount(errors),
                              requests: formatCount(requests),
                            },
                          )}
                        </span>
                        {errors > 0 ? (
                          <Typography.Link
                            onClick={() =>
                              props.onNavigate(
                                buildRequestsUrl({
                                  from: windowFrom,
                                  to: windowTo,
                                  status: '5xx',
                                }),
                              )
                            }
                          >
                            {intl.formatMessage({
                              id: 'pages.gateway.usage.viewErrorRequests',
                              defaultMessage: '查看错误请求',
                            })}
                          </Typography.Link>
                        ) : null}
                      </Space>
                    }
                  />
                </Col>
                <Col xs={24} sm={12}>
                  <MetricCard
                    title={intl.formatMessage({
                      id: 'pages.gateway.usage.blocks',
                      defaultMessage: '策略阻断',
                    })}
                    value={formatCount(blocked)}
                    foot={
                      <Space size={8} wrap>
                        <span>
                          {intl.formatMessage(
                            {
                              id: 'pages.gateway.usage.resultShare',
                              defaultMessage:
                                '{share} · {count} 次 / {requests} 条请求',
                            },
                            {
                              share: formatShare(blocked, requests),
                              count: formatCount(blocked),
                              requests: formatCount(requests),
                            },
                          )}
                        </span>
                        {blocked > 0 ? (
                          <Typography.Link
                            onClick={() =>
                              props.onNavigate(
                                buildRequestsUrl({
                                  from: windowFrom,
                                  to: windowTo,
                                  decision: 'block',
                                }),
                              )
                            }
                          >
                            {intl.formatMessage({
                              id: 'pages.gateway.usage.viewBlockedRequests',
                              defaultMessage: '查看阻断请求',
                            })}
                          </Typography.Link>
                        ) : null}
                      </Space>
                    }
                  />
                </Col>
              </Row>
            </Col>
            <Col xs={24} xl={8}>
              <div className={styles.chartBlock}>
                <div className={styles.subChartTitle}>
                  {intl.formatMessage({
                    id: 'pages.gateway.usage.resultBreakdownTitle',
                    defaultMessage: '结果构成',
                  })}
                </div>
                <Pie
                  data={resultPie}
                  angleField="value"
                  colorField="type"
                  innerRadius={0.62}
                  height={190}
                  theme={chartTheme}
                  scale={{
                    color: {
                      domain: [httpErrorLabel, blockLabel, otherLabel],
                      range: [
                        token.colorError,
                        token.colorWarning,
                        token.colorPrimary,
                      ],
                    },
                  }}
                  label={false}
                  legend={{ color: { position: 'bottom', title: false } }}
                  tooltip={{
                    items: [
                      {
                        field: 'value',
                        name: intl.formatMessage({
                          id: 'pages.gateway.usage.trend.requests',
                          defaultMessage: '请求数（次）',
                        }),
                      },
                    ],
                  }}
                />
              </div>
            </Col>
          </Row>
        )}
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.gateway.usage.latencyTitle',
          defaultMessage: '延迟',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.usage.latencyDescription',
          defaultMessage:
            '总延迟分位与流式 TTFT 分开统计；分位与分解来自 trace，非精确分解。',
        })}
      >
        <Row gutter={[16, 16]}>
          <Col xs={24} sm={12} xl={6}>
            <MetricCard
              title={intl.formatMessage({
                id: 'pages.gateway.usage.p50',
                defaultMessage: 'P50 延迟',
              })}
              value={formatDuration(health?.p50_ms)}
              foot={intl.formatMessage({
                id: 'pages.gateway.usage.percentileFoot',
                defaultMessage: '基于 trace latency_ms 推导',
              })}
            />
          </Col>
          <Col xs={24} sm={12} xl={6}>
            <MetricCard
              title={intl.formatMessage({
                id: 'pages.gateway.usage.p95',
                defaultMessage: 'P95 延迟',
              })}
              value={formatDuration(health?.p95_ms)}
              foot={intl.formatMessage({
                id: 'pages.gateway.usage.percentileFoot',
                defaultMessage: '基于 trace latency_ms 推导',
              })}
            />
          </Col>
          <Col xs={24} sm={12} xl={6}>
            <MetricCard
              title={intl.formatMessage({
                id: 'pages.gateway.usage.p99',
                defaultMessage: 'P99 延迟',
              })}
              value={formatDuration(health?.p99_ms)}
              foot={intl.formatMessage({
                id: 'pages.gateway.usage.percentileFoot',
                defaultMessage: '基于 trace latency_ms 推导',
              })}
            />
          </Col>
          <Col xs={24} sm={12} xl={6}>
            <MetricCard
              title={intl.formatMessage({
                id: 'pages.gateway.usage.ttft',
                defaultMessage: '平均 TTFT（流式）',
              })}
              value={
                ttft > 0
                  ? formatDuration(ttft)
                  : intl.formatMessage({
                      id: 'pages.gateway.usage.ttftNoSamples',
                      defaultMessage: '无有效样本',
                    })
              }
              foot={
                ttft > 0
                  ? intl.formatMessage(
                      {
                        id: 'pages.gateway.usage.ttftSamplesFoot',
                        defaultMessage: '{samples} 个有效流式样本',
                      },
                      { samples: formatCount(ttftSamples) },
                    )
                  : intl.formatMessage({
                      id: 'pages.gateway.usage.ttftNoSamplesFoot',
                      defaultMessage:
                        '所选时间范围内没有 ttft_ms > 0 的流式请求',
                    })
              }
            />
          </Col>
        </Row>

        <div className={styles.subSectionTitle}>
          {intl.formatMessage({
            id: 'pages.gateway.usage.latencyBreakdown',
            defaultMessage: '延迟分解',
          })}
        </div>
        <Row gutter={[16, 16]}>
          <Col xs={24} md={8}>
            <MetricCard
              title={intl.formatMessage({
                id: 'pages.gateway.usage.inspectAvg',
                defaultMessage: '检测平均耗时（inspect）',
              })}
              value={formatDuration(health?.latency.inspect_avg_ms)}
              foot={intl.formatMessage({
                id: 'pages.gateway.usage.spanAvgFoot',
                defaultMessage: 'span 平均 · 缺少该 span 的请求不计入',
              })}
            />
          </Col>
          <Col xs={24} md={8}>
            <MetricCard
              title={intl.formatMessage({
                id: 'pages.gateway.usage.upstreamAvg',
                defaultMessage: '上游平均耗时（upstream）',
              })}
              value={formatDuration(health?.latency.upstream_avg_ms)}
              foot={intl.formatMessage({
                id: 'pages.gateway.usage.spanAvgFoot',
                defaultMessage: 'span 平均 · 缺少该 span 的请求不计入',
              })}
            />
          </Col>
          <Col xs={24} md={8}>
            <MetricCard
              title={intl.formatMessage({
                id: 'pages.gateway.usage.streamAvg',
                defaultMessage: '流式生成平均耗时（stream）',
              })}
              value={formatDuration(health?.latency.stream_avg_ms)}
              foot={intl.formatMessage({
                id: 'pages.gateway.usage.spanAvgFoot',
                defaultMessage: 'span 平均 · 缺少该 span 的请求不计入',
              })}
            />
          </Col>
        </Row>

        <div className={styles.subChartTitle}>
          {intl.formatMessage({
            id: 'pages.gateway.usage.latencyChartTitle',
            defaultMessage: '平均耗时对比',
          })}
        </div>
        {spanData.length > 0 ? (
          <Bar
            data={spanData}
            xField="name"
            yField="value"
            height={160}
            theme={chartTheme}
            axis={{
              x: {
                labelFill: token.colorTextSecondary,
                lineStroke: token.colorBorderSecondary,
                tickStroke: token.colorBorderSecondary,
              },
              y: {
                labelFormatter: (value: number) => formatDuration(value),
                labelAutoRotate: false,
                labelFill: token.colorTextTertiary,
                gridStroke: token.colorBorderSecondary,
                lineStroke: token.colorBorderSecondary,
                tickStroke: token.colorBorderSecondary,
              },
            }}
            style={{
              fill: token.colorPrimary,
              radiusTopRight: 2,
              radiusBottomRight: 2,
            }}
            tooltip={{
              items: [
                {
                  field: 'value',
                  name: intl.formatMessage({
                    id: 'pages.gateway.usage.chart.averageLatency',
                    defaultMessage: '平均耗时',
                  }),
                },
              ],
            }}
          />
        ) : (
          <Typography.Text type="secondary" className={styles.sectionNote}>
            {intl.formatMessage({
              id: 'pages.gateway.usage.chart.noSpanData',
              defaultMessage: '暂无可绘制的 span 数据',
            })}
          </Typography.Text>
        )}
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.gateway.usage.coverageTitle',
          defaultMessage: '检测覆盖',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.usage.coverageDescription',
          defaultMessage:
            '已检测与覆盖缺失按 trace 是否包含 inspect span 推导；未检测不等于安全。',
        })}
        extra={
          <Tag>
            {intl.formatMessage({
              id: 'pages.gateway.usage.coverageTag',
              defaultMessage: '以是否包含 inspect span 推导',
            })}
          </Tag>
        }
      >
        {!hasRequests ? (
          <EmptyState
            title={intl.formatMessage({
              id: 'pages.gateway.usage.noCoverageTitle',
              defaultMessage: '暂无覆盖数据',
            })}
            description={intl.formatMessage({
              id: 'pages.gateway.usage.noCoverageDescription',
              defaultMessage:
                '所选时间范围内没有可推导覆盖的 trace；未检测不等于安全。',
            })}
          />
        ) : (
          <>
            <Row gutter={[16, 16]} align="middle">
              <Col xs={24} md={8}>
                <MetricCard
                  title={intl.formatMessage({
                    id: 'pages.gateway.usage.coverageHeadline',
                    defaultMessage: '已检测 / 总请求',
                  })}
                  value={`${formatCount(health?.coverage.inspected ?? 0)} / ${formatCount(requests)}`}
                  foot={intl.formatMessage(
                    {
                      id: 'pages.gateway.usage.coverageRate',
                      defaultMessage: '覆盖率 {share}',
                    },
                    {
                      share: formatShare(
                        health?.coverage.inspected ?? 0,
                        requests,
                      ),
                    },
                  )}
                />
              </Col>
              <Col xs={24} md={8}>
                <MetricCard
                  title={intl.formatMessage({
                    id: 'pages.gateway.usage.coverageMissing',
                    defaultMessage: '覆盖缺失',
                  })}
                  value={formatCount(health?.coverage.unchecked ?? 0)}
                  foot={intl.formatMessage(
                    {
                      id: 'pages.gateway.usage.coverageMissingFoot',
                      defaultMessage: '占请求数 {share}',
                    },
                    {
                      share: formatShare(
                        health?.coverage.unchecked ?? 0,
                        requests,
                      ),
                    },
                  )}
                />
              </Col>
              <Col xs={24} md={8}>
                <div className={styles.chartBlock}>
                  <div className={styles.subChartTitle}>
                    {intl.formatMessage({
                      id: 'pages.gateway.usage.coverageChartTitle',
                      defaultMessage: '覆盖构成',
                    })}
                  </div>
                  <Pie
                    data={coveragePie}
                    angleField="value"
                    colorField="type"
                    innerRadius={0.62}
                    height={170}
                    theme={chartTheme}
                    scale={{
                      color: {
                        domain: [
                          hitChartLabel,
                          noHitChartLabel,
                          uncheckedChartLabel,
                        ],
                        range: [
                          token.colorWarning,
                          token.colorSuccess,
                          token.colorError,
                        ],
                      },
                    }}
                    label={false}
                    legend={{ color: { position: 'bottom', title: false } }}
                    tooltip={{
                      items: [
                        {
                          field: 'value',
                          name: intl.formatMessage({
                            id: 'pages.gateway.usage.trend.requests',
                            defaultMessage: '请求数（次）',
                          }),
                        },
                      ],
                    }}
                  />
                </div>
              </Col>
            </Row>
            <Table<CoverageRow>
              rowKey="key"
              size="small"
              style={{ marginTop: 16 }}
              columns={coverageColumns}
              dataSource={coverageRows}
              pagination={false}
            />
            <Typography.Text type="secondary" className={styles.sectionNote}>
              {intl.formatMessage({
                id: 'pages.gateway.usage.coverageNote',
                defaultMessage:
                  '解析失败 / 超限跳过来自网关审计事件，与 trace 覆盖口径不同，不能与已检测 / 未检测直接相加；命中 / 未命中按 trace findings 是否非空推导。',
              })}
            </Typography.Text>
          </>
        )}
      </SectionCard>

      <SectionCard
        title={intl.formatMessage({
          id: 'pages.gateway.usage.pipelineTitle',
          defaultMessage: '流水线状态',
        })}
        description={intl.formatMessage({
          id: 'pages.gateway.usage.pipelineDescription',
          defaultMessage:
            '遥测、网关存活、异常与策略发布状态；心跳由网关实例直接上报，与时间范围筛选无关。',
        })}
      >
        <Descriptions
          size="small"
          bordered
          column={2}
          items={[
            {
              key: 'telemetry',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.telemetry',
                defaultMessage: '遥测状态',
              }),
              children: (
                <Tag color={hasRequests ? 'green' : undefined}>
                  {hasRequests
                    ? intl.formatMessage({
                        id: 'pages.gateway.usage.pipeline.reported',
                        defaultMessage: '已上报',
                      })
                    : intl.formatMessage({
                        id: 'pages.gateway.usage.pipeline.notReported',
                        defaultMessage: '未上报',
                      })}
                </Tag>
              ),
            },
            {
              key: 'requests',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.requests',
                defaultMessage: '时间范围内请求数',
              }),
              children: formatCount(requests),
            },
            {
              key: 'lastTraffic',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.lastTraffic',
                defaultMessage: '最近有流量的时间桶',
              }),
              children: lastTraffic
                ? formatInterval(
                    new Date(lastTraffic.bucket).getTime(),
                    new Date(lastTraffic.bucket).getTime() + HOUR_MS,
                  )
                : intl.formatMessage({
                    id: 'pages.gateway.usage.pipeline.notReported',
                    defaultMessage: '未上报',
                  }),
            },
            {
              key: 'heartbeat',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.heartbeat',
                defaultMessage: '网关心跳',
              }),
              children: (
                <Space size={8} wrap>
                  {heartbeat ? (
                    <Tag color={heartbeat.instances > 0 ? 'green' : 'orange'}>
                      {heartbeat.instances > 0
                        ? intl.formatMessage(
                            {
                              id: 'pages.gateway.usage.pipeline.heartbeatActive',
                              defaultMessage: '在线 {count} 个实例',
                            },
                            { count: heartbeat.instances },
                          )
                        : intl.formatMessage({
                            id: 'pages.gateway.usage.pipeline.heartbeatStale',
                            defaultMessage: '心跳过期',
                          })}
                    </Tag>
                  ) : null}
                  <span>
                    {heartbeat?.last_reported_at
                      ? intl.formatMessage(
                          {
                            id: 'pages.gateway.usage.pipeline.heartbeatLast',
                            defaultMessage: '最近上报 {time}',
                          },
                          {
                            time: formatDateTime(heartbeat.last_reported_at),
                          },
                        )
                      : intl.formatMessage({
                          id: 'pages.gateway.usage.pipeline.heartbeatNone',
                          defaultMessage: '未上报（网关未启动或版本不支持）',
                        })}
                  </span>
                </Space>
              ),
            },
            {
              key: 'errors',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.upstreamErrors',
                defaultMessage: '上游 5xx',
              }),
              children: (
                <Space size={8} wrap>
                  <span>{formatCount(errors)}</span>
                  {errors > 0 ? (
                    <Typography.Link
                      onClick={() =>
                        props.onNavigate(
                          buildRequestsUrl({
                            from: windowFrom,
                            to: windowTo,
                            status: '5xx',
                          }),
                        )
                      }
                    >
                      {intl.formatMessage({
                        id: 'pages.gateway.usage.viewErrorRequests',
                        defaultMessage: '查看错误请求',
                      })}
                    </Typography.Link>
                  ) : null}
                </Space>
              ),
            },
            {
              key: 'blocked',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.blocks',
                defaultMessage: '策略阻断',
              }),
              children: (
                <Space size={8} wrap>
                  <span>{formatCount(blocked)}</span>
                  {blocked > 0 ? (
                    <Typography.Link
                      onClick={() =>
                        props.onNavigate(
                          buildRequestsUrl({
                            from: windowFrom,
                            to: windowTo,
                            decision: 'block',
                          }),
                        )
                      }
                    >
                      {intl.formatMessage({
                        id: 'pages.gateway.usage.viewBlockedRequests',
                        defaultMessage: '查看阻断请求',
                      })}
                    </Typography.Link>
                  ) : null}
                </Space>
              ),
            },
            {
              key: 'version',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.policyVersion',
                defaultMessage: '策略版本',
              }),
              children: (
                <Space size={8} wrap>
                  <span>{props.policy?.version || '—'}</span>
                  {props.policy?.dirty ? (
                    <Tag color="orange">
                      {intl.formatMessage({
                        id: 'pages.gateway.usage.pipeline.dirty',
                        defaultMessage: '有未发布变更',
                      })}
                    </Tag>
                  ) : null}
                </Space>
              ),
            },
            {
              key: 'published',
              label: intl.formatMessage({
                id: 'pages.gateway.usage.pipeline.policyPublishedAt',
                defaultMessage: '最近策略发布时间',
              }),
              children: props.policy?.published_at
                ? formatDateTime(props.policy.published_at)
                : intl.formatMessage({
                    id: 'pages.gateway.usage.pipeline.notPublished',
                    defaultMessage: '未发布',
                  }),
            },
          ]}
        />
        <Typography.Text type="secondary" className={styles.sectionNote}>
          {intl.formatMessage({
            id: 'pages.gateway.usage.pipelineNote',
            defaultMessage:
              '遥测状态按所选时间范围内是否存在 trace 判断；心跳来自网关实例上报，在线口径为最近 10 分钟内有上报。',
          })}
          {props.policyError
            ? intl.formatMessage(
                {
                  id: 'pages.gateway.usage.policyError',
                  defaultMessage: ' 策略状态读取失败：{error}',
                },
                { error: props.policyError },
              )
            : ''}
        </Typography.Text>
      </SectionCard>
    </Space>
  );
}
