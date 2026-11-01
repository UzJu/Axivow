import { Empty, Typography, theme } from 'antd';
import { useMemo } from 'react';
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

export default function Waterfall({ trace, selectedId, onSelect }: Props) {
  const { token } = theme.useToken();
  const spans = trace.spans ?? [];

  const model = useMemo(() => {
    if (!spans.length) {
      return { rows: [], start: 0, total: 1 };
    }
    const byId = new Map(spans.map((span) => [span.span_id, span]));
    const starts = spans
      .map((span) => timeValue(span.started_at))
      .filter(Number.isFinite);
    const ends = spans
      .map((span) => timeValue(span.ended_at) || timeValue(span.started_at))
      .filter(Number.isFinite);
    const start = Math.min(...starts);
    const end = Math.max(...ends, start + 1);
    const total = Math.max(end - start, 1);
    const rows = [...spans]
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
  }, [spans]);

  if (!spans.length) {
    return (
      <Empty description="该产品尚未生成执行区间；可在时间线查看原始事件。" />
    );
  }

  const axis = [0, 0.25, 0.5, 0.75, 1];

  return (
    <div className="trace-waterfall">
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
                title={`${span.name} · ${span.status} · ${durationLabel(duration)}`}
              />
            </div>
          </button>
        );
      })}
    </div>
  );
}
