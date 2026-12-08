import { getIntl, getLocale } from '@umijs/max';
import {
  SESSION_MAX_PAGES,
  SESSION_PAGE_SIZES,
  type SessionOrder,
  type SessionPage,
  type SessionPageItem,
  type SessionPageSize,
  type SessionRange,
} from './types';

/**
 * 会话浏览器的 URL 状态、分组与展示格式化。这里保持纯函数，
 * 便于把可分享的查询参数、分页上限和时间分组一起测试。
 */

export type SessionBrowserView = 'sessions' | 'terminals';
export type SessionBrowserStatus = 'all' | 'active' | 'resumed' | 'ended';
export type SessionBrowserRisk = 'all' | 'risk' | 'gap';
export type SessionQuickFilter = 'all' | 'active' | 'ended' | 'risk' | 'gap';

export type SessionBrowserState = {
  session: string;
  endpoint: string;
  product: string;
  user: string;
  status: SessionBrowserStatus;
  risk: SessionBrowserRisk;
  range: SessionRange;
  order: SessionOrder;
  q: string;
  page: number;
  pageSize: SessionPageSize;
  view: SessionBrowserView;
};

export const DEFAULT_SESSION_BROWSER_STATE: SessionBrowserState = {
  session: '',
  endpoint: '',
  product: '',
  user: '',
  status: 'all',
  risk: 'all',
  range: '24h',
  order: 'recent',
  q: '',
  page: 1,
  pageSize: 20,
  view: 'sessions',
};

export const RANGE_SHORT_LABEL_KEYS: Record<SessionRange, string> = {
  '1h': 'pages.runtime.sessions.range.1h',
  '24h': 'pages.runtime.sessions.range.24h',
  '7d': 'pages.runtime.sessions.range.7d',
  '30d': 'pages.runtime.sessions.range.30d',
};

const RANGE_SHORT_MESSAGES: Record<
  SessionRange,
  { id: string; defaultMessage: string }
> = {
  '1h': {
    id: RANGE_SHORT_LABEL_KEYS['1h'],
    defaultMessage: '近 1 小时',
  },
  '24h': {
    id: RANGE_SHORT_LABEL_KEYS['24h'],
    defaultMessage: '近 24 小时',
  },
  '7d': {
    id: RANGE_SHORT_LABEL_KEYS['7d'],
    defaultMessage: '近 7 天',
  },
  '30d': {
    id: RANGE_SHORT_LABEL_KEYS['30d'],
    defaultMessage: '近 30 天',
  },
};

export function rangeShortLabel(range: SessionRange): string {
  return getIntl().formatMessage(RANGE_SHORT_MESSAGES[range]);
}

export const WIDER_RANGE: Record<SessionRange, SessionRange> = {
  '1h': '24h',
  '24h': '7d',
  '7d': '30d',
  '30d': '30d',
};

const RANGE_VALUES: SessionRange[] = ['1h', '24h', '7d', '30d'];
const STATUS_VALUES: SessionBrowserStatus[] = [
  'all',
  'active',
  'resumed',
  'ended',
];
const RISK_VALUES: SessionBrowserRisk[] = ['all', 'risk', 'gap'];

function normalizeSearch(input: URLSearchParams | string): URLSearchParams {
  if (typeof input !== 'string') return input;
  return new URLSearchParams(input.startsWith('?') ? input.slice(1) : input);
}

function pick<T extends string>(
  value: string | null,
  allowed: readonly T[],
  fallback: T,
): T {
  return value && (allowed as readonly string[]).includes(value)
    ? (value as T)
    : fallback;
}

function isPageSize(value: number): value is SessionPageSize {
  return (SESSION_PAGE_SIZES as readonly number[]).includes(value);
}

/** 从 URL 读取浏览器状态；非法值回退到默认值，保证深链不会崩溃。 */
export function parseBrowserState(
  input: URLSearchParams | string,
): SessionBrowserState {
  const search = normalizeSearch(input);
  const pageRaw = Number(search.get('page'));
  const sizeRaw = Number(search.get('page_size'));
  const page =
    Number.isInteger(pageRaw) && pageRaw > 0
      ? Math.min(pageRaw, SESSION_MAX_PAGES)
      : 1;

  return {
    session: search.get('session')?.trim() ?? '',
    endpoint: search.get('endpoint')?.trim() ?? '',
    product: search.get('product')?.trim() ?? '',
    user: search.get('user')?.trim() ?? '',
    status: pick(search.get('status'), STATUS_VALUES, 'all'),
    risk: pick(search.get('risk'), RISK_VALUES, 'all'),
    range: pick(search.get('range'), RANGE_VALUES, '24h'),
    order: search.get('order') === 'oldest' ? 'oldest' : 'recent',
    q: search.get('q') ?? '',
    page,
    pageSize: isPageSize(sizeRaw) ? sizeRaw : 20,
    view: search.get('view') === 'terminals' ? 'terminals' : 'sessions',
  };
}

/** 写回 URL；默认值省略，保持分享链接紧凑。 */
export function browserStateToSearchParams(
  state: SessionBrowserState,
): URLSearchParams {
  const params = new URLSearchParams();
  if (state.session) params.set('session', state.session);
  if (state.endpoint) params.set('endpoint', state.endpoint);
  if (state.product) params.set('product', state.product);
  if (state.user) params.set('user', state.user);
  if (state.status !== 'all') params.set('status', state.status);
  if (state.risk !== 'all') params.set('risk', state.risk);
  if (state.range !== '24h') params.set('range', state.range);
  if (state.order !== 'recent') params.set('order', state.order);
  if (state.q) params.set('q', state.q);
  if (state.page !== 1) params.set('page', String(state.page));
  if (state.pageSize !== 20) params.set('page_size', String(state.pageSize));
  if (state.view !== 'sessions') params.set('view', state.view);
  return params;
}

export function browserStateToSearch(state: SessionBrowserState): string {
  return browserStateToSearchParams(state).toString();
}

const PAGE_RESET_KEYS = [
  'endpoint',
  'product',
  'user',
  'status',
  'risk',
  'range',
  'order',
  'q',
  'pageSize',
] as const satisfies ReadonlyArray<keyof SessionBrowserState>;

/**
 * 合并 URL 状态变更。筛选、排序、时间范围和页大小变化会回到第 1 页；
 * 选中会话或视图切换不改变页码。
 */
export function applyBrowserPatch(
  current: SessionBrowserState,
  patch: Partial<SessionBrowserState>,
): SessionBrowserState {
  const next = { ...current, ...patch };
  const resetPage = PAGE_RESET_KEYS.some(
    (key) => patch[key] !== undefined && patch[key] !== current[key],
  );
  if (resetPage && patch.page === undefined) next.page = 1;
  if (!Number.isInteger(next.page) || next.page < 1) next.page = 1;
  return next;
}

/** 当前生效的快捷筛选 chip；不在快捷集合内的 URL 状态回退到“全部”。 */
export function quickFilterOf(state: SessionBrowserState): SessionQuickFilter {
  if (state.risk === 'risk') return 'risk';
  if (state.risk === 'gap') return 'gap';
  if (state.status === 'active' || state.status === 'resumed') return 'active';
  if (state.status === 'ended') return 'ended';
  return 'all';
}

export function quickFilterPatch(
  filter: SessionQuickFilter,
): Partial<SessionBrowserState> {
  switch (filter) {
    case 'active':
      return { status: 'active', risk: 'all' };
    case 'ended':
      return { status: 'ended', risk: 'all' };
    case 'risk':
      return { status: 'all', risk: 'risk' };
    case 'gap':
      return { status: 'all', risk: 'gap' };
    default:
      return { status: 'all', risk: 'all' };
  }
}

function trimNumber(value: number): string {
  return Number(value.toFixed(1)).toString();
}

/** 大数用中文万/亿压缩，英文用 K/M/B；缺失值统一显示“—”。 */
export function formatCount(value?: number | null): string {
  if (value == null || !Number.isFinite(value)) return '—';
  const intl = getIntl();
  const locale = getLocale();
  const abs = Math.abs(value);
  if (locale.startsWith('zh')) {
    if (abs >= 100_000_000) {
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.model.countLarge',
          defaultMessage: '{value} 亿',
        },
        { value: trimNumber(value / 100_000_000) },
      );
    }
    if (abs >= 10_000) {
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.model.countMedium',
          defaultMessage: '{value} 万',
        },
        { value: trimNumber(value / 10_000) },
      );
    }
  } else {
    if (abs >= 1_000_000_000) {
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.model.countLarge',
          defaultMessage: '{value} 亿',
        },
        { value: trimNumber(value / 1_000_000_000) },
      );
    }
    if (abs >= 1_000_000) {
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.model.countMedium',
          defaultMessage: '{value} 万',
        },
        { value: trimNumber(value / 1_000_000) },
      );
    }
    if (abs >= 1_000) {
      return intl.formatMessage(
        {
          id: 'pages.runtime.sessions.model.countSmall',
          defaultMessage: '{value} 千',
        },
        { value: trimNumber(value / 1_000) },
      );
    }
  }
  return new Intl.NumberFormat(locale).format(value);
}

export function shortId(value?: string): string {
  if (!value) return '—';
  return value.length > 10 ? `${value.slice(0, 8)}…` : value;
}

export function sessionTitle(item: SessionPageItem): string {
  const title = item.title?.trim();
  if (title) return title;
  if (item.native_session_id) return item.native_session_id;
  return getIntl().formatMessage(
    {
      id: 'pages.runtime.sessions.model.sessionTitleFallback',
      defaultMessage: '会话 {id}',
    },
    { id: shortId(item.id) },
  );
}

export function fidelityLabel(item: Pick<SessionPageItem, 'fidelity'>): string {
  return (
    item.fidelity ??
    getIntl().formatMessage({
      id: 'pages.runtime.sessions.model.noFidelity',
      defaultMessage: '无画像',
    })
  );
}

export function trustLabel(trust?: SessionPageItem['trust']): string {
  const intl = getIntl();
  switch (trust) {
    case 'trusted':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.trust.trusted',
        defaultMessage: '可信',
      });
    case 'untrusted':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.trust.untrusted',
        defaultMessage: '不可信',
      });
    case 'unknown':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.trust.unknown',
        defaultMessage: '未知',
      });
    case 'not-required':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.trust.notRequired',
        defaultMessage: '无需信任',
      });
    default:
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.trust.unknown',
        defaultMessage: '未知',
      });
  }
}

export function sessionStatusLabel(status?: string): string {
  const intl = getIntl();
  switch (status) {
    case 'active':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.status.active',
        defaultMessage: '进行中',
      });
    case 'resumed':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.status.resumed',
        defaultMessage: '已恢复',
      });
    case 'ended':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.status.ended',
        defaultMessage: '已结束',
      });
    case 'stale':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.model.status.stale',
        defaultMessage: '已过期',
      });
    default:
      return (
        status ||
        intl.formatMessage({
          id: 'pages.runtime.sessions.model.status.unknown',
          defaultMessage: '未知',
        })
      );
  }
}

function parseTime(value?: string | null): number | null {
  if (!value) return null;
  const time = Date.parse(value);
  return Number.isFinite(time) ? time : null;
}

function pad(value: number): string {
  return String(value).padStart(2, '0');
}

function dayStart(date: Date): number {
  return new Date(
    date.getFullYear(),
    date.getMonth(),
    date.getDate(),
  ).getTime();
}

function isYesterday(date: Date, now: Date): boolean {
  const yesterday = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() - 1,
  );
  return (
    date.getFullYear() === yesterday.getFullYear() &&
    date.getMonth() === yesterday.getMonth() &&
    date.getDate() === yesterday.getDate()
  );
}

function relevantTime(item: SessionPageItem): number | null {
  return (
    parseTime(item.last_event_at) ??
    parseTime(item.ended_at) ??
    parseTime(item.started_at)
  );
}

/** 近期活动：刚刚 / N 分钟前 / N 小时前 / 昨天 HH:mm / MM-DD HH:mm。 */
export function formatRelativeTime(
  value: string | undefined,
  now: Date = new Date(),
): string {
  const intl = getIntl();
  const time = parseTime(value);
  if (time == null) return '—';
  const diff = now.getTime() - time;
  if (diff < 0) {
    const date = new Date(time);
    return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }
  if (diff < 60_000) {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.model.time.justNow',
      defaultMessage: '刚刚',
    });
  }
  if (diff < 3_600_000) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.model.time.minutesAgo',
        defaultMessage: '{minutes} 分钟前',
      },
      { minutes: Math.floor(diff / 60_000) },
    );
  }

  const date = new Date(time);
  if (dayStart(date) === dayStart(now)) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.model.time.hoursAgo',
        defaultMessage: '{hours} 小时前',
      },
      { hours: Math.floor(diff / 3_600_000) },
    );
  }
  if (isYesterday(date, now)) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.model.time.yesterday',
        defaultMessage: '昨天 {time}',
      },
      { time: `${pad(date.getHours())}:${pad(date.getMinutes())}` },
    );
  }
  if (date.getFullYear() === now.getFullYear()) {
    return `${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/** 会话时长；进行中会话以最近事件时间为界。 */
export function formatDuration(
  startedAt?: string,
  endedAt?: string | null,
  now: Date = new Date(),
): string {
  const from = parseTime(startedAt);
  if (from == null) return '—';
  const to = endedAt ? parseTime(endedAt) : now.getTime();
  if (to == null || !Number.isFinite(to)) return '—';
  const duration = Math.max(0, to - from);
  const intl = getIntl();
  if (duration < 1000) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.model.duration.milliseconds',
        defaultMessage: '{value} 毫秒',
      },
      { value: Math.round(duration) },
    );
  }
  if (duration < 60_000) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.model.duration.seconds',
        defaultMessage: '{value} 秒',
      },
      { value: trimNumber(duration / 1000) },
    );
  }

  const totalSeconds = Math.floor(duration / 1000);
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  if (hours > 0) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.model.duration.hoursMinutes',
        defaultMessage: '{hours} 小时 {minutes} 分',
      },
      { hours, minutes },
    );
  }
  if (minutes > 0) {
    return seconds > 0
      ? intl.formatMessage(
          {
            id: 'pages.runtime.sessions.model.duration.minutesSeconds',
            defaultMessage: '{minutes} 分 {seconds} 秒',
          },
          { minutes, seconds },
        )
      : intl.formatMessage(
          {
            id: 'pages.runtime.sessions.model.duration.minutes',
            defaultMessage: '{minutes} 分',
          },
          { minutes },
        );
  }
  return intl.formatMessage(
    {
      id: 'pages.runtime.sessions.model.duration.secondsOnly',
      defaultMessage: '{seconds} 秒',
    },
    { seconds },
  );
}

export type SessionGroupKey = 'active' | 'today' | 'yesterday' | 'earlier';

export type SessionGroup = {
  key: SessionGroupKey;
  label: string;
  items: SessionPageItem[];
};

const GROUP_LABEL_MESSAGES: Record<
  SessionGroupKey,
  { id: string; defaultMessage: string }
> = {
  active: {
    id: 'pages.runtime.sessions.model.group.active',
    defaultMessage: '进行中',
  },
  today: {
    id: 'pages.runtime.sessions.model.group.today',
    defaultMessage: '今天',
  },
  yesterday: {
    id: 'pages.runtime.sessions.model.group.yesterday',
    defaultMessage: '昨天',
  },
  earlier: {
    id: 'pages.runtime.sessions.model.group.earlier',
    defaultMessage: '更早',
  },
};

function groupLabel(key: SessionGroupKey): string {
  return getIntl().formatMessage(GROUP_LABEL_MESSAGES[key]);
}

const GROUP_ORDER: SessionGroupKey[] = [
  'active',
  'today',
  'yesterday',
  'earlier',
];

/**
 * 只对当前页按 `server_time` 分组；服务端排序决定组内顺序，
 * 前端不做全局重排。进行中的会话优先进入“进行中”组。
 */
export function groupSessions(
  items: SessionPageItem[],
  serverTime?: string,
): SessionGroup[] {
  const now = new Date(parseTime(serverTime) ?? Date.now());
  const todayStart = dayStart(now);
  const yesterday = new Date(
    now.getFullYear(),
    now.getMonth(),
    now.getDate() - 1,
  );
  const yesterdayStart = dayStart(yesterday);

  const buckets: Record<SessionGroupKey, SessionPageItem[]> = {
    active: [],
    today: [],
    yesterday: [],
    earlier: [],
  };

  for (const item of items) {
    if (item.status === 'active' || item.status === 'resumed') {
      buckets.active.push(item);
      continue;
    }
    const time = relevantTime(item);
    if (time == null) {
      buckets.earlier.push(item);
    } else if (time >= todayStart) {
      buckets.today.push(item);
    } else if (time >= yesterdayStart) {
      buckets.yesterday.push(item);
    } else {
      buckets.earlier.push(item);
    }
  }

  return GROUP_ORDER.map((key) => ({
    key,
    label: groupLabel(key),
    items: buckets[key],
  })).filter((group) => group.items.length > 0);
}

/** 后端允许的最大页码，前端硬上限同样不超过 200 页。 */
export function clampMaxPage(value?: number): number {
  if (!value || !Number.isFinite(value) || value < 1) return SESSION_MAX_PAGES;
  return Math.min(Math.floor(value), SESSION_MAX_PAGES);
}

/** 近似总页数；不信任超过 max_page 的 page_count。 */
export function browserPageCount(page?: SessionPage): number {
  if (!page) return 1;
  const maxPage = clampMaxPage(page.max_page);
  if (page.page_count && page.page_count > 0) {
    return Math.min(page.page_count, maxPage);
  }
  if (page.approx_total && page.approx_total > 0) {
    return Math.max(
      1,
      Math.min(maxPage, Math.ceil(page.approx_total / page.page_size)),
    );
  }
  return 1;
}

/** 分页器 total：min(approx_total, max_page * page_size)，避免生成超过 200 页。 */
export function browserTotal(page?: SessionPage): number {
  if (!page) return 0;
  const maxPage = clampMaxPage(page.max_page);
  const pages = browserPageCount(page);
  const total = page.approx_total ?? pages * page.page_size;
  return Math.min(total, maxPage * page.page_size);
}
