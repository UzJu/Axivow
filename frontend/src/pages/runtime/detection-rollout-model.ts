import type {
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

export const ROLLOUT_ARM_COLORS: Record<DetectionRolloutArm, string> = {
  control_no_alert: 'default',
  shadow: 'gold',
  canary: 'blue',
  primary: 'green',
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
