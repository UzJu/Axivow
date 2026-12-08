import { getIntl } from '@umijs/max';

export function formatCount(n?: number): string {
  if (n == null || Number.isNaN(n)) return '—';
  if (n >= 1e9) return `${(n / 1e9).toFixed(2).replace(/\.?0+$/, '')}B`;
  if (n >= 1e6) return `${(n / 1e6).toFixed(2).replace(/\.?0+$/, '')}M`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1).replace(/\.0$/, '')}K`;
  return String(n);
}

export function formatDuration(ms?: number): string {
  if (ms == null || ms <= 0) return '—';
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}s`;
  return `${ms}ms`;
}

export function formatTime(value?: string): string {
  if (!value) return '—';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/**
 * 长范围（7 天等）显示日期 + 分钟，短范围只显示时分秒。
 * 时间按浏览器本地时区渲染，与服务端 UTC 存储口径区分。
 */
export function formatTimeBySpan(value: string | undefined, withDate: boolean): string {
  if (!value) return '—';
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, '0');
  const time = `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  if (!withDate) return time;
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/**
 * 统一提取后端错误原因。后端同时存在 {code,message,request_id}（控制面）
 * 与 {error} / {error:{message,code}}（网关数据面）两种错误体。
 */
export function apiErrorText(err: unknown, fallback?: string): string {
  const fallbackText =
    fallback ??
    getIntl().formatMessage({
      id: 'pages.gateway.shared.requestFailed',
      defaultMessage: '请求失败',
    });
  const error = err as {
    response?: {
      data?: {
        message?: string;
        error?: string | { message?: string; code?: string };
        code?: string;
      };
    };
    message?: string;
  };
  const body = error?.response?.data;
  const nested = body?.error;
  const nestedText =
    typeof nested === 'string' ? nested : nested?.message || nested?.code;
  return (
    body?.message ||
    nestedText ||
    body?.code ||
    (err instanceof Error ? err.message : fallbackText)
  );
}

export function decisionLabel(decision?: string): {
  text: string;
  color: string;
} {
  const intl = getIntl();
  switch ((decision || '').toLowerCase()) {
    case 'allow':
    case 'pass':
      return {
        text: intl.formatMessage({
          id: 'pages.gateway.shared.decision.allow',
          defaultMessage: '放行',
        }),
        color: 'green',
      };
    case 'redact':
      return {
        text: intl.formatMessage({
          id: 'pages.gateway.shared.decision.redact',
          defaultMessage: '脱敏',
        }),
        color: 'blue',
      };
    case 'alert':
      return {
        text: intl.formatMessage({
          id: 'pages.gateway.shared.decision.alert',
          defaultMessage: '告警',
        }),
        color: 'orange',
      };
    case 'block':
    case 'blocked':
      return {
        text: intl.formatMessage({
          id: 'pages.gateway.shared.decision.block',
          defaultMessage: '阻断',
        }),
        color: 'red',
      };
    case 'deny':
    case 'denied':
      return {
        text: intl.formatMessage({
          id: 'pages.gateway.shared.decision.deny',
          defaultMessage: '拒绝',
        }),
        color: 'volcano',
      };
    case 'observe':
      return {
        text: intl.formatMessage({
          id: 'pages.gateway.shared.decision.observe',
          defaultMessage: '仅记录',
        }),
        color: 'default',
      };
    default:
      return { text: decision || '—', color: 'default' };
  }
}
