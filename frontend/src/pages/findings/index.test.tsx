import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';

const api = vi.hoisted(() => ({
  listFindingsPage: vi.fn(),
}));

vi.mock('@/services/ant-design-pro/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/services/ant-design-pro/api')>();
  return { ...actual, listFindingsPage: api.listFindingsPage };
});

import FindingsPage from './index';

const finding = (id: string, category: string) => ({
  id,
  assessment_run_id: 'run-1',
  asset_id: 'asset-1',
  asset_version_id: null,
  content_hash: 'hash',
  category,
  severity: 'high',
  confidence: 0.9,
  detector: 'static',
  detector_version: 'static-0.8.0',
  file: `skills/${id}.md`,
  line: 1,
  rule_id: 'rule',
  quote: 'quote',
  column_start: null,
  column_end: null,
  context: '',
  evidence_redacted: false,
  evidence_hash: 'evidence',
  trigger: 'trigger',
  impact: 'impact',
  recommendation: 'recommendation',
  state: 'open',
  created_at: '2026-12-11T00:00:00Z',
});

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listFindingsPage.mockImplementation(
    async (params: { cursor?: string | null; limit?: number } = {}) => {
      if (!params.cursor) {
        return {
          items: Array.from({ length: 20 }, (_, index) =>
            finding(`f${index + 1}`, `first-page-${index + 1}`),
          ),
          next_cursor: 'f20',
        };
      }
      return {
        items: [finding('f21', 'second-page-21')],
        next_cursor: null,
      };
    },
  );
});

describe('FindingsPage', () => {
  it('loads the first page and follows the next cursor', async () => {
    await render(
      <AntApp>
        <FindingsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('first-page-1')).toBeVisible();
    expect(api.listFindingsPage).toHaveBeenCalledWith(
      expect.objectContaining({ cursor: null, limit: 20 }),
    );

    await page.getByTitle('2').click();

    await expect.element(page.getByText('second-page-21')).toBeVisible();
    expect(api.listFindingsPage).toHaveBeenCalledWith(
      expect.objectContaining({ cursor: 'f20', limit: 20 }),
    );
  });
});
