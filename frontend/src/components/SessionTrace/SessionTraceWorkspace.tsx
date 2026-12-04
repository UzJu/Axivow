import {
  Alert,
  Card,
  Collapse,
  Descriptions,
  Empty,
  Flex,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import type {
  Capability,
  ConversationItem,
  ConversationPage,
  RuntimeEndpoint,
  SessionTrace,
} from '@/services/axivow/runtime';
import ConversationView from './Conversation';
import CoveragePanel from './CoveragePanel';
import { buildGraph } from './graph/buildGraph';
import TraceCanvas from './graph/TraceCanvas';
import { primaryProfile, selectProfiles } from './profiles';
import TimelineView from './TimelineView';
import TraceDetailDrawer from './TraceDetailDrawer';
import type { BuildGraphResult, GraphNode } from './types';
import Waterfall from './Waterfall';

type Props = {
  trace: SessionTrace;
  endpoint?: RuntimeEndpoint;
  capabilities?: Capability[];
  conversation?: ConversationPage | null;
  conversationError?: string | null;
};

function findCapability(capabilities: Capability[] | undefined, name: string) {
  return capabilities?.find((cap) => cap.capability === name);
}

/** "dev" only identifies a local build, not the installed product release. */
function displayVersion(value?: string) {
  const version = value?.trim();
  if (!version || version === 'dev' || version === 'unknown') return '';
  return version;
}

function nodeEventIds(node: GraphNode): string[] {
  const ids = new Set<string>();
  const attrEventId = node.data.attributes?.event_id;
  if (typeof attrEventId === 'string') ids.add(attrEventId);
  if (node.id.startsWith('evt:')) ids.add(node.id.slice('evt:'.length));
  for (const member of node.data.members ?? []) ids.add(member);
  return [...ids];
}

/** 聚焦到节点所属的 Turn，事件/工具细节仍通过详情卡展示。 */
function turnAncestorId(
  node: GraphNode,
  byId: Map<string, GraphNode>,
): string {
  let current = node;
  const visited = new Set<string>();
  while (current.parentId && !visited.has(current.parentId)) {
    visited.add(current.parentId);
    const parent = byId.get(current.parentId);
    if (!parent) break;
    if (parent.type === 'turn') return parent.id;
    current = parent;
  }
  return node.id;
}

type ConversationViewProps = {
  sessionId: string;
  conversation?: ConversationPage | null;
  conversationError?: string | null;
  graphEventIds: Set<string>;
  onJumpToGraph: (item: ConversationItem) => void;
  onOpenPolicies: () => void;
};

/** 对话视图：语义与未采集占位由 ConversationView 负责，这里只做接线。 */
export function SessionConversationView({
  sessionId,
  conversation,
  conversationError,
  graphEventIds,
  onJumpToGraph,
  onOpenPolicies,
}: ConversationViewProps) {
  return (
    <ConversationView
      sessionId={sessionId}
      page={conversation}
      error={conversationError}
      graphEventIds={graphEventIds}
      onJumpToGraph={onJumpToGraph}
      onOpenPolicies={onOpenPolicies}
    />
  );
}

export function SessionGraphView({
  trace,
  onSelect,
  focusRequest,
}: {
  trace: SessionTrace;
  onSelect: (node: GraphNode | null) => void;
  focusRequest?: string;
}) {
  const profiles = selectProfiles(trace);
  if (!profiles.length) {
    return (
      <Alert
        type="warning"
        showIcon
        title="该产品尚未接入执行链路画像"
        description="Axivow 不会为无 Profile 的产品生成执行图。请在「时间线 / 事件」页查看原始事件；没有执行图不代表没有活动。"
      />
    );
  }
  return (
    <TraceCanvas trace={trace} onSelect={onSelect} focusRequest={focusRequest} />
  );
}

export function SessionWaterfallView({
  trace,
  selectedId,
  onSelect,
}: {
  trace: SessionTrace;
  selectedId?: string;
  onSelect: (spanId: string) => void;
}) {
  return <Waterfall trace={trace} selectedId={selectedId} onSelect={onSelect} />;
}

export function SessionTimelineView({ trace }: { trace: SessionTrace }) {
  return <TimelineView trace={trace} />;
}

export function SessionEventsView({ trace }: { trace: SessionTrace }) {
  const hasNativeToolId = trace.events.some((event) => !!event.native_tool_id);
  return (
    <Table
      size="small"
      rowKey="event_id"
      dataSource={trace.events}
      pagination={{ pageSize: 20, hideOnSinglePage: true }}
      tableLayout="fixed"
      scroll={{ y: 480 }}
      columns={[
        { title: '事件', dataIndex: 'native_event_name', width: 170 },
        { title: '产品', dataIndex: 'agent_product', width: 110 },
        { title: '表面', dataIndex: 'surface', width: 80 },
        {
          title: '时间',
          dataIndex: 'observed_at',
          width: 160,
          render: (value: string) => new Date(value).toLocaleString(),
        },
        ...(hasNativeToolId
          ? [
              {
                title: '原生工具 ID',
                dataIndex: 'native_tool_id',
                width: 140,
                render: (value?: string) => value || '—',
              },
            ]
          : []),
        {
          title: '结构化字段',
          dataIndex: 'normalized_fields',
          ellipsis: true,
          render: (value?: Record<string, unknown>) => {
            const text = value ? JSON.stringify(value) : '—';
            return <span title={text}>{text}</span>;
          },
        },
      ]}
    />
  );
}

export function SessionPolicyView({ trace }: { trace: SessionTrace }) {
  if (!trace.policy_decisions.length) {
    return (
      <Empty description="该会话没有策略判定记录。Observe 模式只记录不改变行为。" />
    );
  }
  return (
    <Table
      size="small"
      rowKey={(row) =>
        `${row.event_id}-${row.rule_id ?? ''}-${row.observed_at}`
      }
      dataSource={trace.policy_decisions}
      pagination={false}
      tableLayout="fixed"
      columns={[
        {
          title: '动作',
          dataIndex: 'action',
          width: 100,
          render: (value: string) => <Tag>{value}</Tag>,
        },
        { title: '规则', dataIndex: 'rule_id', width: 160 },
        { title: '控制点', dataIndex: 'control_point', width: 150 },
        { title: '执行状态', dataIndex: 'execution_status', width: 110 },
        { title: '原因', dataIndex: 'reason', ellipsis: true },
        {
          title: '时间',
          dataIndex: 'observed_at',
          width: 180,
          render: (value: string) => new Date(value).toLocaleString(),
        },
      ]}
    />
  );
}

export function SessionCoverageView({
  trace,
  capabilities,
}: {
  trace: SessionTrace;
  capabilities?: Capability[];
}) {
  return <CoveragePanel trace={trace} capabilities={capabilities} />;
}

/**
 * 执行图与对话/瀑布共享的节点模型。旧工作区和新工作区都从这里取选中
 * 状态与对话定位逻辑，避免两边对 span 的配对判断产生分歧。
 */
export function useTraceGraph(trace: SessionTrace) {
  const graph: BuildGraphResult = useMemo(() => buildGraph(trace), [trace]);
  const graphNodes = graph.nodes;
  const graphEventIds = useMemo(() => {
    const ids = new Set<string>();
    for (const node of graphNodes) {
      for (const eventId of nodeEventIds(node)) ids.add(eventId);
    }
    return ids;
  }, [graphNodes]);
  const [selected, setSelected] = useState<GraphNode | null>(null);
  const [focusRequest, setFocusRequest] = useState<string | undefined>();

  useEffect(() => {
    setSelected(null);
    setFocusRequest(undefined);
  }, [trace.session.id]);

  // 返回是否找到可定位节点；调用方决定是否切换视图。
  const jumpToConversationItem = useCallback(
    (item: ConversationItem) => {
      const eventIds = new Set(item.event_ids ?? []);
      const promptId =
        typeof item.attrs?.prompt_id === 'string'
          ? item.attrs.prompt_id
          : undefined;
      const node =
        graphNodes.find((candidate) =>
          nodeEventIds(candidate).some(
            (eventId) => eventIds.has(eventId) || eventId === promptId,
          ),
        ) ??
        graphNodes.find((candidate) => {
          const attrPromptId = candidate.data.attributes?.prompt_id;
          return (
            typeof attrPromptId === 'string' && attrPromptId === promptId
          );
        }) ??
        graphNodes.find((candidate) => candidate.id === item.turn_id);
      if (!node) return false;
      const nodesById = new Map(graphNodes.map((entry) => [entry.id, entry]));
      setSelected(node);
      setFocusRequest(turnAncestorId(node, nodesById));
      return true;
    },
    [graphNodes],
  );

  return {
    graph,
    graphNodes,
    graphEventIds,
    selected,
    setSelected,
    focusRequest,
    jumpToConversationItem,
  };
}

export default function SessionTraceWorkspace({
  trace,
  capabilities,
  conversation,
  conversationError,
}: Props) {
  const [activeTab, setActiveTab] = useState('conversation');
  const {
    graphNodes,
    graphEventIds,
    selected,
    setSelected,
    focusRequest,
    jumpToConversationItem,
  } = useTraceGraph(trace);
  const profile = primaryProfile(trace);
  const { session } = trace;

  useEffect(() => {
    setActiveTab('conversation');
  }, [session.id]);

  const trust = findCapability(capabilities, 'hook:trust');
  const install = findCapability(capabilities, 'hook:install');
  const versionCap = capabilities?.find(
    (cap) => cap.agent_product === session.agent_product && cap.product_version,
  );
  const productVersion = displayVersion(
    versionCap?.product_version ??
      (session as { product_version?: string }).product_version,
  );

  const handleJumpToGraph = (item: ConversationItem) => {
    if (jumpToConversationItem(item)) setActiveTab('graph');
  };

  return (
    <Flex vertical gap="middle">
      <Collapse
        ghost
        items={[
          {
            key: 'metadata',
            label: (
              <Space>
                <Typography.Text strong>会话信息</Typography.Text>
                <ProductTag product={session.agent_product} />
                <Tag
                  color={
                    session.status === 'active' || session.status === 'resumed'
                      ? 'processing'
                      : 'default'
                  }
                >
                  {session.status === 'active'
                    ? '进行中 · 未观测到结束'
                    : session.status === 'resumed'
                      ? '已恢复 · 未观测到结束'
                      : session.status === 'ended'
                        ? '已结束'
                        : session.status}
                </Tag>
                {profile && !profile.verified ? (
                  <Tag color="gold">未实机验证</Tag>
                ) : null}
                <Typography.Text type="secondary">
                  {trace.events.length} 条原始事件
                </Typography.Text>
              </Space>
            ),
            children: (
              <>
                <Descriptions
                  size="small"
                  column={{ xs: 1, md: 2, xl: 3 }}
                  items={[
                    {
                      key: 'product',
                      label: 'Agent',
                      children: <ProductTag product={session.agent_product} />,
                    },
                    {
                      key: 'version',
                      label: '版本',
                      children: productVersion || '未上报',
                    },
                    {
                      key: 'surface',
                      label: '运行入口',
                      children:
                        versionCap?.surface ??
                        (session as { surface?: string }).surface ??
                        '—',
                    },
                    {
                      key: 'user',
                      label: 'OS 用户',
                      children: session.os_user_id,
                    },
                    {
                      key: 'cwd',
                      label: '工作区',
                      children: session.cwd || '—',
                    },
                    {
                      key: 'status',
                      label: '状态',
                      children: <Tag>{session.status}</Tag>,
                    },
                    {
                      key: 'started',
                      label: '开始',
                      children: new Date(session.started_at).toLocaleString(),
                    },
                    {
                      key: 'last',
                      label: '最近活动',
                      children: session.last_event_at
                        ? new Date(session.last_event_at).toLocaleString()
                        : '—',
                    },
                    {
                      key: 'profile',
                      label: 'Profile',
                      children: profile
                        ? `${profile.profile_id} · ${profile.fidelity}`
                        : '未声明',
                    },
                    {
                      key: 'trust',
                      label: 'Hook 信任',
                      children: trust ? (
                        <Space size={4}>
                          <Tag
                            color={
                              trust.state === 'supported' ? 'green' : 'orange'
                            }
                          >
                            {trust.state}
                          </Tag>
                          {trust.reason ? (
                            <Typography.Text type="secondary">
                              {trust.reason}
                            </Typography.Text>
                          ) : null}
                        </Space>
                      ) : (
                        '未上报'
                      ),
                    },
                    {
                      key: 'install',
                      label: 'Hook 安装',
                      children: install ? install.state : '未上报',
                    },
                    {
                      key: 'runs',
                      label: 'Run 数',
                      children: trace.runs?.length ?? 0,
                    },
                  ]}
                />
              </>
            ),
          },
        ]}
      />

      <Card styles={{ body: { padding: '4px 20px 20px' } }}>
        <Tabs
          activeKey={activeTab}
          onChange={setActiveTab}
          items={[
            {
              key: 'conversation',
              label: '对话',
              children: (
                <SessionConversationView
                  sessionId={session.id}
                  conversation={conversation}
                  conversationError={conversationError}
                  graphEventIds={graphEventIds}
                  onJumpToGraph={handleJumpToGraph}
                  onOpenPolicies={() => setActiveTab('policies')}
                />
              ),
            },
            {
              key: 'graph',
              label: '执行图',
              children: (
                <SessionGraphView
                  trace={trace}
                  onSelect={setSelected}
                  focusRequest={focusRequest}
                />
              ),
            },
            {
              key: 'waterfall',
              label: '瀑布',
              children: (
                <SessionWaterfallView
                  trace={trace}
                  selectedId={selected?.id}
                  onSelect={(spanId) =>
                    setSelected(
                      graphNodes.find((node) => node.id === spanId) ?? null,
                    )
                  }
                />
              ),
            },
            {
              key: 'timeline',
              label: '时间线',
              children: <SessionTimelineView trace={trace} />,
            },
            {
              key: 'events',
              label: '事件',
              children: <SessionEventsView trace={trace} />,
            },
            {
              key: 'policies',
              label: '策略',
              children: <SessionPolicyView trace={trace} />,
            },
            {
              key: 'coverage',
              label: '覆盖',
              children: (
                <SessionCoverageView
                  trace={trace}
                  capabilities={capabilities}
                />
              ),
            },
          ]}
        />
      </Card>

      <TraceDetailDrawer
        node={selected}
        sessionId={session.id}
        onClose={() => setSelected(null)}
        inline
      />
    </Flex>
  );
}
