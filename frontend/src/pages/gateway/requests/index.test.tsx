import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';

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
  api.getRequestLog.mockResolvedValue({
    request: 'POST /v1 HTTP/1.1',
    response: 'HTTP/1.1 200',
  });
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

  it('masks raw content until the user confirms', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '详情' }).first().click();

    await expect
      .element(page.getByText('该记录包含原始 Header 与正文，可能含凭证'))
      .toBeVisible();
    await expect
      .element(page.getByText('POST /v1 HTTP/1.1'))
      .not.toBeInTheDocument();

    await page.getByRole('button', { name: '查看原文' }).click();
    await page
      .getByRole('dialog')
      .last()
      .getByRole('button', { name: '查看原文' })
      .click();

    await expect.element(page.getByText('POST /v1 HTTP/1.1')).toBeVisible();
    await expect.element(page.getByText('HTTP/1.1 200')).toBeVisible();
  });

  it('explains forbidden access instead of treating it as no content', async () => {
    api.getRequestLog.mockRejectedValue({
      response: { status: 403, data: { code: 'forbidden' } },
    });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '详情' }).first().click();

    await expect.element(page.getByText('缺少查看原文的权限')).toBeVisible();
    await expect
      .element(page.getByText('该请求没有原始记录', { exact: false }))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByRole('button', { name: /重\s*试/ }))
      .not.toBeInTheDocument();
  });

  it('shows an error with retry when loading raw content fails', async () => {
    api.getRequestLog
      .mockRejectedValueOnce({ response: { status: 500 } })
      .mockResolvedValueOnce({ request: 'retried request' });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '详情' }).first().click();

    await expect.element(page.getByText('加载原文失败')).toBeVisible();
    await expect
      .element(page.getByText('该请求没有原始记录', { exact: false }))
      .not.toBeInTheDocument();

    await page.getByRole('button', { name: /重\s*试/ }).click();
    await expect
      .element(page.getByText('该记录包含原始 Header 与正文，可能含凭证'))
      .toBeVisible();
  });

  it('keeps the no-content state when the endpoint returns nothing', async () => {
    api.getRequestLog.mockResolvedValue({});
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await page.getByRole('button', { name: '详情' }).first().click();

    await expect
      .element(page.getByText('该请求没有原始记录', { exact: false }))
      .toBeVisible();
  });

  it('sends the search term to the audit API as q', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await vi.waitFor(() => expect(api.listAudit).toHaveBeenCalledTimes(1));

    await page
      .getByPlaceholder('搜索 event id / 应用 / 模型 / Key')
      .fill('real-e2e');

    await vi.waitFor(() =>
      expect(api.listAudit).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: 'real-e2e', offset: 0 }),
      ),
    );
  });

  it('jumps to a page by offset without a fabricated total', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await vi.waitFor(() => expect(api.listAudit).toHaveBeenCalledTimes(1));

    await page.getByRole('textbox', { name: /Page|页/ }).fill('3');
    await userEvent.keyboard('{Enter}');

    await vi.waitFor(() =>
      expect(api.listAudit).toHaveBeenLastCalledWith(
        expect.objectContaining({ offset: 100, limit: 50 }),
      ),
    );
    await expect
      .element(page.getByRole('button', { name: /Previous Page|上一页/ }))
      .toBeEnabled();
  });

  it('renders the deny decision as 拒绝', async () => {
    api.listAudit.mockResolvedValue({
      items: [row({ decision: 'deny' })],
      has_more: false,
    });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await expect.element(page.getByText('拒绝')).toBeVisible();
  });
});
