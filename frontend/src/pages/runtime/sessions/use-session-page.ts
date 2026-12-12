import {
  keepPreviousData,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { getIntl } from '@umijs/max';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  listSessionPage,
  type SessionPageParams,
} from '@/services/axivow/runtime';
import { rangeToWindow, type SessionPage, type SessionQuery } from './types';

type SessionSnapshot = {
  asOf: string;
  /**
   * 快照窗口的固定下界。翻页必须复用首屏返回的 `range.from`，
   * 不能按服务端 `as_of` 重算，否则首屏与后续页的时间窗口不一致。
   */
  from: string;
  /** 生成该快照时的筛选/排序签名；变化后必须重新开始快照。 */
  signature: string;
};

export type SessionPageState = {
  data?: SessionPage;
  /** `data` 仍是上一页/上一次查询的占位数据，尚未对应当前页码。 */
  isPlaceholder: boolean;
  /** 当前查询还没有任何数据（首屏骨架）。 */
  loading: boolean;
  /** 任意请求进行中，包括翻页和刷新；用于保留旧页时显示进度条。 */
  fetching: boolean;
  /** 已转成可读中文的查询错误。 */
  error: string | null;
  /** 丢弃当前快照并从第 1 页重新查询。 */
  refresh: () => void;
};

type WireFilters = Pick<
  SessionPageParams,
  | 'endpoint_id'
  | 'os_user_id'
  | 'agent_product'
  | 'status'
  | 'order'
  | 'q'
  | 'risk'
>;

/** 不包含页码与快照的查询签名；这些字段变化会开启新快照。 */
function filterSignature(params: SessionQuery): string {
  return JSON.stringify([
    params.range,
    params.from ?? '',
    params.to ?? '',
    params.pageSize,
    params.endpointId ?? '',
    params.agentProduct ?? '',
    params.osUserId ?? '',
    params.status ?? 'all',
    params.risk ?? 'all',
    params.order,
    params.search?.trim() ?? '',
  ]);
}

function toWireFilters(params: SessionQuery): WireFilters {
  return {
    endpoint_id: params.endpointId || undefined,
    os_user_id: params.osUserId || undefined,
    agent_product: params.agentProduct || undefined,
    status:
      params.status && params.status !== 'all' ? params.status : undefined,
    order: params.order,
    q: params.search?.trim() || undefined,
    risk: params.risk && params.risk !== 'all' ? params.risk : undefined,
  };
}

/**
 * 后端把 `to` 默认取为快照 `as_of`，并限制窗口不超过 30 天。首屏的
 * `from` 由客户端时钟计算，服务端 `as_of` 会略晚于它；30 天范围需要
 * 预留请求延迟余量，否则会被后端的窗口上限检查拒绝。
 */
const FIRST_PAGE_30D_GUARD_MS = 60_000;

function firstPageWindowFrom(
  range: SessionQuery['range'],
  from: string,
): string {
  if (range !== '30d') return from;
  return new Date(
    new Date(from).getTime() + FIRST_PAGE_30D_GUARD_MS,
  ).toISOString();
}

/**
 * 快照有效时 query key 固定使用该 `as_of`（包括第 1 页），这样从第 2 页
 * 返回第 1 页仍在同一快照内；只有新快照（首次加载、筛选变化、refresh）
 * 还没有 `as_of` 时才用 revision 区分。
 */
function sessionPageQueryKey(input: {
  params: SessionQuery;
  asOf?: string;
  revision: number;
  page: number;
}) {
  const { params } = input;
  return [
    'runtime',
    'session-page',
    params.range,
    params.from ?? '',
    params.to ?? '',
    params.pageSize,
    input.asOf ? `asof:${input.asOf}` : `start:${input.revision}`,
    params.endpointId ?? '',
    params.agentProduct ?? '',
    params.osUserId ?? '',
    params.status ?? 'all',
    params.risk ?? 'all',
    params.order,
    params.search?.trim() ?? '',
    input.page,
  ] as const;
}

type ParsedQueryError = {
  code?: string;
  message?: string;
  status?: number;
};

function parseQueryError(error: unknown): ParsedQueryError {
  if (typeof error === 'string') return { message: error };
  if (!error || typeof error !== 'object') return {};

  const candidate = error as {
    code?: unknown;
    message?: unknown;
    response?: { status?: unknown; data?: unknown };
  };
  const response = candidate.response;
  const body =
    response?.data && typeof response.data === 'object'
      ? (response.data as {
          code?: unknown;
          message?: unknown;
          error?: unknown;
        })
      : undefined;
  const nested = body?.error;
  const nestedMessage =
    typeof nested === 'string'
      ? nested
      : nested &&
          typeof nested === 'object' &&
          typeof (nested as { message?: unknown }).message === 'string'
        ? (nested as { message: string }).message
        : undefined;

  return {
    code:
      typeof body?.code === 'string'
        ? body.code
        : typeof candidate.code === 'string'
          ? candidate.code
          : undefined,
    message:
      typeof body?.message === 'string'
        ? body.message
        : (nestedMessage ??
          (typeof candidate.message === 'string'
            ? candidate.message
            : undefined)),
    status: typeof response?.status === 'number' ? response.status : undefined,
  };
}

const SESSION_ERROR_COPY: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  page_out_of_range: {
    id: 'pages.runtime.sessions.queryError.pageOutOfRange',
    defaultMessage: '页码超出范围，请返回可用页或缩小时间范围。',
  },
  query_too_broad: {
    id: 'pages.runtime.sessions.queryError.tooBroad',
    defaultMessage: '查询范围过大，请缩短时间范围或增加终端/产品筛选。',
  },
  snapshot_expired: {
    id: 'pages.runtime.sessions.queryError.snapshotExpired',
    defaultMessage: '查询快照已失效，请刷新后重新查询。',
  },
  as_of_expired: {
    id: 'pages.runtime.sessions.queryError.snapshotExpired',
    defaultMessage: '查询快照已失效，请刷新后重新查询。',
  },
  invalid_as_of: {
    id: 'pages.runtime.sessions.queryError.snapshotExpired',
    defaultMessage: '查询快照已失效，请刷新后重新查询。',
  },
  stale_snapshot: {
    id: 'pages.runtime.sessions.queryError.snapshotExpired',
    defaultMessage: '查询快照已失效，请刷新后重新查询。',
  },
  query_timeout: {
    id: 'pages.runtime.sessions.queryError.timeout',
    defaultMessage: '查询超时，请缩短时间范围或增加筛选条件。',
  },
  unauthenticated: {
    id: 'pages.runtime.sessions.queryError.unauthenticated',
    defaultMessage: '登录已失效，请重新登录。',
  },
};

/**
 * 把后端查询错误（`{code, message}` 或网关 `{error}`）转成面向用户的中文。
 * 未知错误保留服务端消息，不把它伪装成“没有结果”。
 */
export function describeSessionQueryError(error: unknown): string {
  const intl = getIntl();
  const { code, message, status } = parseQueryError(error);
  const known = code ? SESSION_ERROR_COPY[code] : undefined;
  if (known) return intl.formatMessage(known);
  if (status === 401)
    return intl.formatMessage({
      id: 'pages.runtime.sessions.queryError.unauthenticated',
      defaultMessage: '登录已失效，请重新登录。',
    });
  if (status === 403)
    return intl.formatMessage({
      id: 'pages.runtime.sessions.queryError.forbidden',
      defaultMessage: '没有查看这些会话的权限。',
    });
  const text = message?.trim();
  return (
    text ||
    intl.formatMessage({
      id: 'pages.runtime.sessions.queryError.unknown',
      defaultMessage: '会话查询失败，请稍后重试。',
    })
  );
}

/**
 * 页码会话查询。只有首次加载、筛选/排序/页大小变化或 refresh 才不带
 * `as_of` 并开启新快照；快照有效后任意页码（含返回第 1 页）都复用同一
 * `as_of`，新会话不会顶动页码。
 *
 * 首屏只发送 `from`，`to` 由后端取为快照 `as_of`；响应回显的 `range.from`
 * 会作为快照窗口下界被后续页原样复用，避免首屏与后续页使用不同时间窗口。
 *
 * `refresh` 会丢弃当前快照并查询第 1 页；调用方随后把受控页码重置为 1 时，
 * hook 会解除内部覆盖并恢复正常分页。
 */
export function useSessionPage(params: SessionQuery): SessionPageState {
  const queryClient = useQueryClient();
  const signature = useMemo(
    () => filterSignature(params),
    [
      params.range,
      params.from,
      params.to,
      params.pageSize,
      params.endpointId,
      params.agentProduct,
      params.osUserId,
      params.status,
      params.risk,
      params.order,
      params.search,
    ],
  );

  const [snapshot, setSnapshot] = useState<SessionSnapshot | null>(null);
  const [refreshPage, setRefreshPage] = useState<number | null>(null);
  const [revision, setRevision] = useState(0);

  // refresh 后页码被覆盖为 1；调用方翻页时解除覆盖，恢复受控页码。
  const lastPageRef = useRef(params.page);
  useEffect(() => {
    if (lastPageRef.current === params.page) return;
    lastPageRef.current = params.page;
    setRefreshPage(null);
  }, [params.page]);

  // 筛选/排序/页大小变化同样固定在第 1 页，直到调用方翻页。
  const lastSignatureRef = useRef(signature);
  useEffect(() => {
    if (lastSignatureRef.current === signature) return;
    lastSignatureRef.current = signature;
    setRefreshPage(1);
  }, [signature]);

  const snapshotValid = snapshot !== null && snapshot.signature === signature;
  const asOf = snapshotValid ? snapshot.asOf : undefined;
  const windowFrom = snapshotValid ? snapshot.from : undefined;
  // 已有快照但筛选条件变化时回到第 1 页；首次加载则保留调用方指定的页码。
  const filterChanged = snapshot !== null && !snapshotValid;
  const page = refreshPage ?? (filterChanged ? 1 : params.page);
  // 记录本次请求实际发送的 from；响应缺少 range 时用它固定快照窗口。
  const requestFromRef = useRef<string | undefined>(undefined);

  const queryKey = useMemo(
    () => sessionPageQueryKey({ params, asOf, revision, page }),
    [
      params.range,
      params.from,
      params.to,
      params.pageSize,
      asOf,
      revision,
      page,
      params.endpointId,
      params.agentProduct,
      params.osUserId,
      params.status,
      params.risk,
      params.order,
      params.search,
    ],
  );

  const query = useQuery({
    queryKey,
    queryFn: async ({ signal }) => {
      // 首屏只发送 from，由后端把 to 默认为快照 as_of；后续页复用同一个
      // from 和 as_of，保证所有页的时间窗口完全一致。自定义时间范围
      // （from/to）由调用方指定，快照仍按首屏 from 固定。
      const window = rangeToWindow(params.range);
      const from =
        windowFrom ??
        params.from ??
        firstPageWindowFrom(params.range, window.from);
      requestFromRef.current = from;
      const request: SessionPageParams = {
        page,
        page_size: params.pageSize,
        as_of: asOf,
        from,
        to: params.to,
        ...toWireFilters(params),
      };
      return listSessionPage(request, signal);
    },
    placeholderData: keepPreviousData,
    // 快照内的页数据不可变，命中后不再重复请求；没有 as_of 的 key 表示
    // 新快照请求，保持可重新获取，避免复用旧筛选的快照缓存。
    staleTime: asOf ? Infinity : 0,
  });

  const data = query.data;
  const isPlaceholder = query.isPlaceholderData;

  useEffect(() => {
    if (!data || isPlaceholder) return;
    // 优先使用服务端回显的窗口下界；缺失时沿用本次实际发送的 from。
    const snapshotFrom = data.range?.from ?? requestFromRef.current;
    if (!snapshotFrom) return;
    if (snapshot?.asOf === data.as_of && snapshot.signature === signature) {
      // 快照已经固定；后续页即使回显不同的 range.from 也不改窗口。
      return;
    }
    // 仍在请求或请求失败时，data 可能来自旧缓存的同一筛选；不能把它
    // 当成新快照，否则会退回旧 as_of。
    if (query.isFetching || query.error) return;
    // 首次快照请求还没有 as_of；把同一份数据写到带 as_of 的 key，
    // 避免 key 切换时对同一快照重复请求。
    queryClient.setQueryData(
      sessionPageQueryKey({ params, asOf: data.as_of, revision, page }),
      data,
    );
    setSnapshot((previous) =>
      previous &&
      previous.asOf === data.as_of &&
      previous.signature === signature &&
      previous.from === snapshotFrom
        ? previous
        : { asOf: data.as_of, from: snapshotFrom, signature },
    );
  }, [
    data,
    isPlaceholder,
    snapshot,
    signature,
    queryClient,
    query.isFetching,
    query.error,
    params,
    revision,
    page,
  ]);

  const refresh = useCallback(() => {
    setSnapshot(null);
    setRefreshPage(1);
    setRevision((value) => value + 1);
  }, []);

  return {
    data,
    isPlaceholder,
    loading: query.isPending,
    fetching: query.isFetching,
    error: query.error ? describeSessionQueryError(query.error) : null,
    refresh,
  };
}
