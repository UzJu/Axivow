import { useCallback, useEffect, useMemo, useState } from 'react';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import type {
  AlertConversationPage,
  SessionTrace,
  TraceEvent,
} from '@/services/axivow/runtime';
import {
  getAlertConversation,
  getSessionEvent,
  getSessionTrace,
} from '@/services/axivow/runtime';
import {
  type ExecutionEvidence,
  isSessionLevelAlert,
  resolveExecutionEvidence,
} from './execution-evidence';
import { scopeValue } from './model';

export type AlertEvidenceState = {
  sessionId: string;
  events: TraceEvent[];
  observation?: TraceEvent;
  eventsLoading: boolean;
  eventsFailed: number;
  trace?: SessionTrace;
  traceRequested: boolean;
  traceLoading: boolean;
  traceFailed: boolean;
  evidence: ExecutionEvidence | null;
  conversation: AlertConversationPage | null;
  conversationLoading: boolean;
  conversationFailed: boolean;
  /** 触发一次会话结果读取；重复调用会重新读取。 */
  review: () => void;
  /** 重新读取证据事件与会话结果。 */
  retry: () => void;
  retryEvents: () => void;
};

/**
 * 告警详情的证据读取。列表不读取会话 trace；只有用户确认「核查执行结果」
 * 后才请求会话结果，避免把未读取展示成未执行或已执行。
 */
export function useAlertEvidence(
  alert: RuntimeAlert | null,
  canReadSensitive: boolean,
): AlertEvidenceState {
  const alertId = alert?.alert_id ?? '';
  const sessionId = scopeValue(alert?.scope, 'runtime_session_id');
  const ids = useMemo(
    () => [...new Set(alert?.evidence_event_ids ?? [])].slice(0, 6),
    [alert],
  );
  const referenceKey = ids.join('|');

  const [events, setEvents] = useState<TraceEvent[]>([]);
  const [eventsLoading, setEventsLoading] = useState(false);
  const [eventsFailed, setEventsFailed] = useState(0);

  const [trace, setTrace] = useState<SessionTrace>();
  const [traceRequested, setTraceRequested] = useState(false);
  const [traceLoading, setTraceLoading] = useState(false);
  const [traceFailed, setTraceFailed] = useState(false);

  const [conversation, setConversation] =
    useState<AlertConversationPage | null>(null);
  const [conversationLoading, setConversationLoading] = useState(false);
  const [conversationFailed, setConversationFailed] = useState(false);

  const [eventsNonce, setEventsNonce] = useState(0);
  const [traceNonce, setTraceNonce] = useState(0);

  // 切换告警时清空旧证据，避免上一条告警的结果进入新告警的时间轴。
  useEffect(() => {
    setEvents([]);
    setEventsFailed(0);
    setEventsLoading(false);
    setTrace(undefined);
    setTraceRequested(false);
    setTraceLoading(false);
    setTraceFailed(false);
    setConversation(null);
    setConversationFailed(false);
    setConversationLoading(false);
  }, [alertId]);

  useEffect(() => {
    let cancelled = false;
    if (!sessionId || !referenceKey) {
      setEvents([]);
      setEventsFailed(0);
      setEventsLoading(false);
      return;
    }
    setEventsLoading(true);
    setEventsFailed(0);
    Promise.allSettled(
      referenceKey.split('|').map((id) => getSessionEvent(sessionId, id)),
    ).then((results) => {
      if (cancelled) return;
      setEvents(
        results.flatMap((result) =>
          result.status === 'fulfilled' ? [result.value] : [],
        ),
      );
      setEventsFailed(
        results.filter((result) => result.status === 'rejected').length,
      );
      setEventsLoading(false);
    });
    return () => {
      cancelled = true;
    };
  }, [sessionId, referenceKey, eventsNonce, alertId]);

  useEffect(() => {
    let cancelled = false;
    if (!sessionId || !traceRequested) {
      setTrace(undefined);
      setTraceLoading(false);
      setTraceFailed(false);
      return;
    }
    setTraceLoading(true);
    setTraceFailed(false);
    getSessionTrace(sessionId)
      .then((value) => {
        if (!cancelled) setTrace(value);
      })
      .catch(() => {
        // 会话窗口可能已过保留期或读取失败。此时不能把“读取失败”展示成
        // “未采集”，执行结果保持未知。
        if (!cancelled) setTraceFailed(true);
      })
      .finally(() => {
        if (!cancelled) setTraceLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sessionId, traceRequested, traceNonce, alertId]);

  useEffect(() => {
    let cancelled = false;
    if (!alertId) {
      setConversation(null);
      setConversationLoading(false);
      setConversationFailed(false);
      return;
    }
    setConversationLoading(true);
    setConversationFailed(false);
    getAlertConversation(alertId)
      .then((value) => {
        if (!cancelled) setConversation(value);
      })
      .catch(() => {
        if (!cancelled) setConversationFailed(true);
      })
      .finally(() => {
        if (!cancelled) setConversationLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [alertId]);

  const review = useCallback(() => {
    if (!alertId || !sessionId) return;
    setTraceRequested(true);
    setTraceNonce((value) => value + 1);
  }, [alertId, sessionId]);

  const retry = useCallback(() => {
    setEventsNonce((value) => value + 1);
    setTraceNonce((value) => value + 1);
  }, []);

  const retryEvents = useCallback(() => {
    setEventsNonce((value) => value + 1);
  }, []);

  const observation = useMemo(
    () =>
      events
        .filter((event) => event.native_event_name !== 'AxivowPolicyDecision')
        .sort((left, right) =>
          (right.observed_at || '').localeCompare(left.observed_at || ''),
        )[0],
    [events],
  );

  const evidence = useMemo(() => {
    if (!alert) return null;
    return resolveExecutionEvidence({
      observation,
      trace,
      traceRequested,
      traceLoading,
      traceFailed,
      canReadSensitive,
      controlPoint: alert.control_point,
      sessionLevel: isSessionLevelAlert(alert),
    });
  }, [
    alert,
    canReadSensitive,
    observation,
    trace,
    traceFailed,
    traceLoading,
    traceRequested,
  ]);

  return {
    sessionId,
    events,
    observation,
    eventsLoading,
    eventsFailed,
    trace,
    traceRequested,
    traceLoading,
    traceFailed,
    evidence,
    conversation,
    conversationLoading,
    conversationFailed,
    review,
    retry,
    retryEvents,
  };
}
