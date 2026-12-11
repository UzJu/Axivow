import {
  ApartmentOutlined,
  BellOutlined,
  MessageOutlined,
  QuestionCircleOutlined,
  RobotOutlined,
  SafetyCertificateOutlined,
  ToolOutlined,
} from '@ant-design/icons';
import { getIntl, getLocale, useIntl } from '@umijs/max';
import {
  Handle,
  type Node,
  type NodeProps,
  type NodeTypes,
  Position,
} from '@xyflow/react';
import { Typography, theme } from 'antd';
import {
  pairingConfidenceLabel,
  traceKindLabel,
  traceStatusLabel,
} from '../labels';
import { traceKindColor, traceStatusColor } from '../tokens';
import type { GraphNodeData, TraceNodeKind, TurnPromptState } from '../types';

type TraceFlowNode = Node<GraphNodeData, TraceNodeKind>;

function kindIcon(kind: TraceNodeKind) {
  switch (kind) {
    case 'session':
      return <ApartmentOutlined />;
    case 'turn':
      return <MessageOutlined />;
    case 'tool':
      return <ToolOutlined />;
    case 'subagent':
      return <RobotOutlined />;
    case 'policy':
      return <SafetyCertificateOutlined />;
    case 'event':
      return <BellOutlined />;
    default:
      return <QuestionCircleOutlined />;
  }
}

function durationLabel(ms?: number) {
  if (ms == null || Number.isNaN(ms)) return null;
  return ms < 1000 ? `${Math.round(ms)}ms` : `${(ms / 1000).toFixed(1)}s`;
}

function clockLabel(value?: string) {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleTimeString(getLocale(), { hour12: false });
}

function turnPromptStatusLabel(state?: TurnPromptState): string | undefined {
  const intl = getIntl();
  switch (state) {
    case 'not_observed':
      return intl.formatMessage({
        id: 'component.sessionTrace.nodes.promptNotObserved',
        defaultMessage: '—',
      });
    case 'permission_denied':
      return intl.formatMessage({
        id: 'component.sessionTrace.nodes.promptPermissionDenied',
        defaultMessage: '无权限查看',
      });
    case 'not_loaded':
      return intl.formatMessage({
        id: 'component.sessionTrace.nodes.promptNotLoaded',
        defaultMessage: '未加载用户输入',
      });
    default:
      return undefined;
  }
}

function TraceNodeCard({ data, selected }: NodeProps<TraceFlowNode>) {
  const intl = useIntl();
  const { token } = theme.useToken();
  const kindColor = traceKindColor(data.kind, token);
  const statusColor = traceStatusColor(data.status, token);
  const duration = durationLabel(data.durationMs);
  const status = data.status ?? 'observed';
  const childCount =
    typeof data.attributes?.child_count === 'number'
      ? data.attributes.child_count
      : 0;
  const pointCount =
    typeof data.attributes?.point_count === 'number'
      ? data.attributes.point_count
      : 0;
  const turnPromptStatus =
    data.kind === 'turn' ? turnPromptStatusLabel(data.promptState) : undefined;

  return (
    <div
      className={`trace-node${selected ? ' is-selected' : ''}${
        data.isAggregate ? ' is-aggregate' : ''
      }`}
      style={{ borderLeftColor: kindColor }}
    >
      <Handle type="target" position={Position.Top} isConnectable={false} />
      <div className="trace-node__head">
        <span className="trace-node__icon" style={{ color: kindColor }}>
          {kindIcon(data.kind)}
        </span>
        <Typography.Text ellipsis className="trace-node__title">
          {data.label}
        </Typography.Text>
      </div>
      <div className="trace-node__meta">
        <span className="trace-node__event" title={data.nativeEventName}>
          {clockLabel(data.startedAt) ||
            data.nativeEventName ||
            traceKindLabel(data.kind)}
        </span>
        {duration ? (
          <span className="trace-node__duration">{duration}</span>
        ) : null}
      </div>
      <div className="trace-node__footer">
        <span className="trace-node__status" style={{ color: statusColor }}>
          {traceStatusLabel(status)}
        </span>
        {data.pairingConfidence !== 'none' ? (
          <span className="trace-node__pairing">
            {pairingConfidenceLabel(data.pairingConfidence)}
          </span>
        ) : null}
        {data.isAggregate && data.members?.length ? (
          <span className="trace-node__pairing">×{data.members.length}</span>
        ) : null}
        {turnPromptStatus ? (
          <span className="trace-node__pairing">{turnPromptStatus}</span>
        ) : null}
        {childCount > 0 ? (
          <span className="trace-node__pairing">
            {intl.formatMessage(
              {
                id: 'component.sessionTrace.nodes.spanCount',
                defaultMessage: '{count} 个区间',
              },
              { count: childCount },
            )}
          </span>
        ) : null}
        {pointCount > 0 ? (
          <span className="trace-node__pairing">
            {intl.formatMessage(
              {
                id: 'component.sessionTrace.nodes.eventCount',
                defaultMessage: '{count} 条事件',
              },
              { count: pointCount },
            )}
          </span>
        ) : null}
      </div>
      <Handle type="source" position={Position.Bottom} isConnectable={false} />
    </div>
  );
}

export const traceNodeTypes = {
  session: TraceNodeCard,
  turn: TraceNodeCard,
  tool: TraceNodeCard,
  subagent: TraceNodeCard,
  policy: TraceNodeCard,
  event: TraceNodeCard,
  unknown: TraceNodeCard,
} satisfies NodeTypes;
