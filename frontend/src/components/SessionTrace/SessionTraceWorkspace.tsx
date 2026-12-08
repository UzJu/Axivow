import { getLocale, useIntl } from '@umijs/max';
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
function turnAncestorId(node: GraphNode, byId: Map<string, GraphNode>): string {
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
  const intl = useIntl();
  if (!profiles.length) {
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'component.sessionTrace.workspace.noProfileTitle',
          defaultMessage: '该产品尚未接入执行链路画像',
        })}
        description={intl.formatMessage({
          id: 'component.sessionTrace.workspace.noProfileDescription',
          defaultMessage:
            'Axivow 不会为无 Profile 的产品生成执行图。请在「时间线 / 事件」页查看原始事件；没有执行图不代表没有活动。',
        })}
      />
    );
  }
  return (
    <TraceCanvas
      trace={trace}
      onSelect={onSelect}
      focusRequest={focusRequest}
    />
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
  return (
    <Waterfall trace={trace} selectedId={selectedId} onSelect={onSelect} />
  );
}

export function SessionTimelineView({ trace }: { trace: SessionTrace }) {
  return <TimelineView trace={trace} />;
}

export function SessionEventsView({ trace }: { trace: SessionTrace }) {
  const intl = useIntl();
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
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.column.event',
            defaultMessage: '事件',
          }),
          dataIndex: 'native_event_name',
          width: 170,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.column.product',
            defaultMessage: '产品',
          }),
          dataIndex: 'agent_product',
          width: 110,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.column.surface',
            defaultMessage: '表面',
          }),
          dataIndex: 'surface',
          width: 80,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.column.time',
            defaultMessage: '时间',
          }),
          dataIndex: 'observed_at',
          width: 160,
          render: (value: string) =>
            new Date(value).toLocaleString(getLocale()),
        },
        ...(hasNativeToolId
          ? [
              {
                title: intl.formatMessage({
                  id: 'component.sessionTrace.workspace.column.nativeToolId',
                  defaultMessage: '原生工具 ID',
                }),
                dataIndex: 'native_tool_id',
                width: 140,
                render: (value?: string) => value || '—',
              },
            ]
          : []),
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.column.normalizedFields',
            defaultMessage: '结构化字段',
          }),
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
  const intl = useIntl();
  if (!trace.policy_decisions.length) {
    return (
      <Empty
        description={intl.formatMessage({
          id: 'component.sessionTrace.workspace.noPolicyDecisions',
          defaultMessage:
            '该会话没有策略判定记录。观察模式只记录、不改变行为。',
        })}
      />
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
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.policy.action',
            defaultMessage: '动作',
          }),
          dataIndex: 'action',
          width: 100,
          render: (value: string) => <Tag>{value}</Tag>,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.policy.rule',
            defaultMessage: '规则',
          }),
          dataIndex: 'rule_id',
          width: 160,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.policy.controlPoint',
            defaultMessage: '控制点',
          }),
          dataIndex: 'control_point',
          width: 150,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.policy.executionStatus',
            defaultMessage: '执行状态',
          }),
          dataIndex: 'execution_status',
          width: 110,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.policy.reason',
            defaultMessage: '原因',
          }),
          dataIndex: 'reason',
          ellipsis: true,
        },
        {
          title: intl.formatMessage({
            id: 'component.sessionTrace.workspace.column.time',
            defaultMessage: '时间',
          }),
          dataIndex: 'observed_at',
          width: 180,
          render: (value: string) =>
            new Date(value).toLocaleString(getLocale()),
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
          return typeof attrPromptId === 'string' && attrPromptId === promptId;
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
  const intl = useIntl();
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
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'component.sessionTrace.workspace.sessionInfo',
                    defaultMessage: '会话信息',
                  })}
                </Typography.Text>
                <ProductTag product={session.agent_product} />
                <Tag
                  color={
                    session.status === 'active' || session.status === 'resumed'
                      ? 'processing'
                      : 'default'
                  }
                >
                  {session.status === 'active'
                    ? intl.formatMessage({
                        id: 'component.sessionTrace.workspace.status.active',
                        defaultMessage: '进行中 · 未观测到结束',
                      })
                    : session.status === 'resumed'
                      ? intl.formatMessage({
                          id: 'component.sessionTrace.workspace.status.resumed',
                          defaultMessage: '已恢复 · 未观测到结束',
                        })
                      : session.status === 'ended'
                        ? intl.formatMessage({
                            id: 'component.sessionTrace.workspace.status.ended',
                            defaultMessage: '已结束',
                          })
                        : session.status}
                </Tag>
                {profile && !profile.verified ? (
                  <Tag color="gold">
                    {intl.formatMessage({
                      id: 'component.sessionTrace.workspace.notVerified',
                      defaultMessage: '未实机验证',
                    })}
                  </Tag>
                ) : null}
                <Typography.Text type="secondary">
                  {intl.formatMessage(
                    {
                      id: 'component.sessionTrace.workspace.rawEventCount',
                      defaultMessage: '{count} 条原始事件',
                    },
                    { count: trace.events.length },
                  )}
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
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.version',
                        defaultMessage: '版本',
                      }),
                      children:
                        productVersion ||
                        intl.formatMessage({
                          id: 'component.sessionTrace.workspace.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'surface',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.surface',
                        defaultMessage: '运行入口',
                      }),
                      children:
                        versionCap?.surface ??
                        (session as { surface?: string }).surface ??
                        '—',
                    },
                    {
                      key: 'user',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.osUser',
                        defaultMessage: 'OS 用户',
                      }),
                      children: session.os_user_id,
                    },
                    {
                      key: 'cwd',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.workspace',
                        defaultMessage: '工作区',
                      }),
                      children: session.cwd || '—',
                    },
                    {
                      key: 'status',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.status',
                        defaultMessage: '状态',
                      }),
                      children: <Tag>{session.status}</Tag>,
                    },
                    {
                      key: 'started',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.started',
                        defaultMessage: '开始',
                      }),
                      children: new Date(session.started_at).toLocaleString(
                        getLocale(),
                      ),
                    },
                    {
                      key: 'last',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.lastActivity',
                        defaultMessage: '最近活动',
                      }),
                      children: session.last_event_at
                        ? new Date(session.last_event_at).toLocaleString(
                            getLocale(),
                          )
                        : '—',
                    },
                    {
                      key: 'profile',
                      label: 'Profile',
                      children: profile
                        ? `${profile.profile_id} · ${profile.fidelity}`
                        : intl.formatMessage({
                            id: 'component.sessionTrace.workspace.notDeclared',
                            defaultMessage: '未声明',
                          }),
                    },
                    {
                      key: 'trust',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.hookTrust',
                        defaultMessage: 'Hook 信任',
                      }),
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
                        intl.formatMessage({
                          id: 'component.sessionTrace.workspace.notReported',
                          defaultMessage: '未上报',
                        })
                      ),
                    },
                    {
                      key: 'install',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.hookInstall',
                        defaultMessage: 'Hook 安装',
                      }),
                      children:
                        install?.state ??
                        intl.formatMessage({
                          id: 'component.sessionTrace.workspace.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'runs',
                      label: intl.formatMessage({
                        id: 'component.sessionTrace.workspace.field.runCount',
                        defaultMessage: 'Run 数',
                      }),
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
              label: intl.formatMessage({
                id: 'component.sessionTrace.workspace.tab.conversation',
                defaultMessage: '对话',
              }),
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
              label: intl.formatMessage({
                id: 'component.sessionTrace.workspace.tab.graph',
                defaultMessage: '执行图',
              }),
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
              label: intl.formatMessage({
                id: 'component.sessionTrace.workspace.tab.waterfall',
                defaultMessage: '瀑布',
              }),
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
              label: intl.formatMessage({
                id: 'component.sessionTrace.workspace.tab.timeline',
                defaultMessage: '时间线',
              }),
              children: <SessionTimelineView trace={trace} />,
            },
            {
              key: 'events',
              label: intl.formatMessage({
                id: 'component.sessionTrace.workspace.tab.events',
                defaultMessage: '事件',
              }),
              children: <SessionEventsView trace={trace} />,
            },
            {
              key: 'policies',
              label: intl.formatMessage({
                id: 'component.sessionTrace.workspace.tab.policies',
                defaultMessage: '策略',
              }),
              children: <SessionPolicyView trace={trace} />,
            },
            {
              key: 'coverage',
              label: intl.formatMessage({
                id: 'component.sessionTrace.workspace.tab.coverage',
                defaultMessage: '覆盖',
              }),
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
