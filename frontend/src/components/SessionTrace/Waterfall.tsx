import { useIntl } from '@umijs/max';
import { Empty, Select, Space, Typography, theme } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { traceStatusLabel } from './labels';
import { traceKindColor, traceStatusColor } from './tokens';
import type { SessionTrace, TraceSpan } from './types';

type Props = {
  trace: SessionTrace;
  selectedId?: string;
  onSelect: (spanId: string) => void;
};

function timeValue(value?: string) {
  if (!value) return Number.NaN;
  return new Date(value).getTime();
}

function durationLabel(ms: number) {
  if (!Number.isFinite(ms) || ms < 0) return '—';
  return ms < 1000 ? `${Math.round(ms)}ms` : `${(ms / 1000).toFixed(1)}s`;
}

function spanDepth(span: TraceSpan, byId: Map<string, TraceSpan>) {
  let depth = 0;
  let current = span;
  const seen = new Set<string>();
  while (current.parent_span_id && !seen.has(current.parent_span_id)) {
    seen.add(current.parent_span_id);
    const parent = byId.get(current.parent_span_id);
    if (!parent) break;
    depth += 1;
    current = parent;
  }
  return depth;
}

function descendantsOf(spans: TraceSpan[], rootId: string): Set<string> {
  const children = new Map<string, TraceSpan[]>();
  for (const span of spans) {
    if (!span.parent_span_id) continue;
    const list = children.get(span.parent_span_id);
    if (list) list.push(span);
    else children.set(span.parent_span_id, [span]);
  }
  const keep = new Set<string>([rootId]);
  const stack = [rootId];
  while (stack.length) {
    const id = stack.pop() as string;
    for (const child of children.get(id) ?? []) {
      if (keep.has(child.span_id)) continue;
      keep.add(child.span_id);
      stack.push(child.span_id);
    }
  }
  return keep;
}

export default function Waterfall({ trace, selectedId, onSelect }: Props) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const spans = trace.spans ?? [];
  const [focus, setFocus] = useState('');

  useEffect(() => {
    setFocus('');
  }, [trace.session?.id]);

  const turns = useMemo(() => {
    const ordered = [...spans].sort(
      (left, right) =>
        timeValue(left.started_at) - timeValue(right.started_at) ||
        left.span_id.localeCompare(right.span_id),
    );
    return ordered
      .filter((span) => span.kind === 'turn')
      .map((span, index) => ({
        id: span.span_id,
        label: `Turn ${index + 1}`,
        count: descendantsOf(spans, span.span_id).size,
      }));
  }, [spans]);

  // A 300-span session is unreadable as one list. Open on the largest turn;
  // the selector still exposes every turn and the full session.
  const defaultFocus = useMemo(() => {
    if (spans.length <= 80) return 'all';
    const largest = turns.reduce(
      (best, turn) => (turn.count > (best?.count ?? 0) ? turn : best),
      turns[0],
    );
    return largest?.id ?? 'all';
  }, [spans.length, turns]);

  const effectiveFocus = focus || defaultFocus;
  const visibleSpans = useMemo(() => {
    if (effectiveFocus === 'all') return spans;
    const keep = descendantsOf(spans, effectiveFocus);
    return spans.filter((span) => keep.has(span.span_id));
  }, [spans, effectiveFocus]);

  const model = useMemo(() => {
    if (!visibleSpans.length) {
      return { rows: [], start: 0, total: 1 };
    }
    const byId = new Map(visibleSpans.map((span) => [span.span_id, span]));
    const starts = visibleSpans
      .map((span) => timeValue(span.started_at))
      .filter(Number.isFinite);
    const ends = visibleSpans
      .map((span) => timeValue(span.ended_at) || timeValue(span.started_at))
      .filter(Number.isFinite);
    const start = Math.min(...starts);
    const end = Math.max(...ends, start + 1);
    const total = Math.max(end - start, 1);
    const rows = [...visibleSpans]
      .sort((a, b) => {
        const byStart = timeValue(a.started_at) - timeValue(b.started_at);
        return byStart !== 0 ? byStart : a.span_id.localeCompare(b.span_id);
      })
      .map((span) => {
        const spanStart = timeValue(span.started_at);
        const spanEnd = timeValue(span.ended_at) || spanStart;
        return {
          span,
          depth: spanDepth(span, byId),
          left: ((spanStart - start) / total) * 100,
          width: Math.max(((spanEnd - spanStart) / total) * 100, 0.4),
          duration: spanEnd - spanStart,
        };
      });
    return { rows, start, total };
  }, [visibleSpans]);

  if (!spans.length) {
    return (
      <Empty
        description={intl.formatMessage({
          id: 'component.sessionTrace.waterfall.empty',
          defaultMessage: '该产品尚未生成执行区间；可在时间线查看原始事件。',
        })}
      />
    );
  }

  const axis = [0, 0.25, 0.5, 0.75, 1];
  const focused = effectiveFocus !== 'all';

  return (
    <div className="trace-waterfall">
      <div className="trace-waterfall__toolbar">
        <Space size="middle" wrap>
          <Select
            size="small"
            aria-label={intl.formatMessage({
              id: 'component.sessionTrace.waterfall.range',
              defaultMessage: '瀑布图区间',
            })}
            value={effectiveFocus}
            onChange={setFocus}
            style={{ minWidth: 240 }}
            options={[
              {
                value: 'all',
                label: intl.formatMessage(
                  {
                    id: 'component.sessionTrace.waterfall.allRanges',
                    defaultMessage: '全部区间 · {count}',
                  },
                  { count: spans.length },
                ),
              },
              ...turns.map((turn) => ({
                value: turn.id,
                label: intl.formatMessage(
                  {
                    id: 'component.sessionTrace.waterfall.turnRange',
                    defaultMessage: '{label} · {count} 个区间',
                  },
                  { label: turn.label, count: turn.count },
                ),
              })),
            ]}
          />
          <Typography.Text type="secondary">
            {intl.formatMessage(
              {
                id: 'component.sessionTrace.waterfall.visibleRanges',
                defaultMessage: '当前 {visible} / {total} 个区间',
              },
              { visible: visibleSpans.length, total: spans.length },
            )}
            {focused
              ? intl.formatMessage({
                  id: 'component.sessionTrace.waterfall.focusedByTurn',
                  defaultMessage: ' · 已按 Turn 聚焦',
                })
              : ''}
          </Typography.Text>
        </Space>
      </div>
      {!visibleSpans.length ? (
        <Empty
          description={intl.formatMessage({
            id: 'component.sessionTrace.waterfall.emptyTurn',
            defaultMessage: '该 Turn 没有可展示的区间',
          })}
        />
      ) : (
        <div className="trace-waterfall__rows">
          <div className="trace-waterfall__axis">
            <div className="trace-waterfall__axis-label" />
            <div className="trace-waterfall__axis-track">
              {axis.map((ratio) => (
                <span
                  key={ratio}
                  className="trace-waterfall__tick"
                  style={{ left: `${ratio * 100}%` }}
                >
                  {durationLabel(model.total * ratio)}
                </span>
              ))}
            </div>
          </div>
          {model.rows.map(({ span, depth, left, width, duration }) => {
            const kindColor = traceKindColor(span.kind, token);
            const statusColor = traceStatusColor(span.status, token);
            return (
              <button
                type="button"
                key={span.span_id}
                className={`trace-waterfall__row${
                  selectedId === span.span_id ? ' is-selected' : ''
                }`}
                onClick={() => onSelect(span.span_id)}
              >
                <div
                  className="trace-waterfall__label"
                  style={{ paddingLeft: 8 + depth * 12 }}
                  title={span.name}
                >
                  <span
                    className="trace-waterfall__dot"
                    style={{ background: kindColor }}
                  />
                  <Typography.Text ellipsis style={{ fontSize: 12 }}>
                    {span.name}
                  </Typography.Text>
                  <span className="trace-waterfall__duration">
                    {durationLabel(duration)}
                  </span>
                </div>
                <div className="trace-waterfall__track">
                  <div
                    className="trace-waterfall__bar"
                    style={{
                      left: `${left}%`,
                      width: `${width}%`,
                      background: kindColor,
                      borderColor: statusColor,
                      borderStyle: span.incomplete ? 'dashed' : 'solid',
                    }}
                    title={`${span.name} · ${traceStatusLabel(span.status)} · ${durationLabel(duration)}`}
                  />
                </div>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
