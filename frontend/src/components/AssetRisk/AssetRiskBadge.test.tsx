import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import { AssetRiskBadge } from './AssetRiskBadge';
import type { AssetRiskAggregate } from './model';

const assessed: AssetRiskAggregate = {
  state: 'assessed',
  level: 'high',
  sources: [
    {
      source: 'skill_findings',
      level: 'high',
      count: 2,
      inferred: false,
      unauthorized: false,
    },
    {
      source: 'runtime_alerts',
      level: 'medium',
      count: 1,
      inferred: true,
      unauthorized: false,
    },
  ],
  unauthorized_sources: [],
};

describe('AssetRiskBadge', () => {
  it('shows 未检测 instead of a safe verdict when there is no data', async () => {
    await render(<AssetRiskBadge />);
    await expect.element(page.getByText('未检测')).toBeVisible();
  });

  it('shows 无权查看 for filtered sources', async () => {
    await render(
      <AssetRiskBadge
        aggregate={{
          state: 'not_authorized',
          level: 'unknown',
          sources: [
            {
              source: 'runtime_alerts',
              level: 'unknown',
              count: 0,
              inferred: false,
              unauthorized: true,
            },
          ],
          unauthorized_sources: ['runtime_alerts'],
        }}
      />,
    );
    await expect.element(page.getByText('无权查看')).toBeVisible();
    await expect.element(page.getByText('运行时 无权查看')).toBeVisible();
  });

  it('lists each source count separately', async () => {
    await render(<AssetRiskBadge aggregate={assessed} />);
    await expect.element(page.getByText('高危')).toBeVisible();
    await expect.element(page.getByText('检测 2')).toBeVisible();
    await expect.element(page.getByText('运行时 1')).toBeVisible();
  });
});
