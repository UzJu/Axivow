import { beforeEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import type { SessionTrace } from '@/services/axivow/runtime';
import SessionObservability from './SessionObservability';

const api = vi.hoisted(() => ({
  getSessionTrace: vi.fn(),
  getSessionConversation: vi.fn(),
  listRuntimeEndpoints: vi.fn(),
  openSessionStream: vi.fn(),
}));

vi.mock('@/services/axivow/runtime', () => api);
vi.mock('@/services/axivow/alerts', () => ({
  listRuntimeAlerts: vi.fn().mockResolvedValue({ total: 0, items: [] }),
}));
vi.mock('@umijs/max', () => {
  const intl = {
    formatMessage: ({ defaultMessage }: { defaultMessage?: string }) =>
      defaultMessage,
  };
  return {
    Link: ({ to, children }: { to: string; children: React.ReactNode }) => (
      <a href={to}>{children}</a>
    ),
    useIntl: () => intl,
    getIntl: () => intl,
    getLocale: () => 'zh-CN',
  };
});
vi.mock('./SessionTraceWorkspace', () => ({
  default: ({ trace }: { trace: SessionTrace }) => (
    <div data-testid="workspace">{trace.session.id}</div>
  ),
}));

type StreamHandlers = {
  onEvent: () => void;
  onEnd?: () => void;
  onCursorExpired?: () => void;
  closed: boolean;
};

function traceWith(status: string): SessionTrace {
  return {
    session: {
      id: 's1',
      endpoint_id: 'e1',
      os_user_id: 'u1',
      agent_instance_id: 'i1',
      agent_product: 'deepseek-harness',
      status,
      started_at: '2026-11-03T00:00:00Z',
    },
    spans: [],
    events: [],
    policy_decisions: [],
    trace_profiles: [],
    events_truncated: false,
  } as SessionTrace;
}

function streams(): StreamHandlers[] {
  return api.openSessionStream.mock.calls.map(() => ({}) as StreamHandlers);
}

beforeEach(() => {
  vi.clearAllMocks();
  api.listRuntimeEndpoints.mockResolvedValue({ items: [], next: '' });
  api.getSessionTrace.mockResolvedValue(traceWith('active'));
  api.getSessionConversation.mockResolvedValue({
    messages: [],
    next_cursor: '',
  });
  api.openSessionStream.mockReturnValue(() => {});
});

it('loads the trace through the shared scheduler and keeps endpoint metadata independent', async () => {
  await render(<SessionObservability sessionId="s1" />);
  await expect.element(page.getByTestId('workspace')).toHaveTextContent('s1');
  expect(api.getSessionTrace).toHaveBeenCalledTimes(1);
  expect(api.listRuntimeEndpoints).toHaveBeenCalledTimes(1);

  await page.getByRole('button', { name: /刷\s*新/ }).click();
  await expect.poll(() => api.getSessionTrace.mock.calls.length).toBe(2);
  // 手动刷新只重读会话，不重复拉端点元信息。
  expect(api.listRuntimeEndpoints).toHaveBeenCalledTimes(1);
});

it('subscribes for active sessions and refreshes on SSE notifications', async () => {
  let handlers: {
    onEvent: () => void;
    onEnd?: () => void;
    onCursorExpired?: () => void;
  } = { onEvent: () => {} };
  api.openSessionStream.mockImplementation(
    (
      _id: string,
      onEvent: () => void,
      onEnd?: () => void,
      onCursorExpired?: () => void,
    ) => {
      handlers = { onEvent, onEnd, onCursorExpired };
      return () => {};
    },
  );
  await render(<SessionObservability sessionId="s1" />);
  await expect.element(page.getByTestId('workspace')).toBeVisible();
  expect(api.openSessionStream).toHaveBeenCalledTimes(1);

  handlers.onEvent();
  await expect.poll(() => api.getSessionTrace.mock.calls.length).toBe(2);
  expect(api.listRuntimeEndpoints).toHaveBeenCalledTimes(1);
});

it('does not subscribe to ended sessions', async () => {
  api.getSessionTrace.mockResolvedValue(traceWith('ended'));
  await render(<SessionObservability sessionId="s1" />);
  await expect.element(page.getByTestId('workspace')).toBeVisible();
  expect(api.openSessionStream).not.toHaveBeenCalled();
});

it('re-queries and resubscribes after a cursor_expired signal', async () => {
  const callbacks: Array<{ onCursorExpired?: () => void }> = [];
  api.openSessionStream.mockImplementation(
    (
      _id: string,
      _onEvent: () => void,
      _onEnd?: () => void,
      onCursorExpired?: () => void,
    ) => {
      callbacks.push({ onCursorExpired });
      return () => {};
    },
  );
  await render(<SessionObservability sessionId="s1" />);
  await expect.element(page.getByTestId('workspace')).toBeVisible();
  expect(callbacks).toHaveLength(1);

  callbacks[0].onCursorExpired?.();
  await expect.poll(() => api.getSessionTrace.mock.calls.length).toBe(2);
  await expect.poll(() => callbacks.length).toBe(2);
});
