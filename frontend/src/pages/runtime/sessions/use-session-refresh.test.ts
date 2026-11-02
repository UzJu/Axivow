import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRefreshScheduler } from './use-session-refresh';

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe('createRefreshScheduler', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('loads immediately and then once per interval after completion', async () => {
    const loads: number[] = [];
    const scheduler = createRefreshScheduler<number>({
      load: async () => {
        loads.push(Date.now());
        return loads.length;
      },
      onData: () => {},
      onError: () => {},
      intervalMs: 10_000,
    });
    const started = scheduler.start();
    await vi.advanceTimersByTimeAsync(0);
    await started;
    expect(loads).toHaveLength(1);

    await vi.advanceTimersByTimeAsync(9_999);
    expect(loads).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(loads).toHaveLength(2);
    scheduler.stop();
  });

  it('coalesces an SSE notification during an in-flight request', async () => {
    const pending = deferred<number>();
    let calls = 0;
    const scheduler = createRefreshScheduler<number>({
      load: () => {
        calls += 1;
        return calls === 1 ? pending.promise : Promise.resolve(calls);
      },
      onData: () => {},
      onError: () => {},
      intervalMs: 10_000,
    });
    const started = scheduler.start();
    expect(calls).toBe(1);

    // SSE arrives while the first request is still running: no second channel.
    void scheduler.refresh('sse');
    void scheduler.refresh('manual');
    expect(calls).toBe(1);

    pending.resolve(1);
    await started;
    await vi.advanceTimersByTimeAsync(0);
    expect(calls).toBe(2);
    scheduler.stop();
  });

  it('pauses while hidden and refreshes immediately when visible again', async () => {
    let calls = 0;
    const scheduler = createRefreshScheduler<number>({
      load: async () => {
        calls += 1;
        return calls;
      },
      onData: () => {},
      onError: () => {},
      intervalMs: 10_000,
    });
    await scheduler.start();
    expect(calls).toBe(1);

    scheduler.setVisible(false);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(calls).toBe(1);

    scheduler.setVisible(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(calls).toBe(2);
    scheduler.stop();
  });

  it('ignores SSE notifications while the page is hidden', async () => {
    let calls = 0;
    const scheduler = createRefreshScheduler<number>({
      load: async () => {
        calls += 1;
        return calls;
      },
      onData: () => {},
      onError: () => {},
      intervalMs: 10_000,
    });
    scheduler.setVisible(false);
    await scheduler.start();
    // 后台标签页仍然完成首次读取，但不再被 SSE 驱动。
    expect(calls).toBe(1);
    await scheduler.refresh('sse');
    expect(calls).toBe(1);

    scheduler.setVisible(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(calls).toBe(2);
    scheduler.stop();
  });

  it('keeps the last successful data and reports the error', async () => {
    let fail = false;
    const data: number[] = [];
    const errors: unknown[] = [];
    const scheduler = createRefreshScheduler<number>({
      load: async () => {
        if (fail) throw new Error('network down');
        return 42;
      },
      onData: (value) => data.push(value),
      onError: (error) => errors.push(error),
      intervalMs: 10_000,
    });
    await scheduler.start();
    fail = true;
    await scheduler.refresh('manual');
    expect(data).toEqual([42]);
    expect(errors).toHaveLength(1);
    expect(String(errors[0])).toContain('network down');
    scheduler.stop();
  });

  it('discards a response that arrives after stop', async () => {
    const pending = deferred<number>();
    const data: number[] = [];
    const scheduler = createRefreshScheduler<number>({
      load: () => pending.promise,
      onData: (value) => data.push(value),
      onError: () => {},
      intervalMs: 10_000,
    });
    void scheduler.start();
    scheduler.stop();
    pending.resolve(7);
    await vi.advanceTimersByTimeAsync(0);
    expect(data).toEqual([]);
  });
});
