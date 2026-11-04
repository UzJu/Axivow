import { useCallback, useEffect, useRef, useState } from 'react';

/** 会话可见性验收阈值：不是运行存活阈值。 */
export const SESSION_REFRESH_MS = 10_000;

export type RefreshTrigger = 'auto' | 'manual' | 'sse' | 'visible';

export type RefreshScheduler = {
  start: () => Promise<void>;
  stop: () => void;
  refresh: (trigger?: RefreshTrigger) => Promise<void>;
  setVisible: (visible: boolean) => void;
  inFlight: () => boolean;
};

type SchedulerConfig<T> = {
  load: () => Promise<T>;
  onData: (value: T) => void;
  onError: (error: unknown) => void;
  intervalMs?: number;
};

/**
 * createRefreshScheduler 串行化读取：请求完成后才排下一次，SSE 通知只提前
 * 触发并重置周期，绝不并发第二个请求。隐藏页暂停自动刷新，恢复可见立即读取。
 */
export function createRefreshScheduler<T>(
  config: SchedulerConfig<T>,
): RefreshScheduler {
  const intervalMs = config.intervalMs ?? SESSION_REFRESH_MS;
  let running = false;
  let visible = true;
  let inFlight = false;
  let queued = false;
  let generation = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;

  const clearTimer = () => {
    if (timer !== undefined) {
      clearTimeout(timer);
      timer = undefined;
    }
  };

  const schedule = () => {
    if (!running || !visible || timer !== undefined) return;
    timer = setTimeout(() => {
      timer = undefined;
      void refresh('auto');
    }, intervalMs);
  };

  const refresh = async (trigger: RefreshTrigger = 'manual') => {
    if (!running) return;
    // 隐藏页暂停自动工作：SSE 通知不应在后台继续发起请求。
    if (trigger === 'sse' && !visible) return;
    if (inFlight) {
      // 合并同一时刻的多个触发：手动刷新与 SSE 通知不能形成两个通道。
      queued = true;
      return;
    }
    inFlight = true;
    queued = false;
    const current = ++generation;
    clearTimer();
    try {
      const value = await config.load();
      if (current === generation) config.onData(value);
    } catch (error) {
      // 失败保留上一次成功数据，错误交给调用方展示。
      if (current === generation) config.onError(error);
    } finally {
      inFlight = false;
      if (current === generation) {
        if (queued) {
          queued = false;
          void refresh('auto');
        } else {
          schedule();
        }
      }
    }
  };

  return {
    start: async () => {
      running = true;
      await refresh('auto');
    },
    stop: () => {
      running = false;
      clearTimer();
      // 丢弃停止之后的响应（例如切换 Session 或卸载）。
      generation += 1;
    },
    refresh,
    setVisible: (next) => {
      if (visible === next) return;
      visible = next;
      if (!visible) {
        clearTimer();
        return;
      }
      if (running) void refresh('visible');
    },
    inFlight: () => inFlight,
  };
}

function errorMessage(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

/**
 * useSessionRefresh 为列表、终端页和详情提供同一个刷新调度器。data 保留
 * 最后一次成功结果；网络错误不会把数据渲染成空。
 */
export function useSessionRefresh<T>(
  sessionId: string,
  load: (sessionId: string) => Promise<T>,
) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const loadRef = useRef(load);
  loadRef.current = load;
  const schedulerRef = useRef<RefreshScheduler | undefined>(undefined);

  useEffect(() => {
    let active = true;
    // 切换 Session 时先清掉上一个会话的数据：旧响应会被 generation 丢弃，
    // 但旧数据本身不能挂在新选中的会话下。
    setData(undefined);
    setError(null);
    setLoading(true);
    const scheduler = createRefreshScheduler<T>({
      load: () => loadRef.current(sessionId),
      onData: (value) => {
        if (!active) return;
        setData(value);
        setError(null);
        setLoading(false);
      },
      onError: (cause) => {
        if (!active) return;
        setError(errorMessage(cause));
        setLoading(false);
      },
    });
    schedulerRef.current = scheduler;
    // 以后台标签页打开时先标记不可见：首次读取保留，但不再排周期。
    scheduler.setVisible(!document.hidden);
    const onVisibility = () => scheduler.setVisible(!document.hidden);
    document.addEventListener('visibilitychange', onVisibility);
    void scheduler.start();
    return () => {
      active = false;
      document.removeEventListener('visibilitychange', onVisibility);
      scheduler.stop();
      schedulerRef.current = undefined;
    };
  }, [sessionId]);

  // trigger 由调用方区分手动刷新与 SSE 通知：隐藏页时 SSE 触发会被调度器
  // 丢弃，手动刷新仍然执行。
  const refreshWith = useCallback((trigger: RefreshTrigger) => {
    void schedulerRef.current?.refresh(trigger);
  }, []);
  // refresh 保持无参形状，可直接作为 antd 的 onClick；SSE 等内部触发使用
  // refreshWith，避免把事件对象误当 trigger。
  const refresh = useCallback(() => refreshWith('manual'), [refreshWith]);

  return { data, error, loading, refresh, refreshWith };
}
