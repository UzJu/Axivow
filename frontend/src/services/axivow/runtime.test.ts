import { beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({ request: vi.fn() }));

vi.mock('@umijs/max', () => ({ request: api.request }));

import {
  ALERT_CONVERSATION_PAGE_LIMIT,
  getAlertConversation,
} from './runtime';

beforeEach(() => {
  vi.clearAllMocks();
  api.request.mockResolvedValue({ items: [] });
});

describe('getAlertConversation', () => {
  it('calls the alert conversation endpoint instead of a session endpoint', async () => {
    await getAlertConversation('alert-1');

    expect(api.request).toHaveBeenCalledTimes(1);
    const [url, options] = api.request.mock.calls[0];
    expect(url).toBe('/api/v1/runtime/alerts/alert-1/conversation');
    expect(options).toEqual({
      method: 'GET',
      params: { cursor: undefined, limit: ALERT_CONVERSATION_PAGE_LIMIT },
    });
  });

  it('forwards the cursor and a bounded limit', async () => {
    await getAlertConversation('alert-1', 'cursor-2', 50);

    const [, options] = api.request.mock.calls[0];
    expect(options).toEqual({
      method: 'GET',
      params: { cursor: 'cursor-2', limit: 50 },
    });
  });
});
