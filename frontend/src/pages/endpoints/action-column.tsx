import type { ProColumns } from '@ant-design/pro-components';
import type { useIntl } from '@umijs/max';
import { Button } from 'antd';
import type { ReactNode } from 'react';
import type { AgentRelease } from '@/services/ant-design-pro/api';
import type { EndpointRow } from '@/services/axivow/inventory';
import EndpointUpgradeModal from './upgrade-modal';

type Intl = ReturnType<typeof useIntl>;

export type EndpointActionContext = {
  canUpdate: boolean;
  canRevoke: boolean;
  canDelete: boolean;
  releasesFor: (endpoint: EndpointRow) => AgentRelease[];
  onUpgradeSuccess: () => void;
  onScan: (endpoint: EndpointRow) => void;
  onUninstall: (endpoint: EndpointRow) => void;
  onRevoke: (endpoint: EndpointRow) => void;
  onDelete: (endpoint: EndpointRow) => void;
};

export function endpointActionsColumn(
  intl: Intl,
  ctx: EndpointActionContext,
): ProColumns<EndpointRow> {
  return {
    title: intl.formatMessage({
      id: 'pages.endpoints.column.actions',
      defaultMessage: '操作',
    }),
    valueType: 'option',
    width: 190,
    render: (_, r) => {
      const actions: ReactNode[] = [];
      if (ctx.canUpdate) {
        actions.push(
          <Button
            key="scan"
            type="link"
            size="small"
            onClick={(e) => {
              e.stopPropagation();
              ctx.onScan(r);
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
            releases={ctx.releasesFor(r)}
            onSuccess={ctx.onUpgradeSuccess}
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
              ctx.onUninstall(r);
            }}
          >
            {intl.formatMessage({
              id: 'pages.endpoints.action.uninstall',
              defaultMessage: '卸载',
            })}
          </Button>,
        );
      }
      if (ctx.canRevoke) {
        actions.push(
          <Button
            key="revoke"
            type="link"
            size="small"
            danger
            onClick={(e) => {
              e.stopPropagation();
              ctx.onRevoke(r);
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
        ctx.canDelete &&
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
              ctx.onDelete(r);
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
  };
}
