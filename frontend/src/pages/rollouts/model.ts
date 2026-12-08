import { getIntl } from '@umijs/max';
import type {
  AgentRollout,
  RolloutAction,
  RolloutStatus,
  RolloutWave,
  TargetStatus,
  WaveStatus,
} from '@/services/axivow/rollouts';

type LabelDescriptor = { id: string; defaultMessage: string };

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
  pending: { id: 'pages.rollouts.waveStatus.pending', defaultMessage: '待开始' },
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

export function formatWindow(
  start?: string | null,
  end?: string | null,
): string {
  const intl = getIntl();
  const unlimited = intl.formatMessage({
    id: 'pages.rollouts.window.unlimited',
    defaultMessage: '不限',
  });
  if (!start && !end) return unlimited;
  const fmt = (value?: string | null) =>
    value ? new Date(value).toLocaleString() : unlimited;
  return `${fmt(start)} ~ ${fmt(end)}`;
}

export function formatDateTime(value?: string | null): string | undefined {
  return value ? new Date(value).toLocaleString() : undefined;
}

export function uniqueVersions(releases: { version: string }[]): string[] {
  return [...new Set(releases.map((release) => release.version))].sort((a, b) =>
    b.localeCompare(a, undefined, { numeric: true }),
  );
}

/**
 * 当前波次：优先 active，否则最近一个 completed。
 * 列表与详情都返回 waves，可直接使用。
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

/** 展示用焦点波次：进行中优先，其次暂停中，最后已完成的最后一批。 */
export function focusedWave(
  waves?: RolloutWave[] | null,
): RolloutWave | undefined {
  const list = waves ?? [];
  return (
    list.find((wave) => wave.status === 'active') ??
    list.find((wave) => wave.status === 'paused') ??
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

/** 终端阶段的展示分组；verified 只来自后端确认回执。 */
export type TargetStageGroup =
  | 'pending'
  | 'offered'
  | 'executing'
  | 'restarted'
  | 'verified'
  | 'failed'
  | 'rolled_back'
  | 'skipped';

export const TARGET_STAGE_ORDER: TargetStageGroup[] = [
  'pending',
  'offered',
  'executing',
  'restarted',
  'verified',
  'failed',
  'rolled_back',
  'skipped',
];

export const TARGET_STAGE_LABELS: Record<TargetStageGroup, LabelDescriptor> = {
  pending: { id: 'pages.rollouts.stage.pending', defaultMessage: '待投递' },
  offered: { id: 'pages.rollouts.stage.offered', defaultMessage: '已投递' },
  executing: { id: 'pages.rollouts.stage.executing', defaultMessage: '执行中' },
  restarted: { id: 'pages.rollouts.stage.restarted', defaultMessage: '待验证' },
  verified: { id: 'pages.rollouts.stage.verified', defaultMessage: '已验证' },
  failed: { id: 'pages.rollouts.stage.failed', defaultMessage: '失败' },
  rolled_back: {
    id: 'pages.rollouts.stage.rolledBack',
    defaultMessage: '已回滚',
  },
  skipped: { id: 'pages.rollouts.stage.skipped', defaultMessage: '已跳过' },
};

export function targetStageLabel(group: TargetStageGroup): string {
  return getIntl().formatMessage(TARGET_STAGE_LABELS[group]);
}

export function targetStageGroup(status: TargetStatus): TargetStageGroup {
  switch (status) {
    case 'pending':
      return 'pending';
    case 'offered':
      return 'offered';
    case 'acknowledged':
    case 'downloading':
    case 'applying':
      return 'executing';
    case 'restarted':
      return 'restarted';
    case 'verified':
      return 'verified';
    case 'failed':
      return 'failed';
    case 'rolled_back':
      return 'rolled_back';
    case 'skipped':
      return 'skipped';
    default:
      return 'skipped';
  }
}

/** Agent 回报的阶段标识；未收录的值原样展示，保留协议证据。 */
export const TARGET_STAGE_TEXT: Record<string, LabelDescriptor> = {
  offered: { id: 'pages.rollouts.stageText.offered', defaultMessage: '已投递' },
  downloading: {
    id: 'pages.rollouts.stageText.downloading',
    defaultMessage: '下载中',
  },
  verifying: {
    id: 'pages.rollouts.stageText.verifying',
    defaultMessage: '校验中',
  },
  applying: {
    id: 'pages.rollouts.stageText.applying',
    defaultMessage: '替换中',
  },
  restarted: {
    id: 'pages.rollouts.stageText.restarted',
    defaultMessage: '已重启',
  },
};

export function targetStageText(stage?: string | null): string | undefined {
  if (!stage) return undefined;
  const descriptor = TARGET_STAGE_TEXT[stage];
  return descriptor ? getIntl().formatMessage(descriptor) : stage;
}

export type TargetStageCounts = Record<TargetStageGroup, number>;

/** 按展示分组汇总 target_counts（全量聚合，不受分页影响）。 */
export function stageCountsFromTotals(
  counts: Partial<Record<TargetStatus, number>>,
): TargetStageCounts & { total: number } {
  const groups = Object.fromEntries(
    TARGET_STAGE_ORDER.map((group) => [group, 0]),
  ) as TargetStageCounts;
  for (const [status, count] of Object.entries(counts)) {
    groups[targetStageGroup(status as TargetStatus)] += count ?? 0;
  }
  const total = Object.values(counts).reduce(
    (sum, count) => sum + (count ?? 0),
    0,
  );
  return { ...groups, total };
}

/** 列表与详情共用的准确进度口径：只有 verified 计入已验证。 */
export function formatProgressLine(
  counts: Partial<Record<TargetStatus, number>>,
): string {
  const intl = getIntl();
  const stage = stageCountsFromTotals(counts);
  const parts = [
    intl.formatMessage(
      {
        id: 'pages.rollouts.progress.verified',
        defaultMessage: '{verified}/{total} 已验证',
      },
      { verified: stage.verified, total: stage.total },
    ),
    intl.formatMessage(
      { id: 'pages.rollouts.progress.pending', defaultMessage: '{count} 待投递' },
      { count: stage.pending },
    ),
    intl.formatMessage(
      { id: 'pages.rollouts.progress.failed', defaultMessage: '{count} 失败' },
      { count: stage.failed },
    ),
  ];
  if (stage.executing > 0)
    parts.splice(
      2,
      0,
      intl.formatMessage(
        {
          id: 'pages.rollouts.progress.executing',
          defaultMessage: '{count} 执行中',
        },
        { count: stage.executing },
      ),
    );
  if (stage.offered > 0)
    parts.splice(
      parts.length - 1,
      0,
      intl.formatMessage(
        {
          id: 'pages.rollouts.progress.offered',
          defaultMessage: '{count} 已投递',
        },
        { count: stage.offered },
      ),
    );
  if (stage.restarted > 0)
    parts.splice(
      parts.length - 1,
      0,
      intl.formatMessage(
        {
          id: 'pages.rollouts.progress.restarted',
          defaultMessage: '{count} 待验证',
        },
        { count: stage.restarted },
      ),
    );
  return parts.join(' · ');
}

export function progressPercent(
  counts: Partial<Record<TargetStatus, number>>,
): number {
  const stage = stageCountsFromTotals(counts);
  return stage.total > 0 ? Math.round((stage.verified / stage.total) * 100) : 0;
}

/** 执行窗口只约束自动推进；窗口开始前 Worker 不会推进。 */
export function isWaitingForWindow(
  rollout: AgentRollout,
  now = Date.now(),
): boolean {
  return Boolean(
    rollout.auto_advance &&
      rollout.window_start &&
      now < new Date(rollout.window_start).getTime(),
  );
}

/**
 * 列表状态副行：只用列表或详情返回的数据，接口没有数据时返回 undefined。
 * 暂停原因以外的等待状态都由批次与 target 计数确认。
 */
export function rolloutStatusDetail(
  rollout: AgentRollout,
  waves?: RolloutWave[] | null,
  counts?: Partial<Record<TargetStatus, number>> | null,
  now = Date.now(),
): string | undefined {
  const intl = getIntl();
  if (rollout.status === 'paused') {
    return (
      pauseReasonText(rollout.pause_reason) ??
      intl.formatMessage({
        id: 'pages.rollouts.detail.paused',
        defaultMessage: '已暂停',
      })
    );
  }
  if (rollout.status !== 'active') return undefined;
  if (!rollout.started_at)
    return intl.formatMessage({
      id: 'pages.rollouts.detail.notStarted',
      defaultMessage: '尚未启动',
    });
  if (isWaitingForWindow(rollout, now))
    return intl.formatMessage({
      id: 'pages.rollouts.detail.waitingWindow',
      defaultMessage: '等待执行窗口开始',
    });
  const wave = focusedWave(waves);
  if (!wave) return undefined;
  const total = counts
    ? Object.values(counts).reduce((sum, count) => sum + (count ?? 0), 0)
    : 0;
  if (wave.status === 'active' && counts) {
    if (total > 0 && (counts.pending ?? 0) === total) {
      return intl.formatMessage(
        {
          id: 'pages.rollouts.detail.waveActivated',
          defaultMessage: '第 {seq} 批已激活 · 0 台已投递',
        },
        { seq: wave.seq },
      );
    }
    return intl.formatMessage(
      {
        id: 'pages.rollouts.detail.waveActive',
        defaultMessage: '第 {seq} 批进行中 · {pending} 待投递',
      },
      { seq: wave.seq, pending: counts.pending ?? 0 },
    );
  }
  if (wave.status === 'completed')
    return intl.formatMessage(
      {
        id: 'pages.rollouts.detail.waveCompleted',
        defaultMessage: '第 {seq} 批已完成',
      },
      { seq: wave.seq },
    );
  return undefined;
}

/** 详情页进度旁的下一步说明，依据调度状态而不是推测。 */
export function rolloutNextStep(
  rollout: AgentRollout,
  waves: RolloutWave[],
  counts: Partial<Record<TargetStatus, number>>,
  now = Date.now(),
): string {
  const intl = getIntl();
  const reasonSuffix = (reason: string) =>
    intl.formatMessage(
      { id: 'pages.rollouts.nextStep.reasonSuffix', defaultMessage: '：{reason}' },
      { reason },
    );
  if (rollout.status === 'completed') {
    return intl.formatMessage({
      id: 'pages.rollouts.nextStep.completed',
      defaultMessage: '计划已完成，全部批次均已结束。',
    });
  }
  if (rollout.status === 'aborted') {
    const reason = pauseReasonText(rollout.pause_reason);
    return intl.formatMessage(
      {
        id: 'pages.rollouts.nextStep.aborted',
        defaultMessage:
          '计划已中止{reason}。未投递的终端已跳过；已进入执行阶段的终端仍由 Agent 完成并回报。',
      },
      { reason: reason ? reasonSuffix(reason) : '' },
    );
  }
  if (rollout.status === 'rolled_back') {
    return intl.formatMessage({
      id: 'pages.rollouts.nextStep.rolledBack',
      defaultMessage: '计划已回滚。',
    });
  }
  if (rollout.status === 'paused') {
    const reason = pauseReasonText(rollout.pause_reason);
    return intl.formatMessage(
      {
        id: 'pages.rollouts.nextStep.paused',
        defaultMessage:
          '计划已暂停{reason}。暂停不会撤回已物化的 offer（已物化但尚未投递的仍可能送达）；恢复后继续当前批次，窗口结束导致的暂停不会自动推进。',
      },
      { reason: reason ? reasonSuffix(reason) : '' },
    );
  }
  if (!rollout.started_at) {
    return intl.formatMessage({
      id: 'pages.rollouts.nextStep.notStarted',
      defaultMessage:
        '计划已创建但尚未启动。点击「启动」激活第 1 批，并向该批终端投递升级 offer。',
    });
  }
  if (isWaitingForWindow(rollout, now)) {
    return intl.formatMessage(
      {
        id: 'pages.rollouts.nextStep.waitingWindow',
        defaultMessage:
          '自动推进将在执行窗口开始（{time}）后生效；手动推进不受窗口限制。',
      },
      { time: formatDateTime(rollout.window_start) ?? '' },
    );
  }
  const wave = focusedWave(waves);
  const stage = stageCountsFromTotals(counts);
  if (wave?.status === 'active') {
    if (stage.total > 0 && stage.pending === stage.total) {
      return intl.formatMessage(
        {
          id: 'pages.rollouts.nextStep.activatedNoDelivery',
          defaultMessage:
            '第 {seq} 批已激活，但尚无终端进入投递；接口未返回具体调度原因。',
        },
        { seq: wave.seq },
      );
    }
    if (rollout.auto_advance) {
      return intl.formatMessage(
        {
          id: 'pages.rollouts.nextStep.activeAuto',
          defaultMessage:
            '第 {seq} 批进行中。当前批全部终端结束后，Worker 会按部署配置的停留间隔自动推进下一批。',
        },
        { seq: wave.seq },
      );
    }
    return intl.formatMessage(
      {
        id: 'pages.rollouts.nextStep.activeManual',
        defaultMessage:
          '第 {seq} 批进行中。当前批全部终端结束后，点击「推进下一批」继续。',
      },
      { seq: wave.seq },
    );
  }
  if (wave?.status === 'completed') {
    return intl.formatMessage(
      {
        id: 'pages.rollouts.nextStep.waveDone',
        defaultMessage: '第 {seq} 批已完成，等待推进下一批。',
      },
      { seq: wave.seq },
    );
  }
  return intl.formatMessage({
    id: 'pages.rollouts.nextStep.idle',
    defaultMessage: '没有进行中的批次，等待推进。',
  });
}
