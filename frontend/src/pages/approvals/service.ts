import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';
import type { ApprovalGrant } from '@/services/axivow/approvals';

dayjs.extend(relativeTime);

/** StatusTag 的语义色调；标签同时带图标和文字，不能只靠颜色区分。 */
export type StatusTone =
  | 'success'
  | 'warning'
  | 'error'
  | 'processing'
  | 'info'
  | 'default';

export const approvalStatusMeta: Record<
  string,
  { label: string; tone: StatusTone }
> = {
  pending: { label: '待审批', tone: 'warning' },
  approved: { label: '已批准', tone: 'success' },
  denied: { label: '已拒绝', tone: 'error' },
  expired: { label: '已过期', tone: 'default' },
  revoked: { label: '已撤销', tone: 'warning' },
};

export const approvalStatusOptions = [
  { value: 'pending', label: '待审批' },
  { value: 'approved', label: '已批准' },
  { value: 'denied', label: '已拒绝' },
  { value: 'expired', label: '已过期' },
  { value: 'revoked', label: '已撤销' },
];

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

export const actionLabel: Record<string, string> = {
  kill_switch: '终止开关',
  uninstall: '卸载 Agent',
  recover: '恢复',
  scan: '立即扫描',
  upgrade: '升级 Agent',
  skill_quarantine: 'Skill 隔离',
  skill_delete: 'Skill 删除',
  skill_restore: 'Skill 恢复',
  kill_session: '终止会话',
  kill_agent: '终止 Agent',
};

export function actionLabelOf(action: string) {
  return actionLabel[action] ?? action;
}

/**
 * 请求的实际展示状态：pending 但已超过 expires_at 的请求在后端仍是 pending
 * （统计里计为 expired），列表与详情必须显示“已过期”，不能显示成待审批。
 */
export function effectiveApprovalStatus(
  status: string,
  expiresAt?: string | null,
): string {
  if (status !== 'pending' || !expiresAt) return status;
  const at = dayjs(expiresAt);
  return at.isValid() && !at.isAfter(dayjs()) ? 'expired' : status;
}

/** 统一截断长标识；完整值始终放在 Tooltip/title 中，不丢信息。 */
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

/** 相对时间（如“3 分钟前”）；无效时间返回 “—”。 */
export function formatRelativeTime(value?: string | null) {
  if (!value) return '—';
  const at = dayjs(value);
  return at.isValid() ? at.fromNow() : '—';
}

/** 秒数转可读时长；null 表示无样本，必须显示 “—”。 */
export function formatDurationSeconds(value?: number | null) {
  if (value == null || !Number.isFinite(value)) return '—';
  if (value < 60) return `${Math.round(value)} 秒`;
  const minutes = value / 60;
  if (minutes < 60) {
    return `${minutes < 10 ? minutes.toFixed(1) : Math.round(minutes)} 分钟`;
  }
  const hours = minutes / 60;
  return `${hours < 10 ? hours.toFixed(1) : Math.round(hours)} 小时`;
}

/** 比例（0–1）转百分比；null 表示无样本，不能显示成 0%。 */
export function formatRatioPercent(value?: number | null) {
  if (value == null || !Number.isFinite(value)) return '—';
  return `${(value * 100).toFixed(1)}%`;
}

export function ttlMinutesToSeconds(minutes: number) {
  const clamped = Math.min(15, Math.max(1, Math.round(minutes)));
  return clamped * 60;
}

export function grantState(grant: ApprovalGrant): {
  label: string;
  tone: StatusTone;
} {
  if (grant.revoked_at) return { label: '已撤销', tone: 'warning' };
  if (grant.consumed_at) return { label: '已使用', tone: 'info' };
  if (dayjs(grant.expires_at).isBefore(dayjs())) {
    return { label: '已过期', tone: 'default' };
  }
  return { label: '生效中', tone: 'success' };
}

/** 只有未消费、未撤销且未过期的 grant 可以撤销。 */
export function isGrantRevocable(grant: ApprovalGrant) {
  if (grant.revoked_at || grant.consumed_at) return false;
  return dayjs(grant.expires_at).isAfter(dayjs());
}
