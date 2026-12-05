import { getIntl } from '@umijs/max';
import { useEffect, useMemo, useState } from 'react';
import type { AssetRiskSummary } from '@/services/axivow/asset-risk';
import { listAssetRiskSummaries } from '@/services/axivow/asset-risk';

// Mirrors maxRiskSummaryAssetIDs in the backend handler.
const RISK_SUMMARY_CHUNK = 200;
const RISK_SUMMARY_CONCURRENCY = 4;

async function runWithLimit<T, R>(
  items: T[],
  limit: number,
  task: (item: T) => Promise<R>,
): Promise<PromiseSettledResult<R>[]> {
  const results: PromiseSettledResult<R>[] = new Array(items.length);
  let next = 0;
  const runners = Array.from(
    { length: Math.min(limit, items.length) },
    async () => {
      while (next < items.length) {
        const index = next++;
        try {
          results[index] = {
            status: 'fulfilled',
            value: await task(items[index]),
          };
        } catch (reason) {
          results[index] = { status: 'rejected', reason };
        }
      }
    },
  );
  await Promise.all(runners);
  return results;
}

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
    // The contract accepts at most 200 ids per request; a page can easily
    // exceed that once many endpoints report risk-bearing assets. Batches run
    // with bounded concurrency so a large page does not flood the API.
    const ids = key.split(',');
    const chunks: string[][] = [];
    for (let index = 0; index < ids.length; index += RISK_SUMMARY_CHUNK) {
      chunks.push(ids.slice(index, index + RISK_SUMMARY_CHUNK));
    }
    runWithLimit(chunks, RISK_SUMMARY_CONCURRENCY, (chunk) =>
      listAssetRiskSummaries(chunk),
    )
      .then((results) => {
        if (!active) return;
        const merged: AssetRiskSummary[] = [];
        let failed = 0;
        for (const result of results) {
          if (result.status === 'fulfilled') {
            merged.push(...(result.value.items ?? []));
          } else {
            failed += 1;
          }
        }
        setSummaries(merged);
        setError(
          failed
            ? getIntl().formatMessage(
                {
                  id: 'component.assetRisk.summaries.partialFailure',
                  defaultMessage:
                    '部分风险摘要加载失败（{failed}/{total} 批）',
                },
                { failed, total: chunks.length },
              )
            : '',
        );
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
