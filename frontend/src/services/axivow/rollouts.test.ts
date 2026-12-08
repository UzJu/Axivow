import { beforeEach, describe, expect, it, vi } from 'vitest';

const api = vi.hoisted(() => ({
  request: vi.fn(),
  mutationHeaders: vi.fn(async () => ({ 'X-CSRF-Token': 'csrf-token' })),
}));

vi.mock('@umijs/max', () => ({
  request: api.request,
  getIntl: () => ({
    formatMessage: ({ defaultMessage }: any) => defaultMessage,
  }),
}));
vi.mock('./mutations', () => ({
  mutationHeaders: api.mutationHeaders,
}));

import {
  type AgentRollout,
  type AgentRolloutDetail,
  createRollout,
  getRollout,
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
    status: 'active',
    scope: { type: 'group', group_ids: ['g1'] },
    failure_threshold: 0.1,
    auto_advance: false,
    created_at: '2026-11-22T00:00:00Z',
    ...overrides,
  };
}

function blankDetail(
  overrides: Partial<AgentRolloutDetail> = {},
): AgentRolloutDetail {
  return {
    rollout: blankRollout(),
    waves: [],
    target_counts: {},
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

  it('returns the dry_run preview with per-wave endpoint counts', async () => {
    api.request.mockResolvedValue({
      ok: false,
      issues: [{ code: 'artifact_missing', message: '缺少制品' }],
      preview: {
        total: 9,
        by_os: { darwin: 9 },
        by_arch: { arm64: 9 },
        by_version: { '0.4.1': 9 },
        waves: [{ seq: 1, endpoints: 1 }],
      },
    });
    const result = await createRollout({
      target_version: '0.5.0',
      scope: { type: 'group', group_ids: ['g1'] },
      waves: [{ percent: 100 }],
      failure_threshold: 0.1,
      auto_advance: false,
      dry_run: true,
    });
    expect(result.ok).toBe(false);
    expect(result.rollout).toBeUndefined();
    expect(result.preview?.waves[0]).toEqual({ seq: 1, endpoints: 1 });
  });

  it('returns the created rollout for dry_run=false', async () => {
    api.request.mockResolvedValue({
      ok: true,
      issues: [],
      preview: null,
      rollout: blankRollout({ id: 'r-new' }),
    });
    const result = await createRollout({
      target_version: '0.5.0',
      scope: { type: 'group', group_ids: ['g1'] },
      waves: [{ percent: 100 }],
      failure_threshold: 0.1,
      auto_advance: false,
      dry_run: false,
    });
    expect(api.request.mock.calls[0][1].data.dry_run).toBe(false);
    expect(result.preview).toBeNull();
    expect(result.rollout?.id).toBe('r-new');
  });
});

describe('listRollouts / listRolloutTargets', () => {
  it('passes status and target_version filters and keeps list enrichment', async () => {
    const item = {
      ...blankRollout(),
      target_counts: { verified: 1, pending: 1 },
      waves: [
        {
          id: 'w1',
          rollout_id: 'r1',
          seq: 1,
          percent: 100,
          status: 'active' as const,
          target_count: 2,
          verified_count: 1,
          failed_count: 0,
        },
      ],
      group_names: ['办公区 Mac'],
    };
    api.request.mockResolvedValue({
      items: [item],
      next_cursor: null,
    });
    const result = await listRollouts({
      status: 'active',
      target_version: '0.5.0',
      cursor: 'c1',
      limit: 20,
    });
    expect(api.request).toHaveBeenCalledWith('/api/v1/agent-rollouts', {
      method: 'GET',
      params: {
        status: 'active',
        target_version: '0.5.0',
        cursor: 'c1',
        limit: 20,
      },
    });
    expect(result.items[0].target_counts).toEqual({
      verified: 1,
      pending: 1,
    });
    expect(result.items[0].waves?.[0].target_count).toBe(2);
    expect(result.items[0].group_names).toEqual(['办公区 Mac']);
  });

  it('omits the cursor on the first page and encodes the rollout id', async () => {
    api.request.mockResolvedValue({ items: [], next_cursor: null });
    await listRolloutTargets('r/1', {
      status: 'failed',
      os: 'darwin',
      wave_id: 'w2',
      limit: 20,
    });
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/agent-rollouts/r%2F1/targets',
      {
        method: 'GET',
        params: {
          status: 'failed',
          os: 'darwin',
          wave_id: 'w2',
          cursor: undefined,
          limit: 20,
        },
      },
    );
  });

  it('returns targets with backend fields only', async () => {
    api.request.mockResolvedValue({
      items: [
        {
          id: 't1',
          rollout_id: 'r1',
          wave_id: 'w1',
          endpoint_id: 'ep-1',
          hostname: 'mac-1',
          os: 'darwin',
          arch: 'arm64',
          from_version: '0.4.6',
          status: 'failed',
          updated_at: '2026-11-22T00:00:00Z',
        },
      ],
      next_cursor: null,
    });
    const result = await listRolloutTargets('r1');
    expect(result.items[0].wave_id).toBe('w1');
    expect(result.items[0].hostname).toBe('mac-1');
    expect('wave_seq' in result.items[0]).toBe(false);
  });
});

describe('getRollout / rolloutAction', () => {
  it('reads the detail envelope by encoded id', async () => {
    const detail = blankDetail({
      waves: [
        {
          id: 'w1',
          rollout_id: 'r/1',
          seq: 1,
          percent: 100,
          status: 'completed',
          target_count: 2,
          verified_count: 2,
          failed_count: 0,
        },
      ],
      target_counts: { verified: 2 },
    });
    api.request.mockResolvedValue(detail);
    const result = await getRollout('r/1');
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/agent-rollouts/r%2F1',
      { method: 'GET' },
    );
    expect(result.rollout.id).toBe('r1');
    expect(result.waves[0].seq).toBe(1);
    expect(result.target_counts.verified).toBe(2);
  });

  it('posts a required reason for pause/abort/rollback', async () => {
    api.request.mockResolvedValue(
      blankDetail({ rollout: blankRollout({ status: 'paused' }) }),
    );
    const result = await rolloutAction('r1', 'pause', { reason: '窗口外暂停' });
    expect(api.request).toHaveBeenCalledWith(
      '/api/v1/agent-rollouts/r1/pause',
      {
        method: 'POST',
        headers: { 'X-CSRF-Token': 'csrf-token' },
        data: { reason: '窗口外暂停' },
      },
    );
    expect(result.rollout.status).toBe('paused');
  });

  it('posts an empty body when no reason applies', async () => {
    api.request.mockResolvedValue(blankDetail());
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
    const detail = blankDetail({
      target_counts: {
        verified: 4,
        failed: 1,
        skipped: 1,
        applying: 2,
      },
    });
    expect(rolloutProgress(detail)).toEqual({
      total: 8,
      verified: 4,
      failed: 1,
      settled: 6,
      percent: 50,
    });
  });

  it('does not report progress when target counts are empty', () => {
    expect(rolloutProgress(blankDetail()).percent).toBe(0);
    expect(rolloutProgress(blankDetail()).total).toBe(0);
  });
});
