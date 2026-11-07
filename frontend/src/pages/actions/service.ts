import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';

dayjs.extend(relativeTime);

export type StatusTone =
  | 'success'
  | 'warning'
  | 'error'
  | 'processing'
  | 'info'
  | 'default';

/**
 * 规范状态机词汇（ControlActionState）与展示语义。状态来自后端
 * `state`，前端不根据事件或时间自行推断。图标的补充映射在 index.tsx。
 */
export const actionStateMeta: Record<
  string,
  { label: string; tone: StatusTone }
> = {
  requested: { label: '已请求', tone: 'info' },
  pending_approval: { label: '等待审批', tone: 'warning' },
  approved: { label: '已批准', tone: 'info' },
  dispatched: { label: '已下发', tone: 'processing' },
  acknowledged: { label: '已确认', tone: 'info' },
  executing: { label: '执行中', tone: 'processing' },
  succeeded: { label: '已成功', tone: 'success' },
  partial: { label: '部分成功', tone: 'warning' },
  failed: { label: '失败', tone: 'error' },
  unsupported: { label: '不支持', tone: 'error' },
  expired: { label: '已过期', tone: 'default' },
  recovery_requested: { label: '已请求恢复', tone: 'warning' },
  recovering: { label: '恢复中', tone: 'processing' },
  recovered: { label: '已恢复', tone: 'success' },
  verified: { label: '已验证', tone: 'success' },
  denied: { label: '已拒绝', tone: 'error' },
  cancelled: { label: '已取消', tone: 'default' },
  // 早期端点返回的别名。
  authorized: { label: '已批准', tone: 'info' },
  sent: { label: '已下发', tone: 'processing' },
};

export const actionStateOptions = Object.entries(actionStateMeta)
  .filter(([value]) => value !== 'authorized' && value !== 'sent')
  .map(([value, meta]) => ({ value, label: meta.label }));

export const actionTypeOptions = [
  { value: 'kill_switch', label: '终止开关' },
  { value: 'kill_session', label: '终止会话' },
  { value: 'kill_agent', label: '终止 Agent' },
  { value: 'uninstall', label: '卸载 Agent' },
  { value: 'upgrade', label: '升级 Agent' },
  { value: 'scan', label: '立即扫描' },
  { value: 'recover', label: '恢复' },
  { value: 'skill_quarantine', label: 'Skill 隔离' },
  { value: 'skill_delete', label: 'Skill 删除' },
  { value: 'skill_restore', label: 'Skill 恢复' },
];

export const actionTypeLabel: Record<string, string> = Object.fromEntries(
  actionTypeOptions.map((option) => [option.value, option.label]),
);

export const targetTypeLabel: Record<string, string> = {
  endpoint: '终端',
  agent: 'Agent',
  session: '会话',
  endpoint_group: '终端组',
  device_group: '设备组',
};

export const targetTypeOptions = [
  { value: 'endpoint', label: '终端' },
  { value: 'agent', label: 'Agent' },
  { value: 'session', label: '会话' },
];

export function actionTypeLabelOf(type: string) {
  return actionTypeLabel[type] ?? type;
}

/** Cancel 只适用于仍可转移到 cancelled 的状态；executing/终态由后端拒绝。 */
const cancellableStates = new Set([
  'requested',
  'pending_approval',
  'approved',
  // 早期端点把 authorized 作为 approved 的别名。
  'authorized',
]);

export function canCancelAction(state: string) {
  return cancellableStates.has(state);
}

/** 与 backend action_service 的 recoverableActionStatuses 保持一致。 */
const recoverableStates = new Set([
  'succeeded',
  'partial',
  'failed',
  'unsupported',
  'expired',
]);

export function canRecoverAction(state: string) {
  return recoverableStates.has(state);
}

export function shortId(value?: string | null, head = 10) {
  if (!value) return '—';
  if (value.length <= head) return value;
  return `${value.slice(0, head)}…`;
}

export function formatAbsoluteTime(value?: string | null) {
  if (!value) return '—';
  const at = dayjs(value);
  return at.isValid() ? at.format('YYYY-MM-DD HH:mm:ss') : '—';
}

export function formatRelativeTime(value?: string | null) {
  if (!value) return '—';
  const at = dayjs(value);
  return at.isValid() ? at.fromNow() : '—';
}

export function formatDurationSeconds(value?: number | null) {
  if (value == null || !Number.isFinite(value)) return '—';
  const seconds = Math.max(0, value);
  if (seconds < 60) return `${Math.round(seconds)} 秒`;
  const minutes = seconds / 60;
  if (minutes < 60) {
    return `${minutes < 10 ? minutes.toFixed(1) : Math.round(minutes)} 分钟`;
  }
  const hours = minutes / 60;
  return `${hours < 10 ? hours.toFixed(1) : Math.round(hours)} 小时`;
}
