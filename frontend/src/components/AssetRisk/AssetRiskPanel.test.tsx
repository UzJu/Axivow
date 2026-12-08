import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type {
  AssetRiskSummary,
  AssetRiskSummaryList,
} from '@/services/axivow/asset-risk';
import AssetRiskPanel from './AssetRiskPanel';

const state = vi.hoisted(() => ({
  access: { canFindings: true, canRuntime: true } as Record<string, boolean>,
}));

const api = vi.hoisted(() => ({
  listAssetRiskSummaries: vi.fn(),
  listAssetFindings: vi.fn(),
}));

const formatMessage = (
  { defaultMessage, id }: { defaultMessage?: string; id: string },
  values?: Record<string, string | number>,
) => {
  let text = defaultMessage ?? id;
  if (values) {
    for (const [key, value] of Object.entries(values)) {
      text = text.replaceAll(`{${key}}`, String(value));
    }
  }
  return text;
};
const intl = { formatMessage };

vi.mock('@umijs/max', () => ({
  useAccess: () => state.access,
  useIntl: () => intl,
  getIntl: () => intl,
  getLocale: () => 'zh-CN',
}));
vi.mock('@/services/axivow/asset-risk', () => ({
  listAssetRiskSummaries: api.listAssetRiskSummaries,
  listAssetFindings: api.listAssetFindings,
}));

function summary(overrides: Partial<AssetRiskSummary> = {}): AssetRiskSummary {
  return {
    asset_id: 'asset-1',
    asset_type: 'skill',
    name: 'asset',
    agent_product: 'claude-code',
    risk_state: 'assessed',
    risk_level: 'high',
    sources: [],
    unauthorized_sources: [],
    limitations: [],
    ...overrides,
  };
}

function envelope(item: AssetRiskSummary): AssetRiskSummaryList {
  return {
    items: [item],
    summary: {
      assets_total: 1,
      assets_with_risk: item.risk_state === 'assessed' ? 1 : 0,
      assets_assessed_none: 0,
      assets_not_assessed: item.risk_state === 'not_assessed' ? 1 : 0,
      assets_unknown: 0,
      by_severity: { critical: 0, high: 0, medium: 0, low: 0, info: 0 },
    },
    unauthorized_sources: item.unauthorized_sources,
  };
}

describe('AssetRiskPanel', () => {
  beforeEach(() => {
    state.access = { canFindings: true, canRuntime: true };
    api.listAssetRiskSummaries.mockReset();
    api.listAssetFindings.mockReset();
    api.listAssetFindings.mockResolvedValue({ items: [], next_cursor: null });
  });

  it('renders not_authorized as 无权查看 rather than none', async () => {
    api.listAssetRiskSummaries.mockResolvedValue(
      envelope(
        summary({
          risk_state: 'not_authorized',
          risk_level: 'unknown',
          unauthorized_sources: ['runtime_alerts'],
        }),
      ),
    );

    await render(<AssetRiskPanel assetId="asset-1" />);

    await expect
      .element(page.getByText('无权查看风险来源'))
      .toBeVisible();
    await expect
      .element(page.getByText('无权查看的来源：运行时'))
      .toBeVisible();
  });

  it('states that an unchecked asset is not assessed', async () => {
    api.listAssetRiskSummaries.mockResolvedValue(
      envelope(
        summary({
          risk_state: 'not_assessed',
          risk_level: 'unknown',
        }),
      ),
    );

    await render(<AssetRiskPanel assetId="asset-1" />);

    await expect
      .element(page.getByText('该资产尚未执行风险检测'))
      .toBeVisible();
  });

  it('explains missing findings:read instead of hiding the risk', async () => {
    state.access = { canFindings: false, canRuntime: false };
    api.listAssetRiskSummaries.mockResolvedValue(
      envelope(
        summary({
          risk_state: 'not_authorized',
          risk_level: 'unknown',
          unauthorized_sources: ['skill_findings', 'runtime_alerts'],
        }),
      ),
    );

    await render(<AssetRiskPanel assetId="asset-1" />);

    await expect
      .element(page.getByText('无权查看检测发现'))
      .toBeVisible();
    expect(api.listAssetFindings).not.toHaveBeenCalled();
  });
});
