import { useIntl } from '@umijs/max';
import { Input, Modal, Typography } from 'antd';
import type { Department, EndpointOwner } from '@/services/axivow/departments';
import InstallAgentDrawer from './install-drawer';
import AssignDepartmentModal, { AssignOwnerModal } from './ownership-modals';

export type ConfirmAction = {
  kind: 'uninstall' | 'revoke';
  id: string;
  hostname: string;
};

export type DeleteTarget = { id: string; hostname: string };

/**
 * The page's dialogs: confirm dispatch, delete, agent install, and ownership
 * assignment. State stays in the page so actions and refresh share one source
 * of truth.
 */
export default function EndpointPageModals({
  confirmAction,
  confirmReason,
  onConfirmReasonChange,
  confirming,
  onCancelConfirm,
  onDirectConfirm,
  onSubmitConfirm,
  deleteTarget,
  deleteReason,
  onDeleteReasonChange,
  deleting,
  onCancelDelete,
  onSubmitDelete,
  installOpen,
  onCloseInstall,
  assignDeptIds,
  departments,
  onCloseAssignDept,
  assignOwnerIds,
  assignOwnerInitial,
  onCloseAssignOwner,
  onAssigned,
}: {
  confirmAction: ConfirmAction | null;
  confirmReason: string;
  onConfirmReasonChange: (value: string) => void;
  confirming: boolean;
  onCancelConfirm: () => void;
  onDirectConfirm: () => void;
  onSubmitConfirm: () => void;
  deleteTarget: DeleteTarget | null;
  deleteReason: string;
  onDeleteReasonChange: (value: string) => void;
  deleting: boolean;
  onCancelDelete: () => void;
  onSubmitDelete: () => void;
  installOpen: boolean;
  onCloseInstall: () => void;
  assignDeptIds: string[] | null;
  departments: Department[];
  onCloseAssignDept: () => void;
  assignOwnerIds: string[] | null;
  assignOwnerInitial: EndpointOwner | null;
  onCloseAssignOwner: () => void;
  onAssigned: () => void;
}) {
  const intl = useIntl();
  return (
    <>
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
        onCancel={onCancelConfirm}
        onOk={onDirectConfirm}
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
          onChange={(e) => onConfirmReasonChange(e.target.value)}
          placeholder={intl.formatMessage({
            id: 'pages.endpoints.dialog.reasonPlaceholder',
            defaultMessage: '操作原因（写入审计）',
          })}
          maxLength={200}
        />
      </Modal>
      <InstallAgentDrawer open={installOpen} onClose={onCloseInstall} />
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
          if (!confirming) onCancelConfirm();
        }}
        onOk={onSubmitConfirm}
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
          onChange={(event) => onConfirmReasonChange(event.target.value)}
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
          if (!deleting) onCancelDelete();
        }}
        onOk={onSubmitDelete}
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
          onChange={(e) => onDeleteReasonChange(e.target.value)}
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
        onClose={onCloseAssignDept}
        onAssigned={onAssigned}
      />
      <AssignOwnerModal
        open={assignOwnerIds !== null}
        endpointIds={assignOwnerIds ?? []}
        initialOwner={assignOwnerInitial}
        onClose={onCloseAssignOwner}
        onAssigned={onAssigned}
      />
    </>
  );
}
