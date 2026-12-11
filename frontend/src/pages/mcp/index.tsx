import {
  ApartmentOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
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

function productOptions(summary: McpSummary) {
  return summary.product_breakdown.map((facet) => ({
    value: facet.agent_product,
    label: `${productName(facet.agent_product)} · ${facet.count}`,
  }));
}

export default function MCPPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const [items, setItems] = useState<McpServerRow[]>([]);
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

  const [detail, setDetail] = useState<McpServerRow | null>(null);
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
        const loadedSummary = listResult.value.summary;
        setItems(listResult.value.items ?? []);
        // 旧版本 Backend 在无数据时可能返回 product_breakdown: null，统一补成空数组。
        setSummary({
          ...EMPTY_SUMMARY,
          ...loadedSummary,
          product_breakdown: loadedSummary?.product_breakdown ?? [],
        });
        setTotal(listResult.value.total ?? 0);
      } else {
        setError(
          listResult.reason instanceof Error
            ? listResult.reason.message
            : intl.formatMessage({
                id: 'pages.mcp.loadFailed',
                defaultMessage: '加载失败',
              }),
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
            : intl.formatMessage({
                id: 'pages.mcp.riskLoadFailed',
                defaultMessage: '风险核对加载失败',
              }),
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
            error instanceof Error
              ? error.message
              : intl.formatMessage({
                  id: 'pages.mcp.versionsLoadFailed',
                  defaultMessage: '版本加载失败',
                }),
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
            error instanceof Error
              ? error.message
              : intl.formatMessage({
                  id: 'pages.mcp.riskLoadFailed',
                  defaultMessage: '风险核对加载失败',
                }),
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
        const data = await loadMcpUsage(detail.asset_id, {
          q: usageQuery || undefined,
          limit: USAGE_PAGE_SIZE,
          offset: (usagePage - 1) * USAGE_PAGE_SIZE,
        });
        if (request !== usageRequest.current) return;
        setUsage(data.items ?? []);
        setUsageTotal(data.total ?? 0);
      } catch {
        if (request === usageRequest.current) setUsage([]);
      } finally {
        if (request === usageRequest.current) setUsageLoading(false);
      }
    }, 250);
    return () => clearTimeout(timer);
  }, [detail, usageQuery, usagePage]);

  const openDetail = (row: McpServerRow, syncUrl = true) => {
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
        const row = response.items?.[0];
        if (!row) return;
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
      message.error(
        intl.formatMessage(
          {
            id: 'pages.mcp.loadHostFailed',
            defaultMessage: '加载终端 {hostname} 详情失败',
          },
          { hostname },
        ),
      );
    } finally {
      if (request === hostRequest.current) setHostLoading(false);
    }
  };

  return (
    <SecurityPage
      icon={<ApartmentOutlined />}
      title="MCP Server"
      subtitle={intl.formatMessage({
        id: 'pages.mcp.subtitle',
        defaultMessage:
          '一行一个 MCP Server；使用规模在服务端聚合，详情里再按终端分页查看。',
      })}
    >
      <StatStrip
        items={[
          {
            key: 'servers',
            label: 'MCP Server',
            value: summary.servers,
            unit: intl.formatMessage({
              id: 'pages.mcp.unit.servers',
              defaultMessage: '个',
            }),
          },
          {
            key: 'endpoints',
            label: intl.formatMessage({
              id: 'pages.mcp.stat.endpoints',
              defaultMessage: '使用终端',
            }),
            value: summary.endpoints,
            unit: intl.formatMessage({
              id: 'pages.mcp.unit.endpoints',
              defaultMessage: '台',
            }),
          },
          {
            key: 'products',
            label: intl.formatMessage({
              id: 'pages.mcp.stat.products',
              defaultMessage: 'AI 产品',
            }),
            value: summary.products,
            unit: intl.formatMessage({
              id: 'pages.mcp.unit.products',
              defaultMessage: '个',
            }),
          },
          {
            key: 'coverage',
            label: intl.formatMessage({
              id: 'pages.mcp.stat.coverage',
              defaultMessage: '覆盖缺口',
            }),
            value: summary.coverage,
            unit: intl.formatMessage({
              id: 'pages.mcp.unit.items',
              defaultMessage: '项',
            }),
            note:
              summary.coverage > 0
                ? intl.formatMessage({
                    id: 'pages.mcp.stat.coverageNote',
                    defaultMessage: '存在未采集的工具清单',
                  })
                : undefined,
          },
        ]}
      />
      <Typography.Paragraph type="secondary" style={{ marginBottom: 12 }}>
        {intl.formatMessage({
          id: 'pages.mcp.intro',
          defaultMessage:
            '基于配置与清单的风险核对，不含代码级静态检测；未命中规则不代表安全。',
        })}
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.mcp.introTooltip',
            defaultMessage:
              '规则只读取已观测的审批状态、传输方式、启动命令、工具定义哈希和工具名；未覆盖工具描述语义、实现代码漏洞、实际调用行为、凭证与数据流和远程服务端实现。',
          })}
        >
          <span style={{ marginInlineStart: 8, cursor: 'help' }}>
            {intl.formatMessage({
              id: 'pages.mcp.risk.scope',
              defaultMessage: '检测口径',
            })}
          </span>
        </Tooltip>
      </Typography.Paragraph>
      <Space wrap className="inventory-filters">
        <Input
          aria-label={intl.formatMessage({
            id: 'pages.mcp.searchServerAria',
            defaultMessage: '搜索 MCP Server',
          })}
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.mcp.searchServerPlaceholder',
            defaultMessage: '搜索 Server、命令或 URL',
          })}
          allowClear
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setPage(1);
          }}
          style={{ width: 300 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.mcp.stat.products',
            defaultMessage: 'AI 产品',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.mcp.allProducts',
            defaultMessage: '全部 AI 产品',
          })}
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
          aria-label={intl.formatMessage({
            id: 'pages.mcp.hostnameAria',
            defaultMessage: '终端主机名',
          })}
          prefix={<SearchOutlined />}
          placeholder={intl.formatMessage({
            id: 'pages.mcp.hostnameAria',
            defaultMessage: '终端主机名',
          })}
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
          {intl.formatMessage({
            id: 'pages.mcp.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      </Space>
      {error && (
        <Typography.Paragraph type="danger">
          {intl.formatMessage(
            {
              id: 'pages.mcp.loadFailedInline',
              defaultMessage: 'MCP 加载失败：{error}',
            },
            { error },
          )}
        </Typography.Paragraph>
      )}
      {riskError && !error && (
        <Typography.Paragraph type="warning">
          {intl.formatMessage(
            {
              id: 'pages.mcp.riskUnavailableInline',
              defaultMessage:
                '风险核对暂不可用：{error}（资产清单仍可正常查看）',
            },
            { error: riskError },
          )}
        </Typography.Paragraph>
      )}
      <Table<McpServerRow>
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
          showTotal: (count) =>
            intl.formatMessage(
              {
                id: 'pages.mcp.totalServers',
                defaultMessage: '共 {count} 个 MCP Server',
              },
              { count },
            ),
          onChange: setPage,
        }}
        locale={{
          emptyText: intl.formatMessage({
            id: 'pages.mcp.emptyServers',
            defaultMessage:
              '没有匹配的 MCP Server；在 Claude Code 或 Codex 中配置 MCP 后，使用关系会显示在这里',
          }),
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
            title: intl.formatMessage({
              id: 'pages.mcp.col.usageScale',
              defaultMessage: '使用规模',
            }),
            width: 250,
            render: (_, row) => (
              <div className="mcp-usage">
                <span className="mcp-usage-counts">
                  <b>{row.endpoint_count}</b>
                  {intl.formatMessage({
                    id: 'pages.mcp.usageEndpoints',
                    defaultMessage: ' 台终端',
                  })}
                  <span className="mcp-usage-sep">·</span>
                  <b>{row.product_count}</b>
                  {intl.formatMessage({
                    id: 'pages.mcp.usageProducts',
                    defaultMessage: ' 个 AI 产品',
                  })}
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
            title: intl.formatMessage({
              id: 'pages.mcp.col.toolInventory',
              defaultMessage: '工具清单',
            }),
            width: 120,
            render: (_, row) => {
              const risk = risks[row.asset_id];
              if (!risk) {
                return row.coverage_count > 0 ? (
                  <span className="inventory-signal is-gap">
                    <i />
                    {intl.formatMessage(
                      {
                        id: 'pages.mcp.coverageGaps',
                        defaultMessage: '{count} 个采集缺口',
                      },
                      { count: row.coverage_count },
                    )}
                  </span>
                ) : (
                  <span className="inventory-muted">—</span>
                );
              }
              if (risk.tool_inventory === 'not_observed') {
                return (
                  <span className="inventory-signal is-gap">
                    <i />
                    {intl.formatMessage({
                      id: 'pages.mcp.inventoryNotObserved',
                      defaultMessage: '清单未观测',
                    })}
                  </span>
                );
              }
              return risk.coverage_count > 0 ? (
                <span className="inventory-signal is-gap">
                  <i />
                  {intl.formatMessage(
                    {
                      id: 'pages.mcp.coverageGaps',
                      defaultMessage: '{count} 个采集缺口',
                    },
                    { count: risk.coverage_count },
                  )}
                </span>
              ) : (
                <span className="inventory-signal is-ok">
                  <i />
                  {intl.formatMessage({
                    id: 'pages.mcp.inventoryObserved',
                    defaultMessage: '清单已采集',
                  })}
                </span>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.mcp.col.riskCheck',
              defaultMessage: '风险核对',
            }),
            width: 150,
            render: (_, row) => {
              const risk = risks[row.asset_id];
              if (!risk) {
                return (
                  <span className="inventory-muted">
                    {riskError
                      ? intl.formatMessage({
                          id: 'pages.mcp.temporarilyUnavailable',
                          defaultMessage: '暂不可用',
                        })
                      : '—'}
                  </span>
                );
              }
              const level = riskLevelTag(risk.risk_level, risk.tool_inventory);
              return (
                <Space size={4} wrap>
                  <Tag color={level.color}>{level.label}</Tag>
                  <span className="inventory-muted">
                    {intl.formatMessage(
                      {
                        id: 'pages.mcp.findingRules',
                        defaultMessage: '{count} 项规则',
                      },
                      { count: risk.finding_count },
                    )}
                  </span>
                </Space>
              );
            },
          },
          {
            title: intl.formatMessage({
              id: 'pages.mcp.col.observationApproval',
              defaultMessage: '观测 / 审批',
            }),
            width: 150,
            render: (_, row) => (
              <Space size={6} wrap>
                <span
                  className={`inventory-signal ${
                    row.observed ? 'is-ok' : 'is-gap'
                  }`}
                >
                  <i />
                  {row.observed
                    ? intl.formatMessage({
                        id: 'pages.mcp.observed',
                        defaultMessage: '观察中',
                      })
                    : intl.formatMessage({
                        id: 'pages.mcp.removed',
                        defaultMessage: '已移除',
                      })}
                </span>
                <Tag color={row.approved ? 'green' : 'default'}>
                  {row.approved
                    ? intl.formatMessage({
                        id: 'pages.mcp.approved',
                        defaultMessage: '已批准',
                      })
                    : intl.formatMessage({
                        id: 'pages.mcp.notApproved',
                        defaultMessage: '未批准',
                      })}
                </Tag>
              </Space>
            ),
          },
          {
            title: intl.formatMessage({
              id: 'pages.gateway.apps.col.action',
              defaultMessage: '操作',
            }),
            width: 80,
            render: (_, row) => (
              <Button size="small" onClick={() => openDetail(row)}>
                {intl.formatMessage({
                  id: 'pages.mcp.usageDetail',
                  defaultMessage: '使用明细',
                })}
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
                label: intl.formatMessage({
                  id: 'pages.mcp.tab.assetsUsage',
                  defaultMessage: '资产与使用',
                }),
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
                          label: intl.formatMessage({
                            id: 'pages.mcp.col.usageScale',
                            defaultMessage: '使用规模',
                          }),
                          children: intl.formatMessage(
                            {
                              id: 'pages.mcp.usageScaleValue',
                              defaultMessage:
                                '{endpoints} 台终端 · {products} 个 AI 产品',
                            },
                            {
                              endpoints: detail.endpoint_count,
                              products: detail.product_count,
                            },
                          ),
                        },
                        {
                          key: 'transport',
                          label: intl.formatMessage({
                            id: 'pages.mcp.transport',
                            defaultMessage: '传输方式',
                          }),
                          children: detail.transport || '—',
                        },
                        {
                          key: 'target',
                          label: intl.formatMessage({
                            id: 'pages.mcp.startCommandAddress',
                            defaultMessage: '启动命令 / 地址',
                          }),
                          span: 2,
                          children: (
                            <span className="inventory-mono">
                              {detail.target || '—'}
                            </span>
                          ),
                        },
                        {
                          key: 'products',
                          label: intl.formatMessage({
                            id: 'pages.mcp.stat.products',
                            defaultMessage: 'AI 产品',
                          }),
                          span: 2,
                          children: detail.products.length ? (
                            <Space size={4} wrap>
                              {detail.products.map((id) => (
                                <ProductTag key={id} product={id} />
                              ))}
                            </Space>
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
                          key: 'approved',
                          label: intl.formatMessage({
                            id: 'pages.mcp.approval',
                            defaultMessage: '审批',
                          }),
                          children: detail.approved
                            ? intl.formatMessage({
                                id: 'pages.mcp.approved',
                                defaultMessage: '已批准',
                              })
                            : intl.formatMessage({
                                id: 'pages.mcp.notApproved',
                                defaultMessage: '未批准',
                              }),
                        },
                        {
                          key: 'updated',
                          label: intl.formatMessage({
                            id: 'pages.mcp.lastUpdated',
                            defaultMessage: '最近更新',
                          }),
                          children: detail.updated_at,
                        },
                      ]}
                    />
                    <div>
                      <div className="mcp-detail-head">
                        <Typography.Title level={5}>
                          {intl.formatMessage({
                            id: 'pages.mcp.usageDetail',
                            defaultMessage: '使用明细',
                          })}
                        </Typography.Title>
                        <Input
                          aria-label={intl.formatMessage({
                            id: 'pages.mcp.searchUsageAria',
                            defaultMessage: '搜索使用明细',
                          })}
                          prefix={<SearchOutlined />}
                          placeholder={intl.formatMessage({
                            id: 'pages.mcp.searchUsagePlaceholder',
                            defaultMessage: '搜索终端、AI 产品或来源',
                          })}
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
                          showTotal: (count) =>
                            intl.formatMessage(
                              {
                                id: 'pages.gateway.apps.totalItems',
                                defaultMessage: '共 {total} 条',
                              },
                              { total: count },
                            ),
                          onChange: setUsagePage,
                        }}
                        columns={[
                          {
                            title: intl.formatMessage({
                              id: 'pages.mcp.col.endpoint',
                              defaultMessage: '终端',
                            }),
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
                            title: intl.formatMessage({
                              id: 'pages.gateway.apps.col.status',
                              defaultMessage: '状态',
                            }),
                            width: 80,
                            render: (_, row) =>
                              row.endpoint_status === 'online'
                                ? intl.formatMessage({
                                    id: 'pages.mcp.online',
                                    defaultMessage: '在线',
                                  })
                                : intl.formatMessage({
                                    id: 'pages.mcp.offline',
                                    defaultMessage: '离线',
                                  }),
                          },
                          {
                            title: intl.formatMessage({
                              id: 'pages.mcp.stat.products',
                              defaultMessage: 'AI 产品',
                            }),
                            width: 130,
                            render: (_, row) =>
                              row.agent_product ? (
                                <ProductTag product={row.agent_product} />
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
                              id: 'pages.mcp.col.source',
                              defaultMessage: '来源',
                            }),
                            width: 110,
                            render: (_, row) => scopeLabel(row.source_scope),
                          },
                          {
                            title: intl.formatMessage({
                              id: 'pages.mcp.col.path',
                              defaultMessage: '路径',
                            }),
                            ellipsis: true,
                            render: (_, row) => (
                              <span className="inventory-mono">
                                {row.source_path || '—'}
                              </span>
                            ),
                          },
                          {
                            title: intl.formatMessage({
                              id: 'pages.mcp.col.evidence',
                              defaultMessage: '证据',
                            }),
                            width: 90,
                            render: (_, row) =>
                              permissionLabel(row.permission_state),
                          },
                        ]}
                      />
                    </div>
                    <div>
                      <Typography.Title level={5}>
                        {intl.formatMessage({
                          id: 'pages.mcp.configVersions',
                          defaultMessage: '配置版本',
                        })}
                      </Typography.Title>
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
                label: intl.formatMessage({
                  id: 'pages.mcp.col.riskCheck',
                  defaultMessage: '风险核对',
                }),
                children: detailRisk ? (
                  <McpRiskPanel risk={detailRisk} />
                ) : detailRiskLoading ? (
                  <Typography.Text type="secondary">
                    {intl.formatMessage({
                      id: 'pages.mcp.loadingRisk',
                      defaultMessage: '正在加载风险核对…',
                    })}
                  </Typography.Text>
                ) : (
                  <Alert
                    type="warning"
                    showIcon
                    title={intl.formatMessage({
                      id: 'pages.mcp.riskUnavailable',
                      defaultMessage: '风险核对暂不可用',
                    })}
                    description={
                      detailRiskError ||
                      intl.formatMessage({
                        id: 'pages.mcp.riskUnavailableDescription',
                        defaultMessage: '接口未返回风险核对结果。',
                      })
                    }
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
        title={
          hostInventory?.endpoint.hostname ??
          intl.formatMessage({
            id: 'pages.mcp.endpointDetail',
            defaultMessage: '终端详情',
          })
        }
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
