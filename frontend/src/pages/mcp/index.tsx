import {
  ApartmentOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Input,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useIntl } from '@umijs/max';
import { useEffect, useRef, useState } from 'react';
import {
  AssetVersionPanel,
  EndpointInventoryView,
  ProductTag,
} from '@/components/AIInventory';
import {
  permissionLabel,
  productName,
  scopeLabel,
} from '@/components/AIInventory/model';
import { SecurityPage, StatStrip } from '@/components/SecurityPage';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import type { EndpointInventory } from '@/pages/endpoints/service';
import { getEndpointInventory } from '@/pages/endpoints/service';
import type { AssetDetail } from '@/services/ant-design-pro/api';
import { getAsset } from '@/services/ant-design-pro/api';
import type { McpServerRisk } from '@/services/axivow/mcp-risk';
import {
  loadMcpServerRisk,
  loadMcpServerRisks,
} from '@/services/axivow/mcp-risk';
import McpRiskPanel, { riskLevelTag } from './risk';
import type { McpServerRow, McpSummary, McpUsageRow } from './service';
import { loadMcpServers, loadMcpUsage } from './service';
import './style.less';

const PAGE_SIZE = 20;
const USAGE_PAGE_SIZE = 20;
const EMPTY_SUMMARY: McpSummary = {
  servers: 0,
  endpoints: 0,
  products: 0,
  coverage: 0,
  product_breakdown: [],
};

function serverName(row: McpServerRow) {
  return row.name.replace(/^(codex:)?mcp:/, '') || row.name;
}

/**
 * 同一 MCP Server 可能同时出现在 CLI 与桌面等多个配置目录，后端按资产
 * 上报时会得到多行。这里按规范化名称聚合为一行，来源资产保留在
 * `sources` 里：列表徽标提示多来源，使用明细合并展示全部路径。
 */
export type AggregatedMcpRow = McpServerRow & { sources: McpServerRow[] };

export function mergeServerRows(items: McpServerRow[]): AggregatedMcpRow[] {
  const byName = new Map<string, AggregatedMcpRow>();
  for (const row of items) {
    const key = serverName(row).toLowerCase();
    const existing = byName.get(key);
    if (!existing) {
      byName.set(key, { ...row, sources: [row] });
      continue;
    }
    existing.sources.push(row);
    const products = [...new Set([...existing.products, ...row.products])];
    existing.products = products;
    existing.endpoint_count = Math.max(
      existing.endpoint_count,
      row.endpoint_count,
    );
    existing.product_count = Math.max(products.length, row.product_count);
    existing.coverage_count = Math.max(
      existing.coverage_count,
      row.coverage_count,
    );
    existing.observed = existing.observed || row.observed;
    existing.approved = existing.approved || row.approved;
    if (row.updated_at > existing.updated_at) existing.updated_at = row.updated_at;
  }
  return [...byName.values()];
}

function productOptions(summary: McpSummary) {
  return summary.product_breakdown.map((facet) => ({
    value: facet.agent_product,
    label: `${productName(facet.agent_product)} · ${facet.count}`,
  }));
}

export default function MCPPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const [items, setItems] = useState<AggregatedMcpRow[]>([]);
  const [risks, setRisks] = useState<Record<string, McpServerRisk>>({});
  const [riskError, setRiskError] = useState('');
  const [summary, setSummary] = useState<McpSummary>(EMPTY_SUMMARY);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [product, setProduct] = useState<string>();
  const [endpointHost, setEndpointHost] = useState('');
  const [page, setPage] = useState(1);
  const [reloadKey, setReloadKey] = useState(0);

  const [detail, setDetail] = useState<AggregatedMcpRow | null>(null);
  const [detailRisk, setDetailRisk] = useState<McpServerRisk | null>(null);
  const [detailRiskLoading, setDetailRiskLoading] = useState(false);
  const [detailRiskError, setDetailRiskError] = useState('');
  const [versions, setVersions] = useState<AssetDetail | null>(null);
  const [versionsError, setVersionsError] = useState('');
  const [usage, setUsage] = useState<McpUsageRow[]>([]);
  const [usageTotal, setUsageTotal] = useState(0);
  const [usagePage, setUsagePage] = useState(1);
  const [usageQuery, setUsageQuery] = useState('');
  const [usageLoading, setUsageLoading] = useState(false);
  const [hostOpen, setHostOpen] = useState(false);
  const [hostInventory, setHostInventory] = useState<EndpointInventory | null>(
    null,
  );
  const [hostLoading, setHostLoading] = useState(false);

  const listRequest = useRef(0);
  const usageRequest = useRef(0);
  const hostRequest = useRef(0);
  const [mcpParam, setMcpParam] = useDrawerParam('mcp');
  const openedParam = useRef<string | undefined>(undefined);

  useEffect(() => {
    const request = ++listRequest.current;
    const timer = setTimeout(async () => {
      setLoading(true);
      setError('');
      const params = {
        q: query || undefined,
        agent_product: product,
        endpoint_hostname: endpointHost || undefined,
        limit: PAGE_SIZE,
        offset: (page - 1) * PAGE_SIZE,
      };
      const [listResult, riskResult] = await Promise.allSettled([
        loadMcpServers(params),
        loadMcpServerRisks(params),
      ]);
      if (request !== listRequest.current) return;
      if (listResult.status === 'fulfilled') {
        setItems(mergeServerRows(listResult.value.items ?? []));
        setSummary(listResult.value.summary ?? EMPTY_SUMMARY);
        setTotal(listResult.value.total ?? 0);
      } else {
        setError(
          listResult.reason instanceof Error
            ? listResult.reason.message
            : '加载失败',
        );
      }
      if (riskResult.status === 'fulfilled') {
        setRisks(
          Object.fromEntries(
            (riskResult.value.items ?? []).map((risk) => [risk.asset_id, risk]),
          ),
        );
        setRiskError('');
      } else {
        setRisks({});
        setRiskError(
          riskResult.reason instanceof Error
            ? riskResult.reason.message
            : '风险核对加载失败',
        );
      }
      setLoading(false);
    }, 250);
    return () => clearTimeout(timer);
  }, [query, product, endpointHost, page, reloadKey]);

  useEffect(() => {
    if (!detail) return;
    let active = true;
    setVersions(null);
    setVersionsError('');
    getAsset(detail.asset_id)
      .then((data) => {
        if (active) setVersions(data);
      })
      .catch((error) => {
        if (active)
          setVersionsError(
            error instanceof Error ? error.message : '版本加载失败',
          );
      });
    return () => {
      active = false;
    };
  }, [detail]);

  useEffect(() => {
    if (!detail) {
      setDetailRisk(null);
      setDetailRiskError('');
      return;
    }
    let active = true;
    setDetailRisk(null);
    setDetailRiskError('');
    setDetailRiskLoading(true);
    loadMcpServerRisk(detail.asset_id)
      .then((risk) => {
        if (active) setDetailRisk(risk);
      })
      .catch((error) => {
        if (active)
          setDetailRiskError(
            error instanceof Error ? error.message : '风险核对加载失败',
          );
      })
      .finally(() => {
        if (active) setDetailRiskLoading(false);
      });
    return () => {
      active = false;
    };
  }, [detail]);

  useEffect(() => {
    if (!detail) return;
    const request = ++usageRequest.current;
    const timer = setTimeout(async () => {
      setUsageLoading(true);
      try {
        // Load usage from all source assets and merge
        const allUsage = await Promise.all(
          detail.sources.map((src) =>
            loadMcpUsage(src.asset_id, {
              q: usageQuery || undefined,
              limit: USAGE_PAGE_SIZE * detail.sources.length,
              offset: 0,
            }),
          ),
        );
        if (request !== usageRequest.current) return;
        const merged = allUsage.flatMap((data) => data.items ?? []);
        // Deduplicate by endpoint_id + source_scope + agent_product
        const seen = new Set<string>();
        const unique = merged.filter((item) => {
          const key = `${item.endpoint_id}:${item.source_scope}:${item.agent_product}`;
          if (seen.has(key)) return false;
          seen.add(key);
          return true;
        });
        const start = (usagePage - 1) * USAGE_PAGE_SIZE;
        const page = unique.slice(start, start + USAGE_PAGE_SIZE);
        setUsage(page);
        setUsageTotal(unique.length);
      } catch {
        if (request === usageRequest.current) setUsage([]);
      } finally {
        if (request === usageRequest.current) setUsageLoading(false);
      }
    }, 250);
    return () => clearTimeout(timer);
  }, [detail, usageQuery, usagePage]);

  const openDetail = (row: AggregatedMcpRow, syncUrl = true) => {
    if (syncUrl) setMcpParam(row.asset_id);
    setDetail(row);
    setUsage([]);
    setUsageTotal(0);
    setUsagePage(1);
    setUsageQuery('');
  };

  // ?mcp=<asset_id> 深链到某个 MCP Server 详情。
  useEffect(() => {
    if (!mcpParam || openedParam.current === mcpParam) return;
    openedParam.current = mcpParam;
    loadMcpServers({ asset_id: mcpParam, limit: 1 })
      .then((response) => {
        const rawRow = response.items?.[0];
        if (!rawRow) return;
        const row: AggregatedMcpRow = { ...rawRow, sources: [rawRow] };
        setDetail(row);
        setUsage([]);
        setUsageTotal(0);
        setUsagePage(1);
        setUsageQuery('');
      })
      .catch(() => undefined);
  }, [mcpParam]);

  const openHost = async (endpointId: string, hostname: string) => {
    const request = ++hostRequest.current;
    setHostInventory(null);
    setHostOpen(true);
    setHostLoading(true);
    try {
      const inventory = await getEndpointInventory(endpointId);
      if (request === hostRequest.current) setHostInventory(inventory);
    } catch {
      message.error(`加载终端 ${hostname} 详情失败`);
    } finally {
      if (request === hostRequest.current) setHostLoading(false);
    }
  };

  return (
    <SecurityPage
      icon={<ApartmentOutlined />}
      title="MCP Server"
      subtitle="一行一个 MCP Server；使用规模在服务端聚合，详情里再按终端分页查看。"
    >
      <StatStrip
        items={[
          {
            key: 'servers',
            label: 'MCP Server',
            value: summary.servers,
            unit: '个',
          },
          {
            key: 'endpoints',
            label: '使用终端',
            value: summary.endpoints,
            unit: '台',
          },
          {
            key: 'products',
            label: 'AI 产品',
            value: summary.products,
            unit: '个',
          },
          {
            key: 'coverage',
            label: '覆盖缺口',
            value: summary.coverage,
            unit: '项',
            note: summary.coverage > 0 ? '存在未采集的工具清单' : undefined,
          },
        ]}
      />
      <Typography.Paragraph type="secondary" style={{ marginBottom: 12 }}>
        基于配置与清单的风险核对，不含代码级静态检测；未命中规则不代表安全。
        <Tooltip title="规则只读取已观测的审批状态、传输方式、启动命令、工具定义哈希和工具名；未覆盖工具描述语义、实现代码漏洞、实际调用行为、凭证与数据流和远程服务端实现。">
          <span style={{ marginInlineStart: 8, cursor: 'help' }}>检测口径</span>
        </Tooltip>
      </Typography.Paragraph>
      <Space wrap className="inventory-filters">
        <Input
          aria-label="搜索 MCP Server"
          prefix={<SearchOutlined />}
          placeholder="搜索 Server、命令或 URL"
          allowClear
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setPage(1);
          }}
          style={{ width: 300 }}
        />
        <Select
          aria-label="AI 产品"
          placeholder="全部 AI 产品"
          allowClear
          value={product}
          onChange={(value) => {
            setProduct(value);
            setPage(1);
          }}
          style={{ width: 190 }}
          options={productOptions(summary)}
        />
        <Input
          aria-label="终端主机名"
          prefix={<SearchOutlined />}
          placeholder="终端主机名"
          allowClear
          value={endpointHost}
          onChange={(event) => {
            setEndpointHost(event.target.value);
            setPage(1);
          }}
          style={{ width: 200 }}
        />
        <Button
          icon={<ReloadOutlined />}
          onClick={() => setReloadKey((key) => key + 1)}
          loading={loading}
        >
          刷新
        </Button>
      </Space>
      {error && (
        <Typography.Paragraph type="danger">
          MCP 加载失败：{error}
        </Typography.Paragraph>
      )}
      {riskError && !error && (
        <Typography.Paragraph type="warning">
          风险核对暂不可用：{riskError}（资产清单仍可正常查看）
        </Typography.Paragraph>
      )}
      <Table<AggregatedMcpRow>
        loading={loading}
        rowKey="asset_id"
        dataSource={items}
        size="small"
        scroll={{ x: 1010 }}
        pagination={{
          current: page,
          pageSize: PAGE_SIZE,
          total,
          showSizeChanger: false,
          showTotal: (count) => `共 ${count} 个 MCP Server`,
          onChange: setPage,
        }}
        locale={{
          emptyText:
            '没有匹配的 MCP Server；在 Claude Code 或 Codex 中配置 MCP 后，使用关系会显示在这里',
        }}
        columns={[
          {
            title: 'MCP Server',
            width: 260,
            render: (_, row) => (
              <div className="mcp-cell">
                <button
                  type="button"
                  className="mcp-server-link"
                  onClick={() => openDetail(row)}
                >
                  {serverName(row)}
                </button>
                {row.sources.length > 1 && (
                  <Tooltip
                    title={
                      <div>
                        <div style={{ marginBottom: 4 }}>此 Server 在多个来源中发现：</div>
                        {row.sources.map((s) => (
                          <div key={s.asset_id} style={{ fontSize: 12 }}>
                            {(s.products[0] ? productName(s.products[0]) : '未归属')} · {s.target || s.transport || s.asset_id}
                          </div>
                        ))}
                      </div>
                    }
                  >
                    <Tag color="blue" style={{ cursor: 'help', marginInlineEnd: 0 }}>
                      {row.sources.length} 个来源
                    </Tag>
                  </Tooltip>
                )}
                <span className="mcp-cell-meta">
                  {row.transport && (
                    <Tag className="mcp-transport">{row.transport}</Tag>
                  )}
                  {row.target && (
                    <span
                      className="inventory-mono mcp-cell-target"
                      title={row.target}
                    >
                      {row.target}
                    </span>
                  )}
                </span>
              </div>
            ),
          },
          {
            title: '使用规模',
            width: 250,
            render: (_, row) => (
              <div className="mcp-usage">
                <span className="mcp-usage-counts">
                  <b>{row.endpoint_count}</b> 台终端
                  <span className="mcp-usage-sep">·</span>
                  <b>{row.product_count}</b> 个 AI 产品
                </span>
                <span className="mcp-usage-products">
                  {row.products.slice(0, 3).map((id) => (
                    <ProductTag key={id} product={id} />
                  ))}
                  {row.products.length > 3 && (
                    <span className="inventory-muted">
                      +{row.products.length - 3}
                    </span>
                  )}
                </span>
              </div>
            ),
          },
          {
            title: '工具清单',
            width: 120,
            render: (_, row) => {
              const risk = risks[row.asset_id];
              if (!risk) {
                return row.coverage_count > 0 ? (
                  <span className="inventory-signal is-gap">
                    <i />
                    {row.coverage_count} 个采集缺口
                  </span>
                ) : (
                  <span className="inventory-muted">—</span>
                );
              }
              if (risk.tool_inventory === 'not_observed') {
                return (
                  <span className="inventory-signal is-gap">
                    <i />
                    清单未观测
                  </span>
                );
              }
              return risk.coverage_count > 0 ? (
                <span className="inventory-signal is-gap">
                  <i />
                  {risk.coverage_count} 个采集缺口
                </span>
              ) : (
                <span className="inventory-signal is-ok">
                  <i />
                  清单已采集
                </span>
              );
            },
          },
          {
            title: '风险核对',
            width: 150,
            render: (_, row) => {
              const risk = risks[row.asset_id];
              if (!risk) {
                return (
                  <span className="inventory-muted">
                    {riskError ? '暂不可用' : '—'}
                  </span>
                );
              }
              const level = riskLevelTag(risk.risk_level, risk.tool_inventory);
              return (
                <Space size={4} wrap>
                  <Tag color={level.color}>{level.label}</Tag>
                  <span className="inventory-muted">
                    {risk.finding_count} 项规则
                  </span>
                </Space>
              );
            },
          },
          {
            title: '观测 / 审批',
            width: 150,
            render: (_, row) => (
              <Space size={6} wrap>
                <span
                  className={`inventory-signal ${
                    row.observed ? 'is-ok' : 'is-gap'
                  }`}
                >
                  <i />
                  {row.observed ? '观察中' : '已移除'}
                </span>
                <Tag color={row.approved ? 'green' : 'default'}>
                  {row.approved ? '已批准' : '未批准'}
                </Tag>
              </Space>
            ),
          },
          {
            title: '操作',
            width: 80,
            render: (_, row) => (
              <Button size="small" onClick={() => openDetail(row)}>
                使用明细
              </Button>
            ),
          },
        ]}
      />
      <Drawer
        open={detail !== null}
        onClose={() => {
          setDetail(null);
          setMcpParam(undefined);
        }}
        title={detail ? serverName(detail) : 'MCP Server'}
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      >
        {detail && (
          <Tabs
            items={[
              {
                key: 'overview',
                label: '资产与使用',
                children: (
                  <Space
                    orientation="vertical"
                    size="large"
                    style={{ width: '100%' }}
                  >
                    <Descriptions
                      column={2}
                      items={[
                        {
                          key: 'usage',
                          label: '使用规模',
                          children: `${detail.endpoint_count} 台终端 · ${detail.product_count} 个 AI 产品`,
                        },
                        {
                          key: 'transport',
                          label: '传输方式',
                          children: detail.transport || '—',
                        },
                        {
                          key: 'target',
                          label: '启动命令 / 地址',
                          span: 2,
                          children: (
                            <span className="inventory-mono">
                              {detail.target || '—'}
                            </span>
                          ),
                        },
                        {
                          key: 'products',
                          label: 'AI 产品',
                          span: 2,
                          children: detail.products.length ? (
                            <Space size={4} wrap>
                              {detail.products.map((id) => (
                                <ProductTag key={id} product={id} />
                              ))}
                            </Space>
                          ) : (
                            <span className="inventory-muted">未归属</span>
                          ),
                        },
                        {
                          key: 'approved',
                          label: '审批',
                          children: detail.approved ? '已批准' : '未批准',
                        },
                        {
                          key: 'updated',
                          label: '最近更新',
                          children: detail.updated_at,
                        },
                      ]}
                    />
                    <div>
                      <div className="mcp-detail-head">
                        <Typography.Title level={5}>使用明细</Typography.Title>
                        <Input
                          aria-label="搜索使用明细"
                          prefix={<SearchOutlined />}
                          placeholder="搜索终端、AI 产品或来源"
                          allowClear
                          value={usageQuery}
                          onChange={(event) => {
                            setUsageQuery(event.target.value);
                            setUsagePage(1);
                          }}
                          style={{ width: 260 }}
                        />
                      </div>
                      <Table<McpUsageRow>
                        size="small"
                        rowKey={(row) =>
                          `${row.endpoint_id}:${row.source_scope}:${row.agent_product}`
                        }
                        loading={usageLoading}
                        dataSource={usage}
                        scroll={{ x: 760 }}
                        pagination={{
                          current: usagePage,
                          pageSize: USAGE_PAGE_SIZE,
                          total: usageTotal,
                          showSizeChanger: false,
                          showTotal: (count) => `共 ${count} 条`,
                          onChange: setUsagePage,
                        }}
                        columns={[
                          {
                            title: '终端',
                            render: (_, row) => (
                              <Space orientation="vertical" size={0}>
                                <button
                                  type="button"
                                  className="mcp-host-link"
                                  onClick={() =>
                                    void openHost(row.endpoint_id, row.hostname)
                                  }
                                >
                                  {row.hostname}
                                </button>
                                <Typography.Text
                                  type="secondary"
                                  style={{ fontSize: 12 }}
                                >
                                  {endpointOwnerText(row.endpoint_owner)
                                    ? intl.formatMessage(
                                        {
                                          id: 'component.endpointIdentity.owner',
                                          defaultMessage: '归属：{owner}',
                                        },
                                        {
                                          owner: endpointOwnerText(
                                            row.endpoint_owner,
                                          ),
                                        },
                                      )
                                    : intl.formatMessage({
                                        id: 'component.endpointIdentity.unregistered',
                                        defaultMessage: '归属：未登记',
                                      })}
                                </Typography.Text>
                              </Space>
                            ),
                          },
                          {
                            title: '状态',
                            width: 80,
                            render: (_, row) =>
                              row.endpoint_status === 'online'
                                ? '在线'
                                : '离线',
                          },
                          {
                            title: 'AI 产品',
                            width: 130,
                            render: (_, row) =>
                              row.agent_product ? (
                                <ProductTag product={row.agent_product} />
                              ) : (
                                <span className="inventory-muted">未归属</span>
                              ),
                          },
                          {
                            title: '来源',
                            width: 110,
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
                          {
                            title: '证据',
                            width: 90,
                            render: (_, row) =>
                              permissionLabel(row.permission_state),
                          },
                        ]}
                      />
                    </div>
                    <div>
                      <Typography.Title level={5}>配置版本</Typography.Title>
                      <AssetVersionPanel
                        assetType="mcp_server"
                        versions={versions?.versions ?? []}
                        error={versionsError}
                      />
                    </div>
                  </Space>
                ),
              },
              {
                key: 'risk',
                label: '风险核对',
                children: detailRisk ? (
                  <McpRiskPanel risk={detailRisk} />
                ) : detailRiskLoading ? (
                  <Typography.Text type="secondary">
                    正在加载风险核对…
                  </Typography.Text>
                ) : (
                  <Alert
                    type="warning"
                    showIcon
                    title="风险核对暂不可用"
                    description={detailRiskError || '接口未返回风险核对结果。'}
                  />
                ),
              },
            ]}
          />
        )}
      </Drawer>
      <Drawer
        open={hostOpen}
        onClose={() => {
          ++hostRequest.current;
          setHostOpen(false);
        }}
        loading={hostLoading}
        title={hostInventory?.endpoint.hostname ?? '终端详情'}
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
      >
        {hostInventory && (
          <EndpointInventoryView
            key={hostInventory.endpoint.id}
            inventory={hostInventory}
          />
        )}
      </Drawer>
    </SecurityPage>
  );
}
