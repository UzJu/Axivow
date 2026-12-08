import { Link, useIntl } from '@umijs/max';
import {
  Button,
  Descriptions,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { AssetVersionRow } from '@/components/AIInventory/asset-version';
import {
  assessmentStateLabel,
  limitationLabel,
  riskLinkBasisLabel,
  riskSourceLabel,
  sourceEvidenceCount,
} from '@/components/AssetRisk/model';
import { SeverityTag } from '@/components/AssetRisk/SeverityTag';
import {
  categoryName,
  detectorName,
  findingStateLabels,
  versionName,
} from '@/pages/skills/detail/presentation';
import type { Run } from '@/services/axivow/assessments';
import type {
  AssetRiskFinding,
  AssetRiskSummary,
} from '@/services/axivow/asset-risk';
import { formatFullTime, formatShortDate } from '@/utils/format';
import { detectionOf } from './skill-model';

const FINDING_PREVIEW_LIMIT = 200;

/**
 * Risk tab: detection state, report version/time and the finding list with
 * clickable file:line evidence. Findings stay grouped by their report so two
 * hits on the same location remain distinguishable.
 */
export function SkillRiskTab({
  summary,
  summaryLoading,
  summaryError,
  findings,
  findingsLoading,
  findingsError,
  findingsTruncated,
  runs,
  currentVersion,
  reportVersion,
  canFindings,
  onLocate,
  onRefresh,
  showRefresh,
}: {
  summary?: AssetRiskSummary;
  summaryLoading: boolean;
  summaryError: string;
  findings: AssetRiskFinding[];
  findingsLoading: boolean;
  findingsError: string;
  findingsTruncated: boolean;
  runs: Run[];
  currentVersion?: AssetVersionRow;
  reportVersion?: AssetVersionRow;
  canFindings: boolean;
  onLocate: (finding: AssetRiskFinding) => void;
  onRefresh: () => void;
  showRefresh: boolean;
}) {
  const intl = useIntl();
  const detection = detectionOf(summary);
  const latestRun = latestCompletedRun(runs);
  const latestRunAt =
    latestRun?.completed_at ??
    runs.find((run) => run.completed_at)?.completed_at ??
    null;
  const reportHash = reportVersion?.content_hash;
  const currentHash = currentVersion?.content_hash;
  const versionMismatch =
    Boolean(reportHash) && Boolean(currentHash) && reportHash !== currentHash;
  const sources = summary?.sources ?? [];
  const emptyFindings =
    summary?.risk_state === 'assessed' && summary.risk_level === 'none'
      ? intl.formatMessage({
          id: 'component.assetCatalog.riskTab.assessedNoneEmpty',
          defaultMessage:
            '已完成检测，未发现计入风险的问题；这不代表 Skill 绝对安全。',
        })
      : intl.formatMessage({
          id: 'component.assetCatalog.riskTab.emptyFindings',
          defaultMessage:
            '暂无检测发现；未检测、检测失败或结论未知都不代表安全。',
        });

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space wrap align="center">
        <Tag color={detection.color} title={detection.description}>
          {detection.label}
        </Tag>
        {showRefresh ? (
          <Button size="small" onClick={onRefresh}>
            {intl.formatMessage({
              id: 'component.assetCatalog.riskTab.refresh',
              defaultMessage: '刷新风险',
            })}
          </Button>
        ) : null}
        {latestRun && canFindings ? (
          <Link to={`/detection/skills/tasks/${latestRun.id}`}>
            <Button size="small" type="link">
              {intl.formatMessage({
                id: 'component.assetCatalog.riskTab.viewReport',
                defaultMessage: '查看完整检测报告',
              })}
            </Button>
          </Link>
        ) : null}
      </Space>

      <Descriptions
        size="small"
        column={2}
        items={[
          {
            key: 'state',
            label: intl.formatMessage({
              id: 'component.assetCatalog.riskTab.state',
              defaultMessage: '检测状态',
            }),
            children: (
              <Tooltip title={detection.description}>
                <span>{detection.label}</span>
              </Tooltip>
            ),
          },
          {
            key: 'report-time',
            label: intl.formatMessage({
              id: 'component.assetCatalog.riskTab.lastReport',
              defaultMessage: '最近报告',
            }),
            children: (
              <span title={latestRunAt ?? ''}>
                {formatFullTime(latestRunAt)}
              </span>
            ),
          },
          {
            key: 'report-version',
            label: intl.formatMessage({
              id: 'component.assetCatalog.riskTab.reportVersion',
              defaultMessage: '报告对应版本',
            }),
            children: reportVersion ? (
              <span
                className="inventory-mono"
                title={reportVersion.content_hash}
              >
                {versionName(reportVersion)}
              </span>
            ) : (
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'component.assetCatalog.riskTab.reportVersionUnknown',
                  defaultMessage: '报告未提供可靠的内容版本关联',
                })}
              </Typography.Text>
            ),
          },
          {
            key: 'current-version',
            label: intl.formatMessage({
              id: 'component.assetCatalog.riskTab.currentVersion',
              defaultMessage: '当前内容版本',
            }),
            children: currentVersion ? (
              <span
                className="inventory-mono"
                title={currentVersion.content_hash}
              >
                {versionName(currentVersion)}
              </span>
            ) : (
              '—'
            ),
          },
          {
            key: 'basis',
            label: intl.formatMessage({
              id: 'component.assetCatalog.riskTab.basis',
              defaultMessage: '关联依据',
            }),
            children: sources.length ? (
              <Space size={4} wrap>
                {[...new Set(sources.map((source) => source.link_basis))].map(
                  (basis) => (
                    <Tag key={basis}>{riskLinkBasisLabel(basis)}</Tag>
                  ),
                )}
              </Space>
            ) : (
              '—'
            ),
          },
          {
            key: 'report',
            label: intl.formatMessage({
              id: 'component.assetCatalog.riskTab.reportBatch',
              defaultMessage: '检测批次',
            }),
            children: latestRun ? (
              <span
                className="inventory-mono"
                title={intl.formatMessage(
                  {
                    id: 'component.assetCatalog.taskIdTitle',
                    defaultMessage: '检测任务 {id}',
                  },
                  { id: latestRun.id },
                )}
              >
                #{latestRun.id.slice(0, 8)}
              </span>
            ) : (
              '—'
            ),
          },
        ]}
      />

      {versionMismatch ? (
        <Typography.Text type="warning">
          {intl.formatMessage({
            id: 'component.assetCatalog.riskTab.versionMismatch',
            defaultMessage:
              '当前内容版本与报告对应版本不一致，风险结论只适用于报告对应版本。',
          })}
        </Typography.Text>
      ) : null}
      {summaryLoading && !summary ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.assetCatalog.riskTab.loading',
            defaultMessage: '风险数据加载中…',
          })}
        </Typography.Text>
      ) : null}
      {summaryError ? (
        <Typography.Text type="warning">
          {intl.formatMessage(
            {
              id: 'component.assetCatalog.riskTab.summaryError',
              defaultMessage:
                '风险摘要加载失败：{error}。这不代表 Skill 没有风险。',
            },
            { error: summaryError },
          )}
        </Typography.Text>
      ) : null}
      {summary && summary.risk_state === 'not_assessed' ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.assetCatalog.riskTab.notAssessed',
            defaultMessage: '尚未执行检测；未检测的 Skill 不能视为安全。',
          })}
        </Typography.Text>
      ) : null}
      {summary && summary.risk_state === 'unknown' ? (
        <Typography.Text type="warning">
          {intl.formatMessage({
            id: 'component.assetCatalog.riskTab.unknown',
            defaultMessage:
              '检测已执行，但结论不完整、失败或缺少可判定数据，不能据此判定 Skill 安全。',
          })}
        </Typography.Text>
      ) : null}
      {summary && summary.risk_state === 'not_authorized' ? (
        <Typography.Text type="warning">
          {intl.formatMessage({
            id: 'component.assetCatalog.riskTab.notAuthorized',
            defaultMessage:
              '当前账号没有读取风险来源的权限；无权查看不代表没有风险。',
          })}
        </Typography.Text>
      ) : null}
      {summary?.limitations?.length ? (
        <Typography.Text type="secondary">
          {intl.formatMessage(
            {
              id: 'component.assetCatalog.riskTab.limitations',
              defaultMessage: '风险结论限制：{limitations}',
            },
            {
              limitations: summary.limitations.map(limitationLabel).join('；'),
            },
          )}
        </Typography.Text>
      ) : null}

      {sources.length ? (
        <Table
          size="small"
          rowKey={(source) => source.source}
          dataSource={sources}
          pagination={false}
          scroll={{ x: 640 }}
          columns={[
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.source',
                defaultMessage: '来源',
              }),
              width: 110,
              render: (_, source) => riskSourceLabel(source.source),
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.level',
                defaultMessage: '最高等级',
              }),
              width: 100,
              render: (_, source) => <SeverityTag level={source.risk_level} />,
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.evidenceCount',
                defaultMessage: '证据数',
              }),
              width: 100,
              render: (_, source) => sourceEvidenceCount(source),
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.state',
                defaultMessage: '检测状态',
              }),
              width: 120,
              render: (_, source) =>
                assessmentStateLabel(source.assessment_state),
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.lastReport',
                defaultMessage: '最近报告',
              }),
              width: 170,
              render: (_, source) => formatFullTime(source.last_assessed_at),
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.basis',
                defaultMessage: '关联依据',
              }),
              render: (_, source) => riskLinkBasisLabel(source.link_basis),
            },
          ]}
        />
      ) : null}

      <Space wrap align="center">
        <Typography.Title level={5} style={{ margin: 0 }}>
          {intl.formatMessage({
            id: 'component.assetCatalog.riskTab.findings',
            defaultMessage: '检测发现',
          })}
        </Typography.Title>
        {findingsTruncated ? (
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'component.assetCatalog.riskTab.findingsTruncated',
                defaultMessage: '仅展示最近 {limit} 条',
              },
              { limit: FINDING_PREVIEW_LIMIT },
            )}
          </Typography.Text>
        ) : null}
      </Space>
      {findingsError ? (
        <Typography.Text type="warning">
          {intl.formatMessage(
            {
              id: 'component.assetCatalog.riskTab.findingsError',
              defaultMessage: '检测发现加载失败：{error}',
            },
            { error: findingsError },
          )}
        </Typography.Text>
      ) : !canFindings ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.assetCatalog.riskTab.findingsForbidden',
            defaultMessage:
              '当前账号无权查看检测发现；这不代表 Skill 没有风险。',
          })}
        </Typography.Text>
      ) : (
        <Table<AssetRiskFinding>
          size="small"
          rowKey="id"
          loading={findingsLoading}
          dataSource={findings}
          pagination={findings.length > 20 ? { pageSize: 20 } : false}
          scroll={{ x: 880 }}
          locale={{ emptyText: emptyFindings }}
          columns={[
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.severity',
                defaultMessage: '严重度',
              }),
              dataIndex: 'severity',
              width: 90,
              render: (value: string) => <SeverityTag level={value} />,
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.issue',
                defaultMessage: '问题',
              }),
              key: 'category',
              render: (_, finding) => (
                <Space orientation="vertical" size={0}>
                  <span>
                    {categoryName(finding.category) || finding.rule_id}
                  </span>
                  <Typography.Text type="secondary" className="inventory-mono">
                    {finding.rule_id}
                  </Typography.Text>
                </Space>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.location',
                defaultMessage: '位置',
              }),
              key: 'location',
              width: 170,
              render: (_, finding) => {
                if (!finding.file) {
                  return (
                    <Typography.Text type="secondary">
                      {intl.formatMessage({
                        id: 'component.assetCatalog.riskTab.noLocation',
                        defaultMessage: '未提供位置',
                      })}
                    </Typography.Text>
                  );
                }
                return (
                  <Space orientation="vertical" size={0}>
                    <Button
                      size="small"
                      type="link"
                      style={{ padding: 0 }}
                      onClick={() => onLocate(finding)}
                    >
                      {finding.file}
                      {finding.line ? `:${finding.line}` : ''}
                    </Button>
                    {!finding.line ? (
                      <Typography.Text type="secondary">
                        {intl.formatMessage({
                          id: 'component.assetCatalog.riskTab.noLine',
                          defaultMessage: '未提供行号',
                        })}
                      </Typography.Text>
                    ) : null}
                    {!finding.asset_version_id && !finding.content_hash ? (
                      <Typography.Text type="secondary">
                        {intl.formatMessage({
                          id: 'component.assetCatalog.riskTab.noVersion',
                          defaultMessage: '未关联内容版本',
                        })}
                      </Typography.Text>
                    ) : null}
                  </Space>
                );
              },
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.source',
                defaultMessage: '来源',
              }),
              key: 'source',
              width: 160,
              render: (_, finding) => (
                <Space orientation="vertical" size={0}>
                  <span>
                    {intl.formatMessage({
                      id: 'component.assetCatalog.riskTab.detection',
                      defaultMessage: '检测',
                    })}
                  </span>
                  <Typography.Text type="secondary">
                    {detectorName(finding.detector ?? '')}
                    {finding.detector_version
                      ? ` · ${finding.detector_version}`
                      : ''}
                  </Typography.Text>
                </Space>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.report',
                defaultMessage: '报告',
              }),
              key: 'report',
              width: 160,
              render: (_, finding) => (
                <Space orientation="vertical" size={0}>
                  <span
                    className="inventory-mono"
                    title={
                      finding.assessment_run_id
                        ? intl.formatMessage(
                            {
                              id: 'component.assetCatalog.taskIdTitle',
                              defaultMessage: '检测任务 {id}',
                            },
                            { id: finding.assessment_run_id },
                          )
                        : intl.formatMessage({
                            id: 'component.assetCatalog.riskTab.noRun',
                            defaultMessage: '未提供检测任务',
                          })
                    }
                  >
                    {finding.assessment_run_id
                      ? `#${finding.assessment_run_id.slice(0, 8)}`
                      : '—'}
                  </span>
                  <span title={finding.created_at}>
                    {formatShortDate(finding.created_at)}
                  </span>
                </Space>
              ),
            },
            {
              title: intl.formatMessage({
                id: 'component.assetCatalog.riskTab.col.disposition',
                defaultMessage: '处理状态',
              }),
              dataIndex: 'state',
              width: 100,
              render: (value: string) => findingStateLabels[value] ?? value,
            },
          ]}
        />
      )}
    </Space>
  );
}

function latestCompletedRun(runs: Run[]): Run | undefined {
  return [...runs]
    .filter((run) =>
      ['completed', 'partial', 'inconclusive'].includes(run.state),
    )
    .sort((a, b) =>
      (b.completed_at ?? b.created_at).localeCompare(
        a.completed_at ?? a.created_at,
      ),
    )[0];
}
