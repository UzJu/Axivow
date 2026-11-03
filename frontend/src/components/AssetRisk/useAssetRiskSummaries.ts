import { useEffect, useMemo, useState } from 'react';
import type { AssetRiskSummary } from '@/services/axivow/asset-risk';
import { listAssetRiskSummaries } from '@/services/axivow/asset-risk';

export type AssetRiskSummaryState = {
  summaries: AssetRiskSummary[];
  loading: boolean;
  error: string;
  reload: () => void;
};

/**
 * Load risk for the page's risk-bearing assets. This is intentionally a
 * separate read model (findings:read / runtime:read), so the page renders the
 * inventory immediately and the risk column has its own explicit loading
 * state. Only Skill and MCP Server assets have risk sources; callers should
 * pass `riskApplicableIDs` rather than every plugin/prompt row.
 */
export function useAssetRiskSummaries(assetIds: string[]): AssetRiskSummaryState {
  const [summaries, setSummaries] = useState<AssetRiskSummary[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const key = useMemo(
    () =>
      [...new Set(assetIds.map((id) => id.trim()).filter(Boolean))]
        .sort()
        .join(','),
    [assetIds],
  );

  useEffect(() => {
    if (!key) {
      setSummaries([]);
      setLoading(false);
      setError('');
      return;
    }
    let active = true;
    setLoading(true);
    setError('');
    listAssetRiskSummaries(key.split(','))
      .then((list) => {
        if (active) setSummaries(list.items ?? []);
      })
      .catch((err) => {
        if (!active) return;
        setSummaries([]);
        setError(err instanceof Error ? err.message : '风险加载失败');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [key, revision]);

  return {
    summaries,
    loading,
    error,
    reload: () => setRevision((value) => value + 1),
  };
}
