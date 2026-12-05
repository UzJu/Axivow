import { App } from 'antd';
import { beforeEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SensitiveEndpointGroup } from '@/services/axivow/sensitive-events';
import EndpointSensitiveDrawer from './endpoint-drawer';

const api = vi.hoisted(() => ({ listSensitiveEvents: vi.fn() }));

vi.mock('@umijs/max', () => ({
  useModel: () => ({
    initialState: { currentUser: { permissions: [] } },
  }),
  request: () => {
    throw new Error('request 应在服务边界被 mock');
  },
}));
vi.mock('@/services/ant-design-pro/api', () => api);

const endpoint: SensitiveEndpointGroup = {
  endpoint_id: 'ep1',
  hostname: 'test-host',
  agent_products: ['claude-code'],
  event_count: 2,
  categories: [{ value: 'pii.email', count: 2 }],
  first_seen: '2026-11-01T11:00:00Z',
  last_seen: '2026-11-01T11:11:47Z',
};

beforeEach(() => {
  api.listSensitiveEvents.mockReset();
  api.listSensitiveEvents.mockResolvedValue({
    items: [
      {
        event_id: 'e1',
        endpoint_id: 'ep1',
        hostname: 'test-host',
        agent_product: 'claude-code',
        session_id: 's1',
        native_event_name: 'UserPromptSubmit',
        categories: ['pii.email'],
        detections: [{ field: 'prompt', category: 'pii.email', count: 1 }],
        excerpts: [{ field: 'prompt', text: 'Contact [已脱敏:pii.email]' }],
        scrubbed: true,
        applied: false,
        observed_at: '2026-11-01T11:11:47Z',
      },
      {
        event_id: 'e2',
        endpoint_id: 'ep1',
        hostname: 'test-host',
        agent_product: 'claude-code',
        session_id: 's1',
        native_event_name: 'prompt.attachment',
        categories: ['pii.email'],
        detections: [],
        excerpts: [],
        scrubbed: true,
        applied: false,
        observed_at: '2026-11-01T11:01:47Z',
      },
    ],
    total: 2,
    limit: 20,
    offset: 0,
    facets: {
      categories: [{ value: 'pii.email', count: 2 }],
      actions: [],
    },
  });
});

it('lists the endpoint events with the page filters and opens evidence', async () => {
  await render(
    <App>
      <EndpointSensitiveDrawer
        endpoint={endpoint}
        filters={{ category: 'pii.email', q: 'test' }}
        onClose={vi.fn()}
      />
    </App>,
  );

  await expect
    .element(page.getByText('用户提交提示词', { exact: true }))
    .toBeVisible();
  expect(api.listSensitiveEvents).toHaveBeenCalledWith(
    expect.objectContaining({
      endpoint_id: 'ep1',
      category: 'pii.email',
      q: 'test',
      page: 1,
      page_size: 20,
    }),
  );

  await page
    .getByRole('button', { name: '查看 e1 的详情', exact: true })
    .click();

  await expect.element(page.getByText('命中字段')).toBeVisible();
  await expect.element(page.getByText('prompt', { exact: true })).toBeVisible();

  await page.getByRole('button', { name: /返回事件列表/ }).click();
  await expect
    .element(page.getByText('用户提交提示词', { exact: true }))
    .toBeVisible();
});
