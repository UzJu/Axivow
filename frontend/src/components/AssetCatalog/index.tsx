import { FileTextOutlined, SafetyCertificateOutlined } from '@ant-design/icons';
import { Link, useAccess, useIntl } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Flex,
  Input,
  Select,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import { productName } from '@/components/AIInventory/model';
import AssessmentCreateDrawer from '@/components/AssessmentCreateDrawer';
import { riskApplicableIDs } from '@/components/AssetRisk/model';
import { useAssetRiskSummaries } from '@/components/AssetRisk/useAssetRiskSummaries';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { Run } from '@/services/axivow/assessments';
import type { CatalogAsset } from '@/services/axivow/assets';
import { listAssetsPage } from '@/services/axivow/assets';
import {
  listProductsPage,
  type ProductSummary,
} from '@/services/axivow/inventory';
import BatchAssessmentDrawer from './batch-drawer';
import type { SkillDrawerTab } from './skill-detail-drawer';
import { SkillDetailDrawer } from './skill-detail-drawer';
import {
  type DetectionFilter,
  detectionFilterOptions,
  detectionOf,
  fullTime,
  matchesDetectionFilter,
  matchesRiskFilter,
  type RiskFilter,
  riskFilterOptions,
  shortDate,
  skillName,
} from './skill-model';
import { SkillRiskCell } from './skill-risk-cell';

const PAGE_SIZE = 20;

export default function SkillCatalog() {
  const intl = useIntl();
  const access = useAccess();
  const { message } = App.useApp();
  const selectable = access.canRunAssessments;
  const [query, setQuery] = useState('');
  const [search, setSearch] = useState('');
  const [product, setProduct] = useState<string>();
  const [products, setProducts] = useState<ProductSummary[]>([]);
  const [riskFilter, setRiskFilter] = useState<RiskFilter>('all');
  const [detectionFilter, setDetectionFilter] =
    useState<DetectionFilter>('all');
  const [drawerId, setDrawerId] = useState<string>();
  const [drawerTab, setDrawerTab] = useState<SkillDrawerTab>('risk');
  const [selected, setSelected] = useState<Map<string, string>>(new Map());
  const [batchOpen, setBatchOpen] = useState(false);
  const [scanAsset, setScanAsset] = useState<string>();
  const [created, setCreated] = useState<Run>();
  const [assetParam, setAssetParam] = useDrawerParam('asset');

  useEffect(() => {
    const timer = setTimeout(() => setSearch(query.trim()), 300);
    return () => clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    listProductsPage({ limit: 100 })
      .then((page) => setProducts(page.items ?? []))
      .catch(() => setProducts([]));
  }, []);

  useEffect(() => {
    if (assetParam && assetParam !== drawerId) {
      setDrawerId(assetParam);
      setDrawerTab('risk');
    }
  }, [assetParam]);

  const list = usePagedList<CatalogAsset>({
    key: `${search}|${product ?? ''}`,
    fetcher: (cursor) =>
      listAssetsPage({
        asset_type: 'skill',
        q: search || undefined,
        agent_product: product || undefined,
        cursor,
        limit: PAGE_SIZE,
      }),
  });

  const riskIds = useMemo(
    () =>
      riskApplicableIDs(
        list.items.map((asset) => ({
          asset_id: asset.id,
          asset_type: asset.asset_type,
        })),
      ),
    [list.items],
  );
  const {
    summaries: riskSummaries,
    loading: riskLoading,
    error: riskError,
    reload: reloadRisks,
  } = useAssetRiskSummaries(riskIds);
  const riskIndex = useMemo(
    () => new Map(riskSummaries.map((item) => [item.asset_id, item])),
    [riskSummaries],
  );

  const productOptions = useMemo(() => {
    const ids = new Set<string>();
    for (const item of products) {
      if (item.agent_product) ids.add(item.agent_product);
    }
    for (const asset of list.items) {
      if (asset.agent_product) ids.add(asset.agent_product);
    }
    return [...ids]
      .sort((a, b) => productName(a).localeCompare(productName(b)))
      .map((id) => ({ value: id, label: productName(id) }));
  }, [products, list.items]);

  const filtered = useMemo(
    () =>
      list.items.filter((asset) => {
        const summary = riskIndex.get(asset.id);
        return (
          matchesRiskFilter(summary, riskFilter) &&
          matchesDetectionFilter(summary, detectionFilter)
        );
      }),
    [list.items, riskIndex, riskFilter, detectionFilter],
  );
  const scopedFilter = riskFilter !== 'all' || detectionFilter !== 'all';

  const openDrawer = (id: string, tab: SkillDrawerTab = 'risk') => {
    setDrawerId(id);
    setDrawerTab(tab);
    setAssetParam(id);
  };
  const closeDrawer = () => {
    setDrawerId(undefined);
    setAssetParam(undefined);
  };
  const reloadAll = () => {
    list.reload();
    reloadRisks();
  };

  const selectedTargets = useMemo(
    () => [...selected.entries()].map(([id, name]) => ({ id, name })),
    [selected],
  );
  const allPageSelected =
    list.items.length > 0 &&
    list.items.every((asset) => selected.has(asset.id));

  const onSelectionChange = (keys: React.Key[]) => {
    const wanted = new Set(keys.map(String));
    const next = new Map<string, string>();
    for (const [id, name] of selected) {
      if (wanted.has(id)) next.set(id, name);
    }
    for (const asset of list.items) {
      if (wanted.has(asset.id) && !next.has(asset.id)) {
        next.set(asset.id, skillName(asset));
      }
    }
    setSelected(next);
  };

  return (
    <>
      {created && (
        <Alert
          type="success"
          title={intl.formatMessage({
            id: 'component.assetCatalog.taskCreated',
            defaultMessage: '检测任务已创建',
          })}
          closable={{ onClose: () => setCreated(undefined) }}
          action={
            <Link to={`/detection/skills/tasks/${created.id}`}>
              {intl.formatMessage({
                id: 'component.assetCatalog.viewTask',
                defaultMessage: '查看任务',
              })}
            </Link>
          }
          style={{ marginBottom: 16 }}
        />
      )}
      <AssessmentCreateDrawer
        open={Boolean(scanAsset)}
        assetId={scanAsset}
        onClose={() => setScanAsset(undefined)}
        onCreated={(run) => {
          setCreated(run);
          reloadAll();
        }}
      />
      <BatchAssessmentDrawer
        open={batchOpen}
        targets={selectedTargets}
        onClose={() => setBatchOpen(false)}
        onFinished={(summary) => {
          const skipped = [
            summary.skipped
              ? intl.formatMessage(
                  {
                    id: 'component.assetCatalog.batch.skipped',
                    defaultMessage: '跳过 {count} 个',
                  },
                  { count: summary.skipped },
                )
              : '',
            summary.failed
              ? intl.formatMessage(
                  {
                    id: 'component.assetCatalog.batch.failed',
                    defaultMessage: '失败 {count} 个',
                  },
                  { count: summary.failed },
                )
              : '',
          ]
            .filter(Boolean)
            .join(
              intl.formatMessage({
                id: 'component.aiInventory.composition.separator',
                defaultMessage: '，',
              }),
            );
          if (skipped) {
            message.warning({
              content: intl.formatMessage(
                {
                  id: 'component.assetCatalog.batch.submittedWithSkipped',
                  defaultMessage:
                    '批量检测已提交：成功 {created} 个，{skipped}',
                },
                { created: summary.created, skipped },
              ),
              duration: 6,
            });
          } else {
            message.success({
              content: intl.formatMessage(
                {
                  id: 'component.assetCatalog.batch.submitted',
                  defaultMessage: '批量检测已提交：成功创建 {created} 个任务',
                },
                { created: summary.created },
              ),
              duration: 6,
            });
          }
          reloadAll();
        }}
      />

      <PageHeading
        icon={<FileTextOutlined />}
        title="Skill"
        subtitle={intl.formatMessage({
          id: 'component.assetCatalog.subtitle',
          defaultMessage: '查看 Skill 的用途、终端观测与检测证据。',
        })}
      />

      <Flex className="inventory-filters" wrap="wrap" align="center" gap={12}>
        <Input.Search
          aria-label={intl.formatMessage({
            id: 'component.assetCatalog.searchAria',
            defaultMessage: '搜索 Skill',
          })}
          placeholder={intl.formatMessage({
            id: 'component.assetCatalog.searchPlaceholder',
            defaultMessage: '搜索 Skill 名称',
          })}
          allowClear
          enterButton={false}
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          onSearch={(value) => {
            setQuery(value);
            setSearch(value.trim());
          }}
          style={{ width: 280, maxWidth: '100%' }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'component.assetCatalog.productAria',
            defaultMessage: 'AI 产品',
          })}
          placeholder={intl.formatMessage({
            id: 'component.assetCatalog.allProducts',
            defaultMessage: '全部 AI 产品',
          })}
          allowClear
          showSearch={{ optionFilterProp: 'label' }}
          value={product}
          onChange={setProduct}
          options={productOptions}
          style={{ width: 180 }}
        />
        <Select<RiskFilter>
          aria-label={intl.formatMessage({
            id: 'component.assetCatalog.riskAria',
            defaultMessage: '风险',
          })}
          value={riskFilter}
          onChange={setRiskFilter}
          options={riskFilterOptions()}
          style={{ width: 150 }}
        />
        <Select<DetectionFilter>
          aria-label={intl.formatMessage({
            id: 'component.assetCatalog.detectionStateAria',
            defaultMessage: '检测状态',
          })}
          value={detectionFilter}
          onChange={setDetectionFilter}
          options={detectionFilterOptions()}
          style={{ width: 170 }}
        />
        <Button
          size="small"
          type={riskFilter === 'has_risk' ? 'primary' : 'default'}
          onClick={() =>
            setRiskFilter(riskFilter === 'has_risk' ? 'all' : 'has_risk')
          }
        >
          {intl.formatMessage({
            id: 'component.assetCatalog.riskFilter.hasRisk',
            defaultMessage: '有风险',
          })}
        </Button>
        <Button
          size="small"
          type={detectionFilter === 'not_assessed' ? 'primary' : 'default'}
          onClick={() =>
            setDetectionFilter(
              detectionFilter === 'not_assessed' ? 'all' : 'not_assessed',
            )
          }
        >
          {intl.formatMessage({
            id: 'component.assetCatalog.detection.notAssessed',
            defaultMessage: '未检测',
          })}
        </Button>
        {scopedFilter ? (
          <Button
            size="small"
            type="link"
            onClick={() => {
              setRiskFilter('all');
              setDetectionFilter('all');
            }}
          >
            {intl.formatMessage({
              id: 'component.assetCatalog.clearRiskFilter',
              defaultMessage: '清除风险筛选',
            })}
          </Button>
        ) : null}
        <Typography.Text type="secondary" className="inventory-caption">
          {list.total === undefined
            ? '—'
            : intl.formatMessage(
                {
                  id: 'component.assetCatalog.totalSkills',
                  defaultMessage: '共 {total} 个 Skill',
                },
                { total: list.total },
              )}
          {scopedFilter
            ? intl.formatMessage(
                {
                  id: 'component.assetCatalog.scopedFilterNote',
                  defaultMessage:
                    '；风险与检测筛选仅作用于当前页（本页 {matched}/{total} 条符合）',
                },
                { matched: filtered.length, total: list.items.length },
              )
            : ''}
        </Typography.Text>
      </Flex>

      {selectable && selected.size > 0 ? (
        <Flex
          wrap="wrap"
          align="center"
          gap={12}
          style={{
            marginBottom: 16,
            padding: '8px 12px',
            border: '1px solid var(--ant-color-border-secondary, #e7e9ec)',
            borderRadius: 8,
            background: 'var(--ant-color-fill-quaternary, #fafbfc)',
          }}
        >
          <Typography.Text>
            {intl.formatMessage(
              {
                id: 'component.assetCatalog.selectedNote',
                defaultMessage:
                  '已选 {count} 个 Skill（跨页保留；批量检测覆盖已选范围）',
              },
              { count: selected.size },
            )}
          </Typography.Text>
          <Space size={8}>
            <Button
              size="small"
              disabled={!list.items.length || allPageSelected}
              onClick={() => {
                const next = new Map(selected);
                for (const asset of list.items) {
                  if (!next.has(asset.id)) next.set(asset.id, skillName(asset));
                }
                setSelected(next);
              }}
            >
              {intl.formatMessage(
                {
                  id: 'component.assetCatalog.selectPage',
                  defaultMessage: '全选本页（{count}）',
                },
                { count: list.items.length },
              )}
            </Button>
            <Button size="small" onClick={() => setSelected(new Map())}>
              {intl.formatMessage({
                id: 'component.assetCatalog.clearSelection',
                defaultMessage: '清空选择',
              })}
            </Button>
            <Button
              type="primary"
              size="small"
              icon={<SafetyCertificateOutlined />}
              onClick={() => setBatchOpen(true)}
            >
              {intl.formatMessage(
                {
                  id: 'component.assetCatalog.batchAssess',
                  defaultMessage: '批量检测（{count}）',
                },
                { count: selected.size },
              )}
            </Button>
          </Space>
        </Flex>
      ) : null}

      {list.error && (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'component.assetCatalog.listLoadFailed',
            defaultMessage: 'Skill 列表加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'component.assetCatalog.listLoadFailedDescription',
              defaultMessage:
                '{note}当前列表不完整，不代表没有更多 Skill。',
            },
            { note: pagedFailureNote(list.error, list.lastSuccessAt) },
          )}
          action={
            <Button size="small" onClick={list.reload}>
              {intl.formatMessage({
                id: 'component.assetCatalog.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      )}
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'component.assetCatalog.riskLoadFailed',
            defaultMessage: '风险摘要加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'component.assetCatalog.riskLoadFailedDescription',
              defaultMessage:
                '{error}。风险列显示“风险未加载”，不代表 Skill 无风险。',
            },
            { error: riskError },
          )}
          action={
            <Button size="small" onClick={reloadRisks}>
              {intl.formatMessage({
                id: 'component.assetCatalog.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      )}

      <Table<CatalogAsset>
        loading={list.loading}
        rowKey="id"
        dataSource={filtered}
        rowSelection={
          selectable
            ? {
                selectedRowKeys: [...selected.keys()],
                preserveSelectedRowKeys: true,
                hideSelectAll: true,
                onChange: (keys) => onSelectionChange(keys),
              }
            : undefined
        }
        pagination={false}
        tableLayout="fixed"
        scroll={{ x: 1082 }}
        locale={{
          emptyText: scopedFilter
            ? intl.formatMessage({
                id: 'component.assetCatalog.emptyFiltered',
                defaultMessage:
                  '当前页没有符合筛选条件的 Skill；风险与检测筛选不跨页。',
              })
            : intl.formatMessage({
                id: 'component.assetCatalog.empty',
                defaultMessage: '暂无 Skill 资产；终端 Agent 上报后会出现在这里',
              }),
        }}
        columns={[
          {
            title: 'Skill',
            key: 'skill',
            width: 270,
            render: (_, asset) => (
              <div className="inventory-asset-name">
                <button
                  type="button"
                  className="inventory-skill-link"
                  title={asset.name}
                  onClick={() => openDrawer(asset.id, 'risk')}
                >
                  {skillName(asset)}
                </button>
                {asset.description ? (
                  <Tooltip title={asset.description}>
                    <span className="inventory-asset-sub">
                      {asset.description}
                    </span>
                  </Tooltip>
                ) : null}
              </div>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.assetCatalog.col.product',
              defaultMessage: 'AI 产品',
            }),
            key: 'product',
            width: 140,
            render: (_, asset) =>
              asset.agent_product ? (
                <ProductTag product={asset.agent_product} />
              ) : (
                <span className="inventory-muted">
                  {intl.formatMessage({
                    id: 'pages.mcp.unattributed',
                    defaultMessage: '未归属',
                  })}
                </span>
              ),
          },
          {
            title: intl.formatMessage({
              id: 'component.assetCatalog.col.endpoints',
              defaultMessage: '观测终端',
            }),
            key: 'endpoints',
            width: 90,
            render: (_, asset) => {
              const count = asset.observation_endpoint_count;
              if (!count) {
                return (
                  <Tooltip
                    title={intl.formatMessage({
                      id: 'component.assetCatalog.col.endpointsEmptyTooltip',
                      defaultMessage:
                        '当前没有观测到该 Skill 的终端；Agent 上报后会更新。',
                    })}
                  >
                    <span className="inventory-muted">—</span>
                  </Tooltip>
                );
              }
              return (
                <Tooltip
                  title={intl.formatMessage({
                    id: 'component.assetCatalog.col.endpointsTooltip',
                    defaultMessage:
                      '按终端唯一 ID 计数，不是使用次数；点击查看终端观测。',
                  })}
                >
                  <Button
                    size="small"
                    type="link"
                    style={{ padding: 0 }}
                    onClick={() => openDrawer(asset.id, 'observations')}
                  >
                    {intl.formatMessage(
                      {
                        id: 'component.assetCatalog.col.endpointCount',
                        defaultMessage: '{count} 台',
                      },
                      { count },
                    )}
                  </Button>
                </Tooltip>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'component.assetCatalog.col.riskDetection',
              defaultMessage: '风险与检测',
            }),
            key: 'risk',
            width: 260,
            render: (_, asset) => (
              <SkillRiskCell
                summary={riskIndex.get(asset.id)}
                loading={riskLoading}
                error={riskError}
              />
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.assetCatalog.col.approval',
              defaultMessage: '批准状态',
            }),
            key: 'approval',
            width: 100,
            render: (_, asset) => (
              <Space orientation="vertical" size={2}>
                <Tag color={asset.approved ? 'green' : 'default'}>
                  {asset.approved
                    ? intl.formatMessage({
                        id: 'pages.mcp.approved',
                        defaultMessage: '已批准',
                      })
                    : intl.formatMessage({
                        id: 'pages.mcp.notApproved',
                        defaultMessage: '未批准',
                      })}
                </Tag>
                <span
                  className={`inventory-signal ${
                    asset.observed ? 'is-ok' : 'is-gap'
                  }`}
                >
                  <i />
                  {asset.observed
                    ? intl.formatMessage({
                        id: 'pages.mcp.observed',
                        defaultMessage: '观察中',
                      })
                    : intl.formatMessage({
                        id: 'pages.mcp.removed',
                        defaultMessage: '已移除',
                      })}
                </span>
              </Space>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'component.assetCatalog.col.lastObserved',
              defaultMessage: '最近观测',
            }),
            key: 'last-observed',
            width: 100,
            render: (_, asset) => (
              <Tooltip title={fullTime(asset.last_observed_at)}>
                <span className="inventory-time">
                  {shortDate(asset.last_observed_at)}
                </span>
              </Tooltip>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.gateway.apps.col.action',
              defaultMessage: '操作',
            }),
            key: 'actions',
            width: 90,
            render: (_, asset) => {
              if (!selectable) return '—';
              const detection = detectionOf(riskIndex.get(asset.id));
              return (
                <Tooltip
                  title={
                    detection.state === 'not_assessed'
                      ? intl.formatMessage({
                          id: 'component.assetCatalog.submitScan',
                          defaultMessage: '提交一次 Skill 检测',
                        })
                      : intl.formatMessage({
                          id: 'component.assetCatalog.resubmitScan',
                          defaultMessage: '对该 Skill 重新提交检测',
                        })
                  }
                >
                  <Button
                    size="small"
                    type="link"
                    style={{ padding: 0 }}
                    onClick={() => setScanAsset(asset.id)}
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
                </Tooltip>
              );
            },
          },
        ]}
      />
      <PagedFooter list={list} pageSize={PAGE_SIZE} style={{ marginTop: 12 }} />

      <SkillDetailDrawer
        assetId={drawerId}
        open={Boolean(drawerId)}
        initialTab={drawerTab}
        initialSummary={drawerId ? riskIndex.get(drawerId) : undefined}
        onClose={closeDrawer}
        onChanged={reloadAll}
      />
    </>
  );
}
