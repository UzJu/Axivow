import { request } from '@umijs/max';
import type { DetectionRolloutArm } from './detection-rollouts';

/**
 * One experiment/arm/product aggregate from
 * `GET /api/v1/runtime/detection-quality`. `recall` and
 * `false_positive_rate` are null when the backend has no labeled samples;
 * `metric_gaps` explains why. The console must render them as unavailable
 * instead of substituting zero.
 */
export type DetectionQualityArmGroup = {
  experiment_id: string;
  arm: string;
  agent_product?: string;
  findings: number;
  positive: number;
  confirmed: number;
  false_positive: number;
  needs_review: number;
  insufficient_context: number;
  conflict: number;
  open: number;
  alerts: number;
  precision: number | null;
  recall: number | null;
  false_positive_rate: number | null;
  coverage: number | null;
  alert_rate: number | null;
  metric_gaps?: string[];
};

export type DetectionQualityBucket = {
  family?: string;
  family_label?: string;
  verdict?: string;
  status?: string;
  coverage_state?: string;
  count: number;
  avg_risk_score: number;
  avg_confidence: number;
};

export type DetectionQualityFilteredReport = {
  generated_at: string;
  since: string;
  days: number;
  filters: {
    arm?: string;
    experiment_id?: string;
    agent_product?: string;
  };
  total: number;
  positive: number;
  confirmed: number;
  false_positive: number;
  needs_review: number;
  insufficient_context: number;
  conflict: number;
  open: number;
  alerts: number;
  groups: DetectionQualityArmGroup[];
  by_family: DetectionQualityBucket[];
  by_coverage: DetectionQualityBucket[];
  metric_notes?: string[];
};

export type DetectionQualityParams = {
  days?: number;
  arm?: DetectionRolloutArm;
  experiment?: string;
  product?: string;
};

export function getDetectionQualityByArm(params: DetectionQualityParams = {}) {
  return request<DetectionQualityFilteredReport>(
    '/api/v1/runtime/detection-quality',
    { method: 'GET', params },
  );
}
