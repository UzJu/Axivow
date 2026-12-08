import { getIntl } from '@umijs/max';
import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';

dayjs.extend(relativeTime);

type MessageDescriptor = { id: string; defaultMessage: string };

function lazyLabel(descriptor: MessageDescriptor) {
  return {
    enumerable: true,
    get: () => getIntl().formatMessage(descriptor),
  };
}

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
const stateMessages: Record<
  string,
  { label: MessageDescriptor; tone: StatusTone }
> = {
  requested: {
    label: { id: 'pages.actions.state.requested', defaultMessage: '已请求' },
    tone: 'info',
  },
  approved: {
    label: { id: 'pages.actions.state.approved', defaultMessage: '已批准' },
    tone: 'info',
  },
  dispatched: {
    label: { id: 'pages.actions.state.dispatched', defaultMessage: '已下发' },
    tone: 'processing',
  },
  acknowledged: {
    label: {
      id: 'pages.actions.state.acknowledged',
      defaultMessage: '已确认',
    },
    tone: 'info',
  },
  executing: {
    label: { id: 'pages.actions.state.executing', defaultMessage: '执行中' },
    tone: 'processing',
  },
  succeeded: {
    label: { id: 'pages.actions.state.succeeded', defaultMessage: '已成功' },
    tone: 'success',
  },
  partial: {
    label: { id: 'pages.actions.state.partial', defaultMessage: '部分成功' },
    tone: 'warning',
  },
  failed: {
    label: { id: 'pages.actions.state.failed', defaultMessage: '失败' },
    tone: 'error',
  },
  unsupported: {
    label: { id: 'pages.actions.state.unsupported', defaultMessage: '不支持' },
    tone: 'error',
  },
  expired: {
    label: { id: 'pages.actions.state.expired', defaultMessage: '已过期' },
    tone: 'default',
  },
  recovery_requested: {
    label: {
      id: 'pages.actions.state.recoveryRequested',
      defaultMessage: '已请求恢复',
    },
    tone: 'warning',
  },
  recovering: {
    label: { id: 'pages.actions.state.recovering', defaultMessage: '恢复中' },
    tone: 'processing',
  },
  recovered: {
    label: { id: 'pages.actions.state.recovered', defaultMessage: '已恢复' },
    tone: 'success',
  },
  verified: {
    label: { id: 'pages.actions.state.verified', defaultMessage: '已验证' },
    tone: 'success',
  },
  cancelled: {
    label: { id: 'pages.actions.state.cancelled', defaultMessage: '已取消' },
    tone: 'default',
  },
  // 早期端点返回的别名。
  authorized: {
    label: { id: 'pages.actions.state.approved', defaultMessage: '已批准' },
    tone: 'info',
  },
  sent: {
    label: { id: 'pages.actions.state.dispatched', defaultMessage: '已下发' },
    tone: 'processing',
  },
};

export const actionStateMeta: Record<
  string,
  { label: string; tone: StatusTone }
> = Object.fromEntries(
  Object.entries(stateMessages).map(([key, meta]) => [
    key,
    Object.defineProperties(
      { tone: meta.tone },
      { label: lazyLabel(meta.label) },
    ),
  ]),
) as Record<string, { label: string; tone: StatusTone }>;

export const actionStateOptions = Object.entries(actionStateMeta)
  .filter(([value]) => value !== 'authorized' && value !== 'sent')
  .map(([value]) =>
    Object.defineProperties(
      { value },
      { label: lazyLabel(stateMessages[value].label) },
    ),
  ) as Array<{ value: string; label: string }>;

const actionTypeMessages: Record<string, MessageDescriptor> = {
  kill_switch: {
    id: 'pages.actions.type.killSwitch',
    defaultMessage: '终止开关',
  },
  kill_session: {
    id: 'pages.actions.type.killSession',
    defaultMessage: '终止会话',
  },
  kill_agent: {
    id: 'pages.actions.type.killAgent',
    defaultMessage: '终止 Agent',
  },
  uninstall: {
    id: 'pages.actions.type.uninstall',
    defaultMessage: '卸载 Agent',
  },
  upgrade: { id: 'pages.actions.type.upgrade', defaultMessage: '升级 Agent' },
  scan: { id: 'pages.actions.type.scan', defaultMessage: '立即扫描' },
  recover: { id: 'pages.actions.type.recover', defaultMessage: '恢复' },
  skill_quarantine: {
    id: 'pages.actions.type.skillQuarantine',
    defaultMessage: 'Skill 隔离',
  },
  skill_delete: {
    id: 'pages.actions.type.skillDelete',
    defaultMessage: 'Skill 删除',
  },
  skill_restore: {
    id: 'pages.actions.type.skillRestore',
    defaultMessage: 'Skill 恢复',
  },
};

export const actionTypeOptions = Object.entries(actionTypeMessages).map(
  ([value, descriptor]) =>
    Object.defineProperties({ value }, { label: lazyLabel(descriptor) }),
) as Array<{ value: string; label: string }>;

export const actionTypeLabel: Record<string, string> = Object.defineProperties(
  {},
  Object.fromEntries(
    Object.entries(actionTypeMessages).map(([value, descriptor]) => [
      value,
      lazyLabel(descriptor),
    ]),
  ),
) as Record<string, string>;

const targetTypeMessages: Record<string, MessageDescriptor> = {
  endpoint: { id: 'pages.actions.target.endpoint', defaultMessage: '终端' },
  agent: { id: 'pages.actions.target.agent', defaultMessage: 'Agent' },
  session: { id: 'pages.actions.target.session', defaultMessage: '会话' },
  endpoint_group: {
    id: 'pages.actions.target.endpointGroup',
    defaultMessage: '终端组',
  },
  device_group: {
    id: 'pages.actions.target.deviceGroup',
    defaultMessage: '设备组',
  },
};

export const targetTypeLabel: Record<string, string> = Object.defineProperties(
  {},
  Object.fromEntries(
    Object.entries(targetTypeMessages).map(([value, descriptor]) => [
      value,
      lazyLabel(descriptor),
    ]),
  ),
) as Record<string, string>;

export const targetTypeOptions = ['endpoint', 'agent', 'session'].map((value) =>
  Object.defineProperties(
    { value },
    { label: lazyLabel(targetTypeMessages[value]) },
  ),
) as Array<{ value: string; label: string }>;

export function actionTypeLabelOf(type: string) {
  return actionTypeLabel[type] ?? type;
}

/** Cancel 只适用于仍可转移到 cancelled 的状态；executing/终态由后端拒绝。 */
const cancellableStates = new Set([
  'requested',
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
  const intl = getIntl();
  const seconds = Math.max(0, value);
  if (seconds < 60) {
    return intl.formatMessage(
      {
        id: 'pages.actions.duration.seconds',
        defaultMessage: '{value} 秒',
      },
      { value: Math.round(seconds) },
    );
  }
  const minutes = seconds / 60;
  if (minutes < 60) {
    return intl.formatMessage(
      {
        id: 'pages.actions.duration.minutes',
        defaultMessage: '{value} 分钟',
      },
      { value: minutes < 10 ? minutes.toFixed(1) : Math.round(minutes) },
    );
  }
  const hours = minutes / 60;
  return intl.formatMessage(
    {
      id: 'pages.actions.duration.hours',
      defaultMessage: '{value} 小时',
    },
    { value: hours < 10 ? hours.toFixed(1) : Math.round(hours) },
  );
}
