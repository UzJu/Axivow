import { beforeEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import SensitiveEventsPage from './index';

const summaryApi = vi.hoisted(() => ({
  getSensitiveEventSummary: vi.fn(),
}));

vi.mock('@umijs/max', () => ({
  useModel: () => ({
    initialState: { currentUser: { permissions: [] } },
  }),
  request: () => {
    throw new Error('request 应在服务边界被 mock');
  },
}));
vi.mock('@/services/axivow/sensitive-events', () => summaryApi);
vi.mock('./endpoint-drawer', () => ({ default: () => null }));

beforeEach(() => {
  summaryApi.getSensitiveEventSummary.mockReset();
  summaryApi.getSensitiveEventSummary.mockResolvedValue({
    total: 3,
    endpoint_count: 2,
    unassigned_count: 1,
    categories: [{ value: 'pii.email', count: 3 }],
    endpoints: [
      {
        endpoint_id: 'ep1',
        hostname: 'test-host',
        agent_products: ['claude-code'],
        event_count: 2,
        categories: [{ value: 'pii.email', count: 2 }],
        first_seen: '2026-11-01T11:00:00Z',
        last_seen: '2026-11-01T11:11:47Z',
      },
      {
        endpoint_id: 'ep2',
        hostname: 'gateway-host',
        agent_products: [],
        event_count: 1,
        categories: [{ value: 'pii.email', count: 1 }],
        first_seen: '2026-11-01T10:00:00Z',
        last_seen: '2026-11-01T10:01:00Z',
      },
    ],
  });
});

it('aggregates by endpoint and explains unassigned hits', async () => {
  await render(<SensitiveEventsPage />);
  await expect
    .element(page.getByText('test-host', { exact: true }))
    .toBeVisible();
  await expect
    .element(page.getByText('邮箱 ×2', { exact: true }))
    .toBeVisible();
  await expect.element(page.getByText(/另有 1 条命中未归属终端/)).toBeVisible();
  await expect.element(page.getByText('涉及终端')).toBeVisible();
});

it('reloads the summary when a category is picked', async () => {
  await render(<SensitiveEventsPage />);
  await page.getByRole('checkbox', { name: /邮箱/ }).click();
  await expect
    .poll(
      () =>
        summaryApi.getSensitiveEventSummary.mock.calls.at(-1)?.[0]?.category,
    )
    .toBe('pii.email');
});
