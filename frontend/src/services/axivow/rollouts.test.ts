import { beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  request: vi.fn(),
  mutationHeaders: vi.fn(async () => ({ 'X-CSRF-Token': 'csrf-token' })),
}));

vi.mock('@umijs/max', () => ({ request: api.request }));
vi.mock('./mutations', () => ({
  mutationHeaders: api.mutationHeaders,
}));

import {
  type AgentRollout,
  createRollout,
  listRollouts,
  listRolloutTargets,
  rolloutAction,
  rolloutErrorBody,
  rolloutIssueLabel,
  rolloutProgress,
} from './rollouts';

function blankRollout(overrides: Partial<AgentRollout> = {}): AgentRollout {
  return {
    id: 'r1',
    target_version: '0.5.0',
    rollback_version: '',
    status: 'active',
    scope: { type: 'group', group_ids: ['g1'] },
    failure_threshold: 0.1,
    auto_advance: false,
    window_start: null,
    window_end: null,
    pause_reason: '',
    created_at: '2026-11-22T00:00:00Z',
    started_at: null,
    completed_at: null,
    waves: [],
    ...overrides,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  api.request.mockResolvedValue({ ok: true, issues: [], preview: null });
});

describe('createRollout', () => {
  it('posts the create body with CSRF and honours dry_run', async () => {
    const input = {
      target_version: '0.5.0',
      scope: { type: 'group' as const, group_ids: ['g1', 'g2'] },
      waves: [{ percent: 10 }, { percent: 90 }],
      failure_threshold: 0.1,
      auto_advance: false,
      window_start: '2026-11-23T01:00:00.000Z',
      window_end: '2026-11-23T05:00:00.000Z',
      rollback_version: '0.4.6',
      dry_run: true,
    };
    await createRollout(input);
    expect(api.mutationHeaders).toHaveBeenCalledTimes(1);
    expect(api.request).toHaveBeenCalledWith('/api/v1/agent-rollouts', {
      method: 'POST',
      headers: { 'X-CSRF-Token': 'csrf-token' },
      data: input,
    });
  });
});

describe('listRollouts / listRolloutTargets', () => {
  it('passes list filters as query params', async () => {
    api.request.mockResolvedValue({ items: [], next_cursor: null });
    await listRollouts({ status: 'active', cursor: 'c1', limit: 20 });
    expect(api.request).toHaveBeenCalledWith('/api/v1/agent-rollouts', {
      method: 'GET',
      params: { status: 'active', cursor: 'c1', limit: 20 },
    });
  });

  it('omits the cursor on the first page and encodes the rollout id', async () => {
    api.request.mockResolvedValue({ items: [], next_cursor: null });
    await listRolloutTargets('r/1', { status: 'failed', os: 'darwin', limit: 20 });
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/agent-rollouts/r%2F1/targets',
      {
        method: 'GET',
        params: { status: 'failed', os: 'darwin', cursor: undefined, limit: 20 },
      },
    );
  });
});

describe('rolloutAction', () => {
  it('posts a required reason for pause/abort/rollback', async () => {
    api.request.mockResolvedValue(blankRollout({ status: 'paused' }));
    await rolloutAction('r1', 'pause', { reason: '窗口外暂停' });
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/agent-rollouts/r1/pause',
      {
        method: 'POST',
        headers: { 'X-CSRF-Token': 'csrf-token' },
        data: { reason: '窗口外暂停' },
      },
    );
  });

  it('posts an empty body when no reason applies', async () => {
    api.request.mockResolvedValue(blankRollout());
    await rolloutAction('r1', 'start');
    expect(api.request).toHaveBeenCalledWith('/api/v1/agent-rollouts/r1/start', {
      method: 'POST',
      headers: { 'X-CSRF-Token': 'csrf-token' },
      data: {},
    });
  });
});

describe('rolloutErrorBody', () => {
  it('extracts preflight issues from details.issues', () => {
    const body = rolloutErrorBody({
      response: {
        data: {
          code: 'rollout_preflight_failed',
          details: {
            issues: [
              {
                code: 'artifact_missing',
                message: 'windows/arm64 缺少 0.5.0 制品',
                endpoint_ids: ['ep-1', 'ep-2'],
              },
            ],
          },
        },
      },
    });
    expect(body.code).toBe('rollout_preflight_failed');
    expect(body.issues).toHaveLength(1);
    expect(body.issues[0].endpoint_ids).toEqual(['ep-1', 'ep-2']);
  });

  it('returns empty issues for unrelated errors', () => {
    expect(rolloutErrorBody(new Error('boom')).issues).toEqual([]);
  });
});

describe('rolloutIssueLabel', () => {
  it('localises known codes and falls back to the raw code', () => {
    expect(rolloutIssueLabel('artifact_missing')).toBe('缺少目标版本制品');
    expect(rolloutIssueLabel('new_backend_code')).toBe('new_backend_code');
  });
});

describe('rolloutProgress', () => {
  it('counts only verified as success and sums all terminal states as settled', () => {
    const rollout = blankRollout({
      waves: [
        {
          id: 'w1',
          seq: 1,
          percent: 50,
          status: 'completed',
          started_at: null,
          completed_at: null,
          total: 4,
          counts: { verified: 3, failed: 1 },
        },
        {
          id: 'w2',
          seq: 2,
          percent: 50,
          status: 'active',
          started_at: null,
          completed_at: null,
          total: 4,
          counts: { verified: 1, skipped: 1, applying: 2 },
        },
      ],
    });
    expect(rolloutProgress(rollout)).toEqual({
      total: 8,
      verified: 4,
      failed: 1,
      settled: 6,
      percent: 50,
    });
  });

  it('does not report progress when waves are missing', () => {
    expect(rolloutProgress(blankRollout({ waves: undefined })).percent).toBe(0);
    expect(rolloutProgress(blankRollout({ waves: undefined })).total).toBe(0);
  });
});
