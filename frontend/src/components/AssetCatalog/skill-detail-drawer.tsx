import { SafetyCertificateOutlined } from '@ant-design/icons';
import { getIntl, useAccess, useIntl } from '@umijs/max';
import {
  App,
  Button,
  Drawer,
  Skeleton,
  Space,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import type { AssetVersionRow } from '@/components/AIInventory/asset-version';
import { scopeLabel } from '@/components/AIInventory/model';
import AssessmentCreateDrawer from '@/components/AssessmentCreateDrawer';
import AssetObservationTable from '@/components/AssetObservations';
import { SeverityTag } from '@/components/AssetRisk/SeverityTag';
import { shortPath } from '@/pages/skills/detail/presentation';
import type { Run } from '@/services/axivow/assessments';
import { getAssetRuns } from '@/services/axivow/assessments';
import {
  type AssetRiskFinding,
  type AssetRiskSummary,
  listAssetFindings,
  listAssetRiskSummaries,
} from '@/services/axivow/asset-risk';
import type { CatalogAssetDetail } from '@/services/axivow/assets';
import { getAssetDetail } from '@/services/axivow/assets';
import { SkillContentTab, type SkillFindingTarget } from './skill-content-tab';
import { detectionOf, shortDate, skillName } from './skill-model';
import { SkillRiskTab } from './skill-risk-tab';

const FINDINGS_LIMIT = 200;

export type SkillDrawerTab = 'risk' | 'content' | 'observations';

/**
 * One drawer for a Skill: header facts plus 风险 / 内容 / 终端观测 tabs.
 * Findings and the list page stay mounted while switching tabs, so returning
 * from a finding keeps the original evidence in place.
 */
export function SkillDetailDrawer({
  assetId,
  open,
  initialTab = 'risk',
  initialSummary,
  onClose,
  onChanged,
}: {
  assetId?: string;
  open: boolean;
  initialTab?: SkillDrawerTab;
  initialSummary?: AssetRiskSummary;
  onClose: () => void;
  onChanged?: () => void;
}) {
  const intl = useIntl();
  const { message } = App.useApp();
  const access = useAccess();
  const canFindings = Boolean(access.canFindings);
  const [tab, setTab] = useState<SkillDrawerTab>(initialTab);
  const [detail, setDetail] = useState<CatalogAssetDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState('');
  const [summary, setSummary] = useState<AssetRiskSummary | undefined>(
    initialSummary,
  );
  const [summaryLoading, setSummaryLoading] = useState(false);
  const [summaryError, setSummaryError] = useState('');
  const [findings, setFindings] = useState<AssetRiskFinding[]>([]);
  const [findingsLoading, setFindingsLoading] = useState(false);
  const [findingsError, setFindingsError] = useState('');
  const [findingsTruncated, setFindingsTruncated] = useState(false);
  const [runs, setRuns] = useState<Run[]>([]);
  const [target, setTarget] = useState<SkillFindingTarget>(null);
  const [scanOpen, setScanOpen] = useState(false);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    if (!open) return;
    setTab(initialTab);
    setTarget(null);
    setSummary(
      initialSummary && initialSummary.asset_id === assetId
        ? initialSummary
        : undefined,
    );
  }, [open, assetId, initialTab]);

  useEffect(() => {
    if (!open || !assetId) return;
    let active = true;
    setDetailLoading(true);
    setDetailError('');
    getAssetDetail(assetId)
      .then((data) => {
        if (active) setDetail(data);
      })
      .catch((err) => {
        if (active)
          setDetailError(
            err instanceof Error
              ? err.message
              : getIntl().formatMessage({
                  id: 'component.assetCatalog.drawer.detailLoadFailed',
                  defaultMessage: '加载 Skill 详情失败',
                }),
          );
      })
      .finally(() => {
        if (active) setDetailLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open, assetId, revision]);

  useEffect(() => {
    if (!open || !assetId) return;
    let active = true;
    setSummaryLoading(true);
    setSummaryError('');
    listAssetRiskSummaries([assetId])
      .then((list) => {
        if (!active) return;
        setSummary(
          (list.items ?? []).find((item) => item.asset_id === assetId),
        );
      })
      .catch((err) => {
        if (active)
          setSummaryError(
            err instanceof Error
              ? err.message
              : getIntl().formatMessage({
                  id: 'component.assetCatalog.drawer.summaryLoadFailed',
                  defaultMessage: '风险摘要加载失败',
                }),
          );
      })
      .finally(() => {
        if (active) setSummaryLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open, assetId, revision]);

  useEffect(() => {
    if (!open || !assetId || !canFindings) {
      if (!canFindings) {
        setFindings([]);
        setRuns([]);
        setFindingsError('');
      }
      return;
    }
    let active = true;
    setFindingsLoading(true);
    setFindingsError('');
    listAssetFindings(assetId, FINDINGS_LIMIT)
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
                  id: 'component.assetCatalog.drawer.findingsLoadFailed',
                  defaultMessage: '检测发现加载失败',
                }),
          );
      })
      .finally(() => {
        if (active) setFindingsLoading(false);
      });
    getAssetRuns(assetId)
      .then((data) => {
        if (active) setRuns(data.items ?? []);
      })
      .catch(() => {
        if (active) setRuns([]);
      });
    return () => {
      active = false;
    };
  }, [open, assetId, revision]);

  const versions = (detail?.versions ?? []) as AssetVersionRow[];
  const currentVersion = versions[0];
  const reportVersion = useMemo(() => {
    const latestRun = [...runs]
      .filter((run) =>
        ['completed', 'partial', 'inconclusive'].includes(run.state),
      )
      .sort((a, b) =>
        (b.completed_at ?? b.created_at).localeCompare(
          a.completed_at ?? a.created_at,
        ),
      )[0];
    const byRun = latestRun?.asset_version_id
      ? versions.find((version) => version.id === latestRun.asset_version_id)
      : undefined;
    if (byRun) return byRun;
    const hash = findings.find((finding) => finding.content_hash)?.content_hash;
    return hash
      ? versions.find((version) => version.content_hash === hash)
      : undefined;
  }, [runs, findings, versions]);

  const detection = detectionOf(summary);
  const riskNode =
    summary && detection.state === 'assessed' ? (
      <SeverityTag level={summary.risk_level} />
    ) : (
      <Tag color={detection.color} title={detection.description}>
        {detection.label}
      </Tag>
    );
  const endpointCount =
    detail?.observation_endpoint_count ?? detail?.observation_count;

  const locate = (finding: AssetRiskFinding) => {
    const hash =
      finding.content_hash ||
      versions.find((version) => version.id === finding.asset_version_id)
        ?.content_hash;
    setTarget({
      contentHash: hash || undefined,
      file: finding.file ?? '',
      line: finding.line,
      findingId: finding.id,
      missingVersion: !finding.asset_version_id && !finding.content_hash,
    });
    setTab('content');
  };

  return (
    <Drawer
      open={open}
      onClose={onClose}
      size="large"
      styles={{ wrapper: { width: 'min(1180px, 100vw)' } }}
      title={
        detail ? (
          <Space orientation="vertical" size={4} style={{ maxWidth: '100%' }}>
            <Space wrap size={8} align="center">
              <Typography.Text strong style={{ fontSize: 16 }}>
                {skillName(detail)}
              </Typography.Text>
              {detail.agent_product ? (
                <ProductTag product={detail.agent_product} />
              ) : (
                <span className="inventory-muted">
                  {intl.formatMessage({
                    id: 'pages.mcp.unattributed',
                    defaultMessage: '未归属',
                  })}
                </span>
              )}
              {riskNode}
              <Tag>
                {intl.formatMessage(
                  {
                    id: 'component.assetCatalog.drawer.endpointCount',
                    defaultMessage: '观测终端 {count} 台',
                  },
                  { count: endpointCount ?? '—' },
                )}
              </Tag>
              <Tag color={detail.approved ? 'green' : 'default'}>
                {detail.approved
                  ? intl.formatMessage({
                      id: 'pages.mcp.approved',
                      defaultMessage: '已批准',
                    })
                  : intl.formatMessage({
                      id: 'pages.mcp.notApproved',
                      defaultMessage: '未批准',
                    })}
              </Tag>
              <Tag color={detail.observed ? 'green' : 'default'}>
                {detail.observed
                  ? intl.formatMessage({
                      id: 'pages.mcp.observed',
                      defaultMessage: '观察中',
                    })
                  : intl.formatMessage({
                      id: 'pages.mcp.removed',
                      defaultMessage: '已移除',
                    })}
              </Tag>
            </Space>
            {detail.description ? (
              <Typography.Text
                type="secondary"
                ellipsis={{ tooltip: detail.description }}
                style={{ maxWidth: 760, fontSize: 12 }}
              >
                {detail.description}
              </Typography.Text>
            ) : null}
            <Space wrap size={12} align="center">
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {intl.formatMessage(
                  {
                    id: 'component.assetCatalog.drawer.createdAt',
                    defaultMessage: '创建时间 {date}',
                  },
                  { date: shortDate(detail.created_at) },
                )}
              </Typography.Text>
              {detail.observations?.[0] ? (
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {intl.formatMessage(
                    {
                      id: 'component.assetCatalog.drawer.source',
                      defaultMessage: '采集来源 {scope}',
                    },
                    {
                      scope: scopeLabel(detail.observations[0].source_scope),
                    },
                  )}
                </Typography.Text>
              ) : null}
              {detail.observations?.[0]?.source_path ? (
                <Typography.Text
                  type="secondary"
                  className="inventory-mono"
                  style={{ fontSize: 12 }}
                  title={detail.observations[0].source_path}
                >
                  {intl.formatMessage(
                    {
                      id: 'component.assetCatalog.drawer.installPath',
                      defaultMessage: '安装路径 {path}',
                    },
                    {
                      path: shortPath(detail.observations[0].source_path),
                    },
                  )}
                </Typography.Text>
              ) : null}
            </Space>
          </Space>
        ) : (
          intl.formatMessage({
            id: 'component.assetCatalog.drawer.title',
            defaultMessage: 'Skill 详情',
          })
        )
      }
      extra={
        <Button
          icon={<SafetyCertificateOutlined />}
          disabled={!detail}
          onClick={() => setScanOpen(true)}
        >
          {detection.state === 'not_assessed'
            ? intl.formatMessage({
                id: 'component.assetCatalog.scan',
                defaultMessage: '检测',
              })
            : intl.formatMessage({
                id: 'component.assetCatalog.rescan',
                defaultMessage: '重新检测',
              })}
        </Button>
      }
    >
      <AssessmentCreateDrawer
        open={scanOpen}
        assetId={detail?.id}
        versionId={currentVersion?.id}
        onClose={() => setScanOpen(false)}
        onCreated={() => {
          message.success(
            intl.formatMessage({
              id: 'component.assetCatalog.drawer.scanCreated',
              defaultMessage: '检测任务已创建',
            }),
          );
          setRevision((value) => value + 1);
          onChanged?.();
        }}
      />
      {detailError ? (
        <Typography.Text type="warning">{detailError}</Typography.Text>
      ) : null}
      {detailLoading && !detail ? <Skeleton active /> : null}
      {detail ? (
        <Tabs
          activeKey={tab}
          onChange={(key) => setTab(key as SkillDrawerTab)}
          items={[
            {
              key: 'risk',
              label: intl.formatMessage({
                id: 'component.assetCatalog.drawer.tab.risk',
                defaultMessage: '风险',
              }),
              children: (
                <SkillRiskTab
                  summary={summary}
                  summaryLoading={summaryLoading}
                  summaryError={summaryError}
                  findings={findings}
                  findingsLoading={findingsLoading}
                  findingsError={findingsError}
                  findingsTruncated={findingsTruncated}
                  runs={runs}
                  currentVersion={currentVersion}
                  reportVersion={reportVersion}
                  canFindings={canFindings}
                  onLocate={locate}
                  onRefresh={() => setRevision((value) => value + 1)}
                  showRefresh
                />
              ),
            },
            {
              key: 'content',
              label: intl.formatMessage({
                id: 'component.assetCatalog.drawer.tab.content',
                defaultMessage: '内容',
              }),
              children: (
                <SkillContentTab
                  assetId={detail.id}
                  versions={versions}
                  currentHash={currentVersion?.content_hash}
                  reportHash={reportVersion?.content_hash}
                  target={target}
                  onReturnToFinding={() => {
                    setTarget(null);
                    setTab('risk');
                  }}
                />
              ),
            },
            {
              key: 'observations',
              label: intl.formatMessage({
                id: 'component.assetCatalog.drawer.tab.observations',
                defaultMessage: '终端观测',
              }),
              children: (
                <AssetObservationTable
                  assetId={detail.id}
                  versions={versions}
                />
              ),
            },
          ]}
        />
      ) : null}
    </Drawer>
  );
}
