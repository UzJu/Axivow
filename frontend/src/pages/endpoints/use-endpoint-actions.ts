import type { useIntl } from '@umijs/max';
import { useEffect, useRef, useState } from 'react';
import { useDrawerParam } from '@/hooks/useDrawerParam';
import {
  createUninstallJob,
  revokeEndpoint,
} from '@/services/ant-design-pro/api';
import { deleteEndpoint } from '@/services/axivow/inventory';
import type { ConfirmAction, DeleteTarget } from './page-modals';
import type { EndpointInventory } from './service';
import { getEndpointInventory } from './service';

type Intl = ReturnType<typeof useIntl>;

type MessageApi = {
  error: (content: string) => void;
  success: (content: string) => void;
};

/**
 * Endpoint actions and drawer state. Kept out of the page so the page file
 * stays focused on composition; every action still goes through the same
 * permission-checked Backend API.
 */
export function useEndpointActions({
  intl,
  message,
  reloadData,
  reloadList,
  reloadDepartments,
}: {
  intl: Intl;
  message: MessageApi;
  reloadData: () => void;
  reloadList: () => void;
  reloadDepartments: () => void;
}) {
  const [confirmAction, setConfirmAction] = useState<ConfirmAction | null>(
    null,
  );
  const [confirmReason, setConfirmReason] = useState('');
  const [confirming, setConfirming] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<DeleteTarget | null>(null);
  const [deleteReason, setDeleteReason] = useState('');
  const [deleting, setDeleting] = useState(false);
  const inventoryRequest = useRef(0);
  const [inventoryOpen, setInventoryOpen] = useState(false);
  const [inventory, setInventory] = useState<EndpointInventory | null>(null);
  const [inventoryLoading, setInventoryLoading] = useState(false);
  const [endpointParam, setEndpointParam] = useDrawerParam('endpoint');
  const openedParam = useRef<string | undefined>(undefined);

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
      reloadData();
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

  // 页面同时保留了旧的确认弹窗（待清理）：它不经 confirming 状态直接下发。
  const directConfirm = async () => {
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
      reloadData();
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
      reloadData();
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

  const closeInventory = () => {
    ++inventoryRequest.current;
    setInventoryOpen(false);
    setEndpointParam(undefined);
  };

  const refreshInventory = async () => {
    if (!inventory) return;
    try {
      const result = await getEndpointInventory(inventory.endpoint.id);
      setInventory(result);
      reloadList();
      reloadDepartments();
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

  return {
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
  };
}
