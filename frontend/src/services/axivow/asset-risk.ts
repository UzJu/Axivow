import { request } from '@umijs/max';

/**
 * Asset risk read model. Field names mirror the frozen
 * `GET /api/v1/assets/risk-summary` contract in api/openapi/axivow.yaml; the
 * generated client is not used because this projection is read-only UI data.
 */

export type AssetRiskLevel =
  | 'critical'
  | 'high'
  | 'medium'
  | 'low'
  | 'info'
  | 'none'
  | 'unknown';

export type AssetRiskState =
  | 'assessed'
  | 'not_assessed'
  | 'unknown'
  | 'not_authorized';

export type AssetRiskSource =
  | 'skill_findings'
  | 'mcp_config'
  | 'runtime_alerts'
  | 'sensitive_events';

export type AssetRiskLinkBasis =
  | 'asset_id'
  | 'skill_name_endpoint'
  | 'session_endpoint'
  | 'endpoint'
  | 'none';

export type AssetRiskAssessmentState =
  | 'not_run'
  | 'queued'
  | 'running'
  | 'completed'
  | 'failed'
  | 'inconclusive'
  | 'unknown';

export type AssetRiskSeverityCounts = {
  critical: number;
  high: number;
  medium: number;
  low: number;
  info: number;
};

export type AssetRiskSourceSummary = {
  source: AssetRiskSource;
  risk_level: AssetRiskLevel;
  finding_count: number;
  open_finding_count: number;
  alert_count: number;
  event_count: number;
  coverage_gap_count: number;
  by_severity: AssetRiskSeverityCounts;
  last_seen_at: string | null;
  last_assessed_at: string | null;
  assessment_state: AssetRiskAssessmentState;
  link_basis: AssetRiskLinkBasis;
  inferred: boolean;
  limitations: string[];
};

export type AssetRiskSummary = {
  asset_id: string;
  asset_type: string;
  name: string;
  agent_product: string;
  risk_state: AssetRiskState;
  risk_level: AssetRiskLevel;
  sources: AssetRiskSourceSummary[];
  unauthorized_sources: AssetRiskSource[];
  limitations: string[];
};

export type AssetRiskSummaryTotals = {
  assets_total: number;
  assets_with_risk: number;
  assets_assessed_none: number;
  assets_not_assessed: number;
  assets_unknown: number;
  by_severity: AssetRiskSeverityCounts;
};

export type AssetRiskSummaryList = {
  items: AssetRiskSummary[];
  summary: AssetRiskSummaryTotals;
  unauthorized_sources: AssetRiskSource[];
};

/** Finding projection shown in asset risk views. The list endpoint returns the
 * full finding row; fields are optional here so older backend responses keep
 * rendering without inventing evidence. */
export type AssetRiskFinding = {
  id: string;
  assessment_run_id?: string;
  asset_id: string;
  asset_version_id?: string | null;
  content_hash?: string;
  category: string;
  severity: string;
  confidence?: number;
  detector?: string;
  detector_version?: string;
  rule_id: string;
  file?: string;
  line?: number | null;
  context?: string;
  state: string;
  created_at?: string;
  updated_at?: string;
};

export type AssetRiskFindingList = {
  items: AssetRiskFinding[];
  next_cursor?: string | null;
};

export const ASSET_RISK_BATCH_SIZE = 200;

export const emptySeverityCounts = (): AssetRiskSeverityCounts => ({
  critical: 0,
  high: 0,
  medium: 0,
  low: 0,
  info: 0,
});

export const emptyRiskTotals = (): AssetRiskSummaryTotals => ({
  assets_total: 0,
  assets_with_risk: 0,
  assets_assessed_none: 0,
  assets_not_assessed: 0,
  assets_unknown: 0,
  by_severity: emptySeverityCounts(),
});

/** Merge summaries returned by several 200-ID batches into one envelope. */
export function mergeRiskSummaryLists(
  lists: AssetRiskSummaryList[],
): AssetRiskSummaryList {
  if (lists.length === 1) return lists[0];
  const summary = emptyRiskTotals();
  const unauthorized = new Set<AssetRiskSource>();
  for (const list of lists) {
    summary.assets_total += list.summary?.assets_total ?? 0;
    summary.assets_with_risk += list.summary?.assets_with_risk ?? 0;
    summary.assets_assessed_none += list.summary?.assets_assessed_none ?? 0;
    summary.assets_not_assessed += list.summary?.assets_not_assessed ?? 0;
    summary.assets_unknown += list.summary?.assets_unknown ?? 0;
    for (const level of ['critical', 'high', 'medium', 'low', 'info'] as const) {
      summary.by_severity[level] += list.summary?.by_severity?.[level] ?? 0;
    }
    for (const source of list.unauthorized_sources ?? []) unauthorized.add(source);
  }
  return {
    items: lists.flatMap((list) => list.items ?? []),
    summary,
    unauthorized_sources: [...unauthorized],
  };
}

/**
 * Batch risk summaries for AI BOM rows. IDs are de-duplicated and sent in
 * batches of 200; an empty input never issues a request. A failed batch rejects
 * the whole call so callers never present partial evidence as complete.
 */
export async function listAssetRiskSummaries(
  assetIds: string[],
  sources?: AssetRiskSource[],
): Promise<AssetRiskSummaryList> {
  const ids = [...new Set(assetIds.map((id) => id.trim()).filter(Boolean))];
  if (!ids.length) {
    return {
      items: [],
      summary: emptyRiskTotals(),
      unauthorized_sources: [],
    };
  }
  const batches: string[][] = [];
  for (let index = 0; index < ids.length; index += ASSET_RISK_BATCH_SIZE) {
    batches.push(ids.slice(index, index + ASSET_RISK_BATCH_SIZE));
  }
  const lists = await Promise.all(
    batches.map((batch) =>
      request<AssetRiskSummaryList>('/api/v1/assets/risk-summary', {
        method: 'GET',
        params: {
          asset_ids: batch.join(','),
          ...(sources?.length ? { sources: sources.join(',') } : {}),
        },
      }),
    ),
  );
  return mergeRiskSummaryLists(lists);
}

/**
 * Findings for one asset, used as the panel preview. This reuses the existing
 * findings list endpoint; findings:read is enforced by the backend.
 */
export async function listAssetFindings(
  assetId: string,
  limit = 20,
): Promise<AssetRiskFindingList> {
  return request<AssetRiskFindingList>(
    `/api/v1/findings?asset_id=${encodeURIComponent(assetId)}&limit=${limit}`,
    { method: 'GET' },
  );
}
