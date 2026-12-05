import { getIntl } from '@umijs/max';
import dayjs from 'dayjs';
import type {
  CollectionState,
  ReceiptInfo,
  ReceiptState,
  SecurityLevel,
} from './types';

export function formatRelative(iso?: string, now = new Date()): string {
  const intl = getIntl();
  const notReported = () =>
    intl.formatMessage({
      id: 'pages.runtime.sessions.utils.notReported',
      defaultMessage: '未上报',
    });
  if (!iso) return notReported();
  const value = Date.parse(iso);
  if (!Number.isFinite(value)) return notReported();
  const diff = now.getTime() - value;
  if (diff < 60_000) {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.justNow',
      defaultMessage: '刚刚',
    });
  }
  const minutes = Math.floor(diff / 60_000);
  if (minutes < 60) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.utils.minutesAgo',
        defaultMessage: '{minutes} 分钟前',
      },
      { minutes },
    );
  }
  const hours = Math.floor(minutes / 60);
  if (hours < 24) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.utils.hoursAgo',
        defaultMessage: '{hours} 小时前',
      },
      { hours },
    );
  }
  const days = Math.floor(hours / 24);
  if (days === 1) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.utils.yesterday',
        defaultMessage: '昨天 {time}',
      },
      { time: dayjs(iso).format('HH:mm') },
    );
  }
  if (days < 7) {
    return intl.formatMessage(
      {
        id: 'pages.runtime.sessions.utils.daysAgo',
        defaultMessage: '{days} 天前',
      },
      { days },
    );
  }
  return dayjs(iso).format('MM-DD HH:mm');
}

export function formatDateTime(iso?: string): string {
  if (!iso) {
    return getIntl().formatMessage({
      id: 'pages.runtime.sessions.utils.notReported',
      defaultMessage: '未上报',
    });
  }
  return dayjs(iso).format('YYYY-MM-DD HH:mm:ss');
}

export function formatTime(iso?: string): string {
  if (!iso) return '—';
  return dayjs(iso).format('HH:mm:ss');
}

export function formatDuration(from?: string, to?: string): string {
  const intl = getIntl();
  if (!from || !to) {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.noObservedEnd',
      defaultMessage: '未观测到结束',
    });
  }
  const duration = Date.parse(to) - Date.parse(from);
  if (!Number.isFinite(duration) || duration < 0) {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.notReported',
      defaultMessage: '未上报',
    });
  }
  const minutes = Math.floor(duration / 60_000);
  const seconds = Math.round((duration % 60_000) / 1000);
  if (minutes < 1) return `${seconds}s`;
  const hours = Math.floor(minutes / 60);
  if (hours < 1) return `${minutes}m ${seconds}s`;
  return `${hours}h ${minutes % 60}m`;
}

export const SEVERITY_META: Record<
  SecurityLevel,
  { color: string; order: number }
> = {
  high: { color: 'red', order: 0 },
  medium: { color: 'orange', order: 1 },
  low: { color: 'blue', order: 2 },
};

export function severityLabel(level: SecurityLevel): string {
  const intl = getIntl();
  switch (level) {
    case 'high':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.severity.high',
        defaultMessage: '高危',
      });
    case 'medium':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.severity.medium',
        defaultMessage: '中危',
      });
    case 'low':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.severity.low',
        defaultMessage: '低危',
      });
    default:
      return level;
  }
}

export const COLLECTION_META: Record<CollectionState, { color: string }> = {
  reported: { color: 'green' },
  'not-reported': { color: 'orange' },
  unsupported: { color: 'default' },
  'observed-zero': { color: 'blue' },
  unrecognized: { color: 'gold' },
};

export function collectionLabel(state: CollectionState): string {
  const intl = getIntl();
  switch (state) {
    case 'reported':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.reported',
        defaultMessage: '已上报',
      });
    case 'not-reported':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.notReported',
        defaultMessage: '未上报',
      });
    case 'unsupported':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.unsupported',
        defaultMessage: '接入不支持',
      });
    case 'observed-zero':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.observedZero',
        defaultMessage: '已采集，观察到 0 条',
      });
    case 'unrecognized':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.unrecognized',
        defaultMessage: '已收到，尚未识别',
      });
    default:
      return state;
  }
}

export function collectionDescription(state: CollectionState): string {
  const intl = getIntl();
  switch (state) {
    case 'reported':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.reported.description',
        defaultMessage: '已收到该数据源的事件。',
      });
    case 'not-reported':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.notReported.description',
        defaultMessage: '预期会采集，但当前没有收到数据。',
      });
    case 'unsupported':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.unsupported.description',
        defaultMessage: '当前 Agent 接入方式无法提供该数据源。',
      });
    case 'observed-zero':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.observedZero.description',
        defaultMessage: '数据源已接入，但本会话没有观测到记录。',
      });
    case 'unrecognized':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.collection.unrecognized.description',
        defaultMessage: '收到原始事件，但事件目录尚未识别其语义。',
      });
    default:
      return state;
  }
}

export function receiptLabel(receipt?: ReceiptInfo): string {
  const intl = getIntl();
  if (!receipt) {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.receipt.none',
      defaultMessage: '无处置',
    });
  }
  if (receipt.state === 'confirmed') {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.receipt.confirmed',
      defaultMessage: '有执行回执',
    });
  }
  if (receipt.state === 'pending') {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.receipt.pending',
      defaultMessage: '已下发 · 待回执',
    });
  }
  return intl.formatMessage({
    id: 'pages.runtime.sessions.utils.receipt.notRequired',
    defaultMessage: '无需回执',
  });
}

export function receiptColor(state?: ReceiptState): string {
  if (state === 'confirmed') return 'green';
  if (state === 'pending') return 'orange';
  return 'default';
}

export function decisionActionLabel(action?: string): string {
  const intl = getIntl();
  switch (action) {
    case 'block':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.action.block',
        defaultMessage: '阻断',
      });
    case 'alert':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.action.alert',
        defaultMessage: '告警',
      });
    case 'redact':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.action.redact',
        defaultMessage: '脱敏',
      });
    case 'allow':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.action.allow',
        defaultMessage: '放行',
      });
    default:
      return intl.formatMessage({
        id: 'pages.runtime.sessions.utils.action.none',
        defaultMessage: '未处置',
      });
  }
}

export function statusLabel(status: 'active' | 'ended'): string {
  const intl = getIntl();
  return status === 'ended'
    ? intl.formatMessage({
        id: 'pages.runtime.sessions.utils.status.ended',
        defaultMessage: '已结束',
      })
    : intl.formatMessage({
        id: 'pages.runtime.sessions.utils.status.noObservedEnd',
        defaultMessage: '未观测到结束',
      });
}

export function terminalStatusLabel(
  status: 'online' | 'offline' | 'degraded',
): string {
  const intl = getIntl();
  if (status === 'online') {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.terminalStatus.online',
      defaultMessage: '在线',
    });
  }
  if (status === 'degraded') {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.terminalStatus.degraded',
      defaultMessage: '异常',
    });
  }
  return intl.formatMessage({
    id: 'pages.runtime.sessions.utils.terminalStatus.offline',
    defaultMessage: '离线',
  });
}

const SENSITIVE_KEY =
  /(password|passwd|secret|token|authorization|cookie|api[_-]?key|private[_-]?key|phone|mobile|email|id[_-]?card|bank[_-]?card)/i;

const EMAIL_PATTERN = /[\w.+-]+@[\w-]+\.[\w.-]+/g;
const PHONE_PATTERN = /\b1[3-9]\d{9}\b/g;
const KEY_PATTERN = /-----BEGIN [A-Z ]+-----[\s\S]*?-----END [A-Z ]+-----/g;

/** 默认脱敏的原始事件投影。切换到“显示原始值”后返回原始对象。 */
export function maskPayload(value: unknown, key = ''): unknown {
  const intl = getIntl();
  if (SENSITIVE_KEY.test(key)) {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.utils.mask.redacted',
      defaultMessage: '[已脱敏]',
    });
  }
  if (typeof value === 'string') {
    let text = value
      .replace(
        KEY_PATTERN,
        intl.formatMessage({
          id: 'pages.runtime.sessions.utils.mask.privateKey',
          defaultMessage: '[私钥已脱敏]',
        }),
      )
      .replace(EMAIL_PATTERN, '***@***')
      .replace(PHONE_PATTERN, '1**********');
    if (text.length > 400) {
      text = intl.formatMessage(
        {
          id: 'pages.runtime.sessions.utils.mask.truncated',
          defaultMessage: '{preview}…（已截断，共 {length} 字符）',
        },
        { preview: text.slice(0, 400), length: value.length },
      );
    }
    return text;
  }
  if (Array.isArray(value)) {
    return value.map((item) => maskPayload(item, key));
  }
  if (value && typeof value === 'object') {
    return Object.fromEntries(
      Object.entries(value as Record<string, unknown>).map(
        ([childKey, child]) => [childKey, maskPayload(child, childKey)],
      ),
    );
  }
  return value;
}

export function jsonPreview(value: unknown): string {
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

export function shortId(id: string): string {
  return id.length > 12 ? `${id.slice(0, 8)}…${id.slice(-4)}` : id;
}
