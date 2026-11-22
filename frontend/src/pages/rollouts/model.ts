import type {
  AgentRollout,
  RolloutAction,
  RolloutStatus,
  RolloutWave,
  TargetStatus,
  WaveStatus,
} from '@/services/axivow/rollouts';

export const ROLLOUT_STATUS_ORDER: RolloutStatus[] = [
  'active',
  'paused',
  'completed',
  'aborted',
  'rolled_back',
];

export const ROLLOUT_STATUS_LABELS: Record<RolloutStatus, string> = {
  active: '进行中',
  paused: '已暂停',
  completed: '已完成',
  aborted: '已中止',
  rolled_back: '已回滚',
};

export const WAVE_STATUS_LABELS: Record<WaveStatus, string> = {
  pending: '待开始',
  active: '进行中',
  paused: '已暂停',
  completed: '已完成',
  failed: '失败',
};

export const TARGET_STATUS_LABELS: Record<TargetStatus, string> = {
  pending: '待投递',
  offered: '已投递',
  acknowledged: '已接收',
  downloading: '下载中',
  applying: '替换中',
  restarted: '已重启待确认',
  verified: '已验证',
  failed: '失败',
  rolled_back: '已回滚',
  skipped: '已跳过',
};

export function formatWindow(
  start?: string | null,
  end?: string | null,
): string {
  if (!start && !end) return '不限';
  const fmt = (value?: string | null) =>
    value ? new Date(value).toLocaleString() : '不限';
  return `${fmt(start)} ~ ${fmt(end)}`;
}

/**
 * 当前波次：优先 active，否则最近一个 completed。
 * 列表项不返回波次，调用方只能传详情的 `waves`；没有波次时返回 undefined。
 */
export function currentWave(
  waves?: RolloutWave[] | null,
): RolloutWave | undefined {
  const list = waves ?? [];
  return (
    list.find((wave) => wave.status === 'active') ??
    [...list].reverse().find((wave) => wave.status === 'completed')
  );
}

/**
 * 计划详情可用动作，只表达“现在可以下发的请求”，不代表执行结果。
 * 与 Backend 状态机保持一致；前端隐藏按钮不是授权。
 */
export function availableRolloutActions(
  rollout?: AgentRollout | null,
): RolloutAction[] {
  if (!rollout) return [];
  const actions: RolloutAction[] = [];
  if (rollout.status === 'active' && !rollout.started_at) actions.push('start');
  if (rollout.status === 'active' && rollout.started_at) {
    actions.push('promote');
  }
  if (rollout.status === 'active') actions.push('pause');
  if (rollout.status === 'paused') actions.push('resume');
  if (rollout.status === 'active' || rollout.status === 'paused') {
    actions.push('abort');
  }
  if (
    rollout.rollback_version &&
    (rollout.status === 'completed' ||
      rollout.status === 'active' ||
      rollout.status === 'paused')
  ) {
    actions.push('rollback');
  }
  return actions;
}
