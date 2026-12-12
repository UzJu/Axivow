import {
  CopyOutlined,
  DesktopOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import { getIntl, Link, useIntl } from '@umijs/max';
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
import { type ReactNode, useEffect, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import { primaryProfile } from '@/components/SessionTrace/profiles';
import { useSessionTraceData } from '@/components/SessionTrace/SessionTraceView';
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
import SessionInspector, { type SessionInspectorTab } from './SessionInspector';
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
  const intl = getIntl();
  switch (status) {
    case 'active':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.workspace.status.active',
        defaultMessage: '进行中 · 未观测到结束',
      });
    case 'resumed':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.workspace.status.resumed',
        defaultMessage: '已恢复 · 未观测到结束',
      });
    case 'ended':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.workspace.status.ended',
        defaultMessage: '已结束',
      });
    case 'stale':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.workspace.status.stale',
        defaultMessage: '已过期',
      });
    default:
      return (
        status ||
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.notReported',
          defaultMessage: '未上报',
        })
      );
  }
}

function statusColor(status?: string) {
  if (status === 'active' || status === 'resumed') return 'processing';
  if (status === 'ended') return 'default';
  if (status === 'stale') return 'orange';
  return 'default';
}

function durationLabel(start?: string, end?: string) {
  const notReported = getIntl().formatMessage({
    id: 'pages.runtime.sessions.workspace.notReported',
    defaultMessage: '未上报',
  });
  if (!start) return notReported;
  const startMs = Date.parse(start);
  if (!Number.isFinite(startMs)) return notReported;
  if (!end) return notReported;
  const endMs = Date.parse(end);
  if (!Number.isFinite(endMs)) return notReported;
  const duration = Math.max(0, endMs - startMs);
  if (duration < 1000) return `${Math.round(duration)}ms`;
  if (duration < 60_000) return `${(duration / 1000).toFixed(1)}s`;
  const minutes = Math.floor(duration / 60_000);
  const seconds = Math.round((duration % 60_000) / 1000);
  return `${minutes}m ${seconds}s`;
}

function riskSummary(session?: SessionPageItem) {
  const intl = getIntl();
  const rows = [
    {
      key: 'risk',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workspace.risk',
        defaultMessage: '风险',
      }),
      color: 'orange',
      value: session?.risk_count,
    },
    {
      key: 'blocked',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workspace.blocked',
        defaultMessage: '阻断',
      }),
      color: 'red',
      value: session?.blocked_count,
    },
    {
      key: 'gap',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.workspace.gap',
        defaultMessage: '缺口',
      }),
      color: 'gold',
      value: session?.coverage_gap_count,
    },
  ];
  return (
    <Space size={4} wrap>
      {rows.map((row) =>
        typeof row.value === 'number' ? (
          <Tag key={row.key} color={row.color}>
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.workspace.countWithLabel',
                defaultMessage: '{count} {label}',
              },
              { count: row.value, label: row.label },
            )}
          </Tag>
        ) : (
          <Tag key={row.key}>
            {intl.formatMessage(
              {
                id: 'pages.runtime.sessions.workspace.labelNotReported',
                defaultMessage: '{label}未上报',
              },
              { label: row.label },
            )}
          </Tag>
        ),
      )}
    </Space>
  );
}

function fidelityTag(fidelity?: string) {
  if (!fidelity) {
    return getIntl().formatMessage({
      id: 'pages.runtime.sessions.workspace.notReported',
      defaultMessage: '未上报',
    });
  }
  const color =
    fidelity === 'L3' ? 'green' : fidelity === 'L2' ? 'blue' : 'default';
  return <Tag color={color}>{fidelity}</Tag>;
}

function trustTag(state?: string) {
  if (!state) {
    return getIntl().formatMessage({
      id: 'pages.runtime.sessions.workspace.notReported',
      defaultMessage: '未上报',
    });
  }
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
  const intl = useIntl();
  const { message } = App.useApp();
  const [activeView, setActiveView] = useState<SessionViewKey>(
    initialView ?? 'overview',
  );
  const [assuranceTab, setAssuranceTab] = useState<SessionInspectorTab>('risk');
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
  const install = capabilities?.find(
    (cap) => cap.capability === 'hook:install',
  );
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
      message?.warning?.(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.clipboardUnavailable',
          defaultMessage: '当前环境无法访问剪贴板，请手动复制地址栏链接',
        }),
      );
      return;
    }
    try {
      await navigator.clipboard.writeText(window.location.href);
      message?.success?.(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.copied',
          defaultMessage: '已复制会话链接',
        }),
      );
    } catch {
      message?.warning?.(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.copyFailed',
          defaultMessage: '复制失败，请手动复制地址栏链接',
        }),
      );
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
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.overview',
          defaultMessage: '概览',
        }),
      ),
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
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.conversation',
          defaultMessage: '对话',
        }),
        true,
      ),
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
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.graph',
          defaultMessage: '执行图',
        }),
        true,
      ),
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
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.waterfall',
          defaultMessage: '瀑布',
        }),
      ),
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
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.timeline',
          defaultMessage: '时间线',
        }),
        true,
      ),
      children: <SessionTimelineView trace={trace} />,
    },
    {
      key: 'events',
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.events',
          defaultMessage: '事件',
        }),
      ),
      children: <SessionEventsView trace={trace} />,
    },
    {
      key: 'policy',
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.policy',
          defaultMessage: '策略',
        }),
      ),
      children: <SessionPolicyView trace={trace} />,
    },
    {
      key: 'assurance',
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.assurance',
          defaultMessage: '研判',
        }),
        true,
      ),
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
      label: tabLabel(
        intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.tab.coverage',
          defaultMessage: '覆盖',
        }),
      ),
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
                <Tag color="orange">
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.profileUndeclared',
                    defaultMessage: '未声明画像',
                  })}
                </Tag>
              )}
              {profile && !profile.verified ? (
                <Tag color="gold">
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.notVerified',
                    defaultMessage: '未实机验证',
                  })}
                </Tag>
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
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.sessions.workspace.hookTrustWithState',
                      defaultMessage: 'Hook 信任 {state}',
                    },
                    { state: trust.state },
                  )}
                </Tag>
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.trustNotReported',
                    defaultMessage: '信任未上报',
                  })}
                </Tag>
              )}
            </Space>
            <div className="session-workspace__meta-line">
              <span>
                {endpoint?.hostname ||
                  trace.session.endpoint_id ||
                  intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.terminalNotReported',
                    defaultMessage: '终端未上报',
                  })}
              </span>
              <span className="session-workspace__sep">·</span>
              <span>
                {endpointOwnerText(endpoint?.owner)
                  ? intl.formatMessage(
                      {
                        id: 'component.endpointIdentity.owner',
                        defaultMessage: '归属：{owner}',
                      },
                      { owner: endpointOwnerText(endpoint?.owner) },
                    )
                  : intl.formatMessage({
                      id: 'component.endpointIdentity.unregistered',
                      defaultMessage: '归属：未登记',
                    })}
              </span>
              <span className="session-workspace__sep">·</span>
              <span>
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.sessions.workspace.osUser',
                    defaultMessage: 'OS 用户 {user}',
                  },
                  {
                    user:
                      trace.session.os_user_id ||
                      intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.notReported',
                        defaultMessage: '未上报',
                      }),
                  },
                )}
              </span>
              <span className="session-workspace__sep">·</span>
              <span className="session-workspace__path">
                {trace.session.cwd ||
                  intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.cwdNotReported',
                    defaultMessage: '工作目录未上报',
                  })}
              </span>
              <span className="session-workspace__sep">·</span>
              <span>
                {trace.session.started_at
                  ? intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.workspace.startedAt',
                        defaultMessage: '{time} 开始',
                      },
                      {
                        time: new Date(
                          trace.session.started_at,
                        ).toLocaleString(),
                      },
                    )
                  : intl.formatMessage({
                      id: 'pages.runtime.sessions.workspace.startNotReported',
                      defaultMessage: '开始时间未上报',
                    })}
              </span>
              <span className="session-workspace__sep">·</span>
              <span>
                {intl.formatMessage(
                  {
                    id: 'pages.runtime.sessions.workspace.duration',
                    defaultMessage: '时长 {duration}',
                  },
                  {
                    duration: durationLabel(
                      trace.session.started_at,
                      observedEnd,
                    ),
                  },
                )}
              </span>
            </div>
            <Space size={4} wrap className="session-workspace__riskline">
              {typeof session?.risk_count === 'number' ? (
                session.risk_count > 0 ? (
                  <Tag color="orange">
                    {intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.workspace.countWithLabel',
                        defaultMessage: '{count} {label}',
                      },
                      {
                        count: session.risk_count,
                        label: intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.risk',
                          defaultMessage: '风险',
                        }),
                      },
                    )}
                  </Tag>
                ) : null
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.riskNotReported',
                    defaultMessage: '风险未上报',
                  })}
                </Tag>
              )}
              {typeof session?.blocked_count === 'number' ? (
                session.blocked_count > 0 ? (
                  <Tag color="red">
                    {intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.workspace.countWithLabel',
                        defaultMessage: '{count} {label}',
                      },
                      {
                        count: session.blocked_count,
                        label: intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.blocked',
                          defaultMessage: '阻断',
                        }),
                      },
                    )}
                  </Tag>
                ) : null
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.blockedNotReported',
                    defaultMessage: '阻断未上报',
                  })}
                </Tag>
              )}
              {typeof session?.coverage_gap_count === 'number' ? (
                session.coverage_gap_count > 0 ? (
                  <Tag color="gold">
                    {intl.formatMessage(
                      {
                        id: 'pages.runtime.sessions.workspace.countWithLabel',
                        defaultMessage: '{count} {label}',
                      },
                      {
                        count: session.coverage_gap_count,
                        label: intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.gap',
                          defaultMessage: '缺口',
                        }),
                      },
                    )}
                  </Tag>
                ) : null
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.gapNotReported',
                    defaultMessage: '缺口未上报',
                  })}
                </Tag>
              )}
              {alertTotal > 0 && trace.session.native_session_id ? (
                <Typography.Link
                  href={`/runtime/alerts?session_id=${encodeURIComponent(
                    trace.session.native_session_id,
                  )}`}
                >
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.sessions.workspace.relatedAlerts',
                      defaultMessage: '相关告警 {count}',
                    },
                    { count: alertTotal },
                  )}
                </Typography.Link>
              ) : null}
              {error ? (
                <Typography.Text type="warning">
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.refreshFailedInline',
                    defaultMessage: '刷新失败，显示上一次结果',
                  })}
                </Typography.Text>
              ) : null}
            </Space>
          </Flex>
          <Space size={8} wrap>
            <Button size="small" icon={<CopyOutlined />} onClick={copyLink}>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.workspace.copyLink',
                defaultMessage: '复制链接',
              })}
            </Button>
            {trace.session.endpoint_id ? (
              <Link
                to={`/runtime/sessions?endpoint=${encodeURIComponent(
                  trace.session.endpoint_id,
                )}&session=${encodeURIComponent(trace.session.id)}`}
              >
                <Button size="small" icon={<DesktopOutlined />}>
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.openTerminal',
                    defaultMessage: '打开终端',
                  })}
                </Button>
              </Link>
            ) : (
              <Button size="small" icon={<DesktopOutlined />} disabled>
                {intl.formatMessage({
                  id: 'pages.runtime.sessions.workspace.openTerminal',
                  defaultMessage: '打开终端',
                })}
              </Button>
            )}
            <Button
              size="small"
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={refresh}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.workspace.refresh',
                defaultMessage: '刷新',
              })}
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
                  {intl.formatMessage({
                    id: 'pages.runtime.sessions.workspace.detailsAndProfile',
                    defaultMessage: '会话详情与画像',
                  })}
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
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.agentProduct',
                        defaultMessage: 'Agent 产品',
                      }),
                      children: (
                        <ProductTag product={trace.session.agent_product} />
                      ),
                    },
                    {
                      key: 'version',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.version',
                        defaultMessage: '版本',
                      }),
                      children:
                        productVersion ||
                        intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'surface',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.surface',
                        defaultMessage: 'Surface',
                      }),
                      children:
                        surface ||
                        intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'terminal',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.terminal',
                        defaultMessage: '终端',
                      }),
                      children: endpoint?.hostname
                        ? `${endpoint.hostname} · ${endpoint.id} · ${
                            endpointOwnerText(endpoint.owner)
                              ? intl.formatMessage(
                                  {
                                    id: 'component.endpointIdentity.owner',
                                    defaultMessage: '归属：{owner}',
                                  },
                                  { owner: endpointOwnerText(endpoint.owner) },
                                )
                              : intl.formatMessage({
                                  id: 'component.endpointIdentity.unregistered',
                                  defaultMessage: '归属：未登记',
                                })
                          }`
                        : trace.session.endpoint_id ||
                          intl.formatMessage({
                            id: 'pages.runtime.sessions.workspace.notReported',
                            defaultMessage: '未上报',
                          }),
                    },
                    {
                      key: 'user',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.osUserLabel',
                        defaultMessage: 'OS 用户',
                      }),
                      children:
                        trace.session.os_user_id ||
                        intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'cwd',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.cwd',
                        defaultMessage: '工作目录',
                      }),
                      children:
                        trace.session.cwd ||
                        intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'status',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.status',
                        defaultMessage: '状态',
                      }),
                      children: (
                        <Tag color={statusColor(status)}>
                          {statusLabel(status)}
                        </Tag>
                      ),
                    },
                    {
                      key: 'duration',
                      label:
                        status === 'active' || status === 'resumed'
                          ? intl.formatMessage({
                              id: 'pages.runtime.sessions.workspace.durationObserved',
                              defaultMessage: '时长（已观测）',
                            })
                          : intl.formatMessage({
                              id: 'pages.runtime.sessions.workspace.durationLabel',
                              defaultMessage: '时长',
                            }),
                      children: durationLabel(
                        trace.session.started_at,
                        observedEnd,
                      ),
                    },
                    {
                      key: 'risk',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.riskBlockedGap',
                        defaultMessage: '风险 / 阻断 / 缺口',
                      }),
                      children: riskSummary(session),
                      span: { xs: 1, sm: 2 },
                    },
                    {
                      key: 'profile',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.profile',
                        defaultMessage: 'Profile',
                      }),
                      children:
                        profile?.profile_id ??
                        session?.profile_id ??
                        intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.undeclared',
                          defaultMessage: '未声明',
                        }),
                    },
                    {
                      key: 'fidelity',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.fidelity',
                        defaultMessage: '保真度',
                      }),
                      children: fidelityTag(
                        profile?.fidelity ?? session?.fidelity,
                      ),
                    },
                    {
                      key: 'trust',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.hookTrust',
                        defaultMessage: 'Hook 信任',
                      }),
                      children: trust ? (
                        <Space size={4} wrap>
                          {trustTag(trust.state)}
                          {trust.reason ? (
                            <Typography.Text
                              type="secondary"
                              style={{ fontSize: 12 }}
                            >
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
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.hookInstall',
                        defaultMessage: 'Hook 安装',
                      }),
                      children:
                        install?.state ??
                        intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.notReported',
                          defaultMessage: '未上报',
                        }),
                    },
                    {
                      key: 'pairing',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.pairingPolicy',
                        defaultMessage: '配对策略',
                      }),
                      children: profile
                        ? `turn ${profile.pairing.turn_boundary} · tool ${profile.pairing.tool_pairing} · subagent ${profile.pairing.subagent_pairing}`
                        : intl.formatMessage({
                            id: 'pages.runtime.sessions.workspace.notReported',
                            defaultMessage: '未上报',
                          }),
                    },
                    {
                      key: 'runs',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.run',
                        defaultMessage: 'Run',
                      }),
                      children: trace.runs
                        ? trace.runs.length
                        : intl.formatMessage({
                            id: 'pages.runtime.sessions.workspace.notReported',
                            defaultMessage: '未上报',
                          }),
                    },
                    {
                      key: 'alerts',
                      label: intl.formatMessage({
                        id: 'pages.runtime.sessions.workspace.relatedAlertsLabel',
                        defaultMessage: '相关告警',
                      }),
                      children: trace.session.native_session_id ? (
                        <Typography.Link
                          href={`/runtime/alerts?session_id=${encodeURIComponent(
                            trace.session.native_session_id,
                          )}`}
                        >
                          {intl.formatMessage(
                            {
                              id: 'pages.runtime.sessions.workspace.alertCount',
                              defaultMessage: '{count} 条',
                            },
                            { count: alertTotal },
                          )}
                        </Typography.Link>
                      ) : (
                        intl.formatMessage({
                          id: 'pages.runtime.sessions.workspace.notLinked',
                          defaultMessage: '未关联',
                        })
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
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.workspace.refreshFailedBanner',
            defaultMessage: '刷新失败，以下为上一次成功读取的结果',
          })}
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
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.nodeDetails',
          defaultMessage: '节点详情',
        })}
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
  const intl = useIntl();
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
    return (
      <Alert
        type="warning"
        showIcon
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.workspace.notFound',
          defaultMessage: '会话不存在或无权访问',
        })}
      />
    );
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
