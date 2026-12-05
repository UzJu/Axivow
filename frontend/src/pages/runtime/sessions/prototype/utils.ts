import dayjs from 'dayjs';
import type {
  CollectionState,
  ReceiptInfo,
  ReceiptState,
  SecurityLevel,
} from './types';

export function formatRelative(iso?: string, now = new Date()): string {
  if (!iso) return '未上报';
  const value = Date.parse(iso);
  if (!Number.isFinite(value)) return '未上报';
  const diff = now.getTime() - value;
  if (diff < 60_000) return '刚刚';
  const minutes = Math.floor(diff / 60_000);
  if (minutes < 60) return `${minutes} 分钟前`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时前`;
  const days = Math.floor(hours / 24);
  if (days === 1) return `昨天 ${dayjs(iso).format('HH:mm')}`;
  if (days < 7) return `${days} 天前`;
  return dayjs(iso).format('MM-DD HH:mm');
}

export function formatDateTime(iso?: string): string {
  if (!iso) return '未上报';
  return dayjs(iso).format('YYYY-MM-DD HH:mm:ss');
}

export function formatTime(iso?: string): string {
  if (!iso) return '—';
  return dayjs(iso).format('HH:mm:ss');
}

export function formatDuration(from?: string, to?: string): string {
  if (!from || !to) return '未观测到结束';
  const duration = Date.parse(to) - Date.parse(from);
  if (!Number.isFinite(duration) || duration < 0) return '未上报';
  const minutes = Math.floor(duration / 60_000);
  const seconds = Math.round((duration % 60_000) / 1000);
  if (minutes < 1) return `${seconds}s`;
  const hours = Math.floor(minutes / 60);
  if (hours < 1) return `${minutes}m ${seconds}s`;
  return `${hours}h ${minutes % 60}m`;
}

export const SEVERITY_META: Record<
  SecurityLevel,
  { label: string; color: string; order: number }
> = {
  high: { label: '高危', color: 'red', order: 0 },
  medium: { label: '中危', color: 'orange', order: 1 },
  low: { label: '低危', color: 'blue', order: 2 },
};

export const COLLECTION_META: Record<
  CollectionState,
  { label: string; color: string; description: string }
> = {
  reported: {
    label: '已上报',
    color: 'green',
    description: '已收到该数据源的事件。',
  },
  'not-reported': {
    label: '未上报',
    color: 'orange',
    description: '预期会采集，但当前没有收到数据。',
  },
  unsupported: {
    label: '接入不支持',
    color: 'default',
    description: '当前 Agent 接入方式无法提供该数据源。',
  },
  'observed-zero': {
    label: '已采集，观察到 0 条',
    color: 'blue',
    description: '数据源已接入，但本会话没有观测到记录。',
  },
  unrecognized: {
    label: '已收到，尚未识别',
    color: 'gold',
    description: '收到原始事件，但事件目录尚未识别其语义。',
  },
};

export function receiptLabel(receipt?: ReceiptInfo): string {
  if (!receipt) return '无处置';
  if (receipt.state === 'confirmed') return '有执行回执';
  if (receipt.state === 'pending') return '已下发 · 待回执';
  return '无需回执';
}

export function receiptColor(state?: ReceiptState): string {
  if (state === 'confirmed') return 'green';
  if (state === 'pending') return 'orange';
  return 'default';
}

export function decisionActionLabel(action?: string): string {
  switch (action) {
    case 'block':
      return '阻断';
    case 'alert':
      return '告警';
    case 'redact':
      return '脱敏';
    case 'allow':
      return '放行';
    default:
      return '未处置';
  }
}

export function statusLabel(status: 'active' | 'ended'): string {
  return status === 'ended' ? '已结束' : '未观测到结束';
}

export function terminalStatusLabel(status: 'online' | 'offline'): string {
  return status === 'online' ? '在线' : '离线';
}

const SENSITIVE_KEY =
  /(password|passwd|secret|token|authorization|cookie|api[_-]?key|private[_-]?key|phone|mobile|email|id[_-]?card|bank[_-]?card)/i;

const EMAIL_PATTERN = /[\w.+-]+@[\w-]+\.[\w.-]+/g;
const PHONE_PATTERN = /\b1[3-9]\d{9}\b/g;
const KEY_PATTERN = /-----BEGIN [A-Z ]+-----[\s\S]*?-----END [A-Z ]+-----/g;

/** 默认脱敏的原始事件投影。切换到“显示原始值”后返回原始对象。 */
export function maskPayload(value: unknown, key = ''): unknown {
  if (SENSITIVE_KEY.test(key)) {
    return '[已脱敏]';
  }
  if (typeof value === 'string') {
    let text = value
      .replace(KEY_PATTERN, '[私钥已脱敏]')
      .replace(EMAIL_PATTERN, '***@***')
      .replace(PHONE_PATTERN, '1**********');
    if (text.length > 400) {
      text = `${text.slice(0, 400)}…（已截断，共 ${value.length} 字符）`;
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
