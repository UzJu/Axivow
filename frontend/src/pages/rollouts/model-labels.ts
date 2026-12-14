import { getIntl } from '@umijs/max';
import type {
  RolloutStatus,
  TargetStatus,
  WaveStatus,
} from '@/services/axivow/rollouts';

export type LabelDescriptor = { id: string; defaultMessage: string };

export const ROLLOUT_STATUS_ORDER: RolloutStatus[] = [
  'active',
  'paused',
  'completed',
  'aborted',
  'rolled_back',
];

export const ROLLOUT_STATUS_LABELS: Record<RolloutStatus, LabelDescriptor> = {
  active: { id: 'pages.rollouts.status.active', defaultMessage: '进行中' },
  paused: { id: 'pages.rollouts.status.paused', defaultMessage: '已暂停' },
  completed: {
    id: 'pages.rollouts.status.completed',
    defaultMessage: '已完成',
  },
  aborted: { id: 'pages.rollouts.status.aborted', defaultMessage: '已中止' },
  rolled_back: {
    id: 'pages.rollouts.status.rolledBack',
    defaultMessage: '已回滚',
  },
};

export function rolloutStatusLabel(status: RolloutStatus): string {
  const descriptor = ROLLOUT_STATUS_LABELS[status];
  return descriptor ? getIntl().formatMessage(descriptor) : status;
}

export const WAVE_STATUS_LABELS: Record<WaveStatus, LabelDescriptor> = {
  pending: {
    id: 'pages.rollouts.waveStatus.pending',
    defaultMessage: '待开始',
  },
  active: { id: 'pages.rollouts.waveStatus.active', defaultMessage: '进行中' },
  paused: { id: 'pages.rollouts.waveStatus.paused', defaultMessage: '已暂停' },
  completed: {
    id: 'pages.rollouts.waveStatus.completed',
    defaultMessage: '已完成',
  },
  failed: { id: 'pages.rollouts.waveStatus.failed', defaultMessage: '失败' },
};

export function waveStatusLabel(status: WaveStatus): string {
  const descriptor = WAVE_STATUS_LABELS[status];
  return descriptor ? getIntl().formatMessage(descriptor) : status;
}

export const TARGET_STATUS_LABELS: Record<TargetStatus, LabelDescriptor> = {
  pending: {
    id: 'pages.rollouts.targetStatus.pending',
    defaultMessage: '待投递',
  },
  offered: {
    id: 'pages.rollouts.targetStatus.offered',
    defaultMessage: '已投递',
  },
  acknowledged: {
    id: 'pages.rollouts.targetStatus.acknowledged',
    defaultMessage: '已接收',
  },
  downloading: {
    id: 'pages.rollouts.targetStatus.downloading',
    defaultMessage: '下载中',
  },
  applying: {
    id: 'pages.rollouts.targetStatus.applying',
    defaultMessage: '替换中',
  },
  restarted: {
    id: 'pages.rollouts.targetStatus.restarted',
    defaultMessage: '已重启待确认',
  },
  verified: {
    id: 'pages.rollouts.targetStatus.verified',
    defaultMessage: '已验证',
  },
  failed: { id: 'pages.rollouts.targetStatus.failed', defaultMessage: '失败' },
  rolled_back: {
    id: 'pages.rollouts.targetStatus.rolledBack',
    defaultMessage: '已回滚',
  },
  skipped: {
    id: 'pages.rollouts.targetStatus.skipped',
    defaultMessage: '已跳过',
  },
};

export function targetStatusLabel(status: TargetStatus): string {
  const descriptor = TARGET_STATUS_LABELS[status];
  return descriptor ? getIntl().formatMessage(descriptor) : status;
}

/** 终端状态筛选项顺序；与后端 status 枚举一一对应。 */
export const TARGET_STATUS_ORDER: TargetStatus[] = [
  'pending',
  'offered',
  'acknowledged',
  'downloading',
  'applying',
  'restarted',
  'verified',
  'failed',
  'rolled_back',
  'skipped',
];

/** Backend 写入的自动暂停原因；其他值视为管理员填写的备注原文。 */
export const PAUSE_REASON_LABELS: Record<string, LabelDescriptor> = {
  failure_threshold_exceeded: {
    id: 'pages.rollouts.pauseReason.failureThreshold',
    defaultMessage: '失败率超过阈值，已自动暂停',
  },
  window_elapsed: {
    id: 'pages.rollouts.pauseReason.windowElapsed',
    defaultMessage: '执行窗口已结束，已自动暂停',
  },
};

export function pauseReasonText(reason?: string | null): string | undefined {
  if (!reason) return undefined;
  const descriptor = PAUSE_REASON_LABELS[reason];
  return descriptor ? getIntl().formatMessage(descriptor) : reason;
}
