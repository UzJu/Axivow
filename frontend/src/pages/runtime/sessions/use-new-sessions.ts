import { useQuery } from '@tanstack/react-query';
import { getIntl } from '@umijs/max';
import { useCallback } from 'react';
import {
  getNewSessionCount,
  type NewSessionCountParams,
} from '@/services/axivow/runtime';
import { describeSessionQueryError } from './use-session-page';

/** 轮询下限/上限：设计稿要求 30–60 秒，超出范围时夹到边界。 */
export const NEW_SESSIONS_MIN_POLL_MS = 30_000;
export const NEW_SESSIONS_MAX_POLL_MS = 60_000;

export type NewSessionsQuery = {
  /** 当前列表快照的 as_of；缺省时无法判断“新”，不发起查询。 */
  asOf?: string | null;
  endpointId?: string;
  agentProduct?: string;
  osUserId?: string;
  /**
   * 可选的计数轮询间隔。默认不轮询：新会话只更新计数提示，
   * 绝不自动把行插入列表或重排当前页。
   */
  pollIntervalMs?: number;
  enabled?: boolean;
};

export type NewSessionsState = {
  count: number;
  loading: boolean;
  error: string | null;
  refresh: () => void;
};

function clampPollInterval(value: number | undefined): number | false {
  if (value === undefined) return false;
  return Math.min(
    NEW_SESSIONS_MAX_POLL_MS,
    Math.max(NEW_SESSIONS_MIN_POLL_MS, value),
  );
}

/**
 * `as_of` 之后新入库的会话数。只读取计数，不读取行；列表需要用户显式
 * 刷新才会以新快照重新查询。轮询默认关闭，避免后台无谓请求。
 */
export function useNewSessions(params: NewSessionsQuery): NewSessionsState {
  const since = params.asOf ?? undefined;
  const enabled = params.enabled !== false && Boolean(since);

  const query = useQuery({
    queryKey: [
      'runtime',
      'new-sessions',
      since ?? '',
      params.endpointId ?? '',
      params.agentProduct ?? '',
      params.osUserId ?? '',
    ],
    enabled,
    refetchInterval: clampPollInterval(params.pollIntervalMs),
    queryFn: ({ signal }) => {
      if (!since) {
        throw new Error(
          getIntl().formatMessage({
            id: 'pages.runtime.sessions.newSessions.missingSnapshotTime',
            defaultMessage: '缺少会话快照时间，无法统计新会话。',
          }),
        );
      }
      const request: NewSessionCountParams = {
        since,
        endpoint_id: params.endpointId || undefined,
        os_user_id: params.osUserId || undefined,
        agent_product: params.agentProduct || undefined,
      };
      return getNewSessionCount(request, signal);
    },
  });

  const refresh = useCallback(() => {
    if (!enabled) return;
    void query.refetch();
  }, [enabled, query.refetch]);

  return {
    count: query.data?.count ?? 0,
    loading: query.isFetching,
    error: query.error ? describeSessionQueryError(query.error) : null,
    refresh,
  };
}
