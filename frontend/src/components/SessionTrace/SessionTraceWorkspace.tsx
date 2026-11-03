import {
  Card,
  Collapse,
  Descriptions,
  Empty,
  Flex,
  Pagination,
  Space,
  Table,
  Tabs,
  Tag,
  Timeline,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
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
import { primaryProfile } from './profiles';
import TraceDetailDrawer from './TraceDetailDrawer';
import type { GraphNode } from './types';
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

function eventFields(event: SessionTrace['events'][number]) {
  return event.normalized_fields ?? {};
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

/** 聚焦到节点所属的 Turn，事件/工具细节仍通过下方详情卡展示。 */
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

export default function SessionTraceWorkspace({
  trace,
  capabilities,
  conversation,
  conversationError,
}: Props) {
  const [selected, setSelected] = useState<GraphNode | null>(null);
  const [activeTab, setActiveTab] = useState('conversation');
  const [focusRequest, setFocusRequest] = useState<string | undefined>();
  const [eventPage, setEventPage] = useState(1);
  const profile = primaryProfile(trace);
  const { session } = trace;
  const graphNodes = useMemo(() => buildGraph(trace).nodes, [trace]);
  const graphEventIds = useMemo(() => {
    const ids = new Set<string>();
    for (const node of graphNodes) {
      for (const eventId of nodeEventIds(node)) ids.add(eventId);
    }
    return ids;
  }, [graphNodes]);
  const timelinePageSize = 20;
  const timelinePageCount = Math.max(
    1,
    Math.ceil(trace.events.length / timelinePageSize),
  );
  const timelineEvents = useMemo(
    () =>
      trace.events.slice(
        (eventPage - 1) * timelinePageSize,
        eventPage * timelinePageSize,
      ),
    [trace.events, eventPage],
  );

  useEffect(() => {
    setEventPage(1);
    setActiveTab('conversation');
    setFocusRequest(undefined);
    setSelected(null);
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

  const graphTab = (
    <TraceCanvas
      trace={trace}
      onSelect={setSelected}
      focusRequest={focusRequest}
    />
  );

  const jumpToConversationItem = (item: ConversationItem) => {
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
        return typeof attrPromptId === 'string' && attrPromptId === promptId;
      }) ??
      graphNodes.find((candidate) => candidate.id === item.turn_id);
    if (!node) return false;
    const nodesById = new Map(graphNodes.map((entry) => [entry.id, entry]));
    setSelected(node);
    setFocusRequest(turnAncestorId(node, nodesById));
    setActiveTab('graph');
    return true;
  };

  const conversationTab = (
    <ConversationView
      sessionId={session.id}
      page={conversation}
      error={conversationError}
      graphEventIds={graphEventIds}
      onJumpToGraph={jumpToConversationItem}
      onOpenPolicies={() => setActiveTab('policies')}
    />
  );

  const waterfallTab = (
    <Waterfall
      trace={trace}
      selectedId={selected?.id}
      onSelect={(spanId) =>
        setSelected(graphNodes.find((node) => node.id === spanId) ?? null)
      }
    />
  );

  const timelineTab = trace.events.length ? (
    <Flex vertical gap="middle">
      <Space wrap style={{ justifyContent: 'space-between', width: '100%' }}>
        <Typography.Text type="secondary">
          共 {trace.events.length} 条事件 · 第 {eventPage} / {timelinePageCount}{' '}
          页
        </Typography.Text>
        <Pagination
          size="small"
          current={eventPage}
          pageSize={timelinePageSize}
          total={trace.events.length}
          showSizeChanger={false}
          onChange={setEventPage}
        />
      </Space>
      <Timeline
        items={timelineEvents.map((event) => ({
          key: event.event_id,
          color:
            event.native_event_name === 'AxivowPolicyDecision'
              ? 'gray'
              : 'blue',
          content: (
            <details className="trace-event">
              <summary>
                <Space size={8} wrap>
                  <Typography.Text strong>
                    {event.native_event_name}
                  </Typography.Text>
                  <Tag>{event.agent_product}</Tag>
                  <Typography.Text type="secondary">
                    {event.surface} ·{' '}
                    {new Date(event.observed_at).toLocaleString()}
                  </Typography.Text>
                </Space>
              </summary>
              <pre className="trace-fields">
                {JSON.stringify(eventFields(event), null, 2)}
              </pre>
            </details>
          ),
        }))}
      />
    </Flex>
  ) : (
    <Empty description="尚未收到该会话的运行时事件；空列表不代表安全通过。" />
  );

  const hasNativeToolId = trace.events.some((event) => !!event.native_tool_id);

  const eventsTab = (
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

  const policiesTab = trace.policy_decisions.length ? (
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
  ) : (
    <Empty description="该会话没有策略判定记录。Observe 模式只记录不改变行为。" />
  );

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
            { key: 'conversation', label: '对话', children: conversationTab },
            { key: 'graph', label: '执行图', children: graphTab },
            { key: 'waterfall', label: '瀑布', children: waterfallTab },
            { key: 'timeline', label: '时间线', children: timelineTab },
            { key: 'events', label: '事件', children: eventsTab },
            { key: 'policies', label: '策略', children: policiesTab },
            {
              key: 'coverage',
              label: '覆盖',
              children: (
                <CoveragePanel trace={trace} capabilities={capabilities} />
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
