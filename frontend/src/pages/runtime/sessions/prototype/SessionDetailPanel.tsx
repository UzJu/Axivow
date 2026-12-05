import {
  CopyOutlined,
  DesktopOutlined,
  ExclamationCircleOutlined,
} from '@ant-design/icons';
import {
  Button,
  Descriptions,
  Flex,
  Skeleton,
  Space,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { ProductTag } from '@/components/AIInventory';
import type {
  GraphNode,
  SessionTrace,
  TraceEvent,
  TraceSpan,
} from '@/components/SessionTrace/types';
import CoverageView from './CoverageView';
import JudgmentView from './JudgmentView';
import ReplayView from './ReplayView';
import { useWorkbenchStyles } from './styles';
import TraceView from './TraceView';
import type {
  AgentProduct,
  EventSource,
  EvidenceSelection,
  ReplayItem,
  SessionDetail,
  SessionListItem,
  SessionView,
} from './types';
import {
  formatDateTime,
  formatDuration,
  formatRelative,
  SEVERITY_META,
  statusLabel,
  terminalStatusLabel,
} from './utils';

type Props = {
  session: SessionListItem;
  detail?: SessionDetail;
  loading: boolean;
  activeTab: SessionView;
  focusItemId?: string;
  onTabChange: (tab: SessionView) => void;
  onSelectEvidence: (selection: EvidenceSelection) => void;
  onCopyLink: () => void;
  onViewTerminal: () => void;
  onJumpToItem: (itemId: string) => void;
  onOpenCoverage: () => void;
};

function knownNames(trace: SessionTrace): Set<string> {
  const names = new Set<string>();
  for (const profile of trace.trace_profiles ?? []) {
    for (const event of profile.events ?? []) names.add(event.name);
  }
  return names;
}

function toEventSource(event: TraceEvent, names: Set<string>): EventSource {
  return {
    eventId: event.event_id,
    sequence: event.sequence,
    nativeEventName: event.native_event_name,
    product: event.agent_product as AgentProduct,
    surface: event.surface,
    observedAt: event.observed_at,
    recognized: names.has(event.native_event_name),
    payload: event.normalized_fields ?? {},
  };
}

function eventById(
  trace: SessionTrace,
  eventId?: string,
): EventSource | undefined {
  if (!eventId) return undefined;
  const record = trace.events.find((event) => event.event_id === eventId);
  if (!record) return undefined;
  return toEventSource(record, knownNames(trace));
}

function TabLabel({
  label,
  count,
  risk,
}: {
  label: string;
  count?: number;
  risk?: boolean;
}) {
  const { styles } = useWorkbenchStyles();
  return (
    <span className={styles.tabLabel}>
      {label}
      {typeof count === 'number' ? (
        <span
          className={`${styles.tabCount} ${risk ? styles.tabCountRisk : ''}`}
        >
          {count}
        </span>
      ) : null}
    </span>
  );
}

/** 右侧会话详情：固定标题与标签页，内容独立滚动。 */
export default function SessionDetailPanel({
  session,
  detail,
  loading,
  activeTab,
  focusItemId,
  onTabChange,
  onSelectEvidence,
  onCopyLink,
  onViewTerminal,
  onJumpToItem,
  onOpenCoverage,
}: Props) {
  const { styles } = useWorkbenchStyles();
  const data = detail?.session ?? session;
  const trace = detail?.trace;

  const replaySelection = (item: ReplayItem, turnIndex: number) => {
    onSelectEvidence({ type: 'item', item, turnIndex, event: item.event });
  };

  const openNode = (node: GraphNode) => {
    if (!trace) return;
    onSelectEvidence({
      type: 'node',
      node,
      event: eventById(
        trace,
        node.data.attributes?.event_id as string | undefined,
      ),
    });
  };

  const openSpan = (span: TraceSpan) => {
    if (!trace) return;
    onSelectEvidence({
      type: 'span',
      span,
      event: eventById(trace, span.attributes?.event_id as string | undefined),
    });
  };

  const openEvent = (event: TraceEvent) => {
    if (!trace) return;
    onSelectEvidence({
      type: 'event',
      event: toEventSource(event, knownNames(trace)),
    });
  };

  const tabs = [
    {
      key: 'replay',
      label: (
        <TabLabel
          label="会话回放"
          count={detail?.turns.reduce(
            (sum, turn) => sum + turn.items.length,
            0,
          )}
        />
      ),
      children:
        detail && !loading ? (
          <ReplayView
            detail={detail}
            focusItemId={focusItemId}
            onOpenItem={replaySelection}
            onJumpToItem={onJumpToItem}
            onOpenCoverage={onOpenCoverage}
          />
        ) : null,
    },
    {
      key: 'trace',
      label: <TabLabel label="执行链路" count={detail?.trace.spans.length} />,
      children:
        detail && !loading ? (
          <TraceView
            detail={detail}
            onOpenNode={openNode}
            onOpenSpan={openSpan}
            onOpenEvent={openEvent}
          />
        ) : null,
    },
    {
      key: 'judgment',
      label: (
        <TabLabel
          label="安全研判"
          count={detail?.judgments.length}
          risk={(detail?.judgments.length ?? 0) > 0}
        />
      ),
      children:
        detail && !loading ? (
          <JudgmentView
            detail={detail}
            onOpenJudgment={(judgment) =>
              onSelectEvidence({ type: 'judgment', judgment })
            }
            onJumpToItem={onJumpToItem}
          />
        ) : null,
    },
    {
      key: 'coverage',
      label: (
        <TabLabel
          label="采集详情"
          count={
            detail?.coverage.filter((row) => row.state !== 'reported').length
          }
          risk={
            (detail?.coverage.filter((row) => row.state !== 'reported')
              .length ?? 0) > 0
          }
        />
      ),
      children: detail && !loading ? <CoverageView detail={detail} /> : null,
    },
  ];

  return (
    <>
      <div className={styles.detailHeader}>
        <div className={styles.headerTop}>
          <div className={styles.headerMain}>
            <Typography.Title level={4} className={styles.title}>
              {data.title}
            </Typography.Title>
            <div className={styles.headerTags}>
              <ProductTag product={data.product} />
              <Tag color={data.status === 'active' ? 'orange' : 'default'}>
                {statusLabel(data.status)}
              </Tag>
              {data.highestRisk ? (
                <Tag color={SEVERITY_META[data.highestRisk].color}>
                  最高 {SEVERITY_META[data.highestRisk].label}
                </Tag>
              ) : null}
              {data.blockedCount > 0 ? (
                <Tag color="red">{data.blockedCount} 次阻断</Tag>
              ) : null}
              {data.anomalyCount > 0 ? (
                <Tag color="orange" icon={<ExclamationCircleOutlined />}>
                  采集异常
                </Tag>
              ) : null}
              {data.terminalStatus === 'offline' ? (
                <Tag color="orange">终端离线</Tag>
              ) : null}
            </div>
            <div className={styles.headerMeta}>
              <span
                className={`${styles.dot} ${
                  data.terminalStatus === 'online'
                    ? styles.dotEnded
                    : styles.dotWarn
                }`}
              />
              <span>{data.terminalName}</span>
              <span>·</span>
              <span>终端{terminalStatusLabel(data.terminalStatus)}</span>
              <span className={styles.metaSep}>|</span>
              <span>用户 {data.osUser}</span>
              <span className={styles.metaSep}>|</span>
              <span>
                {formatDateTime(data.startedAt)} 开始 ·{' '}
                {formatDuration(
                  data.startedAt,
                  data.endedAt ?? data.lastEventAt,
                )}
              </span>
            </div>
          </div>
          <Space size={8} className={styles.headerActions} wrap>
            <Button size="small" icon={<CopyOutlined />} onClick={onCopyLink}>
              复制链接
            </Button>
            <Button
              size="small"
              icon={<DesktopOutlined />}
              onClick={onViewTerminal}
            >
              查看终端
            </Button>
          </Space>
        </div>

        <Descriptions
          size="small"
          column={{ xs: 1, md: 2, xl: 3 }}
          style={{ marginTop: 10 }}
          items={[
            {
              key: 'id',
              label: '会话 ID',
              children: <span className={styles.mono}>{data.id}</span>,
            },
            {
              key: 'last',
              label: '最后上报',
              children: (
                <span title={formatDateTime(data.lastEventAt)}>
                  {formatRelative(data.lastEventAt)}
                </span>
              ),
            },
            {
              key: 'source',
              label: '来源',
              children: `${data.product} · ${data.productVersion}`,
            },
            {
              key: 'risk',
              label: '风险 / 阻断',
              children: `${data.riskCount} / ${data.blockedCount}`,
            },
            {
              key: 'events',
              label: '原始事件',
              children: `${data.rawEventCount} 条 · ${data.unrecognizedCount} 未识别`,
            },
            {
              key: 'summary',
              label: '会话摘要',
              children: data.summary,
              span: { xs: 2, md: 3, xl: 3 },
            },
          ]}
        />
      </div>

      {loading ? <div className={styles.progressLine} /> : null}

      <div className={styles.tabsFill}>
        <Tabs
          activeKey={activeTab}
          onChange={(key) => onTabChange(key as SessionView)}
          size="small"
          items={tabs}
        />
      </div>

      {loading ? (
        <div style={{ padding: '0 18px 16px' }}>
          <Flex vertical gap={10}>
            <Skeleton active title paragraph={{ rows: 2 }} />
            <Skeleton active title={false} paragraph={{ rows: 4 }} />
          </Flex>
        </div>
      ) : null}
    </>
  );
}
