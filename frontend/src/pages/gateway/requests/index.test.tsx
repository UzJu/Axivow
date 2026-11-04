import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';

vi.mock('antd-style', () => ({
  createStyles: () => () => ({
    styles: new Proxy({}, { get: () => '' }),
    cx: (...args: unknown[]) => args.filter(Boolean).join(' '),
    theme: {},
  }),
}));

import { render } from 'vitest-browser-react';
import GatewayRequestsPage from './index';

const api = vi.hoisted(() => ({ listAudit: vi.fn(), getRequestLog: vi.fn() }));

vi.mock('@/services/axivow/gateway', () => ({
  listAudit: api.listAudit,
  getRequestLog: api.getRequestLog,
}));

function row(overrides: Record<string, unknown> = {}) {
  return {
    event_id: 'evt-1',
    request_id: 'req-1',
    occurred_at: '2026-11-04T01:00:00Z',
    app_id: 'real-e2e',
    model: 'deepseek-v4-flash',
    decision: 'redact',
    protocol: 'anthropic',
    http_status: 200,
    latency_ms: 1240,
    ttft_ms: 380,
    stream: true,
    findings: [
      {
        rule_id: 'pii.phone-request',
        detector: 'pii.phone',
        field_path: '$.messages[0].content',
        action: 'alert',
        count: 1,
      },
    ],
    ...overrides,
  };
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listAudit.mockResolvedValue({ items: [row()], has_more: false });
  api.getRequestLog.mockResolvedValue({ request: 'POST /v1 HTTP/1.1', response: 'HTTP/1.1 200' });
});

describe('GatewayRequestsPage', () => {
  it('renders real audit fields including rule, TTFT and streaming', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('real-e2e')).toBeVisible();
    await expect.element(page.getByText('deepseek-v4-flash')).toBeVisible();
    await expect.element(page.getByText('脱敏')).toBeVisible();
    await expect.element(page.getByText('pii.phone-request')).toBeVisible();
    await expect.element(page.getByText('380ms')).toBeVisible();
    await expect.element(page.getByText('是')).toBeVisible();
    await expect.element(page.getByText('anthropic')).toBeVisible();
  });

  it('shows the empty state without fabricating rows', async () => {
    api.listAudit.mockResolvedValue({ items: [], has_more: false });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await expect.element(page.getByText('暂无请求记录')).toBeVisible();
  });
});
