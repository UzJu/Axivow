import {
  AppleFilled,
  DesktopOutlined,
  LinuxOutlined,
  WindowsFilled,
} from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Drawer,
  Input,
  Modal,
  Select,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  type Key,
  type ReactNode,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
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
  endpointCoverageLimitations,
  endpointCoverageOverview,
  endpointCoverageState,
  groupAgents,
  groupInstallState,
  isProblemEndpointStatus,
  productGroups,
  productName,
} from '@/components/AIInventory/model';
import { AssetRiskBadge } from '@/components/AssetRisk/AssetRiskBadge';
import {
  aggregateAssetRisks,
  assetHasRiskSource,
  riskApplicableIDs,
} from '@/components/AssetRisk/model';
import { useAssetRiskSummaries } from '@/components/AssetRisk/useAssetRiskSummaries';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import { pathLabel } from '@/pages/directory/model';
import type { AgentRelease } from '@/services/ant-design-pro/api';
import {
  createScanJob,
  createUninstallJob,
  listAgentReleases,
  revokeEndpoint,
} from '@/services/ant-design-pro/api';
import {
  type Department,
  type EndpointOwner,
  listDepartments,
} from '@/services/axivow/departments';
import type {
  EndpointInventorySummary,
  EndpointRow,
  InventoryStats as InventoryStatsData,
} from '@/services/axivow/inventory';
import {
  deleteEndpoint,
  getInventoryStats,
  listEndpointInventorySummaries,
  listEndpointsPage,
} from '@/services/axivow/inventory';
import DepartmentFilter, {
  type DepartmentFilterValue,
} from './department-filter';
import InstallAgentDrawer from './install-drawer';
import EndpointOwnershipCard, {
  EndpointDepartmentCell,
  EndpointOwnerCell,
} from './ownership-card';
import AssignDepartmentModal, { AssignOwnerModal } from './ownership-modals';
import RiskPanel from './risk-panel';
import type { EndpointInventory } from './service';
import { getEndpointInventory } from './service';
import EndpointUpgradeModal from './upgrade-modal';
import { AgentVersion, TargetVersion } from './version-cell';
import './style.less';

const PAGE_SIZE = 10;

const osNames: Record<string, string> = {
  darwin: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

const statusColor: Record<string, string> = {
  online: 'green',
  degraded: 'orange',
  offline: 'default',
  revoked: 'red',
  uninstalling: 'orange',
  uninstalled: 'default',
  uninstall_failed: 'red',
  uninstall_partial: 'orange',
  upgrading: 'blue',
  upgrade_pending: 'gold',
  upgrade_failed: 'red',
  rollback: 'purple',
};

type StatusDescriptor = { id: string; defaultMessage: string };

const statusLabels: Record<string, StatusDescriptor> = {
  online: {
    id: 'pages.endpoints.status.online',
    defaultMessage: '在线',
  },
  degraded: {
    id: 'pages.endpoints.status.degraded',
    defaultMessage: '异常',
  },
  offline: {
    id: 'pages.endpoints.status.offline',
    defaultMessage: '离线',
  },
  revoked: {
    id: 'pages.endpoints.status.revoked',
    defaultMessage: '已撤销',
  },
  uninstalling: {
    id: 'pages.endpoints.status.uninstalling',
    defaultMessage: '卸载中',
  },
  uninstalled: {
    id: 'pages.endpoints.status.uninstalled',
    defaultMessage: '已卸载',
  },
  uninstall_failed: {
    id: 'pages.endpoints.status.uninstallFailed',
    defaultMessage: '卸载失败',
  },
  uninstall_partial: {
    id: 'pages.endpoints.status.uninstallPartial',
    defaultMessage: '部分卸载',
  },
  upgrading: {
    id: 'pages.endpoints.status.upgrading',
    defaultMessage: '升级中',
  },
  upgrade_pending: {
    id: 'pages.endpoints.status.upgradePending',
    defaultMessage: '待升级',
  },
  upgrade_failed: {
    id: 'pages.endpoints.status.upgradeFailed',
    defaultMessage: '升级失败',
  },
  rollback: {
    id: 'pages.endpoints.status.rollback',
    defaultMessage: '回滚中',
  },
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
  const intl = useIntl();
  const descriptor = statusLabels[status];
  return (
    <span className={`endpoint-status is-${status}`}>
      <i aria-hidden />
      {descriptor ? intl.formatMessage(descriptor) : status}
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
  const intl = useIntl();
  const { message, modal } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  // 按钮可见性只是 UX；真正授权由 Backend 每个请求重新校验。
  const canUpdate = permissions.includes('endpoints:update');
  const canRevoke = permissions.includes('endpoints:revoke');
  const canDelete = permissions.includes('endpoints:delete');
  const canEnroll = permissions.includes('endpoints:enroll');
  const [confirmAction, setConfirmAction] = useState<{
    kind: 'uninstall' | 'revoke';
    id: string;
    hostname: string;
  } | null>(null);
  const [confirmReason, setConfirmReason] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<{
    id: string;
    hostname: string;
  } | null>(null);
  const [deleteReason, setDeleteReason] = useState('');
  const [deleting, setDeleting] = useState(false);
  const inventoryRequest = useRef(0);
  const [query, setQuery] = useState('');
  const search = useDebouncedValue(query, 300);
  const [os, setOS] = useState<string>();
  const [status, setStatus] = useState<string>();
  const [product, setProduct] = useState<string>();
  const [ownershipFilter, setOwnershipFilter] = useState<DepartmentFilterValue>(
    {
      include_descendants: true,
      unassigned: false,
    },
  );
  const [departments, setDepartments] = useState<Department[]>([]);
  const [departmentsLoading, setDepartmentsLoading] = useState(true);
  const [departmentsError, setDepartmentsError] = useState('');
  const [selectedRowKeys, setSelectedRowKeys] = useState<Key[]>([]);
  const [assignDeptIds, setAssignDeptIds] = useState<string[] | null>(null);
  const [assignOwnerIds, setAssignOwnerIds] = useState<string[] | null>(null);
  const [assignOwnerInitial, setAssignOwnerInitial] =
    useState<EndpointOwner | null>(null);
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

  const filterKey = [
    search,
    os ?? '',
    status ?? '',
    product ?? '',
    ownershipFilter.department_id ?? '',
    ownershipFilter.unassigned ? 'unassigned' : '',
    ownershipFilter.include_descendants ? 'descendants' : '',
  ].join('|');

  const list = usePagedList<EndpointRow>({
    key: filterKey,
    fetcher: (cursor) =>
      listEndpointsPage({
        cursor,
        limit: PAGE_SIZE,
        q: search || undefined,
        os,
        status,
        agent_product: product,
        department_id: ownershipFilter.unassigned
          ? undefined
          : ownershipFilter.department_id,
        include_descendants: ownershipFilter.department_id
          ? ownershipFilter.include_descendants
          : undefined,
        unassigned: ownershipFilter.unassigned || undefined,
      }),
  });

  // P1 只支持当前页多选；翻页或改筛选后清空，避免跨页误指派。
  useEffect(() => {
    setSelectedRowKeys([]);
  }, [filterKey, list.page]);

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

  const releasesFor = (endpoint: EndpointRow) =>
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
        setSummaries(new Map(items.map((item) => [item.endpoint_id, item])));
        setSummaryError('');
      })
      .catch((error) => {
        if (!active) return;
        setSummaryError(
          error instanceof Error
            ? error.message
            : intl.formatMessage({
                id: 'pages.endpoints.error.summaryLoad',
                defaultMessage: '端点清单摘要加载失败',
              }),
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
        error instanceof Error
          ? error.message
          : intl.formatMessage({
              id: 'pages.endpoints.error.statsLoad',
              defaultMessage: '资产统计加载失败',
            }),
      );
    }
  };

  useEffect(() => {
    void loadStats();
  }, []);

  const loadDepartments = async () => {
    setDepartmentsLoading(true);
    try {
      const result = await listDepartments();
      setDepartments(result.items);
      setDepartmentsError('');
    } catch (error) {
      setDepartmentsError(
        error instanceof Error
          ? error.message
          : intl.formatMessage({
              id: 'pages.endpoints.error.departmentsLoad',
              defaultMessage: '部门数据加载失败',
            }),
      );
    } finally {
      setDepartmentsLoading(false);
    }
  };

  useEffect(() => {
    void loadDepartments();
  }, []);

  const refreshInventory = async () => {
    if (!inventory) return;
    try {
      const result = await getEndpointInventory(inventory.endpoint.id);
      setInventory(result);
      list.reload();
      void loadDepartments();
    } catch (error) {
      message.error(
        error instanceof Error
          ? error.message
          : intl.formatMessage({
              id: 'pages.endpoints.error.refreshInventory',
              defaultMessage: '刷新端点详情失败',
            }),
      );
    }
  };

  const refresh = () => {
    list.reload();
    void loadStats();
    void loadDepartments();
    setSummaryRevision((value) => value + 1);
  };

  const askScan = (endpoint: EndpointRow) => {
    modal.confirm({
      title: intl.formatMessage({
        id: 'pages.endpoints.scan.confirmTitle',
        defaultMessage: '下发扫描任务',
      }),
      content: intl.formatMessage(
        {
          id: 'pages.endpoints.scan.confirmContent',
          defaultMessage:
            '向「{hostname}」下发资产扫描。这只创建扫描任务，资产要等端点上报后才会更新。',
        },
        { hostname: endpoint.hostname },
      ),
      okText: intl.formatMessage({
        id: 'pages.endpoints.scan.confirmOk',
        defaultMessage: '下发扫描',
      }),
      cancelText: intl.formatMessage({
        id: 'common.action.cancel',
        defaultMessage: '取消',
      }),
      onOk: async () => {
        try {
          await createScanJob(endpoint.id);
          message.success(
            intl.formatMessage({
              id: 'pages.endpoints.scan.success',
              defaultMessage: '扫描命令已下发，资产刷新后可见',
            }),
          );
          setTimeout(refresh, 5000);
        } catch {
          const failed = intl.formatMessage({
            id: 'pages.endpoints.scan.failed',
            defaultMessage: '扫描命令下发失败',
          });
          message.error(failed);
          throw new Error(failed);
        }
      },
    });
  };

  const submitConfirm = async () => {
    if (!confirmAction) return;
    const reason = confirmReason.trim();
    if (!reason) {
      message.error(
        intl.formatMessage({
          id: 'pages.endpoints.confirm.reasonRequired',
          defaultMessage: '请填写原因',
        }),
      );
      return;
    }
    setConfirming(true);
    try {
      if (confirmAction.kind === 'uninstall') {
        await createUninstallJob(confirmAction.id, reason);
        message.success(
          intl.formatMessage({
            id: 'pages.endpoints.confirm.uninstallDispatched',
            defaultMessage: '卸载任务已下发，端点回报前不会变成已卸载',
          }),
        );
      } else {
        await revokeEndpoint(confirmAction.id, reason);
        message.success(
          intl.formatMessage({
            id: 'pages.endpoints.confirm.revokeDispatched',
            defaultMessage: '撤销请求已下发，端点回报前不会变成已撤销',
          }),
        );
      }
      setConfirmAction(null);
      refresh();
    } catch {
      message.error(
        confirmAction.kind === 'uninstall'
          ? intl.formatMessage({
              id: 'pages.endpoints.confirm.uninstallFailed',
              defaultMessage: '卸载任务下发失败',
            })
          : intl.formatMessage({
              id: 'pages.endpoints.confirm.revokeFailed',
              defaultMessage: '撤销请求下发失败',
            }),
      );
    } finally {
      setConfirming(false);
    }
  };

  const submitDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await deleteEndpoint(deleteTarget.id, deleteReason.trim() || undefined);
      message.success(
        intl.formatMessage({
          id: 'pages.endpoints.delete.success',
          defaultMessage: '终端已删除',
        }),
      );
      setDeleteTarget(null);
      setDeleteReason('');
      refresh();
    } catch (error) {
      message.error(
        error instanceof Error && error.message
          ? error.message
          : intl.formatMessage({
              id: 'pages.endpoints.delete.failed',
              defaultMessage: '删除失败：仅已撤销或已卸载的终端可以删除',
            }),
      );
    } finally {
      setDeleting(false);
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
    if (syncUrl) setEndpointParam(id);
    setInventory(null);
    setInventoryOpen(true);
    setInventoryLoading(true);
    try {
      const result = await getEndpointInventory(id);
      if (request === inventoryRequest.current) setInventory(result);
    } catch (err) {
      message.error(
        err instanceof Error
          ? err.message
          : intl.formatMessage({
              id: 'pages.endpoints.error.inventoryLoad',
              defaultMessage: '加载端点详情失败',
            }),
      );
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

  const columns: ProColumns<EndpointRow>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.hostname',
        defaultMessage: '终端电脑',
      }),
      dataIndex: 'hostname',
      width: 160,
      ellipsis: true,
      render: (_, r) => (
        <Tooltip title={r.hostname}>
          <Button
            type="link"
            style={{
              maxWidth: '100%',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
              whiteSpace: 'nowrap',
              display: 'inline-block',
              verticalAlign: 'bottom',
            }}
            onClick={(e) => {
              e.stopPropagation();
              void openInventory(r.id);
            }}
          >
            {r.hostname}
          </Button>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.owner',
        defaultMessage: '用户名',
      }),
      width: 120,
      search: false,
      render: (_, r) => (
        <EndpointOwnerCell
          endpoint={r}
          canUpdate={canUpdate}
          onEdit={() => {
            setAssignOwnerInitial(r.owner ?? null);
            setAssignOwnerIds([r.id]);
          }}
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.department',
        defaultMessage: '部门',
      }),
      width: 180,
      search: false,
      render: (_, r) => (
        <EndpointDepartmentCell
          endpoint={r}
          canUpdate={canUpdate}
          onAssign={() => setAssignDeptIds([r.id])}
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.coverage',
        defaultMessage: '采集覆盖',
      }),
      width: 110,
      render: (_, r) => {
        const host = summaries.get(r.id);
        if (!host && summaryLoading) {
          return (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'common.status.loading',
                defaultMessage: '加载中',
              })}
            </Typography.Text>
          );
        }
        const state = endpointCoverageState(host?.scopes);
        if (state === 'unknown')
          return (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.endpoints.coverage.unknown',
                defaultMessage: '未上报',
              })}
            </Typography.Text>
          );
        if (state === 'limited') {
          const limits = endpointCoverageLimitations(host?.scopes);
          return (
            <Tooltip
              title={intl.formatMessage(
                {
                  id: 'pages.endpoints.coverage.limitedTooltip',
                  defaultMessage: '{count} 项平台限制，不是漏扫：{reason}',
                },
                { count: limits.count, reason: limits.firstReason },
              )}
            >
              <Typography.Text type="success">
                {intl.formatMessage({
                  id: 'pages.endpoints.coverage.limited',
                  defaultMessage: '覆盖完成',
                })}
                <Typography.Text type="secondary">
                  {intl.formatMessage(
                    {
                      id: 'pages.endpoints.coverage.limitedSuffix',
                      defaultMessage: '（{count} 项平台限制）',
                    },
                    { count: limits.count },
                  )}
                </Typography.Text>
              </Typography.Text>
            </Tooltip>
          );
        }
        if (state === 'partial') {
          const overview = endpointCoverageOverview(host?.scopes);
          return (
            <Tooltip
              title={intl.formatMessage(
                {
                  id: 'pages.endpoints.coverage.partialTooltip',
                  defaultMessage: '{incomplete} 个范围未完成：{reason}',
                },
                {
                  incomplete: overview.incomplete,
                  reason: overview.firstReason,
                },
              )}
            >
              <Typography.Text type="warning">
                {intl.formatMessage({
                  id: 'pages.endpoints.coverage.partial',
                  defaultMessage: '部分',
                })}
              </Typography.Text>
            </Tooltip>
          );
        }
        return (
          <Typography.Text type="success">
            {intl.formatMessage({
              id: 'pages.endpoints.coverage.complete',
              defaultMessage: '完整',
            })}
          </Typography.Text>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.agent',
        defaultMessage: 'AI Agent',
      }),
      width: 250,
      render: (_, r) => {
        const host = summaries.get(r.id);
        if (!host && summaryLoading) {
          return (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'common.status.loading',
                defaultMessage: '加载中',
              })}
            </Typography.Text>
          );
        }
        // 仅有配置/指令文件、未检测到安装的产品不算已安装 Agent，不在此列展示。
        const products = productGroups(groupsForSummary(host)).filter(
          (group) => groupInstallState(group) !== 'config-only',
        );
        return products.length ? (
          <Space size={[4, 4]} wrap>
            {products.map((group) => (
              <ProductTag key={group.id} product={group.id} />
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">—</Typography.Text>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.assets',
        defaultMessage: '资产总览',
      }),
      width: 160,
      render: (_, r) => {
        const host = summaries.get(r.id);
        if (!host && summaryLoading) {
          return (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'common.status.loading',
                defaultMessage: '加载中',
              })}
            </Typography.Text>
          );
        }
        return <AssetCounts assets={host?.assets ?? []} />;
      },
    },
    {
      title: (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.endpoints.column.riskTooltip',
            defaultMessage:
              '汇总该终端上已观测资产的风险证据，取最高等级并分来源计数；不代表终端本身被执行了检测。',
          })}
        >
          <span>
            {intl.formatMessage({
              id: 'pages.endpoints.column.risk',
              defaultMessage: '风险',
            })}
          </span>
        </Tooltip>
      ),
      width: 190,
      search: false,
      render: (_, r) => {
        const host = summaries.get(r.id);
        const summariesForHost = host
          ? assetRisksOf(riskIndex, host.assets)
          : [];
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
      title: intl.formatMessage({
        id: 'pages.endpoints.column.model',
        defaultMessage: '模型端点',
      }),
      width: 180,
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
              {intl.formatMessage(
                {
                  id: 'pages.endpoints.model.total',
                  defaultMessage: '{count} 个',
                },
                { count: modelStatus.total },
              )}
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
                {intl.formatMessage({
                  id: 'pages.endpoints.model.attention',
                  defaultMessage: '需关注',
                })}
              </span>
            )}
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.os',
        defaultMessage: '系统',
      }),
      dataIndex: 'os',
      width: 160,
      render: (_, r) => <OSBadge os={r.os} architecture={r.architecture} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      width: 90,
      ellipsis: true,
      render: (_, r) => <StatusBadge status={r.status} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.agentVersion',
        defaultMessage: 'Agent 版本',
      }),
      dataIndex: 'agent_version',
      width: 100,
      search: false,
      render: (_, r) => <AgentVersion version={r.agent_version} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.targetVersion',
        defaultMessage: '目标版本',
      }),
      dataIndex: 'target_agent_version',
      width: 150,
      search: false,
      render: (_, r) => (
        <TargetVersion
          actual={r.agent_version}
          target={r.target_agent_version}
          upgrade={r.upgrade}
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.lastHeartbeat',
        defaultMessage: '最后心跳',
      }),
      dataIndex: 'last_heartbeat_at',
      valueType: 'dateTime',
      width: 150,
      search: false,
    },
    {
      title: (
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.endpoints.column.spoolTooltip',
            defaultMessage:
              '端点本地尚未成功上报的事件队列长度；持续增长可能表示与 Backend 连接异常。',
          })}
        >
          <span>
            {intl.formatMessage({
              id: 'pages.endpoints.column.spool',
              defaultMessage: '待发送队列',
            })}
          </span>
        </Tooltip>
      ),
      dataIndex: 'spool_depth',
      width: 70,
      search: false,
    },
    {
      title: intl.formatMessage({
        id: 'pages.endpoints.column.actions',
        defaultMessage: '操作',
      }),
      valueType: 'option',
      width: 190,
      render: (_, r) => {
        const actions: ReactNode[] = [];
        if (canUpdate) {
          actions.push(
            <Button
              key="scan"
              type="link"
              size="small"
              onClick={(e) => {
                e.stopPropagation();
                askScan(r);
              }}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.scan',
                defaultMessage: '立即扫描',
              })}
            </Button>,
          );
          actions.push(
            <EndpointUpgradeModal
              key="upgrade"
              endpoint={r}
              releases={releasesFor(r)}
              onSuccess={refresh}
              trigger={
                <Button
                  type="link"
                  size="small"
                  onClick={(e) => e.stopPropagation()}
                >
                  {intl.formatMessage({
                    id: 'pages.endpoints.action.upgrade',
                    defaultMessage: '升级',
                  })}
                </Button>
              }
            />,
          );
          actions.push(
            <Button
              key="uninstall"
              type="link"
              size="small"
              onClick={(e) => {
                e.stopPropagation();
                setConfirmAction({
                  kind: 'uninstall',
                  id: r.id,
                  hostname: r.hostname,
                });
                setConfirmReason(
                  intl.formatMessage({
                    id: 'pages.endpoints.confirm.defaultReasonUninstall',
                    defaultMessage: '管理员下发卸载',
                  }),
                );
              }}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.uninstall',
                defaultMessage: '卸载',
              })}
            </Button>,
          );
        }
        if (canRevoke) {
          actions.push(
            <Button
              key="revoke"
              type="link"
              size="small"
              danger
              onClick={(e) => {
                e.stopPropagation();
                setConfirmAction({
                  kind: 'revoke',
                  id: r.id,
                  hostname: r.hostname,
                });
                setConfirmReason(
                  intl.formatMessage({
                    id: 'pages.endpoints.confirm.defaultReasonRevoke',
                    defaultMessage: '管理员撤销',
                  }),
                );
              }}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.revoke',
                defaultMessage: '撤销',
              })}
            </Button>,
          );
        }
        if (
          canDelete &&
          (r.status === 'revoked' || r.status === 'uninstalled')
        ) {
          actions.push(
            <Button
              key="delete"
              type="link"
              size="small"
              danger
              onClick={(e) => {
                e.stopPropagation();
                setDeleteTarget({ id: r.id, hostname: r.hostname });
                setDeleteReason('');
              }}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.delete',
                defaultMessage: '删除',
              })}
            </Button>,
          );
        }
        return actions;
      },
    },
  ];

  const productOptions = stats?.agent_products ?? [];
  const selectedDepartment = departments.find(
    (department) => department.id === ownershipFilter.department_id,
  );
  const ownershipFilterSummary = ownershipFilter.unassigned
    ? intl.formatMessage({
        id: 'pages.endpoints.departmentFilter.unassigned',
        defaultMessage: '未归属终端',
      })
    : selectedDepartment
      ? `${pathLabel(selectedDepartment)}${
          ownershipFilter.include_descendants
            ? intl.formatMessage({
                id: 'pages.endpoints.filter.includeChildrenSuffix',
                defaultMessage: '（含子部门）',
              })
            : ''
        }`
      : '';

  return (
    <>
      <PageHeading
        icon={<DesktopOutlined />}
        title={intl.formatMessage({
          id: 'pages.endpoints.title',
          defaultMessage: '终端资产',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.endpoints.subtitle',
          defaultMessage:
            '从终端电脑追踪 AI Agent、扩展组件与运行证据；用户名与部门归属在这里维护。',
        })}
      />
      <InventoryStats
        endpoints={list.total ?? stats?.endpoints ?? 0}
        agents={productOptions.length}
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
          aria-label={intl.formatMessage({
            id: 'pages.endpoints.filter.searchAria',
            defaultMessage: '搜索终端及资产',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.filter.searchPlaceholder',
            defaultMessage: '搜索终端、用户名、Agent 或路径',
          })}
          allowClear
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ width: 280 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.endpoints.filter.osAria',
            defaultMessage: '操作系统',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.filter.osPlaceholder',
            defaultMessage: '全部系统',
          })}
          allowClear
          value={os}
          onChange={setOS}
          options={Object.entries(osNames).map(([value, label]) => ({
            value,
            label,
          }))}
          style={{ width: 130 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.endpoints.filter.statusAria',
            defaultMessage: '终端状态',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.filter.statusPlaceholder',
            defaultMessage: '全部状态',
          })}
          allowClear
          value={status}
          onChange={setStatus}
          options={Object.keys(statusColor).map((value) => ({
            value,
            label: statusLabels[value]
              ? intl.formatMessage(statusLabels[value])
              : value,
          }))}
          style={{ width: 130 }}
        />
        <Select
          aria-label={intl.formatMessage({
            id: 'pages.endpoints.filter.productAria',
            defaultMessage: '筛选 AI Agent',
          })}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.filter.productPlaceholder',
            defaultMessage: '全部 AI Agent',
          })}
          allowClear
          value={product}
          onChange={setProduct}
          options={productOptions.map((value) => ({
            value,
            label: productName(value),
          }))}
          style={{ width: 160 }}
        />
        <DepartmentFilter
          departments={departments}
          value={ownershipFilter}
          onChange={setOwnershipFilter}
          loading={departmentsLoading}
          error={departmentsError}
        />
        {ownershipFilterSummary ? (
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'pages.endpoints.filter.current',
                defaultMessage: '当前筛选：{summary}',
              },
              { summary: ownershipFilterSummary },
            )}
          </Typography.Text>
        ) : null}
      </Space>
      {departmentsError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.departmentsTitle',
            defaultMessage: '部门数据加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.departmentsDesc',
              defaultMessage:
                '{error}。暂时无法按部门筛选或批量指派，终端列表不受影响。',
            },
            { error: departmentsError },
          )}
          action={
            <Button size="small" onClick={() => void loadDepartments()}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {statsError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.statsTitle',
            defaultMessage: '资产统计加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.statsDesc',
              defaultMessage: '{error}。顶部统计可能不完整，列表数据不受影响。',
            },
            { error: statsError },
          )}
          action={
            <Button size="small" onClick={() => void loadStats()}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {summaryError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.summaryTitle',
            defaultMessage: '端点清单摘要加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.summaryDesc',
              defaultMessage:
                '{error}。覆盖、组件与模型列可能为空，不代表终端没有资产。',
            },
            { error: summaryError },
          )}
          action={
            <Button
              size="small"
              onClick={() => setSummaryRevision((value) => value + 1)}
            >
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {list.error && (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.listTitle',
            defaultMessage: '端点列表加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.listDesc',
              defaultMessage: '{note}当前列表不完整，不代表没有更多端点。',
            },
            { note: pagedFailureNote(list.error, list.lastSuccessAt) },
          )}
          action={
            <Button size="small" onClick={list.reload}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {riskError && (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.endpoints.alert.riskTitle',
            defaultMessage: '风险摘要加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.endpoints.alert.riskDesc',
              defaultMessage:
                '{error}。风险列显示“风险未加载”，不代表终端无风险。',
            },
            { error: riskError },
          )}
          action={
            <Button size="small" onClick={reloadRisks}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      )}
      {canUpdate && selectedRowKeys.length > 0 ? (
        <div className="endpoint-selection-bar">
          <span>
            {intl.formatMessage({
              id: 'pages.endpoints.selection.selectedPrefix',
              defaultMessage: '已选',
            })}{' '}
            <b>{selectedRowKeys.length}</b>{' '}
            {intl.formatMessage({
              id: 'pages.endpoints.selection.selectedSuffix',
              defaultMessage: '台终端',
            })}
          </span>
          <Space wrap>
            <Button
              size="small"
              type="primary"
              onClick={() => setAssignDeptIds(selectedRowKeys.map(String))}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.assignDepartment',
                defaultMessage: '指派部门',
              })}
            </Button>
            <Button
              size="small"
              onClick={() => {
                setAssignOwnerInitial(null);
                setAssignOwnerIds(selectedRowKeys.map(String));
              }}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.assignOwner',
                defaultMessage: '指派用户名',
              })}
            </Button>
            <Button
              size="small"
              type="text"
              onClick={() => setSelectedRowKeys([])}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.clearSelection',
                defaultMessage: '取消选择',
              })}
            </Button>
          </Space>
        </div>
      ) : null}
      <ProTable<EndpointRow>
        className="endpoint-table"
        headerTitle={intl.formatMessage({
          id: 'pages.endpoints.table.title',
          defaultMessage: '端点',
        })}
        rowKey="id"
        search={false}
        pagination={false}
        loading={list.loading}
        dataSource={list.items}
        // 表格使用 dataSource + 自管理分页，ProTable 内置的 reload 只重跑
        // request，在这里是空操作。把工具栏刷新图标接到真正的刷新逻辑。
        options={{ reload: () => refresh() }}
        rowSelection={
          canUpdate
            ? {
                selectedRowKeys,
                onChange: (keys) => setSelectedRowKeys(keys),
                fixed: true,
              }
            : undefined
        }
        scroll={{ x: 2160 }}
        tableAlertRender={false}
        columns={columns}
        onRow={(record) => ({
          onClick: (event) => {
            const target = event.target as HTMLElement;
            if (target.closest('.ant-table-selection-column')) return;
            // Modal/Select 等弹层是 React portal：DOM 上在 body，但合成事件
            // 仍沿 React 树冒泡到行，点击弹层内容不应再打开端点抽屉。
            if (
              target.closest(
                '.ant-modal-root, .ant-drawer, .ant-select-dropdown, .ant-popover, .ant-dropdown',
              )
            ) {
              return;
            }
            void openInventory(record.id);
          },
          style: { cursor: 'pointer' },
        })}
        toolBarRender={() => [
          <Button key="refresh" onClick={refresh}>
            {intl.formatMessage({
              id: 'pages.endpoints.action.refresh',
              defaultMessage: '刷新资产',
            })}
          </Button>,
          canEnroll ? (
            <Button
              key="install"
              type="primary"
              onClick={() => setInstallOpen(true)}
            >
              {intl.formatMessage({
                id: 'pages.endpoints.action.installAgent',
                defaultMessage: '注册并安装 Agent',
              })}
            </Button>
          ) : null,
        ]}
      />
      <PagedFooter
        list={list}
        pageSize={PAGE_SIZE}
        totalUnit={intl.formatMessage({
          id: 'pages.endpoints.footer.unitEndpoints',
          defaultMessage: '台终端',
        })}
        style={{ marginTop: 12 }}
      />
      <Modal
        open={Boolean(confirmAction)}
        title={
          confirmAction?.kind === 'uninstall'
            ? intl.formatMessage({
                id: 'pages.endpoints.modal.confirmTitleUninstall',
                defaultMessage: '确认下发远程卸载',
              })
            : intl.formatMessage({
                id: 'pages.endpoints.modal.confirmTitleRevoke',
                defaultMessage: '确认撤销设备令牌',
              })
        }
        okText={
          confirmAction?.kind === 'uninstall'
            ? intl.formatMessage({
                id: 'pages.endpoints.modal.okUninstall',
                defaultMessage: '下发卸载',
              })
            : intl.formatMessage({
                id: 'pages.endpoints.action.revoke',
                defaultMessage: '撤销',
              })
        }
        okButtonProps={{ danger: true }}
        onCancel={() => setConfirmAction(null)}
        onOk={async () => {
          if (!confirmAction) return;
          const reason = confirmReason.trim();
          if (!reason) {
            message.error(
              intl.formatMessage({
                id: 'pages.endpoints.confirm.reasonRequired',
                defaultMessage: '请填写原因',
              }),
            );
            return;
          }
          try {
            if (confirmAction.kind === 'uninstall') {
              await createUninstallJob(confirmAction.id, reason);
              message.success(
                intl.formatMessage({
                  id: 'pages.endpoints.modal.uninstallPending',
                  defaultMessage: '卸载任务已下发（pending）',
                }),
              );
            } else {
              await revokeEndpoint(confirmAction.id, reason);
              message.success(
                intl.formatMessage({
                  id: 'pages.endpoints.modal.revokeSuccess',
                  defaultMessage: '已撤销设备令牌',
                }),
              );
            }
            setConfirmAction(null);
            refresh();
          } catch {
            message.error(
              confirmAction.kind === 'uninstall'
                ? intl.formatMessage({
                    id: 'pages.endpoints.confirm.uninstallFailed',
                    defaultMessage: '卸载任务下发失败',
                  })
                : intl.formatMessage({
                    id: 'pages.endpoints.modal.revokeFailed',
                    defaultMessage: '撤销失败',
                  }),
            );
          }
        }}
      >
        <Typography.Paragraph type="secondary">
          {confirmAction?.kind === 'uninstall'
            ? intl.formatMessage(
                {
                  id: 'pages.endpoints.modal.uninstallBody',
                  defaultMessage:
                    '将向 {hostname} 下发远程卸载。端点清理完成后 Agent 会删除自身，最终结果以端点状态为准。',
                },
                { hostname: confirmAction?.hostname ?? '' },
              )
            : intl.formatMessage(
                {
                  id: 'pages.endpoints.modal.revokeBody',
                  defaultMessage:
                    '将撤销 {hostname} 的设备令牌，该端点需要重新注册才能继续上报。',
                },
                { hostname: confirmAction?.hostname ?? '' },
              )}
        </Typography.Paragraph>
        <Input
          value={confirmReason}
          onChange={(e) => setConfirmReason(e.target.value)}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.dialog.reasonPlaceholder',
            defaultMessage: '操作原因（写入审计）',
          })}
          maxLength={200}
        />
      </Modal>
      <InstallAgentDrawer
        open={installOpen}
        onClose={() => setInstallOpen(false)}
      />
      <Modal
        open={confirmAction !== null}
        title={
          confirmAction?.kind === 'revoke'
            ? intl.formatMessage({
                id: 'pages.endpoints.modal.dispatchRevokeTitle',
                defaultMessage: '下发撤销',
              })
            : intl.formatMessage({
                id: 'pages.endpoints.modal.dispatchUninstallTitle',
                defaultMessage: '下发卸载任务',
              })
        }
        okText={
          confirmAction?.kind === 'revoke'
            ? intl.formatMessage({
                id: 'pages.endpoints.modal.okDispatchRevoke',
                defaultMessage: '下发撤销',
              })
            : intl.formatMessage({
                id: 'pages.endpoints.modal.okUninstall',
                defaultMessage: '下发卸载',
              })
        }
        cancelText={intl.formatMessage({
          id: 'common.action.cancel',
          defaultMessage: '取消',
        })}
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
            ? intl.formatMessage(
                {
                  id: 'pages.endpoints.modal.revokeConfirmBody',
                  defaultMessage:
                    '撤销「{hostname}」的端点身份。请求下发不等于端点已经撤销，要等端点回报后状态才会变化。',
                },
                { hostname: confirmAction.hostname },
              )
            : intl.formatMessage(
                {
                  id: 'pages.endpoints.modal.uninstallConfirmBody',
                  defaultMessage:
                    '向「{hostname}」下发卸载。任务下发不等于端点已经卸载，要等端点回报后状态才会变化。',
                },
                { hostname: confirmAction?.hostname ?? '' },
              )}
        </Typography.Paragraph>
        <label htmlFor="endpoint-action-reason">
          {intl.formatMessage({
            id: 'pages.endpoints.dialog.reasonLabel',
            defaultMessage: '原因',
          })}
        </label>
        <Input.TextArea
          id="endpoint-action-reason"
          value={confirmReason}
          onChange={(event) => setConfirmReason(event.target.value)}
          rows={3}
          style={{ marginTop: 8 }}
        />
      </Modal>
      <Modal
        open={deleteTarget !== null}
        title={intl.formatMessage({
          id: 'pages.endpoints.delete.title',
          defaultMessage: '删除终端',
        })}
        okText={intl.formatMessage({
          id: 'pages.endpoints.action.delete',
          defaultMessage: '删除',
        })}
        okButtonProps={{ danger: true }}
        confirmLoading={deleting}
        onCancel={() => {
          if (!deleting) setDeleteTarget(null);
        }}
        onOk={() => void submitDelete()}
      >
        <Typography.Paragraph>
          {intl.formatMessage(
            {
              id: 'pages.endpoints.delete.body',
              defaultMessage:
                '将永久删除「{hostname}」及其观测到的资产、会话和运行时事件，无法恢复；审计与操作历史会保留。',
            },
            { hostname: deleteTarget?.hostname ?? '' },
          )}
        </Typography.Paragraph>
        <Input
          value={deleteReason}
          onChange={(e) => setDeleteReason(e.target.value)}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.delete.reasonPlaceholder',
            defaultMessage: '删除原因（写入审计）',
          })}
          maxLength={200}
        />
      </Modal>
      <AssignDepartmentModal
        open={assignDeptIds !== null}
        endpointIds={assignDeptIds ?? []}
        departments={departments}
        onClose={() => setAssignDeptIds(null)}
        onAssigned={refresh}
      />
      <AssignOwnerModal
        open={assignOwnerIds !== null}
        endpointIds={assignOwnerIds ?? []}
        initialOwner={assignOwnerInitial}
        onClose={() => {
          setAssignOwnerIds(null);
          setAssignOwnerInitial(null);
        }}
        onAssigned={refresh}
      />
      <Drawer
        open={inventoryOpen}
        onClose={() => {
          ++inventoryRequest.current;
          setInventoryOpen(false);
          setEndpointParam(undefined);
        }}
        title={
          inventory?.endpoint.hostname ??
          intl.formatMessage({
            id: 'pages.endpoints.drawer.detailTitle',
            defaultMessage: '端点详情',
          })
        }
        size="large"
        styles={{ wrapper: { width: 'min(1120px, 100vw)' } }}
        loading={inventoryLoading}
      >
        {inventory ? (
          <>
            <EndpointOwnershipCard
              key={`ownership-${inventory.endpoint.id}`}
              endpoint={inventory.endpoint as EndpointRow}
              departments={departments}
              onChanged={() => void refreshInventory()}
            />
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
          </>
        ) : null}
      </Drawer>
    </>
  );
}
