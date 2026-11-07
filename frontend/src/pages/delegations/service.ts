import dayjs from 'dayjs';
import type {
  AgentDelegation,
  DelegationScope,
} from '@/services/axivow/delegations';

/** 即将过期判定窗口（天）。 */
export const EXPIRING_DAYS = 7;

export const actionOptions = [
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

export function isActiveDelegation(item: AgentDelegation, now = dayjs()) {
  if (item.revoked_at) return false;
  const expires = dayjs(item.expires_at);
  return expires.isValid() && expires.isAfter(now);
}

export function isExpiringSoon(item: AgentDelegation, now = dayjs()) {
  if (!isActiveDelegation(item, now)) return false;
  const expires = dayjs(item.expires_at);
  return !expires.isAfter(now.add(EXPIRING_DAYS, 'day'));
}

export function distinctAgentCount(items: AgentDelegation[]) {
  const agents = new Set<string>();
  for (const item of items) {
    if (item.parent_agent_id) agents.add(item.parent_agent_id);
    if (item.child_agent_id) agents.add(item.child_agent_id);
  }
  return agents.size;
}

export function scopeEntries(scope?: DelegationScope) {
  return [
    { label: '路径', values: scope?.paths ?? [] },
    { label: '主机', values: scope?.hosts ?? [] },
    { label: '数据分类', values: scope?.data_classes ?? [] },
  ].filter((entry) => entry.values.length > 0);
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
