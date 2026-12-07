import {
  AppleFilled,
  DesktopOutlined,
  LinuxOutlined,
  WindowsFilled,
} from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import { ModalForm, ProFormSelect, ProFormText, ProTable } from '@ant-design/pro-components';
import { useModel } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Drawer,
  Dropdown,
  Input,
  Modal,
  Select,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import {
  AssetCounts,
  EndpointInventoryView,
  InventoryStats,
  ProductTag,
} from '@/components/AIInventory';
import {
  addressClassTone,
  modelAddressClassRows,
  modelAddressStatus,
} from '@/components/AIInventory/address-class';
import {
  assetRisksOf,
  endpointCoverageOverview,
  endpointCoverageState,
  groupAgents,
  groupInstallState,
  isProblemEndpointStatus,
  productGroups,
  productName,
  productNames,
} from '@/components/AIInventory/model';
import { AssetRiskBadge } from '@/components/AssetRisk/AssetRiskBadge';
import {
  aggregateAssetRisks,
  assetHasRiskSource,
  riskApplicableIDs,
} from '@/components/AssetRisk/model';
import { useAssetRiskSummaries } from '@/components/AssetRisk/useAssetRiskSummaries';
import { PageHeading } from '@/components/SecurityPage';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { AgentRelease, Endpoint } from '@/services/ant-design-pro/api';
import {
  createScanJob,
  createUninstallJob,
  createUpgradeJob,
  listAgentReleases,
  revokeEndpoint,
} from '@/services/ant-design-pro/api';
import type {
  EndpointInventorySummary,
  InventoryStats as InventoryStatsData,
} from '@/services/axivow/inventory';
import {
  getInventoryStats,
  listEndpointInventorySummaries,
  listEndpointsPage,
} from '@/services/axivow/inventory';
import InstallAgentDrawer from './install-drawer';
import RiskPanel from './risk-panel';
import type { EndpointInventory } from './service';
import { getEndpointInventory } from './service';
import './style.less';

const PAGE_SIZE = 10;

const osNames: Record<string, string> = {
  darwin: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

const statusColor: Record<string, string> = {
  online: 'green',
  offline: 'default',
  revoked: 'red',
  uninstalling: 'orange',
  uninstalled: 'green',
  uninstall_unconfirmed: 'orange',
  uninstall_lost: 'orange',
  uninstall_partial: 'orange',
  uninstall_failed: 'red',
  upgrading: 'blue',
};

const statusLabels: Record<string, string> = {
  online: '在线',
  offline: '离线',
  revoked: '已撤销',
  uninstalling: '端点已收件，等待核验',
  uninstalled: '已卸载',
  uninstall_unconfirmed: '卸载待核验',
  uninstall_lost: '卸载期间失联',
  uninstall_partial: '卸载清理未完成',
  uninstall_failed: '卸载失败',
  upgrading: '升级中',
};

const osIcons: Record<string, ReactNode> = {
  darwin: <AppleFilled />,
  windows: <WindowsFilled />,
  linux: <LinuxOutlined />,
};

/** Platform identity: vendor icon, readable OS name, and the arch it runs. */
function OSBadge({ os, architecture }: { os: string; architecture?: string }) {
  return (
    <span className="endpoint-os">
      <span className="endpoint-os-icon" aria-hidden>
        {osIcons[os] ?? <DesktopOutlined />}
      </span>
      <span>{osNames[os] ?? os}</span>
      {architecture ? (
        <span className="endpoint-arch">{architecture}</span>
      ) : null}
    </span>
  );
}

/** Filled dot + localised label; the dot carries the state colour. */
function StatusBadge({ status }: { status: string }) {
  return (
    <span className={`endpoint-status is-${status}`}>
      <i aria-hidden />
      {statusLabels[status] ?? status}
    </span>
  );
}

/** Version is evidence, not prose: monospace, with a v-prefix only when numeric. */
function AgentVersion({ version }: { version?: string }) {
  if (!version) return <Typography.Text type="secondary">—</Typography.Text>;
  return (
    <span className="endpoint-version">
      {/^\d/.test(version) ? `v${version}` : version}
    </span>
  );
}

function groupsForSummary(summary?: EndpointInventorySummary) {
  return groupAgents(summary?.assets ?? [], summary?.coverage ?? []);
}

function problemCount(statusCounts?: Record<string, number>) {
  if (!statusCounts) return 0;
  let total = 0;
  for (const [status, count] of Object.entries(statusCounts)) {
    if (isProblemEndpointStatus(status)) total += count;
  }
  return total;
}

export default function EndpointsPage() {
  const { message, modal } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 按钮可见性只是 UX；真正授权由 Backend 每个请求重新校验。
  const canUpdate = permissions.includes('endpoints:update');
  const canRevoke = permissions.includes('endpoints:revoke');
  const canEnroll = permissions.includes('endpoints:enroll');
  const [confirmAction, setConfirmAction] = useState<{
    kind: 'uninstall' | 'revoke';
    id: string;
    hostname: string;
  } | null>(null);
  const [confirmReason, setConfirmReason] = useState('');
  const [confirming, setConfirming] = useState(false);
  const inventoryRequest = useRef(0);
  const [query, setQuery] = useState('');
  const search = useDebouncedValue(query, 300);
  const [os, setOS] = useState<string>();
  const [status, setStatus] = useState<string>();
  const [product, setProduct] = useState<string>();
  const [stats, setStats] = useState<InventoryStatsData | null>(null);
  const [statsError, setStatsError] = useState('');
  const [summaries, setSummaries] = useState<
    Map<string, EndpointInventorySummary>
  >(new Map());
  const [summaryLoading, setSummaryLoading] = useState(false);
  const [summaryError, setSummaryError] = useState('');
  const [summaryRevision, setSummaryRevision] = useState(0);
  const [inventoryOpen, setInventoryOpen] = useState(false);
  const [installOpen, setInstallOpen] = useState(false);
  // 升级弹窗优先从发布索引选择与端点 os/arch 匹配的版本；索引不可用时回退手填。
  const [releases, setReleases] = useState<AgentRelease[]>([]);
  const [inventory, setInventory] = useState<EndpointInventory | null>(null);
  const [inventoryLoading, setInventoryLoading] = useState(false);
  const [endpointParam, setEndpointParam] = useDrawerParam('endpoint');
  const openedParam = useRef<string | undefined>(undefined);

  const list = usePagedList<Endpoint>({
    key: [search, os ?? '', status ?? '', product ?? ''].join('|'),
    fetcher: (cursor) =>
      listEndpointsPage({
        cursor,
        limit: PAGE_SIZE,
        q: search || undefined,
        os,
        status,
        agent_product: product,
      }),
  });

  const pageIds = list.items.map((endpoint) => endpoint.id).join(',');

  useEffect(() => {
    let alive = true;
    listAgentReleases()
      .then((result) => {
        if (alive) setReleases(result.items);
      })
      .catch(() => {
        if (alive) setReleases([]);
      });
    return () => {
      alive = false;
    };
  }, []);

  const releasesFor = (endpoint: Endpoint) =>
    releases.filter(
      (release) =>
        release.os === endpoint.os && release.arch === endpoint.architecture,
    );

  useEffect(() => {
    const ids = pageIds ? pageIds.split(',') : [];
    if (ids.length === 0) {
      setSummaries(new Map());
      setSummaryError('');
      setSummaryLoading(false);
      return;
    }
    let active = true;
    setSummaryLoading(true);
    listEndpointInventorySummaries(ids)
      .then((items) => {
        if (!active) return;
        setSummaries(
          new Map(items.map((item) => [item.endpoint_id, item])),
        );
        setSummaryError('');
      })
      .catch((error) => {
        if (!active) return;
        setSummaryError(
          error instanceof Error ? error.message : '端点清单摘要加载失败',
        );
      })
      .finally(() => {
        if (active) setSummaryLoading(false);
      });
    return () => {
      active = false;
    };
  }, [pageIds, summaryRevision]);

  const loadStats = async () => {
    try {
      setStats(await getInventoryStats());
      setStatsError('');
    } catch (error) {
      setStatsError(
        error instanceof Error ? error.message : '资产统计加载失败',
      );
    }
  };

  useEffect(() => {
    void loadStats();
  }, []);

  const refresh = () => {
    list.reload();
    void loadStats();
    setSummaryRevision((value) => value + 1);
  };

  const askScan = (endpoint: Endpoint) => {
    modal.confirm({
      title: '下发扫描任务',
      content: `向「${endpoint.hostname}」下发资产扫描。这只创建扫描任务，资产要等端点上报后才会更新。`,
      okText: '下发扫描',
      cancelText: '取消',
      onOk: async () => {
        try {
          await createScanJob(endpoint.id);
          message.success('扫描命令已下发，资产刷新后可见');
          setTimeout(refresh, 5000);
        } catch {
          message.error('扫描命令下发失败');
          throw new Error('扫描命令下发失败');
        }
      },
    });
  };

  const submitConfirm = async () => {
    if (!confirmAction) return;
    const reason = confirmReason.trim();
    if (!reason) {
      message.error('请填写原因');
      return;
    }
    setConfirming(true);
    try {
      if (confirmAction.kind === 'uninstall') {
        const job = await createUninstallJob(confirmAction.id, reason);
        message.success(
          job.status === 'pending_approval'
            ? '卸载请求已提交，等待审批'
            : '卸载请求已提交',
        );
      } else {
        await revokeEndpoint(confirmAction.id, reason);
        message.success('撤销请求已下发，端点回报前不会变成已撤销');
      }
      setConfirmAction(null);
      refresh();
    } catch {
      message.error(
        confirmAction.kind === 'uninstall'
          ? '卸载请求提交失败'
          : '撤销请求下发失败',
      );
    } finally {
      setConfirming(false);
    }
  };

  const pageAssets = useMemo(
    () =>
      list.items.flatMap(
        (endpoint) => summaries.get(endpoint.id)?.assets ?? [],
      ),
    [list.items, summaries],
  );
  const {
    summaries: riskSummaries,
    loading: riskLoading,
    error: riskError,
    reload: reloadRisks,
  } = useAssetRiskSummaries(riskApplicableIDs(pageAssets));
  const riskIndex = useMemo(
    () => new Map(riskSummaries.map((item) => [item.asset_id, item])),
    [riskSummaries],
  );

  const openInventory = async (id: string, syncUrl = true) => {
    const request = ++inventoryRequest.current;
    if (syncUrl) {
      openedParam.current = id;
      setEndpointParam(id);
    }
    setInventory(null);
    setInventoryOpen(true);
    setInventoryLoading(true);
    try {
      const result = await getEndpointInventory(id);
      if (request === inventoryRequest.current) setInventory(result);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '加载端点详情失败');
    } finally {
      if (request === inventoryRequest.current) setInventoryLoading(false);
    }
  };

  // Skill / 终端风险页通过 ?endpoint= 深链到该终端；关闭抽屉时清掉参数。
  useEffect(() => {
    if (!endpointParam || openedParam.current === endpointParam) return;
    openedParam.current = endpointParam;
    void openInventory(endpointParam, false);
  }, [endpointParam]);

  const columns: ProColumns<Endpoint>[] = [
    {
      title: '终端电脑',
      dataIndex: 'hostname',
      width: 150,
      ellipsis: true,
      render: (_, r) => (
        <Button
          type="link"
          style={{ paddingInline: 0 }}
          onClick={(e) => {
            e.stopPropagation();
            void openInventory(r.id);
          }}
        >
          {r.hostname}
        </Button>
      ),
    },
    {
      title: '采集覆盖',
      width: 82,
      render: (_, r) => {
        const host = summaries.get(r.id);
        if (!host && summaryLoading) {
          return <Typography.Text type="secondary">加载中</Typography.Text>;
        }
        const state = endpointCoverageState(host?.scopes);
        if (state === 'unknown')
          return <Typography.Text type="secondary">未上报</Typography.Text>;
        if (state === 'partial') {
          const overview = endpointCoverageOverview(host?.scopes);
          return (
            <Tooltip
              title={`${overview.incomplete}/${overview.total} 个范围未完成：${overview.firstReason}`}
            >
              <Typography.Text type="warning">部分</Typography.Text>
            </Tooltip>
          );
        }
        return <Typography.Text>完整</Typography.Text>;
      },
    },
    {
      title: 'AI Agent',
      width: 210,
      render: (_, r) => {
        const host = summaries.get(r.id);
        if (!host && summaryLoading) {
          return <Typography.Text type="secondary">加载中</Typography.Text>;
        }
        const products = productGroups(groupsForSummary(host));
        if (!products.length) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        const visible = products.slice(0, 2);
        const hidden = products.slice(2);
        return (
          <Space size={[4, 4]} wrap>
            {visible.map((group) => (
              <ProductTag
                key={group.id}
                product={group.id}
                installState={groupInstallState(group)}
              />
            ))}
            {hidden.length > 0 && (
              <Tooltip
                title={
                  <Space size={[4, 4]} wrap>
                    {products.map((group) => (
                      <ProductTag
                        key={group.id}
                        product={group.id}
                        installState={groupInstallState(group)}
                      />
                    ))}
                  </Space>
                }
              >
                <Tag style={{ marginInlineEnd: 0, cursor: 'default' }}>
                  +{hidden.length}
                </Tag>
              </Tooltip>
            )}
          </Space>
        );
      },
    },
    {
      title: '资产总览',
      width: 156,
      render: (_, r) => {
        const host = summaries.get(r.id);
        if (!host && summaryLoading) {
          return <Typography.Text type="secondary">加载中</Typography.Text>;
        }
        return <AssetCounts assets={host?.assets ?? []} />;
      },
    },
    {
      title: (
        <Tooltip title="汇总该终端上已观测资产的风险证据，取最高等级并分来源计数；不代表终端本身被执行了检测。">
          <span>风险</span>
        </Tooltip>
      ),
      width: 140,
      search: false,
      render: (_, r) => {
        const host = summaries.get(r.id);
        const summariesForHost = host ? assetRisksOf(riskIndex, host.assets) : [];
        return (
          <AssetRiskBadge
            aggregate={
              summariesForHost.length
                ? aggregateAssetRisks(summariesForHost)
                : undefined
            }
            loading={riskLoading}
            error={riskError}
            applicable={Boolean(
              host?.assets.some((asset) =>
                assetHasRiskSource(asset.asset_type),
              ),
            )}
          />
        );
      },
    },
    {
      title: '模型端点',
      width: 146,
      search: false,
      render: (_, r) => {
        const modelStatus = modelAddressStatus(
          summaries.get(r.id)?.assets ?? [],
        );
        if (!modelStatus.total) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        return (
          <Space size={[4, 4]} wrap>
            <span className="endpoint-model-total">
              {modelStatus.total} 个
            </span>
            {modelAddressClassRows(modelStatus).map((row) => (
              <Tag
                key={row.class}
                color={addressClassTone({ address_class: row.class })}
                style={{ marginInlineEnd: 0 }}
              >
                {row.label} {row.count}
              </Tag>
            ))}
            {modelStatus.relay > 0 && (
              <span className="inventory-signal is-gap">
                <i />
                需关注
              </span>
            )}
          </Space>
        );
      },
    },
    {
      title: '系统',
      dataIndex: 'os',
      width: 118,
      render: (_, r) => <OSBadge os={r.os} architecture={r.architecture} />,
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 78,
      render: (_, r) => <StatusBadge status={r.status} />,
    },
    {
      title: 'Agent 版本',
      dataIndex: 'agent_version',
      width: 88,
      search: false,
      render: (_, r) => <AgentVersion version={r.agent_version} />,
    },
    {
      title: '最后心跳',
      dataIndex: 'last_heartbeat_at',
      valueType: 'dateTime',
      width: 140,
      search: false,
    },
    {
      title: (
        <Tooltip title="端点本地尚未成功上报的事件队列长度；持续增长可能表示与 Backend 连接异常。">
          <span>待发送队列</span>
        </Tooltip>
      ),
      dataIndex: 'spool_depth',
      width: 68,
      search: false,
    },
    {
      title: '操作',
      valueType: 'option',
      width: 120,
      fixed: 'right',
      render: (_, r) => {
        const primary: ReactNode[] = [];
        const more: ReactNode[] = [];
        if (canUpdate) {
          primary.push(
            <Button
              key="scan"
              type="link"
              size="small"
              onClick={(e) => {
                e.stopPropagation();
                askScan(r);
              }}
            >
              立即扫描
            </Button>,
          );
          more.push(
            <ModalForm
              key="upgrade"
              title="升级端点"
              trigger={
                <Button
                  type="text"
                  size="small"
                  block
                  onClick={(e) => e.stopPropagation()}
                >
                  升级
                </Button>
              }
              onFinish={async (values) => {
                try {
                  await createUpgradeJob(
                    r.id,
                    (values as { release_version: string }).release_version,
                  );
                  message.success('升级任务已下发（pending）');
                  refresh();
                  return true;
                } catch {
                  message.error('升级任务下发失败');
                  return false;
                }
              }}
            >
              {releasesFor(r).length > 0 ? (
                <ProFormSelect
                  name="release_version"
                  label="目标版本"
                  rules={[{ required: true }]}
                  placeholder="选择发布索引中的版本"
                  options={releasesFor(r).map((release) => ({
                    label: `${release.version}（${release.os}/${release.arch}）`,
                    value: release.version,
                  }))}
                  fieldProps={{ showSearch: true }}
                />
              ) : (
                <ProFormText
                  name="release_version"
                  label="目标版本"
                  rules={[{ required: true }]}
                  placeholder="发布索引不可用，请手动输入版本号"
                />
              )}
            </ModalForm>,
          );
        }
        if (
          canRevoke &&
          !['revoked', 'uninstalled', 'uninstalling'].includes(r.status)
        ) {
          more.push(
            <Button
              key="uninstall"
              type="text"
              size="small"
              block
              onClick={(e) => {
                e.stopPropagation();
                setConfirmAction({
                  kind: 'uninstall',
                  id: r.id,
                  hostname: r.hostname,
                });
                setConfirmReason('');
              }}
            >
              卸载
            </Button>,
          );
        }
        if (canRevoke) {
          more.push(
            <Button
              key="revoke"
              type="text"
              size="small"
              block
              danger
              onClick={(e) => {
                e.stopPropagation();
                setConfirmAction({
                  kind: 'revoke',
                  id: r.id,
                  hostname: r.hostname,
                });
                setConfirmReason('管理员撤销');
              }}
            >
              撤销
            </Button>,
          );
        }
        return (
          <Space size={0} onClick={(e) => e.stopPropagation()}>
            {primary}
            {more.length > 0 && (
              <Dropdown
                menu={{ items: more.map((node, i) => ({ key: i, label: node })) }}
                trigger={['click']}
              >
                <Button type="link" size="small">
                  更多 ▾
                </Button>
              </Dropdown>
            )}
          </Space>
        );
      },
    },
  ];

  const productOptions = useMemo(() => {
    const seen = new Set<string>([
      ...(stats?.agent_products ?? []),
      ...Object.keys(productNames),
    ]);
    return [...seen].filter(Boolean);
  }, [stats?.agent_products]);

  const productInstallBreakdown = useMemo(() => {
    if (
      summaries.size === 0 ||
      (list.total !== undefined && list.total > list.items.length)
    ) {
      return undefined;
    }
    const installed = new Set<string>();
    const all = new Set<string>();
    for (const summary of summaries.values()) {
      for (const group of productGroups(groupsForSummary(summary))) {
        all.add(group.id);
        if (groupInstallState(group) !== 'config-only') {
          installed.add(group.id);
        }
      }
    }
    const configOnly = [...all].filter((id) => !installed.has(id));
    return {
      installed: installed.size,
      configOnly: configOnly.length,
    };
  }, [summaries, list.total, list.items.length]);

  return (
    <>
      <PageHeading
        icon={<DesktopOutlined />}
        title="终端资产"
        subtitle="从电脑终端追踪 AI Agent、扩展组件与运行证据"
      />
      <InventoryStats
        endpoints={list.total ?? stats?.endpoints ?? 0}
        agents={(stats?.agent_products ?? []).length}
        installedAgents={productInstallBreakdown?.installed}
        configOnlyAgents={productInstallBreakdown?.configOnly}
        components={stats?.components}
        unattributed={stats?.unattributed}
        online={stats?.status_counts.online ?? 0}
        problem={problemCount(stats?.status_counts)}
        modelStatus={
          stats
            ? {
                total: stats.model_total,
                relay: stats.model_relay,
                classes: stats.model_classes,
              }
            : undefined
        }
      />
      <Space wrap className="inventory-filters">
        <Input
          aria-label="搜索终端及资产"
          placeholder="搜索电脑、Agent、组件或路径"
          allowClear
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ width: 300 }}
        />
        <Select
          aria-label="操作系统"
          placeholder="全部系统"
          allowClear
          value={os}
          onChange={setOS}
          options={Object.entries(osNames).map(([value, label]) => ({
            value,
            label,
          }))}
          style={{ width: 140 }}
        />
        <Select
          aria-label="终端状态"
          placeholder="全部状态"
          allowClear
          value={status}
          onChange={setStatus}
          options={Object.keys(statusColor).map((value) => ({
            value,
            label: statusLabels[value] ?? value,
          }))}
          style={{ width: 140 }}
        />
        <Select
          aria-label="筛选 AI Agent"
          placeholder="全部 AI Agent"
          allowClear
          value={product}
          onChange={setProduct}
          options={productOptions.map((value) => ({
            value,
            label: productName(value),
          }))}
          style={{ width: 180 }}
        />
      </Space>
      {statsError && (
        <Alert
          type="warning"
          showIcon
          title="资产统计加载失败"
          description={`${statsError}。顶部统计可能不完整，列表数据不受影响。`}
          action={
            <Button size="small" onClick={() => void loadStats()}>
              重试
            </Button>
          }
        />
      )}
      {summaryError && (
        <Alert
          type="warning"
          showIcon
          title="端点清单摘要加载失败"
          description={`${summaryError}。覆盖、组件与模型列可能为空，不代表终端没有资产。`}
          action={
            <Button
              size="small"
              onClick={() => setSummaryRevision((value) => value + 1)}
            >
              重试
            </Button>
          }
        />
      )}
      {list.error && (
        <Alert
          type="error"
          showIcon
          title="端点列表加载失败"
          description={`${pagedFailureNote(list.error, list.lastSuccessAt)}当前列表不完整，不代表没有更多端点。`}
          action={
            <Button size="small" onClick={list.reload}>
              重试
            </Button>
          }
        />
      )}
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title="风险摘要加载失败"
          description={`${riskError}。风险列显示“风险未加载”，不代表终端无风险。`}
          action={
            <Button size="small" onClick={reloadRisks}>
              重试
            </Button>
          }
        />
      )}
      <ProTable<Endpoint>
        headerTitle="端点"
        rowKey="id"
        search={false}
        pagination={false}
        loading={list.loading}
        dataSource={list.items}
        scroll={{ x: 'max-content' }}
        columns={columns}
        onRow={(record) => ({
          onClick: () => {
            void openInventory(record.id);
          },
          style: { cursor: 'pointer' },
        })}
        toolBarRender={() => [
          <Button key="refresh" onClick={refresh}>
            刷新资产
          </Button>,
          canEnroll ? (
            <Button
              key="install"
              type="primary"
              onClick={() => setInstallOpen(true)}
            >
              注册并安装 Agent
            </Button>
          ) : null,
        ]}
      />
      <Space style={{ marginTop: 12 }}>
        <Button size="small" disabled={!list.hasPrev} onClick={list.prev}>
          上一页
        </Button>
        <Button size="small" disabled={!list.hasNext} onClick={list.next}>
          下一页
        </Button>
        <Typography.Text type="secondary">
          第 {list.page} 页
          {list.total === undefined ? '' : ` · 共 ${list.total} 台终端`}
        </Typography.Text>
      </Space>
      <InstallAgentDrawer
        open={installOpen}
        onClose={() => setInstallOpen(false)}
      />
      <Modal
        open={confirmAction !== null}
        title={confirmAction?.kind === 'revoke' ? '下发撤销' : '申请卸载'}
        okText={confirmAction?.kind === 'revoke' ? '下发撤销' : '提交审批'}
        cancelText="取消"
        okButtonProps={{
          danger: confirmAction?.kind === 'revoke',
        }}
        confirmLoading={confirming}
        destroyOnHidden
        onCancel={() => {
          if (!confirming) setConfirmAction(null);
        }}
        onOk={() => void submitConfirm()}
      >
        <Typography.Paragraph>
          {confirmAction?.kind === 'revoke'
            ? `撤销「${confirmAction.hostname}」的端点身份。请求下发不等于端点已经撤销，要等端点回报后状态才会变化。`
            : `申请卸载「${confirmAction?.hostname ?? ''}」。审批通过后平台发送命令。服务和进程退出需要独立核验。`}
        </Typography.Paragraph>
        <label htmlFor="endpoint-action-reason">原因</label>
        <Input.TextArea
          id="endpoint-action-reason"
          value={confirmReason}
          onChange={(event) => setConfirmReason(event.target.value)}
          rows={3}
          style={{ marginTop: 8 }}
        />
      </Modal>
      <Drawer
        open={inventoryOpen}
        onClose={() => {
          ++inventoryRequest.current;
          setInventoryOpen(false);
          setEndpointParam(undefined);
        }}
        title={inventory?.endpoint.hostname ?? '端点详情'}
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
        loading={inventoryLoading}
      >
        {inventory ? (
          <EndpointInventoryView
            key={inventory.endpoint.id}
            inventory={inventory}
            riskTab={
              <RiskPanel
                endpointId={inventory.endpoint.id}
                assets={inventory.assets}
              />
            }
          />
        ) : null}
      </Drawer>
    </>
  );
}
