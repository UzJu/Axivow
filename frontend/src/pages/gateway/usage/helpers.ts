import { getIntl } from '@umijs/max';
import type { GatewaySeriesPoint } from '@/services/axivow/gateway';

export type RangeKey = '1h' | '24h' | '7d';

export type UsageTotals = {
  requests: number;
  tokens: number;
  input_tokens: number;
  output_tokens: number;
  ttft_ms: number;
  ttft_samples: number;
  blocked: number;
};

export type TrendPoint = {
  bucket: string;
  requests: number;
  blocked: number;
  tokens: number;
  intervalLabel: string;
  axisLabel: string;
};

export const HOUR_MS = 3_600_000;

export const RANGE_HOURS: Record<RangeKey, number> = {
  '1h': 1,
  '24h': 24,
  '7d': 168,
};

export const RANGE_OPTIONS: {
  labelId: string;
  label: string;
  value: RangeKey;
}[] = [
  {
    labelId: 'pages.gateway.requests.range.last1h',
    label: '最近 1 小时',
    value: '1h',
  },
  {
    labelId: 'pages.gateway.requests.range.last24h',
    label: '最近 24 小时',
    value: '24h',
  },
  {
    labelId: 'pages.gateway.requests.range.last7d',
    label: '最近 7 天',
    value: '7d',
  },
];

export function rangeLabel(key: RangeKey): string {
  const option =
    RANGE_OPTIONS.find((item) => item.value === key) ?? RANGE_OPTIONS[1];
  return getIntl().formatMessage({
    id: option.labelId,
    defaultMessage: option.label,
  });
}

export function rangeWindow(key: RangeKey, now = new Date()) {
  return {
    from: new Date(now.getTime() - RANGE_HOURS[key] * HOUR_MS),
    to: now,
  };
}

function pad2(value: number): string {
  return String(value).padStart(2, '0');
}

/** 图表横轴按浏览器本地时区渲染；长范围带日期，避免跨天混淆。 */
export function axisLabel(value: string, withDate: boolean): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const time = `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
  if (!withDate) return time;
  return `${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${time}`;
}

/** 时间桶的本地时间区间；跨天时补上结束日期。 */
export function formatInterval(startMs: number, endMs: number): string {
  const start = new Date(startMs);
  const end = new Date(endMs);
  const head = `${pad2(start.getMonth() + 1)}-${pad2(start.getDate())} ${pad2(start.getHours())}:00`;
  const sameDay =
    start.getFullYear() === end.getFullYear() &&
    start.getMonth() === end.getMonth() &&
    start.getDate() === end.getDate();
  const tail = sameDay
    ? `${pad2(end.getHours())}:00`
    : `${pad2(end.getMonth() + 1)}-${pad2(end.getDate())} ${pad2(end.getHours())}:00`;
  return `${head}–${tail}`;
}

export function formatDateTime(value?: string | null): string {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`;
}

/**
 * 后端按 date_trunc('hour') 聚合。时间桶可能因数据库时区带有非整点偏移，
 * 这里以返回的第一个桶的偏移为基准补齐整条时间线；没有数据时按整点对齐。
 */
export function buildTrend(
  from: Date,
  to: Date,
  items: GatewaySeriesPoint[],
  withDate: boolean,
): TrendPoint[] {
  const byBucket = new Map<number, GatewaySeriesPoint>();
  for (const item of items) {
    const time = new Date(item.bucket).getTime();
    if (!Number.isNaN(time)) byBucket.set(time, item);
  }
  const first = items.length > 0 ? new Date(items[0].bucket).getTime() : NaN;
  const offsetMs = Number.isNaN(first)
    ? 0
    : ((first % HOUR_MS) + HOUR_MS) % HOUR_MS;
  const startMs =
    Math.floor((from.getTime() - offsetMs) / HOUR_MS) * HOUR_MS + offsetMs;
  const endMs =
    Math.floor((to.getTime() - offsetMs) / HOUR_MS) * HOUR_MS + offsetMs;
  if (endMs < startMs) return [];

  const points: TrendPoint[] = [];
  for (let time = startMs; time <= endMs; time += HOUR_MS) {
    const item = byBucket.get(time);
    points.push({
      bucket: new Date(time).toISOString(),
      requests: item?.requests ?? 0,
      blocked: item?.blocked ?? 0,
      tokens: item?.tokens ?? 0,
      intervalLabel: formatInterval(time, time + HOUR_MS),
      axisLabel: axisLabel(new Date(time).toISOString(), withDate),
    });
  }
  return points;
}

/** 点击时间桶时只查询该桶与当前窗口的重叠部分。 */
export function clampBucket(
  bucket: string,
  from: Date,
  to: Date,
): { from: string; to: string } {
  const start = new Date(bucket);
  if (Number.isNaN(start.getTime())) {
    return { from: from.toISOString(), to: to.toISOString() };
  }
  const startMs = Math.max(start.getTime(), from.getTime());
  const endMs = Math.min(start.getTime() + HOUR_MS, to.getTime());
  if (endMs <= startMs) {
    return {
      from: start.toISOString(),
      to: new Date(start.getTime() + HOUR_MS).toISOString(),
    };
  }
  return {
    from: new Date(startMs).toISOString(),
    to: new Date(endMs).toISOString(),
  };
}

export function buildRequestsUrl(params: {
  from?: string;
  to?: string;
  q?: string;
  decision?: string;
  status?: string;
  scope?: string;
}): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value) search.set(key, value);
  }
  const query = search.toString();
  return query ? `/gateway/requests?${query}` : '/gateway/requests';
}

export function formatShare(part: number, total: number): string {
  if (!total || !Number.isFinite(part) || !Number.isFinite(total)) return '—';
  return `${((part / total) * 100).toFixed(2)}%`;
}

export function formatRate(value?: number): string {
  if (value == null || Number.isNaN(value)) return '—';
  const percent = value <= 1 ? value * 100 : value;
  return `${percent.toFixed(2)}%`;
}

export function latestTrafficBucket(
  items: GatewaySeriesPoint[],
): GatewaySeriesPoint | null {
  let latest: GatewaySeriesPoint | null = null;
  for (const item of items) {
    if (item.requests <= 0) continue;
    if (
      !latest ||
      new Date(item.bucket).getTime() > new Date(latest.bucket).getTime()
    ) {
      latest = item;
    }
  }
  return latest;
}
