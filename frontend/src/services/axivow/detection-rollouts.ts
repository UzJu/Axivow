import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

/** Arm enum mirrors `DetectionRolloutArm` in api/openapi/axivow.yaml. */
export type DetectionRolloutArm =
  | 'control_no_alert'
  | 'shadow'
  | 'canary'
  | 'primary';

export type DetectionRolloutScopeKind =
  | 'organization'
  | 'agent_product'
  | 'surface'
  | 'endpoint'
  | 'device_group'
  | 'session_bucket';

export type DetectionRolloutAlertProjection = 'off' | 'count_only' | 'on';

export type DetectionRollout = {
  id: string;
  organization_id?: string;
  experiment_id: string;
  scope_kind: DetectionRolloutScopeKind;
  scope_value?: string;
  arm: DetectionRolloutArm;
  /** 该 arm 覆盖的稳定分桶起点（含，0-99）。 */
  bucket_start: number;
  /** 该 arm 覆盖的稳定分桶终点（含，0-99）。 */
  bucket_end: number;
  percentage: number;
  operating_point?: string;
  plan_overrides?: Record<string, unknown>;
  alert_projection: DetectionRolloutAlertProjection;
  enabled: boolean;
  effective_from: string;
  effective_to?: string | null;
  created_by?: string;
  created_at?: string;
};

export type DetectionRolloutList = {
  items: DetectionRollout[];
  next_cursor?: string | null;
};

export type DetectionRolloutInput = {
  experiment_id: string;
  scope_kind: DetectionRolloutScopeKind;
  scope_value?: string;
  arm: DetectionRolloutArm;
  bucket_start?: number;
  bucket_end?: number;
  percentage: number;
  operating_point?: string;
  plan_overrides?: Record<string, unknown>;
  alert_projection: DetectionRolloutAlertProjection;
  enabled: boolean;
  effective_from?: string;
  effective_to?: string;
};

export type DetectionRolloutListParams = {
  experiment_id?: string;
  arm?: DetectionRolloutArm;
  scope_kind?: DetectionRolloutScopeKind;
  scope_value?: string;
  enabled?: boolean;
  limit?: number;
  cursor?: string;
};

export function listDetectionRollouts(params: DetectionRolloutListParams = {}) {
  return request<DetectionRolloutList>('/api/v1/runtime/detection-rollouts', {
    method: 'GET',
    params,
  });
}

export async function saveDetectionRollout(input: DetectionRolloutInput) {
  return request<DetectionRollout>('/api/v1/runtime/detection-rollouts', {
    method: 'POST',
    headers: await mutationHeaders(),
    data: input,
  });
}

/** Promotion gate reason enum mirrors `DetectionRolloutGateArm` in the OpenAPI schema. */
export type DetectionRolloutGateReason =
  | 'control_arm_is_baseline'
  | 'control_alerts_nonzero'
  | 'control_arm_missing'
  | 'precision_below_threshold'
  | 'errors_nonzero'
  | 'recall_below_threshold'
  | 'false_positive_rate_above_threshold'
  | 'insufficient_data'
  | 'already_primary'
  | 'unknown_arm';

export type DetectionRolloutGatePolicy = {
  min_precision?: number;
  min_recall?: number;
  max_false_positive_rate?: number;
};

export type DetectionRolloutGateArm = {
  arm: DetectionRolloutArm;
  can_promote: boolean;
  reasons: DetectionRolloutGateReason[];
  metric_gaps: string[];
  precision?: number | null;
  recall?: number | null;
  false_positive_rate?: number | null;
  findings?: number;
  confirmed?: number;
  false_positive?: number;
  alerts?: number;
  errors?: number;
  errors_known?: boolean;
  insufficient_data: boolean;
  thresholds?: {
    min_precision?: number;
    max_control_alerts?: number;
    max_errors?: number;
    min_recall?: number;
    max_false_positive_rate?: number;
  };
};

/**
 * Read-only promotion gate for one experiment. It never modifies the rollout;
 * `can_promote=false` with `insufficient_data=true` means the backend has no
 * labeled/triage data yet, not that the arm was rejected on quality.
 */
export type DetectionRolloutGateReport = {
  experiment_id: string;
  generated_at: string;
  since: string;
  days: number;
  policy: DetectionRolloutGatePolicy;
  arms: DetectionRolloutGateArm[];
  can_promote_any: boolean;
  insufficient_data: boolean;
  reasons: DetectionRolloutGateReason[];
  metric_gaps: string[];
  metric_notes?: string[];
};

export type DetectionRolloutGateParams = {
  days?: number;
  min_precision?: number;
};

export function getDetectionRolloutGate(
  experimentID: string,
  params: DetectionRolloutGateParams = {},
) {
  return request<DetectionRolloutGateReport>(
    `/api/v1/runtime/detection-rollouts/${encodeURIComponent(experimentID)}/gate`,
    { method: 'GET', params },
  );
}
