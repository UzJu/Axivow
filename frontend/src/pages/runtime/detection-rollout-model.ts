import type {
  DetectionRollout,
  DetectionRolloutAlertProjection,
  DetectionRolloutArm,
  DetectionRolloutScopeKind,
} from '@/services/axivow/detection-rollouts';

/**
 * Presentation-only labels for the arm/scope enums defined by the Backend and
 * api/openapi/axivow.yaml. Results always come from the Backend; the console
 * never derives findings, alerts or enforcement from an arm locally.
 */
export const ROLLOUT_ARM_OPTIONS: {
  value: DetectionRolloutArm;
  label: string;
}[] = [
  {
    value: 'control_no_alert',
    label: 'control_no_alert（对照：只落库，不告警）',
  },
  { value: 'shadow', label: 'shadow（影子：记录 would_block，不阻断）' },
  { value: 'canary', label: 'canary（灰度：按百分比告警/执行）' },
  { value: 'primary', label: 'primary（主路径：全量告警/执行）' },
];

/** StatusTag tone per arm; keeps the status readable without relying on color alone. */
export const ROLLOUT_ARM_META: Record<
  DetectionRolloutArm,
  {
    label: string;
    tone: 'default' | 'warning' | 'processing' | 'success';
    description: string;
  }
> = {
  control_no_alert: {
    label: 'control_no_alert',
    tone: 'default',
    description: '对照：只落库与计数，从不告警或阻断。',
  },
  shadow: {
    label: 'shadow',
    tone: 'warning',
    description: '影子：记录 would_block，不阻断。',
  },
  canary: {
    label: 'canary',
    tone: 'processing',
    description:
      '灰度：在分桶范围内，仅全局 bucket 低于 percentage 的会话执行告警/阻断。',
  },
  primary: {
    label: 'primary',
    tone: 'success',
    description: '主路径：全量告警与执行。',
  },
};

export const ROLLOUT_SCOPE_OPTIONS: {
  value: DetectionRolloutScopeKind;
  label: string;
}[] = [
  { value: 'organization', label: 'organization（组织）' },
  { value: 'agent_product', label: 'agent_product（Agent 产品）' },
  { value: 'surface', label: 'surface（运行表面）' },
  { value: 'endpoint', label: 'endpoint（端点）' },
  { value: 'device_group', label: 'device_group（设备组）' },
  { value: 'session_bucket', label: 'session_bucket（会话分桶 0-99）' },
];

export const ROLLOUT_PROJECTION_OPTIONS: {
  value: DetectionRolloutAlertProjection;
  label: string;
}[] = [
  { value: 'off', label: 'off（不投影告警）' },
  { value: 'count_only', label: 'count_only（仅实验计数）' },
  { value: 'on', label: 'on（正常告警）' },
];

export const ROLLOUT_SEMANTICS =
  'control_no_alert 只落库，从不告警或阻断；shadow 记录 would_block 但从不阻断；' +
  'canary 按 sha256(org + native_session_id + experiment_id) 稳定分桶，仅低于百分比的会话执行；' +
  'primary 全量告警与执行。pending_review 只表示待复核，不等于 supported；' +
  '未验证产品不得进入 canary/primary。';

/**
 * Backend canary validation: execution compares the session bucket with the
 * global percentage threshold. A canary range starting at or above the
 * percentage can never execute, so the API rejects it (409). Surface the same
 * rule in the console instead of silently deploying a no-op.
 */
export const ROLLOUT_CANARY_PERCENTAGE_HINT =
  'canary 使用全局 bucket 阈值：仅当会话稳定分桶 < percentage 时执行；' +
  'percentage 必须大于 bucket_start，否则该 bucket 范围内不会有会话执行。';

/** Human-readable gate reasons; unknown reasons fall back to the raw code. */
export const ROLLOUT_GATE_REASON_LABELS: Record<string, string> = {
  control_arm_is_baseline: '对照组是基线，不参与提升',
  control_alerts_nonzero: '对照组产生了告警，实验隔离失效',
  control_arm_missing: '缺少对照组 arm',
  precision_below_threshold: 'precision 低于阈值',
  errors_nonzero: '存在已知检测错误',
  recall_below_threshold: 'recall 低于阈值',
  false_positive_rate_above_threshold: '误报率高于阈值',
  insufficient_data: '数据不足，暂不能判定',
  already_primary: '已经是 primary，无需提升',
  unknown_arm: '后端返回了未知 arm',
};

export function gateReasonLabel(reason: string) {
  return ROLLOUT_GATE_REASON_LABELS[reason] ?? reason;
}

export type RolloutWindowState =
  | 'disabled'
  | 'scheduled'
  | 'active'
  | 'expired';

/** 7 天内到期视为“即将过期”，只用于控制台提示，不代表后端执行语义。 */
export const ROLLOUT_EXPIRING_SOON_MS = 7 * 24 * 3600 * 1000;

function parseTime(value?: string | null): number | null {
  if (!value) return null;
  const parsed = new Date(value);
  const time = parsed.getTime();
  if (!Number.isFinite(time)) return null;
  // Go 零值时间 (0001-01-01) 表示“未设置/立即生效”，不是真实时间。
  if (parsed.getUTCFullYear() <= 1) return null;
  return time;
}

/** Schedules shown in the console only mirror the effective window fields. */
export function rolloutWindowState(
  row: Pick<DetectionRollout, 'enabled' | 'effective_from' | 'effective_to'>,
  nowMs = Date.now(),
): RolloutWindowState {
  if (!row.enabled) return 'disabled';
  const from = parseTime(row.effective_from);
  const to = parseTime(row.effective_to);
  if (from !== null && nowMs < from) return 'scheduled';
  if (to !== null && nowMs >= to) return 'expired';
  return 'active';
}

export function isRolloutScheduled(
  row: Pick<DetectionRollout, 'enabled' | 'effective_from' | 'effective_to'>,
  nowMs = Date.now(),
) {
  return rolloutWindowState(row, nowMs) === 'scheduled';
}

export function isRolloutExpiringSoon(
  row: Pick<DetectionRollout, 'enabled' | 'effective_from' | 'effective_to'>,
  nowMs = Date.now(),
) {
  if (rolloutWindowState(row, nowMs) !== 'active') return false;
  const to = parseTime(row.effective_to);
  return to !== null && to - nowMs <= ROLLOUT_EXPIRING_SOON_MS;
}
