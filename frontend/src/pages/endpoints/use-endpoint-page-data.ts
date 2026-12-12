import { getIntl } from '@umijs/max';
import { useEffect, useMemo, useState } from 'react';
import { usePagedList } from '@/hooks/usePagedList';
import type { AgentRelease } from '@/services/ant-design-pro/api';
import { listAgentReleases } from '@/services/ant-design-pro/api';
import type { Department } from '@/services/axivow/departments';
import { listDepartments } from '@/services/axivow/departments';
import type {
  EndpointListMeta,
  EndpointRow,
  EndpointRowInventory,
  InventoryStats,
} from '@/services/axivow/inventory';
import {
  getInventoryStats,
  listEndpointsPage,
} from '@/services/axivow/inventory';
import type { DepartmentFilterValue } from './department-filter';

export const ENDPOINT_PAGE_SIZE = 10;

/**
 * Loads the endpoint page. The list request now carries each row's inventory
 * and risk so every column settles in the same response instead of the page
 * chaining dependent requests per wave.
 */
export function useEndpointPageData(params: {
  search: string;
  os?: string;
  status?: string;
  product?: string;
  ownershipFilter: DepartmentFilterValue;
}) {
  const { search, os, status, product, ownershipFilter } = params;

  const filterKey = [
    search,
    os ?? '',
    status ?? '',
    product ?? '',
    ownershipFilter.department_id ?? '',
    ownershipFilter.unassigned ? 'unassigned' : '',
    ownershipFilter.include_descendants ? 'descendants' : '',
  ].join('|');

  const list = usePagedList<EndpointRow, EndpointListMeta>({
    key: filterKey,
    fetcher: (cursor) =>
      listEndpointsPage({
        cursor,
        limit: ENDPOINT_PAGE_SIZE,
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
        include_inventory: true,
        include_risk: true,
      }),
  });

  const [stats, setStats] = useState<InventoryStats | null>(null);
  const [statsError, setStatsError] = useState('');

  const loadStats = async () => {
    try {
      setStats(await getInventoryStats());
      setStatsError('');
    } catch (error) {
      setStatsError(
        error instanceof Error
          ? error.message
          : getIntl().formatMessage({
              id: 'pages.endpoints.error.statsLoad',
              defaultMessage: '资产统计加载失败',
            }),
      );
    }
  };

  useEffect(() => {
    void loadStats();
  }, []);

  const [departments, setDepartments] = useState<Department[]>([]);
  const [departmentsLoading, setDepartmentsLoading] = useState(true);
  const [departmentsError, setDepartmentsError] = useState('');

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
          : getIntl().formatMessage({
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

  // 升级弹窗优先从发布索引选择与端点 os/arch 匹配的版本；索引不可用时回退手填。
  const [releases, setReleases] = useState<AgentRelease[]>([]);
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

  const summaries = useMemo(() => {
    const map = new Map<string, EndpointRowInventory>();
    for (const endpoint of list.items) {
      if (endpoint.inventory) map.set(endpoint.id, endpoint.inventory);
    }
    return map;
  }, [list.items]);

  return {
    list,
    filterKey,
    summaries,
    inventoryLoading: list.loading,
    summaryError: list.meta?.inventoryError ?? '',
    riskLoading: list.loading,
    riskError: list.meta?.riskError ?? '',
    riskDenied: Boolean(list.meta?.riskDenied),
    stats,
    statsError,
    loadStats,
    departments,
    departmentsLoading,
    departmentsError,
    loadDepartments,
    releases,
    reloadData: () => {
      list.reload();
      void loadStats();
      void loadDepartments();
    },
  };
}
