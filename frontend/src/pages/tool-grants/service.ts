import dayjs from 'dayjs';
import type {
  ToolGrant,
  ToolGrantAction,
  ToolGrantEffect,
  ToolGrantPrincipalType,
} from '@/services/axivow/tool-grants';

/** 即将过期判定窗口（天）。 */
export const EXPIRING_DAYS = 7;

export const principalTypeOptions: Array<{
  value: ToolGrantPrincipalType;
  label: string;
}> = [
  { value: 'agent', label: 'Agent' },
  { value: 'user', label: '用户' },
  { value: 'system', label: '系统' },
];

export const principalTypeLabels: Record<string, string> = {
  agent: 'Agent',
  user: '用户',
  system: '系统',
};

export const actionOptions: Array<{ value: ToolGrantAction; label: string }> = [
  { value: 'execute', label: '执行 execute' },
  { value: 'read', label: '读取 read' },
  { value: 'write', label: '写入 write' },
  { value: 'network', label: '网络 network' },
  { value: 'data:read', label: '数据读取 data:read' },
  { value: 'data:egress', label: '数据外发 data:egress' },
];

export const actionLabels: Record<string, string> = Object.fromEntries(
  actionOptions.map((option) => [option.value, option.label.split(' ')[1]]),
);

export const effectOptions: Array<{ value: ToolGrantEffect; label: string }> = [
  { value: 'allow', label: '允许 allow' },
  { value: 'deny', label: '拒绝 deny' },
];

export const sourceLabels: Record<string, string> = {
  policy: '策略',
  approval: '审批',
  builtin_safe: '内置只读',
};

export const dataClassOptions = [
  'credential',
  'secret',
  'personal',
  'source_code',
  'financial',
  'health',
  'pii',
  'confidential',
  'internal',
  'public',
].map((value) => ({ value, label: value }));

export function shortId(value?: string | null) {
  if (!value) return '—';
  return value.length > 12 ? `${value.slice(0, 12)}…` : value;
}

export function formatTime(value?: string | null) {
  if (!value) return '—';
  const at = dayjs(value);
  return at.isValid() ? at.format('YYYY-MM-DD HH:mm') : '—';
}

export function isActiveGrant(grant: ToolGrant, now = dayjs()) {
  if (grant.revoked_at) return false;
  if (!grant.expires_at) return true;
  const expires = dayjs(grant.expires_at);
  return expires.isValid() && expires.isAfter(now);
}

export function isExpiringSoon(grant: ToolGrant, now = dayjs()) {
  if (!grant.expires_at || !isActiveGrant(grant, now)) return false;
  const expires = dayjs(grant.expires_at);
  return expires.isValid() && !expires.isAfter(now.add(EXPIRING_DAYS, 'day'));
}

export function productOptions(items: ToolGrant[]) {
  const counts = new Map<string, number>();
  for (const item of items) {
    if (!item.product) continue;
    counts.set(item.product, (counts.get(item.product) ?? 0) + 1);
  }
  return [...counts.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([value, count]) => ({ value, label: `${value} · ${count}` }));
}

export function cleanList(values?: string[]) {
  const list = (values ?? []).map((value) => value.trim()).filter(Boolean);
  return list.length ? list : undefined;
}

type ApiError = {
  response?: { data?: { message?: string } };
  message?: string;
};

export function backendErrorMessage(error: unknown, fallback: string) {
  const err = error as ApiError | null;
  return err?.response?.data?.message || err?.message || fallback;
}
