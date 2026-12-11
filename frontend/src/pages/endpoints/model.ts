import {
  groupAgents,
  isProblemEndpointStatus,
} from '@/components/AIInventory/model';
import type { EndpointRowInventory } from '@/services/axivow/inventory';

export const osNames: Record<string, string> = {
  darwin: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

export const statusColor: Record<string, string> = {
  online: 'green',
  registered: 'cyan',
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

export type StatusDescriptor = { id: string; defaultMessage: string };

export const statusLabels: Record<string, StatusDescriptor> = {
  online: {
    id: 'pages.endpoints.status.online',
    defaultMessage: '在线',
  },
  registered: {
    id: 'pages.endpoints.status.registered',
    defaultMessage: '已注册·未上线',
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

export function groupsForSummary(summary?: EndpointRowInventory) {
  return groupAgents(summary?.assets ?? [], summary?.coverage ?? []);
}

export function problemCount(statusCounts?: Record<string, number>) {
  if (!statusCounts) return 0;
  let total = 0;
  for (const [status, count] of Object.entries(statusCounts)) {
    if (isProblemEndpointStatus(status)) total += count;
  }
  return total;
}
