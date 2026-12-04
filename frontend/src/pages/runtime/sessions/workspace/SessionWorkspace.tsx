import {
  CopyOutlined,
  DesktopOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Card,
  Collapse,
  Descriptions,
  Drawer,
  Flex,
  Space,
  Spin,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState, type ReactNode } from 'react';
import { ProductTag } from '@/components/AIInventory';
import { primaryProfile } from '@/components/SessionTrace/profiles';
import {
  SessionConversationView,
  SessionCoverageView,
  SessionEventsView,
  SessionGraphView,
  SessionPolicyView,
  SessionTimelineView,
  SessionWaterfallView,
  useTraceGraph,
} from '@/components/SessionTrace/SessionTraceWorkspace';
import TraceDetailDrawer from '@/components/SessionTrace/TraceDetailDrawer';
import { useSessionTraceData } from '@/components/SessionTrace/SessionTraceView';
import type { GraphNode } from '@/components/SessionTrace/types';
import type {
  Capability,
  ConversationPage,
  RuntimeEndpoint,
  SessionTrace,
} from '@/services/axivow/runtime';
import type {
  SessionPageItem,
  SessionViewKey,
  SessionWorkspaceProps,
} from '../types';
import SessionInspector, {
  type SessionInspectorTab,
} from './SessionInspector';
import SessionOverview from './SessionOverview';
import './workspace.less';

function shortId(value: string) {
  return value.length > 8 ? `${value.slice(0, 8)}…` : value;
}

/** "dev" only identifies a local build, not the installed product release. */
function displayVersion(value?: string) {
  const version = value?.trim();
  if (!version || version === 'dev' || version === 'unknown') return '';
  return version;
}

function statusLabel(status?: string) {
  switch (status) {
    case 'active':
      return '进行中 · 未观测到结束';
    case 'resumed':
      return '已恢复 · 未观测到结束';
    case 'ended':
      return '已结束';
    case 'stale':
      return '已过期';
    default:
      return status || '未上报';
  }
}

function statusColor(status?: string) {
  if (status === 'active' || status === 'resumed') return 'processing';
  if (status === 'ended') return 'default';
  if (status === 'stale') return 'orange';
  return 'default';
}

function durationLabel(start?: string, end?: string) {
  if (!start) return '未上报';
  const startMs = Date.parse(start);
  if (!Number.isFinite(startMs)) return '未上报';
  if (!end) return '未上报';
  const endMs = Date.parse(end);
  if (!Number.isFinite(endMs)) return '未上报';
  const duration = Math.max(0, endMs - startMs);
  if (duration < 1000) return `${Math.round(duration)}ms`;
  if (duration < 60_000) return `${(duration / 1000).toFixed(1)}s`;
  const minutes = Math.floor(duration / 60_000);
  const seconds = Math.round((duration % 60_000) / 1000);
  return `${minutes}m ${seconds}s`;
}

function riskSummary(session?: SessionPageItem) {
  const rows = [
    { key: 'risk', label: '风险', color: 'orange', value: session?.risk_count },
    {
      key: 'blocked',
      label: '阻断',
      color: 'red',
      value: session?.blocked_count,
    },
    {
      key: 'gap',
      label: '缺口',
      color: 'gold',
      value: session?.coverage_gap_count,
    },
  ];
  return (
    <Space size={4} wrap>
      {rows.map((row) =>
        typeof row.value === 'number' ? (
          <Tag key={row.key} color={row.color}>
            {row.value} {row.label}
          </Tag>
        ) : (
          <Tag key={row.key}>{row.label}未上报</Tag>
        ),
      )}
    </Space>
  );
}

function fidelityTag(fidelity?: string) {
  if (!fidelity) return '未上报';
  const color =
    fidelity === 'L3' ? 'green' : fidelity === 'L2' ? 'blue' : 'default';
  return <Tag color={color}>{fidelity}</Tag>;
}

function trustTag(state?: string) {
  if (!state) return '未上报';
  const color =
    state === 'trusted' || state === 'supported'
      ? 'green'
      : state === 'untrusted'
        ? 'red'
        : state === 'not-required' || state === 'unsupported'
          ? 'default'
          : 'orange';
  return <Tag color={color}>{state}</Tag>;
}

type LoadedProps = {
  sessionId: string;
  session?: SessionPageItem;
  initialView?: SessionViewKey;
  trace: SessionTrace;
  conversation?: ConversationPage | null;
  conversationError?: string | null;
  endpoint?: RuntimeEndpoint;
  capabilities?: Capability[];
  alertTotal: number;
  error: string | null;
  loading: boolean;
  refresh: () => void;
};

function SessionWorkspaceContent({
  sessionId,
  session,
  initialView,
  trace,
  conversation,
  conversationError,
  endpoint,
  capabilities,
  alertTotal,
  error,
  loading,
  refresh,
}: LoadedProps) {
  const { message } = App.useApp();
  const [activeView, setActiveView] = useState<SessionViewKey>(
    initialView ?? 'overview',
  );
  const [assuranceTab, setAssuranceTab] =
    useState<SessionInspectorTab>('risk');
  const {
    graph,
    graphNodes,
    graphEventIds,
    selected,
    setSelected,
    focusRequest,
    jumpToConversationItem,
  } = useTraceGraph(trace);

  const profile = primaryProfile(trace);
  const trust = capabilities?.find((cap) => cap.capability === 'hook:trust');
  const install = capabilities?.find((cap) => cap.capability === 'hook:install');
  const versionCap = capabilities?.find(
    (cap) =>
      cap.agent_product === trace.session.agent_product && cap.product_version,
  );
  const productVersion = displayVersion(
    versionCap?.product_version ?? trace.session.product_version,
  );
  const surface = versionCap?.surface ?? trace.session.surface;
  // 列表行携带后端投影的首条用户消息摘要；trace 接口不返回 title，不能只读 trace。
  const title =
    session?.title?.trim() ||
    trace.session.title?.trim() ||
    trace.session.native_session_id ||
    shortId(trace.session.id);
  const status = trace.session.status;
  const observedEnd =
    trace.session.ended_at ??
    (status === 'active' || status === 'resumed'
      ? trace.session.last_event_at
      : undefined);

  useEffect(() => {
    setActiveView(initialView ?? 'overview');
  }, [sessionId, initialView]);

  const handleNodeSelect = (node: GraphNode | null) => {
    setSelected(node);
  };

  const copyLink = async () => {
    if (!navigator.clipboard) {
      message?.warning?.('当前环境无法访问剪贴板，请手动复制地址栏链接');
      return;
    }
    try {
      await navigator.clipboard.writeText(window.location.href);
      message?.success?.('已复制会话链接');
    } catch {
      message?.warning?.('复制失败，请手动复制地址栏链接');
    }
  };

  const tabLabel = (label: string, groupStart = false) => (
    <span className="session-workspace__tab-label">
      {groupStart ? (
        <span className="session-workspace__tab-divider" aria-hidden />
      ) : null}
      {label}
    </span>
  );

  const items = [
    {
      key: 'overview',
      label: tabLabel('概览'),
      children: (
        <SessionOverview
          trace={trace}
          session={session}
          capabilities={capabilities}
          conversation={conversation}
          graphStats={graph.stats}
          alertTotal={alertTotal}
          onNavigate={setActiveView}
          onOpenInspector={(tab) => {
            setActiveView('assurance');
            if (tab !== 'context') setAssuranceTab(tab);
          }}
        />
      ),
    },
    {
      key: 'conversation',
      label: tabLabel('对话', true),
      children: (
        <SessionConversationView
          sessionId={trace.session.id}
          conversation={conversation}
          conversationError={conversationError}
          graphEventIds={graphEventIds}
          onJumpToGraph={(item) => {
            if (jumpToConversationItem(item)) setActiveView('graph');
          }}
          onOpenPolicies={() => setActiveView('policy')}
        />
      ),
    },
    {
      key: 'graph',
      label: tabLabel('执行图', true),
      children: (
        <SessionGraphView
          trace={trace}
          onSelect={handleNodeSelect}
          focusRequest={focusRequest}
        />
      ),
    },
    {
      key: 'waterfall',
      label: tabLabel('瀑布'),
      children: (
        <SessionWaterfallView
          trace={trace}
          selectedId={selected?.id}
          onSelect={(spanId) =>
            handleNodeSelect(
              graphNodes.find((node) => node.id === spanId) ?? null,
            )
          }
        />
      ),
    },
    {
      key: 'timeline',
      label: tabLabel('时间线', true),
      children: <SessionTimelineView trace={trace} />,
    },
    {
      key: 'events',
      label: tabLabel('事件'),
      children: <SessionEventsView trace={trace} />,
    },
    {
      key: 'policy',
      label: tabLabel('策略'),
      children: <SessionPolicyView trace={trace} />,
    },
    {
      key: 'assurance',
      label: tabLabel('研判', true),
      children: (
        <SessionInspector
          trace={trace}
          session={session}
          alertTotal={alertTotal}
          activeTab={assuranceTab}
          onTabChange={setAssuranceTab}
          onNavigatePolicy={() => setActiveView('policy')}
        />
      ),
    },
    {
      key: 'coverage',
      label: tabLabel('覆盖'),
      children: (
        <SessionCoverageView trace={trace} capabilities={capabilities} />
      ),
    },
  ] satisfies { key: SessionViewKey; label: ReactNode; children: ReactNode }[];

  return (
    <Flex vertical gap="middle" className="session-workspace">
      <Card
        variant="outlined"
        size="small"
        className="session-workspace__header"
      >
        <Flex justify="space-between" align="flex-start" gap="middle" wrap>
          <Flex vertical gap={8} className="session-workspace__heading">
            <Space size={8} wrap align="center">
              <Typography.Title level={4} className="session-workspace__title">
                {title}
              </Typography.Title>
              <ProductTag product={trace.session.agent_product} />
              <Tag color={statusColor(status)}>{statusLabel(status)}</Tag>
              {profile ? (
                <Tag color="blue">
                  {profile.profile_id} · {profile.fidelity}
                </Tag>
              ) : (
                <Tag color="orange">未声明画像</Tag>
              )}
              {profile && !profile.verified ? (
                <Tag color="gold">未实机验证</Tag>
              ) : null}
              {trust ? (
                <Tag
                  color={
                    trust.state === 'supported'
                      ? 'green'
                      : trust.state === 'unsupported'
                        ? 'default'
                        : 'orange'
                  }
                >
                  Hook 信任 {trust.state}
                </Tag>
              ) : (
                <Tag>信任未上报</Tag>
              )}
            </Space>
            <div className="session-workspace__meta-line">
              <span>
                {endpoint?.hostname ||
                  trace.session.endpoint_id ||
                  '终端未上报'}
              </span>
              <span className="session-workspace__sep">·</span>
              <span>OS 用户 {trace.session.os_user_id || '未上报'}</span>
              <span className="session-workspace__sep">·</span>
              <span className="session-workspace__path">
                {trace.session.cwd || '工作目录未上报'}
              </span>
              <span className="session-workspace__sep">·</span>
              <span>
                {trace.session.started_at
                  ? `${new Date(trace.session.started_at).toLocaleString()} 开始`
                  : '开始时间未上报'}
              </span>
              <span className="session-workspace__sep">·</span>
              <span>
                时长 {durationLabel(trace.session.started_at, observedEnd)}
              </span>
            </div>
            <Space size={4} wrap className="session-workspace__riskline">
              {typeof session?.risk_count === 'number' ? (
                session.risk_count > 0 ? (
                  <Tag color="orange">{session.risk_count} 风险</Tag>
                ) : null
              ) : (
                <Tag>风险未上报</Tag>
              )}
              {typeof session?.blocked_count === 'number' ? (
                session.blocked_count > 0 ? (
                  <Tag color="red">{session.blocked_count} 阻断</Tag>
                ) : null
              ) : (
                <Tag>阻断未上报</Tag>
              )}
              {typeof session?.coverage_gap_count === 'number' ? (
                session.coverage_gap_count > 0 ? (
                  <Tag color="gold">{session.coverage_gap_count} 缺口</Tag>
                ) : null
              ) : (
                <Tag>缺口未上报</Tag>
              )}
              {alertTotal > 0 && trace.session.native_session_id ? (
                <Typography.Link
                  href={`/runtime/alerts?session_id=${encodeURIComponent(
                    trace.session.native_session_id,
                  )}`}
                >
                  相关告警 {alertTotal}
                </Typography.Link>
              ) : null}
              {error ? (
                <Typography.Text type="warning">
                  刷新失败，显示上一次结果
                </Typography.Text>
              ) : null}
            </Space>
          </Flex>
          <Space size={8} wrap>
            <Button size="small" icon={<CopyOutlined />} onClick={copyLink}>
              复制链接
            </Button>
            {trace.session.endpoint_id ? (
              <Link
                to={`/runtime/sessions?endpoint=${encodeURIComponent(
                  trace.session.endpoint_id,
                )}&session=${encodeURIComponent(trace.session.id)}`}
              >
                <Button size="small" icon={<DesktopOutlined />}>
                  打开终端
                </Button>
              </Link>
            ) : (
              <Button size="small" icon={<DesktopOutlined />} disabled>
                打开终端
              </Button>
            )}
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={refresh}
            >
              刷新
            </Button>
          </Space>
        </Flex>
        <Collapse
          ghost
          size="small"
          className="session-workspace__details"
          items={[
            {
              key: 'details',
              label: (
                <Typography.Text type="secondary">
                  会话详情与画像
                </Typography.Text>
              ),
              children: (
        <Descriptions
          size="small"
          className="session-workspace__meta"
          column={{ xs: 1, md: 2, xl: 3 }}
          items={[
            {
              key: 'product',
              label: 'Agent 产品',
              children: <ProductTag product={trace.session.agent_product} />,
            },
            {
              key: 'version',
              label: '版本',
              children: productVersion || '未上报',
            },
            {
              key: 'surface',
              label: 'Surface',
              children: surface || '未上报',
            },
            {
              key: 'terminal',
              label: '终端',
              children: endpoint?.hostname
                ? `${endpoint.hostname} · ${endpoint.id}`
                : trace.session.endpoint_id || '未上报',
            },
            {
              key: 'user',
              label: 'OS 用户',
              children: trace.session.os_user_id || '未上报',
            },
            {
              key: 'cwd',
              label: '工作目录',
              children: trace.session.cwd || '未上报',
            },
            {
              key: 'status',
              label: '状态',
              children: (
                <Tag color={statusColor(status)}>{statusLabel(status)}</Tag>
              ),
            },
            {
              key: 'duration',
              label:
                status === 'active' || status === 'resumed'
                  ? '时长（已观测）'
                  : '时长',
              children: durationLabel(trace.session.started_at, observedEnd),
            },
            {
              key: 'risk',
              label: '风险 / 阻断 / 缺口',
              children: riskSummary(session),
              span: { xs: 1, sm: 2 },
            },
            {
              key: 'profile',
              label: 'Profile',
              children: profile?.profile_id ?? session?.profile_id ?? '未声明',
            },
            {
              key: 'fidelity',
              label: '保真度',
              children: fidelityTag(profile?.fidelity ?? session?.fidelity),
            },
            {
              key: 'trust',
              label: 'Hook 信任',
              children: trust ? (
                <Space size={4} wrap>
                  {trustTag(trust.state)}
                  {trust.reason ? (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {trust.reason}
                    </Typography.Text>
                  ) : null}
                </Space>
              ) : (
                trustTag(session?.trust)
              ),
            },
            {
              key: 'install',
              label: 'Hook 安装',
              children: install?.state ?? '未上报',
            },
            {
              key: 'pairing',
              label: '配对策略',
              children: profile
                ? `turn ${profile.pairing.turn_boundary} · tool ${profile.pairing.tool_pairing} · subagent ${profile.pairing.subagent_pairing}`
                : '未上报',
            },
            {
              key: 'runs',
              label: 'Run',
              children: trace.runs ? trace.runs.length : '未上报',
            },
            {
              key: 'alerts',
              label: '相关告警',
              children: trace.session.native_session_id ? (
                <Typography.Link
                  href={`/runtime/alerts?session_id=${encodeURIComponent(
                    trace.session.native_session_id,
                  )}`}
                >
                  {alertTotal} 条
                </Typography.Link>
              ) : (
                '未关联'
              ),
            },
          ]}
        />
              ),
            },
          ]}
        />
      </Card>

      {error ? (
        <Alert
          type="warning"
          showIcon
          banner
          title="刷新失败，以下为上一次成功读取的结果"
          description={error}
        />
      ) : null}

      <Card
        variant="outlined"
        size="small"
        className="session-workspace__panel"
      >
        <Tabs
          className="session-workspace__tabs"
          activeKey={activeView}
          onChange={(key) => setActiveView(key as SessionViewKey)}
          items={items}
        />
      </Card>

      <Drawer
        title="节点详情"
        placement="right"
        size={520}
        open={Boolean(selected)}
        onClose={() => setSelected(null)}
        destroyOnHidden
      >
        {selected ? (
          <TraceDetailDrawer
            node={selected}
            sessionId={trace.session.id}
            onClose={() => setSelected(null)}
            inline
          />
        ) : null}
      </Drawer>
    </Flex>
  );
}

/**
 * 新会话浏览器的右侧工作区。列表壳直接渲染本组件；数据在内部通过
 * useSessionTraceData 读取，initialView 决定默认一级视图。
 */
export default function SessionWorkspace({
  sessionId,
  session,
  initialView,
}: SessionWorkspaceProps) {
  const {
    trace,
    conversation,
    conversationError,
    endpoint,
    capabilities,
    alertTotal,
    loading,
    error,
    refresh,
  } = useSessionTraceData(sessionId);

  if (loading && !trace) {
    return (
      <Spin size="large" style={{ display: 'block', margin: '80px auto' }} />
    );
  }
  if (error && !trace) {
    return <Alert type="error" showIcon title={error} />;
  }
  if (!trace) {
    return <Alert type="warning" showIcon title="会话不存在或无权访问" />;
  }

  return (
    <SessionWorkspaceContent
      key={sessionId}
      sessionId={sessionId}
      session={session}
      initialView={initialView}
      trace={trace}
      conversation={conversation}
      conversationError={conversationError}
      endpoint={endpoint}
      capabilities={capabilities}
      alertTotal={alertTotal}
      error={error}
      loading={loading}
      refresh={refresh}
    />
  );
}
