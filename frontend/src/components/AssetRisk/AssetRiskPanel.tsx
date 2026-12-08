import { getIntl, useAccess, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Descriptions,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import {
  assessmentStateLabel,
  formatRiskTime,
  limitationLabel,
  riskLinkBasisLabel,
  riskSourceLabel,
} from '@/components/AssetRisk/model';
import { RiskStateTag, SeverityTag } from '@/components/AssetRisk/SeverityTag';
import {
  categoryName,
  findingStateLabels,
} from '@/pages/skills/detail/presentation';
import type {
  AssetRiskFinding,
  AssetRiskSourceSummary,
  AssetRiskSummary,
} from '@/services/axivow/asset-risk';
import {
  listAssetFindings,
  listAssetRiskSummaries,
} from '@/services/axivow/asset-risk';

const FINDING_PREVIEW_LIMIT = 20;

function sourceCountText(source: AssetRiskSourceSummary): string {
  const intl = getIntl();
  switch (source.source) {
    case 'runtime_alerts':
      return intl.formatMessage(
        {
          id: 'component.assetRisk.panel.alertsCount',
          defaultMessage: '告警 {count}',
        },
        { count: source.alert_count ?? 0 },
      );
    case 'sensitive_events':
      return intl.formatMessage(
        {
          id: 'component.assetRisk.panel.eventsCount',
          defaultMessage: '事件 {count}',
        },
        { count: source.event_count ?? 0 },
      );
    default:
      return intl.formatMessage(
        {
          id: 'component.assetRisk.panel.findingsCount',
          defaultMessage: '发现 {count}（未处理 {open}）',
        },
        {
          count: source.finding_count ?? 0,
          open: source.open_finding_count ?? 0,
        },
      );
  }
}

function severityDistribution(source: AssetRiskSourceSummary) {
  const counts = source.by_severity ?? {};
  const items = (['critical', 'high', 'medium', 'low', 'info'] as const)
    .filter((level) => (counts[level] ?? 0) > 0)
    .map((level) => (
      <SeverityTag key={level} level={level} count={counts[level] ?? 0} />
    ));
  return items.length ? <Space size={4}>{items}</Space> : '—';
}

function SourceBlock({ source }: { source: AssetRiskSourceSummary }) {
  const intl = useIntl();
  return (
    <Card
      size="small"
      title={
        <Space wrap size={6}>
          <Typography.Text strong>
            {riskSourceLabel(source.source)}
          </Typography.Text>
          <SeverityTag level={source.risk_level} />
          {source.inferred ? (
            <Tag color="gold">
              {intl.formatMessage({
                id: 'component.assetRisk.inferred',
                defaultMessage: '推断关联，非资产级事实',
              })}
            </Tag>
          ) : null}
        </Space>
      }
      extra={
        <Typography.Text type="secondary">
          {assessmentStateLabel(source.assessment_state)}
        </Typography.Text>
      }
    >
      <Descriptions
        size="small"
        column={2}
        items={[
          {
            key: 'count',
            label: intl.formatMessage({
              id: 'component.assetRisk.panel.evidenceCount',
              defaultMessage: '证据计数',
            }),
            children: sourceCountText(source),
          },
          {
            key: 'gap',
            label: intl.formatMessage({
              id: 'component.assetRisk.panel.coverageGap',
              defaultMessage: '覆盖缺口',
            }),
            children: source.coverage_gap_count ?? 0,
          },
          {
            key: 'severity',
            label: intl.formatMessage({
              id: 'component.assetRisk.panel.severityDistribution',
              defaultMessage: '严重度分布',
            }),
            children: severityDistribution(source),
          },
          {
            key: 'basis',
            label: intl.formatMessage({
              id: 'component.assetRisk.panel.linkBasis',
              defaultMessage: '关联依据',
            }),
            children: riskLinkBasisLabel(source.link_basis),
          },
          {
            key: 'seen',
            label: intl.formatMessage({
              id: 'component.assetRisk.panel.lastSeen',
              defaultMessage: '最近观测',
            }),
            children: formatRiskTime(source.last_seen_at),
          },
          {
            key: 'assessed',
            label: intl.formatMessage({
              id: 'component.assetRisk.panel.lastAssessed',
              defaultMessage: '最近检测',
            }),
            children: formatRiskTime(source.last_assessed_at),
          },
        ]}
      />
      {source.limitations?.length ? (
        <Typography.Paragraph type="warning" style={{ margin: '8px 0 0' }}>
          {source.limitations.map(limitationLabel).join('；')}
        </Typography.Paragraph>
      ) : null}
    </Card>
  );
}

/**
 * Per-asset risk panel for AI BOM drawers.
 *
 * - sources are listed independently and their counts are never added;
 * - not_assessed / unknown / not_authorized each have explicit copy;
 * - findings preview is hidden behind findings:read and its absence is never
 *   presented as a safe verdict.
 */
export default function AssetRiskPanel({
  assetId,
  initialSummary,
}: {
  assetId: string;
  /** Risk already loaded with the page's row data; avoids a second loading phase. */
  initialSummary?: AssetRiskSummary;
}) {
  const intl = useIntl();
  const access = useAccess();
  const canFindings = Boolean(access.canFindings);
  const [summary, setSummary] = useState<AssetRiskSummary | null>(
    initialSummary ?? null,
  );
  const [loading, setLoading] = useState(!initialSummary);
  const [error, setError] = useState('');
  const [findings, setFindings] = useState<AssetRiskFinding[]>([]);
  const [findingsLoading, setFindingsLoading] = useState(false);
  const [findingsError, setFindingsError] = useState('');
  const [findingsTruncated, setFindingsTruncated] = useState(false);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (revision === 0 && initialSummary?.asset_id === assetId) {
      setSummary(initialSummary);
      setError('');
      setLoading(false);
      return;
    }
    let active = true;
    setLoading(true);
    setError('');
    setSummary(null);
    listAssetRiskSummaries([assetId])
      .then((list) => {
        if (!active) return;
        setSummary(
          (list.items ?? []).find((item) => item.asset_id === assetId) ?? null,
        );
      })
      .catch((err) => {
        if (active)
          setError(
            err instanceof Error
              ? err.message
              : getIntl().formatMessage({
                  id: 'component.assetRisk.panel.loadFailed',
                  defaultMessage: '风险加载失败',
                }),
          );
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [assetId, revision, initialSummary]);

  useEffect(() => {
    if (!canFindings) {
      setFindings([]);
      setFindingsError('');
      return;
    }
    let active = true;
    setFindingsLoading(true);
    setFindingsError('');
    listAssetFindings(assetId, FINDING_PREVIEW_LIMIT)
      .then((data) => {
        if (!active) return;
        setFindings(data.items ?? []);
        setFindingsTruncated(Boolean(data.next_cursor));
      })
      .catch((err) => {
        if (active)
          setFindingsError(
            err instanceof Error
              ? err.message
              : getIntl().formatMessage({
                  id: 'component.assetRisk.panel.findingsLoadFailed',
                  defaultMessage: '检测发现加载失败',
                }),
          );
      })
      .finally(() => {
        if (active) setFindingsLoading(false);
      });
    return () => {
      active = false;
    };
  }, [assetId, canFindings, revision]);

  const unauthorized = summary?.unauthorized_sources ?? [];

  return (
    <section>
      <Space wrap align="center" style={{ marginBottom: 12 }}>
        <Typography.Title level={5} style={{ margin: 0 }}>
          {intl.formatMessage({
            id: 'component.assetRisk.panel.title',
            defaultMessage: '风险',
          })}
        </Typography.Title>
        {summary ? (
          <>
            <SeverityTag level={summary.risk_level} />
            <RiskStateTag state={summary.risk_state} />
          </>
        ) : null}
        <Button
          size="small"
          type="link"
          onClick={() => setRevision((value) => value + 1)}
        >
          {intl.formatMessage({
            id: 'component.assetRisk.panel.refresh',
            defaultMessage: '刷新风险',
          })}
        </Button>
      </Space>

      {loading ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.assetRisk.panel.loading',
            defaultMessage: '风险数据加载中…',
          })}
        </Typography.Text>
      ) : null}
      {error ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'component.assetRisk.panel.loadFailed',
            defaultMessage: '风险加载失败',
          })}
          description={error}
        />
      ) : null}
      {!loading && !error && !summary ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'component.assetRisk.panel.noSummaryTitle',
            defaultMessage: '未返回该资产的风险摘要',
          })}
          description={intl.formatMessage({
            id: 'component.assetRisk.panel.noSummaryDescription',
            defaultMessage:
              '这不代表资产没有风险；请刷新重试或确认资产是否仍被观测。',
          })}
        />
      ) : null}

      {summary ? (
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          {summary.risk_state === 'not_authorized' ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'component.assetRisk.panel.notAuthorizedTitle',
                defaultMessage: '无权查看风险来源',
              })}
              description={intl.formatMessage({
                id: 'component.assetRisk.panel.notAuthorizedDescription',
                defaultMessage:
                  '当前账号没有读取任何风险来源的权限。无权查看不代表资产没有风险。',
              })}
            />
          ) : summary.risk_state === 'not_assessed' ? (
            <Alert
              type="info"
              showIcon
              title={intl.formatMessage({
                id: 'component.assetRisk.panel.notAssessedTitle',
                defaultMessage: '该资产尚未执行风险检测',
              })}
              description={intl.formatMessage({
                id: 'component.assetRisk.panel.notAssessedDescription',
                defaultMessage:
                  '未检测的资产不能视为安全；请先提交检测或等待终端上报证据。',
              })}
            />
          ) : summary.risk_state === 'unknown' ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'component.assetRisk.panel.unknownTitle',
                defaultMessage: '风险结论未知',
              })}
              description={intl.formatMessage({
                id: 'component.assetRisk.panel.unknownDescription',
                defaultMessage:
                  '已有来源执行过检查，但结论不完整、失败或缺少可判定数据，不能据此判定资产安全。',
              })}
            />
          ) : summary.risk_level === 'none' ? (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'component.assetRisk.panel.assessedNone',
                defaultMessage:
                  '已完成检测，未发现计入风险的问题；这不代表资产绝对安全。',
              })}
            </Typography.Text>
          ) : (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'component.assetRisk.panel.sourcesSeparate',
                defaultMessage: '不同来源的证据分开展示，计数不相加。',
              })}
            </Typography.Text>
          )}

          {unauthorized.length ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage(
                {
                  id: 'component.assetRisk.panel.unauthorizedSourcesTitle',
                  defaultMessage: '无权查看的来源：{sources}',
                },
                {
                  sources: unauthorized
                    .map((source) => riskSourceLabel(source))
                    .join('、'),
                },
              )}
              description={intl.formatMessage({
                id: 'component.assetRisk.panel.unauthorizedSourcesDescription',
                defaultMessage: '这些来源没有返回数据，不能当作无风险处理。',
              })}
            />
          ) : null}

          {summary.limitations?.length ? (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'component.assetRisk.panel.limitationsTitle',
                defaultMessage: '风险结论限制',
              })}
              description={summary.limitations.map(limitationLabel).join('；')}
            />
          ) : null}

          {summary.sources?.length ? (
            summary.sources.map((source) => (
              <SourceBlock key={source.source} source={source} />
            ))
          ) : (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'component.assetRisk.panel.noAuthorizedSources',
                defaultMessage:
                  '没有已授权的风险来源数据；这不代表资产没有风险。',
              })}
            </Typography.Text>
          )}

          {canFindings ? (
            <div>
              <Space wrap style={{ marginBottom: 8 }}>
                <Typography.Title level={5} style={{ margin: 0 }}>
                  {intl.formatMessage({
                    id: 'component.assetRisk.panel.findingsPreview',
                    defaultMessage: '检测发现预览',
                  })}
                </Typography.Title>
                {findingsTruncated ? (
                  <Typography.Text type="secondary">
                    {intl.formatMessage(
                      {
                        id: 'component.assetRisk.panel.findingsTruncated',
                        defaultMessage: '仅展示最近 {limit} 条',
                      },
                      { limit: FINDING_PREVIEW_LIMIT },
                    )}
                  </Typography.Text>
                ) : null}
              </Space>
              {findingsError ? (
                <Alert
                  type="warning"
                  showIcon
                  title={intl.formatMessage({
                    id: 'component.assetRisk.panel.findingsLoadFailed',
                    defaultMessage: '检测发现加载失败',
                  })}
                  description={findingsError}
                />
              ) : (
                <Table<AssetRiskFinding>
                  size="small"
                  rowKey="id"
                  loading={findingsLoading}
                  dataSource={findings}
                  pagination={false}
                  scroll={{ x: 640 }}
                  locale={{
                    emptyText: intl.formatMessage({
                      id: 'component.assetRisk.panel.emptyFindings',
                      defaultMessage:
                        '暂无检测发现；这不代表资产安全，仍可能有未检测或无权查看的来源。',
                    }),
                  }}
                  columns={[
                    {
                      title: intl.formatMessage({
                        id: 'component.assetRisk.panel.col.severity',
                        defaultMessage: '严重度',
                      }),
                      dataIndex: 'severity',
                      width: 90,
                      render: (value: string) => (
                        <SeverityTag level={value} />
                      ),
                    },
                    {
                      title: intl.formatMessage({
                        id: 'component.assetRisk.panel.col.risk',
                        defaultMessage: '风险',
                      }),
                      key: 'category',
                      render: (_, finding) =>
                        categoryName(finding.category) || finding.rule_id,
                    },
                    {
                      title: intl.formatMessage({
                        id: 'component.assetRisk.panel.col.location',
                        defaultMessage: '位置',
                      }),
                      key: 'location',
                      render: (_, finding) => {
                        if (!finding.file)
                          return intl.formatMessage({
                            id: 'component.assetRisk.panel.noLocation',
                            defaultMessage: '未提供位置',
                          });
                        return finding.line
                          ? `${finding.file}:${finding.line}`
                          : finding.file;
                      },
                    },
                    {
                      title: intl.formatMessage({
                        id: 'component.assetRisk.panel.col.state',
                        defaultMessage: '状态',
                      }),
                      dataIndex: 'state',
                      width: 100,
                      render: (value: string) =>
                        findingStateLabels[value] || value,
                    },
                  ]}
                />
              )}
            </div>
          ) : (
            <Alert
              type="info"
              showIcon
              title={intl.formatMessage({
                id: 'component.assetRisk.panel.findingsForbiddenTitle',
                defaultMessage: '无权查看检测发现',
              })}
              description={intl.formatMessage({
                id: 'component.assetRisk.panel.findingsForbiddenDescription',
                defaultMessage: '需要 findings:read；未展示不等于没有发现问题。',
              })}
            />
          )}
        </Space>
      ) : null}
    </section>
  );
}
