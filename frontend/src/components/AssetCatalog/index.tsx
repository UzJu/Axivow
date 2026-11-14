import {
  FileTextOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { Link, request, useAccess } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Input,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import {
  AssetTypeBadge,
  AssetVersionPanel,
  ProductTag,
} from '@/components/AIInventory';
import { scopeLabel } from '@/components/AIInventory/model';
import { SkillPreviewDrawer } from '@/components/AIInventory/skill-preview';
import AssessmentCreateDrawer from '@/components/AssessmentCreateDrawer';
import { AssetRiskBadge } from '@/components/AssetRisk/AssetRiskBadge';
import AssetRiskPanel from '@/components/AssetRisk/AssetRiskPanel';
import {
  aggregateAssetRisks,
  riskApplicableIDs,
} from '@/components/AssetRisk/model';
import { useAssetRiskSummaries } from '@/components/AssetRisk/useAssetRiskSummaries';
import { PageHeading } from '@/components/SecurityPage';
import type { Asset, AssetDetail, List } from '@/services/ant-design-pro/api';
import { getAsset } from '@/services/ant-design-pro/api';
import type { Run } from '@/services/axivow/assessments';
import BatchAssessmentDrawer from './batch-drawer';

type CatalogKind = 'skills' | 'mcp' | 'models';
type CatalogAsset = Asset & { agent_product?: string };
type CatalogDetail = AssetDetail & { agent_product?: string };

const configs: Record<
  CatalogKind,
  { assetType: string; title: string; description: string }
> = {
  skills: {
    assetType: 'skill',
    title: 'Skill',
    description: '查看 Skill 内容、版本与来源。',
  },
  mcp: {
    assetType: 'mcp_server',
    title: 'MCP Server',
    description:
      '按 Server 汇总 MCP 资产与终端观测；工具清单未采集时不做推断。',
  },
  models: {
    assetType: 'model_endpoint',
    title: 'AI 模型',
    description: '汇总终端上采集到的模型端点与提供方配置。',
  },
};

function catalogName(asset: CatalogAsset): string {
  if (asset.asset_type !== 'skill') return asset.name;
  const cleaned = asset.name.replace(/^(codex:)?skill:/, '');
  const parts = cleaned.split('/').filter(Boolean);
  return parts[parts.length - 1] ?? cleaned;
}

export default function AssetCatalog({ kind }: { kind: CatalogKind }) {
  const config = configs[kind];
  const access = useAccess();
  const { message } = App.useApp();
  const selectable = config.assetType === 'skill' && access.canRunAssessments;
  const [scanAsset, setScanAsset] = useState<string>();
  const [created, setCreated] = useState<Run>();
  const [assets, setAssets] = useState<CatalogAsset[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [detail, setDetail] = useState<CatalogDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailOpen, setDetailOpen] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [selectedRowKeys, setSelectedRowKeys] = useState<string[]>([]);
  const [batchOpen, setBatchOpen] = useState(false);

  useEffect(() => {
    setSelectedRowKeys([]);
    setBatchOpen(false);
  }, [config.assetType]);

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError('');
    request<List<CatalogAsset>>(
      `/api/v1/assets?asset_type=${config.assetType}&limit=100`,
    )
      .then((data) => {
        if (active) setAssets(data.items ?? []);
      })
      .catch((err) => {
        if (active)
          setError(err instanceof Error ? err.message : '资产加载失败');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [config.assetType]);

  const visible = assets.filter((asset) =>
    [asset.name, asset.agent_product ?? '']
      .join(' ')
      .toLowerCase()
      .includes(query.toLowerCase()),
  );
  const allVisibleSelected =
    visible.length > 0 &&
    visible.every((asset) => selectedRowKeys.includes(asset.id));
  const selectedTargets = assets
    .filter((asset) => selectedRowKeys.includes(asset.id))
    .map((asset) => ({ id: asset.id, name: catalogName(asset) }));
  const {
    summaries: riskSummaries,
    loading: riskLoading,
    error: riskError,
    reload: reloadRisks,
  } = useAssetRiskSummaries(
    riskApplicableIDs(
      assets.map((asset) => ({
        asset_id: asset.id,
        asset_type: asset.asset_type,
      })),
    ),
  );
  const riskIndex = new Map(riskSummaries.map((item) => [item.asset_id, item]));

  const openDetail = async (asset: CatalogAsset) => {
    setDetail(null);
    setDetailOpen(true);
    setDetailLoading(true);
    try {
      setDetail((await getAsset(asset.id)) as CatalogDetail);
    } catch {
      setError('加载资产详情失败');
    } finally {
      setDetailLoading(false);
    }
  };

  return (
    <>
      {created && (
        <Alert
          type="success"
          title="检测任务已创建"
          closable={{ onClose: () => setCreated(undefined) }}
          action={
            <Link to={`/detection/skills/tasks/${created.id}`}>查看任务</Link>
          }
          style={{ marginBottom: 16 }}
        />
      )}
      <AssessmentCreateDrawer
        open={Boolean(scanAsset)}
        assetId={scanAsset}
        onClose={() => setScanAsset(undefined)}
        onCreated={setCreated}
      />
      <BatchAssessmentDrawer
        open={batchOpen}
        targets={selectedTargets}
        onClose={() => setBatchOpen(false)}
        onFinished={(summary) => {
          const skipped = [
            summary.skipped ? `跳过 ${summary.skipped} 个` : '',
            summary.failed ? `失败 ${summary.failed} 个` : '',
          ]
            .filter(Boolean)
            .join('，');
          if (skipped) {
            message.warning({
              content: `批量检测已提交：成功 ${summary.created} 个，${skipped}`,
              duration: 6,
            });
          } else {
            message.success({
              content: `批量检测已提交：成功创建 ${summary.created} 个任务`,
              duration: 6,
            });
          }
        }}
      />

      <PageHeading
        icon={<FileTextOutlined />}
        title={config.title}
        subtitle={config.description}
      />
      <div
        className="inventory-filters"
        style={{
          display: 'flex',
          flexWrap: 'wrap',
          alignItems: 'center',
          gap: 12,
        }}
      >
        <Input
          aria-label={`搜索 ${config.title}`}
          prefix={<SearchOutlined />}
          placeholder="搜索名称或 AI 产品"
          allowClear
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          style={{ width: 420, maxWidth: '100%' }}
        />
        <Typography.Text type="secondary" className="inventory-caption">
          {visible.length} 个资产
        </Typography.Text>
        {selectable && (
          <Space size={8} style={{ marginLeft: 'auto' }}>
            <Typography.Text type="secondary">
              已选 {selectedRowKeys.length} 个
            </Typography.Text>
            <Button
              size="small"
              disabled={!visible.length || allVisibleSelected}
              onClick={() =>
                setSelectedRowKeys((keys) =>
                  Array.from(
                    new Set([...keys, ...visible.map((asset) => asset.id)]),
                  ),
                )
              }
            >
              全选当前结果
            </Button>
            {selectedRowKeys.length > 0 && (
              <Button size="small" onClick={() => setSelectedRowKeys([])}>
                清空选择
              </Button>
            )}
            {selectedRowKeys.length > 0 && (
              <Button
                type="primary"
                size="small"
                icon={<SafetyCertificateOutlined />}
                onClick={() => setBatchOpen(true)}
              >
                批量检测（{selectedRowKeys.length}）
              </Button>
            )}
          </Space>
        )}
      </div>
      {error && (
        <Typography.Paragraph type="danger">{error}</Typography.Paragraph>
      )}
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title="风险摘要加载失败"
          description={`${riskError}。风险列显示“风险未加载”，不代表资产无风险。`}
          action={
            <Button size="small" onClick={reloadRisks}>
              重试
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      )}
      <Table<CatalogAsset>
        loading={loading}
        rowKey="id"
        dataSource={visible}
        rowSelection={
          selectable
            ? {
                selectedRowKeys,
                preserveSelectedRowKeys: true,
                onChange: (keys) => setSelectedRowKeys(keys.map(String)),
              }
            : undefined
        }
        pagination={{ pageSize: 20, hideOnSinglePage: true }}
        scroll={{ x: 880 }}
        locale={{
          emptyText: `暂无 ${config.title} 资产；终端 Agent 上报后会出现在这里`,
        }}
        columns={[
          {
            title: '资产',
            render: (_, asset) => (
              <button
                type="button"
                className="inventory-skill-link"
                onClick={() => void openDetail(asset)}
              >
                {catalogName(asset)}
              </button>
            ),
          },
          {
            title: '类型',
            width: 120,
            render: (_, asset) => <AssetTypeBadge type={asset.asset_type} />,
          },
          {
            title: 'AI 产品',
            width: 140,
            render: (_, asset) =>
              asset.agent_product ? (
                <ProductTag product={asset.agent_product} />
              ) : (
                <span className="inventory-muted">未归属</span>
              ),
          },
          {
            title: '状态',
            width: 150,
            render: (_, asset) => (
              <Space size={8} wrap>
                <span
                  className={`inventory-signal ${
                    asset.observed ? 'is-ok' : 'is-gap'
                  }`}
                >
                  <i />
                  {asset.observed ? '观察中' : '已移除'}
                </span>
                <Tag color={asset.approved ? 'green' : 'default'}>
                  {asset.approved ? '已批准' : '未批准'}
                </Tag>
              </Space>
            ),
          },
          {
            title: '风险',
            width: 230,
            render: (_, asset) => {
              const summary = riskIndex.get(asset.id);
              return (
                <AssetRiskBadge
                  aggregate={
                    summary ? aggregateAssetRisks([summary]) : undefined
                  }
                  loading={riskLoading}
                  error={riskError}
                />
              );
            },
          },
          { title: '创建时间', dataIndex: 'created_at', width: 180 },
          {
            title: '操作',
            width: 120,
            render: (_, asset) => (
              <Space size={4}>
                <Button size="small" onClick={() => void openDetail(asset)}>
                  详情
                </Button>
                {asset.asset_type === 'skill' && access.canRunAssessments && (
                  <Button
                    size="small"
                    type="link"
                    onClick={() => setScanAsset(asset.id)}
                  >
                    检测
                  </Button>
                )}
              </Space>
            ),
          },
        ]}
      />
      <Drawer
        open={detailOpen}
        onClose={() => setDetailOpen(false)}
        loading={detailLoading}
        title={detail ? catalogName(detail as CatalogAsset) : config.title}
        size="large"
        styles={{ wrapper: { width: 'min(900px, 100vw)' } }}
      >
        {detail && (
          <Space orientation="vertical" size="large" style={{ width: '100%' }}>
            <Descriptions
              column={2}
              items={[
                {
                  key: 'type',
                  label: '类型',
                  children: <AssetTypeBadge type={detail.asset_type} />,
                },
                {
                  key: 'product',
                  label: 'AI 产品',
                  children: detail.agent_product ? (
                    <ProductTag product={detail.agent_product} />
                  ) : (
                    '未归属'
                  ),
                },
                {
                  key: 'observed',
                  label: '状态',
                  children: detail.observed ? '观察中' : '已移除',
                },
                {
                  key: 'approved',
                  label: '批准',
                  children: detail.approved ? '已批准' : '未批准',
                },
                {
                  key: 'created',
                  label: '创建时间',
                  children: detail.created_at,
                },
              ]}
            />
            <AssetRiskPanel
              assetId={detail.id}
              initialSummary={riskIndex.get(detail.id)}
            />
            {detail.asset_type === 'skill' && (
              <Space wrap>
                <Button type="primary" onClick={() => setPreviewOpen(true)}>
                  查看内容
                </Button>
                <Link to={`/skills/${detail.id}`}>
                  <Button>最近报告</Button>
                </Link>
              </Space>
            )}
            <div>
              <Typography.Title level={5}>版本</Typography.Title>
              <AssetVersionPanel
                assetType={detail.asset_type}
                versions={detail.versions}
              />
            </div>
            <div>
              <Typography.Title level={5}>终端观测</Typography.Title>
              <Table
                size="small"
                rowKey={(row) =>
                  `${row.endpoint_id}:${row.source_scope}:${row.source_key}`
                }
                pagination={false}
                dataSource={detail.observations}
                columns={[
                  {
                    title: '终端',
                    render: (_, row) => (
                      <span className="inventory-mono">
                        {row.endpoint_id.slice(0, 8)}
                      </span>
                    ),
                  },
                  {
                    title: '来源',
                    render: (_, row) => scopeLabel(row.source_scope),
                  },
                  {
                    title: '路径',
                    ellipsis: true,
                    render: (_, row) => (
                      <span className="inventory-mono">
                        {row.source_path || '—'}
                      </span>
                    ),
                  },
                  { title: '状态', render: (_, row) => row.state },
                ]}
              />
            </div>
          </Space>
        )}
      </Drawer>
      <SkillPreviewDrawer
        assetId={detail?.asset_type === 'skill' ? detail.id : undefined}
        name={detail ? catalogName(detail as CatalogAsset) : ''}
        open={previewOpen}
        onClose={() => setPreviewOpen(false)}
      />
    </>
  );
}
