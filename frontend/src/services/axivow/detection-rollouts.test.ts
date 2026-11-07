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
  getDetectionRolloutGate,
  listDetectionRollouts,
  saveDetectionRollout,
} from './detection-rollouts';

beforeEach(() => {
  vi.clearAllMocks();
  api.request.mockResolvedValue({ items: [] });
});

describe('listDetectionRollouts', () => {
  it('sends experiment, scope and enabled filters', async () => {
    await listDetectionRollouts({
      experiment_id: 'exp-1',
      arm: 'shadow',
      scope_kind: 'agent_product',
      scope_value: 'claude-code',
      enabled: true,
      limit: 50,
    });

    const [url, options] = api.request.mock.calls[0];
    expect(url).toBe('/api/v1/runtime/detection-rollouts');
    expect(options).toEqual({
      method: 'GET',
      params: {
        experiment_id: 'exp-1',
        arm: 'shadow',
        scope_kind: 'agent_product',
        scope_value: 'claude-code',
        enabled: true,
        limit: 50,
      },
    });
  });
});

describe('saveDetectionRollout', () => {
  it('posts the rollout with CSRF headers', async () => {
    api.request.mockResolvedValue({ id: 'r1' });
    await saveDetectionRollout({
      experiment_id: 'exp-1',
      scope_kind: 'organization',
      arm: 'canary',
      bucket_start: 20,
      bucket_end: 49,
      percentage: 30,
      alert_projection: 'on',
      enabled: true,
      effective_from: '2026-11-05T00:00:00.000Z',
    });

    expect(api.mutationHeaders).toHaveBeenCalledTimes(1);
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/runtime/detection-rollouts',
      {
        method: 'POST',
        headers: { 'X-CSRF-Token': 'csrf-token' },
        data: expect.objectContaining({
          experiment_id: 'exp-1',
          arm: 'canary',
          bucket_start: 20,
          bucket_end: 49,
          percentage: 30,
        }),
      },
    );
  });
});

describe('getDetectionRolloutGate', () => {
  it('queries the experiment gate without mutating the rollout', async () => {
    api.request.mockResolvedValue({
      experiment_id: 'exp-1',
      arms: [],
      can_promote_any: false,
      insufficient_data: true,
      reasons: ['insufficient_data'],
      metric_gaps: [],
    });
    await getDetectionRolloutGate('exp-1', { days: 7, min_precision: 0.9 });

    expect(api.mutationHeaders).not.toHaveBeenCalled();
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/runtime/detection-rollouts/exp-1/gate',
      { method: 'GET', params: { days: 7, min_precision: 0.9 } },
    );
  });

  it('encodes the experiment id in the path', async () => {
    api.request.mockResolvedValue({});
    await getDetectionRolloutGate('exp/1');

    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/runtime/detection-rollouts/exp%2F1/gate',
      { method: 'GET', params: {} },
    );
  });
});
