import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { AssetRiskSummaryList } from './asset-risk';
import { listAssetFindings, listAssetRiskSummaries } from './asset-risk';

const http = vi.hoisted(() => ({ request: vi.fn() }));

vi.mock('@umijs/max', () => ({ request: http.request }));

function summaryList(assetIds: string[]): AssetRiskSummaryList {
  return {
    items: assetIds.map((assetId) => ({
      asset_id: assetId,
      asset_type: 'skill',
      name: assetId,
      agent_product: 'claude-code',
      risk_state: 'assessed',
      risk_level: 'high',
      sources: [],
      unauthorized_sources: [],
      limitations: [],
    })),
    summary: {
      assets_total: assetIds.length,
      assets_with_risk: assetIds.length,
      assets_assessed_none: 0,
      assets_not_assessed: 0,
      assets_unknown: 0,
      by_severity: { critical: 0, high: 0, medium: 0, low: 0, info: 0 },
    },
    unauthorized_sources: ['runtime_alerts'],
  };
}

describe('listAssetRiskSummaries', () => {
  beforeEach(() => {
    http.request.mockReset();
  });

  it('does not request anything for an empty id list', async () => {
    const result = await listAssetRiskSummaries(['', '  ']);
    expect(http.request).not.toHaveBeenCalled();
    expect(result.items).toEqual([]);
    expect(result.summary.assets_total).toBe(0);
  });

  it('deduplicates ids and batches requests by 200', async () => {
    http.request.mockImplementation(
      async (_url: string, options: { params: { asset_ids: string } }) =>
        summaryList(options.params.asset_ids.split(',')),
    );
    const ids = [
      ...Array.from({ length: 200 }, (_, index) => `asset-${index}`),
      'asset-0',
      'asset-200',
    ];

    const result = await listAssetRiskSummaries(ids);

    expect(http.request).toHaveBeenCalledTimes(2);
    const first = http.request.mock.calls[0][1].params.asset_ids;
    const second = http.request.mock.calls[1][1].params.asset_ids;
    expect(first.split(',')).toHaveLength(200);
    expect(second.split(',')).toEqual(['asset-200']);
    expect(result.items).toHaveLength(201);
    expect(result.summary.assets_total).toBe(201);
    expect(result.unauthorized_sources).toEqual(['runtime_alerts']);
  });

  it('passes an explicit source filter', async () => {
    http.request.mockResolvedValue(summaryList([]));
    await listAssetRiskSummaries(['a1'], ['skill_findings', 'runtime_alerts']);
    expect(http.request.mock.calls[0][1].params).toEqual({
      asset_ids: 'a1',
      sources: 'skill_findings,runtime_alerts',
    });
  });
});

describe('listAssetFindings', () => {
  beforeEach(() => {
    http.request.mockReset();
  });

  it('reuses the findings list endpoint with an asset filter', async () => {
    http.request.mockResolvedValue({ items: [], next_cursor: null });
    await listAssetFindings('asset/1', 10);
    expect(http.request.mock.calls[0][0]).toBe(
      '/api/v1/findings?asset_id=asset%2F1&limit=10',
    );
  });
});
