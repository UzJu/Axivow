import { beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  request: vi.fn(),
  mutationHeaders: vi.fn(async () => ({ 'X-CSRF-Token': 'csrf-token' })),
}));

vi.mock('@umijs/max', () => ({ request: api.request }));
vi.mock('@/services/axivow/mutations', () => ({
  mutationHeaders: api.mutationHeaders,
}));

import { listRuntimeAlerts, triageRuntimeAlert } from './alerts';

beforeEach(() => {
  vi.clearAllMocks();
  api.request.mockResolvedValue({ items: [], total: 0, limit: 20, offset: 0 });
});

describe('listRuntimeAlerts', () => {
  it('sends filters and pagination as query parameters', async () => {
    await listRuntimeAlerts({
      status: 'open',
      severity: 'high',
      endpoint_id: 'ep 1',
      session_id: 's-1',
      agent_product: 'claude-code',
      agent_instance_id: 'agent-1',
      quick: ['open', 'execution_pending'],
      from: '2026-12-01T00:00:00.000Z',
      to: '2026-12-02T00:00:00.000Z',
      limit: 50,
      offset: 100,
    });

    expect(api.request).toHaveBeenCalledTimes(1);
    const [url, options] = api.request.mock.calls[0];
    expect(options).toEqual({ method: 'GET' });
    const parsed = new URL(url, 'http://axivow.local');
    expect(parsed.pathname).toBe('/api/v1/runtime/alerts');
    expect(parsed.searchParams.get('status')).toBe('open');
    expect(parsed.searchParams.get('severity')).toBe('high');
    expect(parsed.searchParams.get('endpoint_id')).toBe('ep 1');
    expect(parsed.searchParams.get('session_id')).toBe('s-1');
    expect(parsed.searchParams.get('agent_product')).toBe('claude-code');
    expect(parsed.searchParams.get('agent_instance_id')).toBe('agent-1');
    expect(parsed.searchParams.get('quick')).toBe('open,execution_pending');
    expect(parsed.searchParams.get('from')).toBe('2026-12-01T00:00:00.000Z');
    expect(parsed.searchParams.get('to')).toBe('2026-12-02T00:00:00.000Z');
    expect(parsed.searchParams.get('limit')).toBe('50');
    expect(parsed.searchParams.get('offset')).toBe('100');
  });

  it('omits empty filters', async () => {
    await listRuntimeAlerts();
    expect(api.request).toHaveBeenCalledWith('/api/v1/runtime/alerts', {
      method: 'GET',
    });
  });
});

describe('triageRuntimeAlert', () => {
  it('posts status and comment with CSRF headers', async () => {
    api.request.mockResolvedValue({ alert_id: 'alert-1', status: 'triaged' });

    await triageRuntimeAlert('alert-1', {
      status: 'triaged',
      comment: '已确认',
    });

    expect(api.mutationHeaders).toHaveBeenCalledTimes(1);
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/runtime/alerts/alert-1/triage',
      {
        method: 'POST',
        headers: { 'X-CSRF-Token': 'csrf-token' },
        data: { status: 'triaged', comment: '已确认' },
      },
    );
  });

  it('encodes the alert id in the path', async () => {
    api.request.mockResolvedValue({ alert_id: 'a/1' });
    await triageRuntimeAlert('a/1', { status: 'accepted_risk' });
    expect(api.request.mock.calls[0][0]).toBe(
      '/api/v1/runtime/alerts/a%2F1/triage',
    );
  });
});
