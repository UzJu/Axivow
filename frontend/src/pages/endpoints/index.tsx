import { DesktopOutlined } from '@ant-design/icons';
import { ProTable } from '@ant-design/pro-components';
import { useIntl, useModel } from '@umijs/max';
import { App, Button, Space } from 'antd';
import { type Key, useEffect, useState } from 'react';
import { InventoryStats } from '@/components/AIInventory';
import { PagedFooter } from '@/components/PagedFooter';
import { PageHeading } from '@/components/SecurityPage';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { createScanJob } from '@/services/ant-design-pro/api';
import type { EndpointOwner } from '@/services/axivow/departments';
import type { EndpointRow } from '@/services/axivow/inventory';
import EndpointPageAlerts from './alerts';
import { buildEndpointColumns } from './columns';
import type { DepartmentFilterValue } from './department-filter';
import EndpointFilters from './filters';
import EndpointInventoryDrawer from './inventory-drawer';
import { problemCount } from './model';
import EndpointPageModals from './page-modals';
import { useEndpointActions } from './use-endpoint-actions';
import {
  ENDPOINT_PAGE_SIZE,
  useEndpointPageData,
} from './use-endpoint-page-data';
import './style.less';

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
  const [selectedRowKeys, setSelectedRowKeys] = useState<Key[]>([]);
  const [assignDeptIds, setAssignDeptIds] = useState<string[] | null>(null);
  const [assignOwnerIds, setAssignOwnerIds] = useState<string[] | null>(null);
  const [assignOwnerInitial, setAssignOwnerInitial] =
    useState<EndpointOwner | null>(null);
  const [installOpen, setInstallOpen] = useState(false);

  const {
    list,
    filterKey,
    summaries,
    inventoryLoading: inventoryColumnsLoading,
    summaryError,
    riskLoading,
    riskError,
    riskDenied,
    stats,
    statsError,
    loadStats,
    departments,
    departmentsLoading,
    departmentsError,
    loadDepartments,
    releases,
    reloadData,
  } = useEndpointPageData({ search, os, status, product, ownershipFilter });

  const {
    confirmAction,
    setConfirmAction,
    confirmReason,
    setConfirmReason,
    confirming,
    submitConfirm,
    directConfirm,
    deleteTarget,
    setDeleteTarget,
    deleteReason,
    setDeleteReason,
    deleting,
    submitDelete,
    inventoryOpen,
    inventory,
    inventoryLoading,
    openInventory,
    closeInventory,
    refreshInventory,
  } = useEndpointActions({
    intl,
    message,
    reloadData,
    reloadList: list.reload,
    reloadDepartments: loadDepartments,
  });

  // P1 只支持当前页多选；翻页或改筛选后清空，避免跨页误指派。
  useEffect(() => {
    setSelectedRowKeys([]);
  }, [filterKey, list.page]);

  const releasesFor = (endpoint: EndpointRow) =>
    releases.filter(
      (release) =>
        release.os === endpoint.os && release.arch === endpoint.architecture,
    );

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
          setTimeout(reloadData, 5000);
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

  const columns = buildEndpointColumns(intl, {
    summaries,
    inventoryLoading: inventoryColumnsLoading,
    riskLoading,
    riskError,
    riskDenied,
    canUpdate,
    onOpenInventory: (id) => void openInventory(id),
    onEditOwner: (endpoint) => {
      setAssignOwnerInitial(endpoint.owner ?? null);
      setAssignOwnerIds([endpoint.id]);
    },
    onAssignDepartment: (endpoint) => setAssignDeptIds([endpoint.id]),
    actions: {
      canUpdate,
      canRevoke,
      canDelete,
      releasesFor,
      onUpgradeSuccess: reloadData,
      onScan: askScan,
      onUninstall: (endpoint) => {
        setConfirmAction({
          kind: 'uninstall',
          id: endpoint.id,
          hostname: endpoint.hostname,
        });
        setConfirmReason(
          intl.formatMessage({
            id: 'pages.endpoints.confirm.defaultReasonUninstall',
            defaultMessage: '管理员下发卸载',
          }),
        );
      },
      onRevoke: (endpoint) => {
        setConfirmAction({
          kind: 'revoke',
          id: endpoint.id,
          hostname: endpoint.hostname,
        });
        setConfirmReason(
          intl.formatMessage({
            id: 'pages.endpoints.confirm.defaultReasonRevoke',
            defaultMessage: '管理员撤销',
          }),
        );
      },
      onDelete: (endpoint) => {
        setDeleteTarget({ id: endpoint.id, hostname: endpoint.hostname });
        setDeleteReason('');
      },
    },
  });

  const productOptions = stats?.agent_products ?? [];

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
      <EndpointFilters
        query={query}
        onQueryChange={setQuery}
        os={os}
        onOSChange={setOS}
        status={status}
        onStatusChange={setStatus}
        product={product}
        onProductChange={setProduct}
        productOptions={productOptions}
        departments={departments}
        ownershipFilter={ownershipFilter}
        onOwnershipFilterChange={setOwnershipFilter}
        departmentsLoading={departmentsLoading}
        departmentsError={departmentsError}
      />
      <EndpointPageAlerts
        departmentsError={departmentsError}
        onRetryDepartments={() => void loadDepartments()}
        statsError={statsError}
        onRetryStats={() => void loadStats()}
        summaryError={summaryError}
        onRetrySummary={list.reload}
        listError={list.error}
        listLastSuccessAt={list.lastSuccessAt}
        onRetryList={list.reload}
        riskError={riskError}
        onRetryRisk={list.reload}
      />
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
        options={{ reload: reloadData }}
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
          <Button key="refresh" onClick={reloadData}>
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
        pageSize={ENDPOINT_PAGE_SIZE}
        totalUnit={intl.formatMessage({
          id: 'pages.endpoints.footer.unitEndpoints',
          defaultMessage: '台终端',
        })}
        style={{ marginTop: 12 }}
      />
      <EndpointPageModals
        confirmAction={confirmAction}
        confirmReason={confirmReason}
        onConfirmReasonChange={setConfirmReason}
        confirming={confirming}
        onCancelConfirm={() => {
          if (!confirming) setConfirmAction(null);
        }}
        onDirectConfirm={() => void directConfirm()}
        onSubmitConfirm={() => void submitConfirm()}
        deleteTarget={deleteTarget}
        deleteReason={deleteReason}
        onDeleteReasonChange={setDeleteReason}
        deleting={deleting}
        onCancelDelete={() => setDeleteTarget(null)}
        onSubmitDelete={() => void submitDelete()}
        installOpen={installOpen}
        onCloseInstall={() => setInstallOpen(false)}
        assignDeptIds={assignDeptIds}
        departments={departments}
        onCloseAssignDept={() => setAssignDeptIds(null)}
        assignOwnerIds={assignOwnerIds}
        assignOwnerInitial={assignOwnerInitial}
        onCloseAssignOwner={() => {
          setAssignOwnerIds(null);
          setAssignOwnerInitial(null);
        }}
        onAssigned={reloadData}
      />
      <EndpointInventoryDrawer
        open={inventoryOpen}
        onClose={closeInventory}
        loading={inventoryLoading}
        inventory={inventory}
        departments={departments}
        onChanged={() => void refreshInventory()}
      />
    </>
  );
}
