import { describe, expect, it } from 'vitest';
import type { AgentRollout, RolloutWave } from '@/services/axivow/rollouts';
import {
  availableRolloutActions,
  currentWave,
  formatProgressLine,
  formatWindow,
  pauseReasonText,
  ROLLOUT_STATUS_LABELS,
  rolloutNextStep,
  rolloutStatusDetail,
  stageCountsFromTotals,
  TARGET_STATUS_LABELS,
  targetStageGroup,
  WAVE_STATUS_LABELS,
} from './model';

function rollout(overrides: Partial<AgentRollout> = {}): AgentRollout {
  return {
    id: 'r1',
    target_version: '0.5.0',
    rollback_version: '0.4.6',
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
    ...overrides,
  };
}

function wave(overrides: Partial<RolloutWave> = {}): RolloutWave {
  return {
    id: 'w1',
    rollout_id: 'r1',
    seq: 1,
    percent: 10,
    status: 'pending',
    started_at: null,
    completed_at: null,
    target_count: 0,
    verified_count: 0,
    failed_count: 0,
    ...overrides,
  };
}

describe('formatWindow', () => {
  it('reports an unbounded window as 不限', () => {
    expect(formatWindow(null, null)).toBe('不限');
  });
});

describe('currentWave', () => {
  it('prefers the active wave, then the latest completed one', () => {
    const waves = [
      wave({ id: 'w1', seq: 1, percent: 10, status: 'completed' }),
      wave({ id: 'w2', seq: 2, percent: 40, status: 'active' }),
    ];
    expect(currentWave(waves)?.seq).toBe(2);
    expect(currentWave([waves[0]])?.seq).toBe(1);
    expect(currentWave([])).toBeUndefined();
    expect(currentWave(undefined)).toBeUndefined();
  });
});

describe('availableRolloutActions', () => {
  it('offers start before the first wave and promote after it', () => {
    expect(availableRolloutActions(rollout())).toEqual([
      'start',
      'pause',
      'abort',
      'rollback',
    ]);
    expect(
      availableRolloutActions(rollout({ started_at: '2026-11-23T01:00:00Z' })),
    ).toEqual(['promote', 'pause', 'abort', 'rollback']);
  });

  it('offers resume only when paused and hides actions on terminal plans', () => {
    expect(
      availableRolloutActions(
        rollout({ status: 'paused', started_at: '2026-11-23T01:00:00Z' }),
      ),
    ).toEqual(['resume', 'abort', 'rollback']);
    expect(
      availableRolloutActions(
        rollout({ status: 'completed', started_at: '2026-11-23T01:00:00Z' }),
      ),
    ).toEqual(['rollback']);
    expect(availableRolloutActions(rollout({ status: 'aborted' }))).toEqual([]);
    expect(availableRolloutActions(null)).toEqual([]);
  });

  it('does not offer plan rollback without a rollback version', () => {
    expect(
      availableRolloutActions(
        rollout({ status: 'completed', rollback_version: '' }),
      ),
    ).toEqual([]);
  });
});

describe('status labels', () => {
  it('covers every backend rollout, wave and target state', () => {
    expect(Object.keys(ROLLOUT_STATUS_LABELS)).toHaveLength(5);
    expect(Object.keys(WAVE_STATUS_LABELS)).toHaveLength(5);
    expect(Object.keys(TARGET_STATUS_LABELS)).toHaveLength(10);
  });
});

describe('pauseReasonText', () => {
  it('translates system pause codes and keeps manual reasons verbatim', () => {
    expect(pauseReasonText('failure_threshold_exceeded')).toBe(
      '失败率超过阈值，已自动暂停',
    );
    expect(pauseReasonText('window_elapsed')).toBe(
      '执行窗口已结束，已自动暂停',
    );
    expect(pauseReasonText('窗口外人工暂停')).toBe('窗口外人工暂停');
    expect(pauseReasonText('')).toBeUndefined();
  });
});

describe('target stage grouping and progress', () => {
  it('groups backend statuses without promoting restarted to verified', () => {
    expect(targetStageGroup('pending')).toBe('pending');
    expect(targetStageGroup('offered')).toBe('offered');
    expect(targetStageGroup('downloading')).toBe('executing');
    expect(targetStageGroup('restarted')).toBe('restarted');
    expect(targetStageGroup('verified')).toBe('verified');

    const counts = stageCountsFromTotals({
      pending: 2,
      offered: 1,
      acknowledged: 1,
      restarted: 1,
      verified: 3,
      failed: 1,
      skipped: 1,
    });
    expect(counts.total).toBe(10);
    expect(counts.executing).toBe(1);
    expect(formatProgressLine({ pending: 2, verified: 0, failed: 0 })).toBe(
      '0/2 已验证 · 2 待投递 · 0 失败',
    );
    expect(
      formatProgressLine({ offered: 1, verified: 1, pending: 0, failed: 0 }),
    ).toBe('1/2 已验证 · 0 待投递 · 1 已投递 · 0 失败');
  });
});

describe('rolloutStatusDetail', () => {
  it('shows only backend-confirmable waiting reasons', () => {
    const started = rollout({ started_at: '2026-11-23T01:00:00Z' });
    const active = [
      wave({
        id: 'w1',
        seq: 1,
        status: 'active',
        started_at: started.started_at,
      }),
    ];
    expect(
      rolloutStatusDetail(started, active, { pending: 2, verified: 0 }),
    ).toBe('第 1 批已激活 · 0 台已投递');
    expect(
      rolloutStatusDetail(started, active, { pending: 1, offered: 1 }),
    ).toBe('第 1 批进行中 · 1 待投递');
    expect(rolloutStatusDetail(rollout(), undefined, undefined)).toBe(
      '尚未启动',
    );
    expect(
      rolloutStatusDetail(
        rollout({ status: 'paused', pause_reason: 'manual' }),
        active,
        {},
      ),
    ).toBe('manual');
  });

  it('reports a pending execution window only for auto plans', () => {
    const waiting = rollout({
      started_at: '2026-11-23T01:00:00Z',
      auto_advance: true,
      window_start: '2026-11-25T00:00:00Z',
    });
    expect(
      rolloutStatusDetail(waiting, [], {}, Date.parse('2026-11-24T00:00:00Z')),
    ).toBe('等待执行窗口开始');
    expect(
      rolloutStatusDetail(
        { ...waiting, auto_advance: false },
        [],
        {},
        Date.parse('2026-11-24T00:00:00Z'),
      ),
    ).toBeUndefined();
  });

  it('shows an unstarted auto plan waiting for its window as waiting, not notStarted', () => {
    const waiting = rollout({
      started_at: null,
      auto_advance: true,
      window_start: '2026-11-25T00:00:00Z',
    });
    const now = Date.parse('2026-11-24T00:00:00Z');
    expect(rolloutStatusDetail(waiting, [], {}, now)).toBe(
      '等待执行窗口开始',
    );
    expect(rolloutNextStep(waiting, [], {}, now)).toContain('执行窗口开始');
    expect(rolloutNextStep(waiting, [], {}, now)).not.toContain('点击「启动」');
  });
});

describe('rolloutNextStep', () => {
  it('explains zero delivery without inventing a cause', () => {
    const started = rollout({ started_at: '2026-11-23T01:00:00Z' });
    const active = [
      wave({
        id: 'w1',
        seq: 1,
        status: 'active',
        started_at: started.started_at,
      }),
    ];
    expect(rolloutNextStep(started, active, { pending: 2 })).toBe(
      '第 1 批已激活，但尚无终端进入投递；接口未返回具体调度原因。',
    );
  });

  it('explains that creation does not start delivery', () => {
    expect(rolloutNextStep(rollout(), [wave()], { pending: 2 })).toBe(
      '计划已创建但尚未启动。点击「启动」激活第 1 批，并向该批终端投递升级 offer。',
    );
  });
});
