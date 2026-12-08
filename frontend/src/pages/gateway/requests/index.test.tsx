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
import { matchHttpStatus, recordKind } from './model';

const api = vi.hoisted(() => ({
  listAudit: vi.fn(),
  getRequestLog: vi.fn(),
  getRequestLogMetadata: vi.fn(),
  listRelatedEvents: vi.fn(),
  exportGatewayAudit: vi.fn(),
}));

vi.mock('@/services/axivow/gateway', () => ({
  listAudit: api.listAudit,
  getRequestLog: api.getRequestLog,
  getRequestLogMetadata: api.getRequestLogMetadata,
  listRelatedEvents: api.listRelatedEvents,
  exportGatewayAudit: api.exportGatewayAudit,
}));

function requestRow(overrides: Record<string, unknown> = {}) {
  return {
    event_id: 'req-alert',
    request_id: 'req-alert',
    occurred_at: '2026-11-04T01:00:00Z',
    key_id: 'key-alert',
    model: 'deepseek-v4-flash',
    decision: 'alert',
    action: 'alert',
    protocol: 'anthropic',
    http_status: 200,
    latency_ms: 1127,
    findings: [
      {
        rule_id: 'credential.password-request',
        detector: 'credential.password',
        field_path: '$.messages[0].content',
        action: 'alert',
        count: 1,
      },
    ],
    ...overrides,
  };
}

function traceReadRow(overrides: Record<string, unknown> = {}) {
  return {
    event_id: 'trace-content:req-alert:abc123',
    request_id: 'req-alert',
    occurred_at: '2026-11-04T01:02:00Z',
    decision: 'allow',
    action: 'trace_content_read',
    actor_type: 'user',
    actor_name: 'admin',
    ...overrides,
  };
}

function keyCreateRow(overrides: Record<string, unknown> = {}) {
  return {
    event_id: 'gateway.key.create:key-alert:def456',
    occurred_at: '2026-11-04T00:59:00Z',
    key_id: 'key-alert',
    decision: 'allow',
    action: 'gateway.key.create',
    actor_type: 'user',
    actor_name: 'admin',
    ...overrides,
  };
}

const rows = [
  requestRow(),
  requestRow({
    event_id: 'req-504',
    request_id: 'req-504',
    key_id: 'key-504',
    decision: 'allow',
    action: 'allow',
    http_status: 504,
    latency_ms: 4004,
    findings: undefined,
  }),
  requestRow({
    event_id: 'req-stream',
    request_id: 'req-stream',
    key_id: 'key-stream',
    decision: 'allow',
    action: 'allow',
    http_status: 200,
    latency_ms: 1661,
    ttft_ms: 1392,
    stream: true,
    findings: undefined,
  }),
  traceReadRow(),
  keyCreateRow(),
];

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.listAudit.mockImplementation(
    async (params?: { kind?: string; http_status?: string }) => {
      const counts = { request: 0, management: 0, body_read: 0, other: 0 };
      for (const row of rows) counts[recordKind(row)] += 1;
      const filtered = rows.filter(
        (row) =>
          (!params?.kind ||
            params.kind === 'all' ||
            recordKind(row) === params.kind) &&
          matchHttpStatus(row, params?.http_status ?? ''),
      );
      return {
        items: filtered,
        has_more: false,
        total: filtered.length,
        kind_counts: counts,
      };
    },
  );
  api.getRequestLogMetadata.mockResolvedValue({
    request_id: 'req-alert',
    state: 'available',
    retention_days: 7,
    readable: true,
  });
  api.listRelatedEvents.mockResolvedValue({
    items: [traceReadRow()],
    total: 1,
    has_more: false,
  });
  api.getRequestLog.mockResolvedValue({
    request: 'POST /v1 HTTP/1.1',
    response: 'HTTP/1.1 200',
  });
});

describe('GatewayRequestsPage', () => {
  it('shows gateway requests by default and keeps read/management events out of the request view', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await expect.element(page.getByText('key-alert')).toBeVisible();
    await expect
      .element(page.getByText('credential.password-request'))
      .toBeVisible();
    await expect.element(page.getByText('key-504')).toBeVisible();
    await expect.element(page.getByText('TTFT 1.39s')).toBeVisible();
    await expect
      .element(page.getByText('trace-content:req-alert:abc123'))
      .not.toBeInTheDocument();
    await expect
      .element(page.getByText('gateway.key.create:key-alert:def456'))
      .not.toBeInTheDocument();
  });

  it('shows management and body-read records under the explicit all-records view', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByText(/全部记录/).click();

    await expect.element(page.getByText('管理操作')).toBeVisible();
    await expect.element(page.getByText('正文读取')).toBeVisible();
    await expect.element(page.getByText('创建 Key')).toBeVisible();
  });

  it('sends HTTP status and decision filters to the server query', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByRole('combobox').nth(2).click();
    await userEvent.keyboard('504');
    await userEvent.keyboard('{Enter}');
    await vi.waitFor(() =>
      expect(api.listAudit).toHaveBeenLastCalledWith(
        expect.objectContaining({
          kind: 'request',
          http_status: '504',
          offset: 0,
        }),
      ),
    );
    await expect.element(page.getByText('key-504')).toBeVisible();
    await expect.element(page.getByText('key-alert')).not.toBeInTheDocument();

    await userEvent.keyboard('{Escape}');
    await page.getByRole('combobox').nth(1).click();
    await userEvent.keyboard('{ArrowDown}{ArrowDown}{ArrowDown}{Enter}');

    await vi.waitFor(() =>
      expect(api.listAudit).toHaveBeenLastCalledWith(
        expect.objectContaining({
          decision: 'alert',
          http_status: '504',
          offset: 0,
        }),
      ),
    );
  });

  it('renders detection evidence and reveals raw content only after confirmation', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByRole('button', { name: '详情' }).first().click();
    await expect.element(page.getByText('请求详情')).toBeVisible();

    await page.getByRole('tab', { name: '安全检测' }).click();
    await expect.element(page.getByText('$.messages[0].content')).toBeVisible();
    await expect.element(page.getByText('credential.password')).toBeVisible();

    await page.getByRole('tab', { name: '请求与响应' }).click();
    await vi.waitFor(() =>
      expect(api.getRequestLogMetadata).toHaveBeenCalledWith('req-alert'),
    );
    await expect
      .element(page.getByText('正文按需读取', { exact: false }))
      .toBeVisible();
    expect(api.getRequestLog).not.toHaveBeenCalled();

    await page.getByRole('button', { name: '查看原文' }).click();
    await page
      .getByRole('dialog')
      .last()
      .getByRole('button', { name: '查看原文' })
      .click();

    await vi.waitFor(() =>
      expect(api.getRequestLog).toHaveBeenCalledWith('req-alert'),
    );
    await expect.element(page.getByText('POST /v1 HTTP/1.1')).toBeVisible();
    await expect.element(page.getByText('HTTP/1.1 200')).toBeVisible();
  });

  it('does not call the body API for body-read records', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByText(/全部记录/).click();
    const readRow = page.getByRole('row', { name: /正文读取/ });
    await readRow.getByRole('button', { name: '详情' }).click();

    await expect.element(page.getByText('记录详情')).toBeVisible();
    await expect
      .element(page.getByRole('tab', { name: '请求与响应' }))
      .not.toBeInTheDocument();
    expect(api.getRequestLog).not.toHaveBeenCalled();
  });

  it('explains a missing body instead of treating it as a failed request', async () => {
    api.getRequestLog.mockRejectedValue({
      response: {
        status: 404,
        data: { error: 'request_log_not_found' },
      },
    });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByRole('button', { name: '详情' }).first().click();
    await page.getByRole('tab', { name: '请求与响应' }).click();
    await page.getByRole('button', { name: '查看原文' }).click();
    await page
      .getByRole('dialog')
      .last()
      .getByRole('button', { name: '查看原文' })
      .click();

    await expect.element(page.getByText('没有该请求的正文记录')).toBeVisible();
    await expect
      .element(page.getByText('request_log_not_found', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /重\s*试/ }))
      .not.toBeInTheDocument();
  });

  it('explains forbidden body access without offering retry', async () => {
    api.getRequestLog.mockRejectedValue({
      response: { status: 403, data: { error: 'forbidden' } },
    });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByRole('button', { name: '详情' }).first().click();
    await page.getByRole('tab', { name: '请求与响应' }).click();
    await page.getByRole('button', { name: '查看原文' }).click();
    await page
      .getByRole('dialog')
      .last()
      .getByRole('button', { name: '查看原文' })
      .click();

    await expect
      .element(page.getByText('缺少查看正文的权限', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: /重\s*试/ }))
      .not.toBeInTheDocument();
  });

  it('associates body-read events by Request ID through the related endpoint', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByRole('button', { name: '详情' }).first().click();
    await page.getByRole('tab', { name: '关联事件' }).click();

    await vi.waitFor(() =>
      expect(api.listRelatedEvents).toHaveBeenCalledWith('req-alert', {
        limit: 100,
      }),
    );
    await expect.element(page.getByText('读取 Trace 正文')).toBeVisible();
    await expect.element(page.getByText('admin')).toBeVisible();
  });

  it('sends the search term to the audit API as q', async () => {
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await vi.waitFor(() => expect(api.listAudit).toHaveBeenCalledTimes(1));

    await page
      .getByPlaceholder('搜索 Request ID / Key / 应用 / 模型')
      .fill('key-alert');

    await vi.waitFor(() =>
      expect(api.listAudit).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: 'key-alert', offset: 0 }),
      ),
    );
  });

  it('jumps to a page by server total and offset', async () => {
    api.listAudit.mockImplementation(async () => ({
      items: rows.filter((row) => recordKind(row) === 'request'),
      has_more: true,
      total: 1000,
      kind_counts: { request: 1000, management: 0, body_read: 0, other: 0 },
    }));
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
      .element(page.getByRole('listitem', { name: /Previous Page|上一页/ }).getByRole('button'))
      .toBeEnabled();
  });

  it('shows the empty state without fabricating rows', async () => {
    api.listAudit.mockResolvedValue({
      items: [],
      has_more: false,
      total: 0,
      kind_counts: { request: 0, management: 0, body_read: 0, other: 0 },
    });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );
    await expect.element(page.getByText('当前筛选范围没有记录')).toBeVisible();
  });

  it('pre-checks body availability and hides the read action when expired', async () => {
    api.getRequestLogMetadata.mockResolvedValue({
      request_id: 'req-alert',
      state: 'expired',
      retention_days: 7,
      readable: false,
    });
    await render(
      <AntApp>
        <GatewayRequestsPage />
      </AntApp>,
    );

    await page.getByRole('button', { name: '详情' }).first().click();
    await page.getByRole('tab', { name: '请求与响应' }).click();

    await expect.element(page.getByText('正文已过保留期')).toBeVisible();
    await expect
      .element(page.getByText('7 天的正文保留期', { exact: false }))
      .toBeVisible();
    await expect
      .element(page.getByRole('button', { name: '查看原文' }))
      .not.toBeInTheDocument();
    expect(api.getRequestLog).not.toHaveBeenCalled();
  });
});
