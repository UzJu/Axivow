import { beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  request: vi.fn(),
  mutationHeaders: vi.fn(async () => ({ 'X-CSRF-Token': 'csrf-token' })),
}));

vi.mock('@umijs/max', () => ({ request: api.request }));
vi.mock('@/services/axivow/mutations', () => ({
  mutationHeaders: api.mutationHeaders,
}));

import {
  listAlertRuleCatalog,
  listRuntimeAlerts,
  triageRuntimeAlert,
} from './alerts';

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
      protection_id: 'p-1',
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
    expect(parsed.searchParams.get('protection_id')).toBe('p-1');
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

describe('listAlertRuleCatalog', () => {
  it('maps builtin rule titles and detection from sensitive-protection', async () => {
    api.request.mockResolvedValue({
      builtin_rules: [
        {
          id: 'rt.command.rm_rf',
          title: '危险命令',
          category: 'command',
          severity: 'high',
          detection: {
            method: 'deterministic',
            signals: ['rm -rf'],
            limitations: ['仅匹配已知模式'],
          },
        },
        { id: 'rt.legacy' },
        { title: '缺少 id' },
        null,
        { id: 'rt.weird', title: '   ', detection: { method: 'unknown' } },
      ],
    });

    const rules = await listAlertRuleCatalog();

    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/sensitive-protection',
      { method: 'GET' },
    );
    expect(rules).toEqual([
      {
        id: 'rt.command.rm_rf',
        title: '危险命令',
        category: 'command',
        severity: 'high',
        detection: {
          method: 'deterministic',
          signals: ['rm -rf'],
          limitations: ['仅匹配已知模式'],
        },
      },
      { id: 'rt.legacy', title: 'rt.legacy', category: '', severity: '' },
      { id: 'rt.weird', title: 'rt.weird', category: '', severity: '' },
    ]);
  });

  it('returns an empty catalog when the backend omits builtin_rules', async () => {
    api.request.mockResolvedValue({ policy_id: 'p-1', mode: 'observe' });
    await expect(listAlertRuleCatalog()).resolves.toEqual([]);
  });

  it('propagates the fetch error so callers can fall back to rule ids', async () => {
    api.request.mockRejectedValue(new Error('forbidden'));
    await expect(listAlertRuleCatalog()).rejects.toThrow('forbidden');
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
