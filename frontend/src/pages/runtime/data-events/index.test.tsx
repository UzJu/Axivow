import { App } from 'antd';
import { beforeEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import SensitiveEventsPage from './index';

const api = vi.hoisted(() => ({ listSensitiveEvents: vi.fn() }));
vi.mock('@/services/ant-design-pro/api', () => api);
vi.mock('./detail-drawer', () => ({ default: () => null }));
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
        applied: true,
        observed_at: '2026-11-01T11:01:47Z',
      },
    ],
    total: 2,
    limit: 20,
    offset: 0,
    facets: {
      categories: [{ value: 'pii.email', count: 2 }],
      actions: [{ value: 'applied', count: 1 }],
    },
  });
});
it('shows actual disposition separately and groups only the current page', async () => {
  await render(
    <App>
      <SensitiveEventsPage />
    </App>,
  );
  await expect
    .element(page.getByRole('button', { name: '用户提交提示词', exact: true }))
    .toBeVisible();
  await expect
    .element(page.getByText('仅检测', { exact: true }).last())
    .toBeVisible();
  await page.getByText('按会话聚合（本页）', { exact: true }).click();
  await expect
    .element(
      page.getByText(
        '仅聚合当前分页的事件；翻页可查看其他结果。不同终端的会话分别展示。',
      ),
    )
    .toBeVisible();
  await expect
    .element(page.getByRole('cell', { name: 's1', exact: true }))
    .toBeVisible();
});
