import { App as AntApp } from 'antd';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import GatewayObservabilityPage from './index';

vi.mock('antd-style', () => ({
  createStyles: () => () => ({
    styles: new Proxy({}, { get: () => '' }),
    cx: (...args: unknown[]) => args.filter(Boolean).join(' '),
    theme: {},
  }),
}));

const api = vi.hoisted(() => ({
  listTraces: vi.fn(),
  getTraceContent: vi.fn(),
}));

const intl = {
  formatMessage: (
    descriptor: { id: string; defaultMessage?: string },
    values?: Record<string, string | number>,
  ) => {
    let text = descriptor.defaultMessage ?? descriptor.id;
    if (values) {
      for (const [key, value] of Object.entries(values)) {
        text = text.replaceAll(`{${key}}`, String(value));
      }
    }
    return text;
  },
};

vi.mock('@umijs/max', () => ({
  history: { push: vi.fn(), replace: vi.fn() },
  useNavigate: () => vi.fn(),
  useSearchParams: () => [new URLSearchParams(), vi.fn()],
  request: vi.fn(),
  Link: ({ children }: { children: unknown }) => children,
  useIntl: () => intl,
  getIntl: () => intl,
  getLocale: () => 'zh-CN',
}));
vi.mock('@/services/axivow/gateway', () => ({
  listTraces: api.listTraces,
  getTraceContent: api.getTraceContent,
}));

function trace(id: string) {
  return {
    id,
    session_id: 'sess_demo',
    app_id: 'real-e2e',
    model: 'deepseek-v4-flash',
    status: '200',
    started_at: '2026-11-04T01:00:00Z',
    latency_ms: 1200,
    ttft_ms: 380,
    input_tokens: 40,
    output_tokens: 60,
    spans: [
      { name: 'inspect', start_ms: 1, duration_ms: 5, status: 'ok' },
      { name: 'upstream', start_ms: 10, duration_ms: 1100, status: 'ok' },
    ],
  };
}

beforeEach(async () => {
  await page.viewport(1440, 1000);
  vi.clearAllMocks();
  api.getTraceContent.mockResolvedValue(null);
  api.listTraces.mockResolvedValue({
    items: [trace('trace-1')],
    next_cursor: null,
    has_more: false,
  });
});

describe('GatewayObservabilityPage', () => {
  it('sends the search term to the traces API as q', async () => {
    await render(
      <AntApp>
        <GatewayObservabilityPage />
      </AntApp>,
    );
    await vi.waitFor(() => expect(api.listTraces).toHaveBeenCalledTimes(1));
    await expect
      .element(
        page.getByText(
          '正文捕获由网关 trace.captureEnabled/captureSample 配置决定',
        ),
      )
      .toBeVisible();
    await expect
      .element(page.getByRole('switch'))
      .not.toBeInTheDocument();
    await page
      .getByPlaceholder('搜索 trace / 会话 / 应用')
      .fill('sess_demo');

    await vi.waitFor(() =>
      expect(api.listTraces).toHaveBeenLastCalledWith(
        expect.objectContaining({ q: 'sess_demo' }),
      ),
    );
  });

  it('filters by blocked status on the server instead of the current page', async () => {
    await render(
      <AntApp>
        <GatewayObservabilityPage />
      </AntApp>,
    );
    await vi.waitFor(() => expect(api.listTraces).toHaveBeenCalledTimes(1));

    await page.getByRole('combobox').nth(1).click();
    await page.getByText('阻断').last().click();

    await vi.waitFor(() =>
      expect(api.listTraces).toHaveBeenLastCalledWith(
        expect.objectContaining({ status: 'blocked' }),
      ),
    );
  });

  it('groups traces by client session and shows tokens', async () => {
    await render(
      <AntApp>
        <GatewayObservabilityPage />
      </AntApp>,
    );
    await expect
      .element(page.getByText('sess_demo · real-e2e · 1 条'))
      .toBeVisible();
    await expect
      .element(
        page
          .getByText('09:00:00 · deepseek-v4-flash', { exact: false })
          .first(),
      )
      .toBeVisible();
    await expect
      .element(page.getByText('100 tok', { exact: false }).first())
      .toBeVisible();
    expect(api.listTraces.mock.calls[0][0]).not.toHaveProperty('cursor');
    expect(api.listTraces.mock.calls[0][0]).not.toHaveProperty('offset');
  });

  it('pages forward with next_cursor and back through the cursor stack', async () => {
    api.listTraces
      .mockResolvedValueOnce({
        items: [trace('trace-1')],
        next_cursor: 'cur-2',
        has_more: true,
      })
      .mockResolvedValueOnce({
        items: [trace('trace-2')],
        next_cursor: 'cur-3',
        has_more: true,
      })
      .mockResolvedValueOnce({
        items: [trace('trace-1')],
        next_cursor: 'cur-2',
        has_more: true,
      });

    await render(
      <AntApp>
        <GatewayObservabilityPage />
      </AntApp>,
    );
    await expect
      .element(page.getByRole('listitem', { name: /Previous Page|上一页/ }).getByRole('button'))
      .toBeDisabled();

    await page.getByRole('listitem', { name: /Next Page|下一页/ }).getByRole('button').click();
    await vi.waitFor(() => expect(api.listTraces).toHaveBeenCalledTimes(2));
    expect(api.listTraces.mock.calls[1][0]).toMatchObject({
      limit: 50,
      cursor: 'cur-2',
    });
    await expect
      .element(page.getByRole('listitem', { name: /Previous Page|上一页/ }).getByRole('button'))
      .toBeEnabled();
    await expect.element(page.getByText('trace-2').first()).toBeVisible();

    await page.getByRole('listitem', { name: /Previous Page|上一页/ }).getByRole('button').click();
    await vi.waitFor(() => expect(api.listTraces).toHaveBeenCalledTimes(3));
    expect(api.listTraces.mock.calls[2][0]).not.toHaveProperty('cursor');
    await expect
      .element(page.getByRole('listitem', { name: /Previous Page|上一页/ }).getByRole('button'))
      .toBeDisabled();
  });

  it('resets the cursor stack when the applied filters change', async () => {
    api.listTraces
      .mockResolvedValueOnce({
        items: [trace('trace-1')],
        next_cursor: 'cur-2',
        has_more: true,
      })
      .mockResolvedValueOnce({
        items: [trace('trace-2')],
        next_cursor: 'cur-3',
        has_more: true,
      })
      .mockResolvedValueOnce({
        items: [trace('trace-1')],
        next_cursor: null,
        has_more: false,
      });

    await render(
      <AntApp>
        <GatewayObservabilityPage />
      </AntApp>,
    );
    await page.getByRole('listitem', { name: /Next Page|下一页/ }).getByRole('button').click();
    await vi.waitFor(() => expect(api.listTraces).toHaveBeenCalledTimes(2));

    await page.getByPlaceholder('应用（回车查询）').fill('real-e2e');
    await userEvent.keyboard('{Enter}');
    await vi.waitFor(() => expect(api.listTraces).toHaveBeenCalledTimes(3));
    expect(api.listTraces.mock.calls[2][0]).toMatchObject({ app: 'real-e2e' });
    expect(api.listTraces.mock.calls[2][0]).not.toHaveProperty('cursor');
    await expect
      .element(page.getByRole('listitem', { name: /Previous Page|上一页/ }).getByRole('button'))
      .toBeDisabled();
  });

  it('falls back to the first page when a cursor is rejected', async () => {
    api.listTraces
      .mockResolvedValueOnce({
        items: [trace('trace-1')],
        next_cursor: 'stale-cursor',
        has_more: true,
      })
      .mockRejectedValueOnce(new Error('invalid cursor'))
      .mockResolvedValueOnce({
        items: [trace('trace-1')],
        next_cursor: null,
        has_more: false,
      });

    await render(
      <AntApp>
        <GatewayObservabilityPage />
      </AntApp>,
    );
    await page.getByRole('listitem', { name: /Next Page|下一页/ }).getByRole('button').click();

    await vi.waitFor(() => expect(api.listTraces).toHaveBeenCalledTimes(3));
    expect(api.listTraces.mock.calls[2][0]).not.toHaveProperty('cursor');
    await expect.element(page.getByText(/已回到第一页/)).toBeVisible();
    await expect
      .element(page.getByRole('listitem', { name: /Previous Page|上一页/ }).getByRole('button'))
      .toBeDisabled();
  });
});
