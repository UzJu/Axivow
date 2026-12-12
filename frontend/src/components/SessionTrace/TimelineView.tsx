import { getIntl, getLocale, useIntl } from '@umijs/max';
import { Flex, Pagination, Space, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import type { SessionTrace, TraceEvent } from '@/services/axivow/runtime';
import { agentProductLabel, surfaceLabel } from './labels';

type Props = {
  trace: SessionTrace;
};

type EventFamily = 'tool' | 'policy' | 'prompt' | 'lifecycle' | 'other';

type EventGroup = {
  time: string;
  events: TraceEvent[];
};

const PAGE_SIZE_OPTIONS = [20, 50, 100];

const FAMILY_MESSAGES: Record<
  EventFamily,
  { id: string; defaultMessage: string }
> = {
  tool: {
    id: 'component.sessionTrace.timeline.family.tool',
    defaultMessage: '工具',
  },
  policy: {
    id: 'component.sessionTrace.timeline.family.policy',
    defaultMessage: '策略',
  },
  prompt: {
    id: 'component.sessionTrace.timeline.family.prompt',
    defaultMessage: '提示',
  },
  lifecycle: {
    id: 'component.sessionTrace.timeline.family.lifecycle',
    defaultMessage: '生命周期',
  },
  other: {
    id: 'component.sessionTrace.timeline.family.other',
    defaultMessage: '其他',
  },
};

function familyLabel(family: EventFamily): string {
  return getIntl().formatMessage(FAMILY_MESSAGES[family]);
}

function eventFamily(event: TraceEvent): EventFamily {
  const name = event.native_event_name;
  if (name === 'AxivowPolicyDecision') return 'policy';
  if (/prompt/i.test(name)) return 'prompt';
  if (
    /^(session|turn|stop|start|resume|end)/i.test(name) ||
    /session(Start|End)|Turn(Start|End)/i.test(name)
  ) {
    return 'lifecycle';
  }
  if (/tool|command|file|read|edit|bash/i.test(name)) return 'tool';
  return 'other';
}

function firstField(
  fields: Record<string, unknown>,
  keys: string[],
): string | undefined {
  for (const key of keys) {
    const value = fields[key];
    if (typeof value === 'string' && value.trim()) return value.trim();
    if (typeof value === 'number') return String(value);
  }
  return undefined;
}

function truncate(value: string, limit = 90) {
  return value.length > limit ? `${value.slice(0, limit)}…` : value;
}

function eventSummary(event: TraceEvent): string {
  const fields = event.normalized_fields ?? {};
  if (event.native_event_name === 'AxivowPolicyDecision') {
    const action = firstField(fields, ['action', 'decision']);
    const rule = firstField(fields, ['rule_id', 'rule']);
    const execution = firstField(fields, ['execution_status']);
    return (
      [action, rule, execution].filter(Boolean).join(' · ') ||
      getIntl().formatMessage({
        id: 'component.sessionTrace.timeline.policyDecision',
        defaultMessage: '策略决定',
      })
    );
  }

  const tool = firstField(fields, ['tool_name', 'tool', 'command']);
  if (tool) return truncate(tool);
  const prompt = firstField(fields, ['prompt', 'user_prompt']);
  if (prompt) return truncate(prompt);
  const message = firstField(fields, [
    'reason',
    'status',
    'message',
    'summary',
  ]);
  return message ? truncate(message) : '—';
}

function formatTime(value: string) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return { date: value, clock: '' };
  return {
    date: date.toLocaleDateString(getLocale(), {
      month: '2-digit',
      day: '2-digit',
    }),
    clock: date.toLocaleTimeString(getLocale(), {
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    }),
  };
}

function groupByTime(events: TraceEvent[]): EventGroup[] {
  const groups: EventGroup[] = [];
  for (const event of events) {
    const last = groups[groups.length - 1];
    if (last?.time === event.observed_at) {
      last.events.push(event);
    } else {
      groups.push({ time: event.observed_at, events: [event] });
    }
  }
  return groups;
}

/**
 * 时间线按观察时间分组，事件类型用颜色和短摘要区分；原始字段默认折叠。
 * 这里只展示已收到的事件，未收到不等于没有发生。
 */
export default function TimelineView({ trace }: Props) {
  const intl = useIntl();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);

  useEffect(() => {
    setPage(1);
  }, [trace.session.id]);

  const pageCount = Math.max(1, Math.ceil(trace.events.length / pageSize));
  const events = useMemo(
    () => trace.events.slice((page - 1) * pageSize, page * pageSize),
    [trace.events, page, pageSize],
  );
  const groups = useMemo(() => groupByTime(events), [events]);

  if (!trace.events.length) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'component.sessionTrace.timeline.empty',
          defaultMessage: '尚未收到该会话的运行时事件；空列表不代表安全通过。',
        })}
      </Typography.Text>
    );
  }

  return (
    <Flex vertical gap={12} className="trace-timeline">
      <Flex
        align="center"
        className="trace-timeline__toolbar"
        gap={12}
        justify="space-between"
        wrap
      >
        <Space size={12} wrap>
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'component.sessionTrace.timeline.pageSummary',
                defaultMessage: '共 {count} 条事件 · 第 {page}/{pageCount} 页',
              },
              {
                count: trace.events.length,
                page,
                pageCount,
              },
            )}
          </Typography.Text>
          <Space className="trace-timeline__legend" size={10} wrap>
            {(Object.keys(FAMILY_MESSAGES) as EventFamily[]).map((family) => (
              <span key={family}>
                <i className={`trace-event__mark is-${family}`} />
                {familyLabel(family)}
              </span>
            ))}
          </Space>
        </Space>
        <Pagination
          current={page}
          pageSize={pageSize}
          pageSizeOptions={PAGE_SIZE_OPTIONS}
          showSizeChanger
          showLessItems
          size="small"
          total={trace.events.length}
          onChange={(nextPage, nextSize) => {
            setPageSize(nextSize);
            setPage(nextSize === pageSize ? nextPage : 1);
          }}
        />
      </Flex>

      <div className="trace-timeline__list">
        {groups.map((group) => {
          const time = formatTime(group.time);
          return (
            <div className="trace-timeline__group" key={group.time}>
              <div className="trace-timeline__time">
                <span>{time.date}</span>
                <strong>{time.clock}</strong>
              </div>
              <div className="trace-timeline__items">
                {group.events.map((event) => {
                  const family = eventFamily(event);
                  return (
                    <details className="trace-event" key={event.event_id}>
                      <summary className="trace-event__summary">
                        <i className={`trace-event__mark is-${family}`} />
                        <span className="trace-event__name">
                          {event.native_event_name}
                        </span>
                        <span className="trace-event__text">
                          {eventSummary(event)}
                        </span>
                        <span className="trace-event__meta">
                          {agentProductLabel(event.agent_product)} ·{' '}
                          {surfaceLabel(event.surface)}
                          {event.native_tool_id
                            ? ` · ${event.native_tool_id}`
                            : ''}
                        </span>
                        <span className="trace-event__action">
                          {intl.formatMessage({
                            id: 'component.sessionTrace.timeline.fields',
                            defaultMessage: '字段',
                          })}
                        </span>
                      </summary>
                      <pre className="trace-fields">
                        {JSON.stringify(event.normalized_fields ?? {}, null, 2)}
                      </pre>
                    </details>
                  );
                })}
              </div>
            </div>
          );
        })}
      </div>
    </Flex>
  );
}
