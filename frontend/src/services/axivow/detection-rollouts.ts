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
