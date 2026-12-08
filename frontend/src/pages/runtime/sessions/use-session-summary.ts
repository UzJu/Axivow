import { useQuery } from '@tanstack/react-query';
import { useCallback } from 'react';
import {
  getSessionSummary,
  type SessionSummaryParams,
} from '@/services/axivow/runtime';
import {
  rangeToWindow,
  type SessionRange,
  type SessionSummary,
} from './types';
import { describeSessionQueryError } from './use-session-page';

/** 摘要查询条件；与列表共享筛选语义，但不带页码与快照。 */
export type SessionSummaryQuery = {
  range: SessionRange;
  /** 自定义时间窗口（ISO）；提供时优先于 `range` 推导的窗口。 */
  from?: string;
  to?: string;
  endpointId?: string;
  agentProduct?: string;
  osUserId?: string;
  status?: 'all' | 'active' | 'resumed' | 'ended';
  risk?: 'all' | 'risk' | 'gap';
  search?: string;
};

export type SessionSummaryState = {
  data?: SessionSummary;
  loading: boolean;
  error: string | null;
  refresh: () => void;
};

function toWireParams(params: SessionSummaryQuery): SessionSummaryParams {
  const window = rangeToWindow(params.range);
  return {
    from: params.from ?? window.from,
    to: params.to ?? window.to,
    endpoint_id: params.endpointId || undefined,
    os_user_id: params.osUserId || undefined,
    agent_product: params.agentProduct || undefined,
    status: params.status && params.status !== 'all' ? params.status : undefined,
    q: params.search?.trim() || undefined,
    risk: params.risk && params.risk !== 'all' ? params.risk : undefined,
  };
}

/**
 * 当前时间范围与筛选下的近似会话计数。与列表查询分离：
 * 它不携带列表的 `as_of` 快照，也不影响列表的排序与分页。
 */
export function useSessionSummary(
  params: SessionSummaryQuery,
): SessionSummaryState {
  const queryKey = [
    'runtime',
    'session-summary',
    params.range,
    params.from ?? '',
    params.to ?? '',
    params.endpointId ?? '',
    params.agentProduct ?? '',
    params.osUserId ?? '',
    params.status ?? 'all',
    params.risk ?? 'all',
    params.search?.trim() ?? '',
  ];

  const query = useQuery({
    queryKey,
    queryFn: ({ signal }) => getSessionSummary(toWireParams(params), signal),
  });

  const refresh = useCallback(() => {
    void query.refetch();
  }, [query.refetch]);

  return {
    data: query.data,
    loading: query.isPending,
    error: query.error ? describeSessionQueryError(query.error) : null,
    refresh,
  };
}
