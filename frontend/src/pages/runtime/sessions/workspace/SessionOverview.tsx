import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Col,
  Descriptions,
  Divider,
  Empty,
  Flex,
  Row,
  Space,
  Statistic,
  Tag,
  Timeline,
  Typography,
} from 'antd';
import { type ReactNode, useMemo } from 'react';
import { buildGraph } from '@/components/SessionTrace/graph/buildGraph';
import {
  primaryProfile,
  selectProfiles,
} from '@/components/SessionTrace/profiles';
import type { BuildGraphStats } from '@/components/SessionTrace/types';
import type {
  Capability,
  ConversationPage,
  SessionTrace,
  TraceEvent,
} from '@/services/axivow/runtime';
import type { SessionPageItem, SessionViewKey } from '../types';

type InspectorTab = 'context' | 'risk' | 'detection' | 'memory';

type Props = {
  trace: SessionTrace;
  session?: SessionPageItem;
  capabilities?: Capability[];
  conversation?: ConversationPage | null;
  graphStats?: BuildGraphStats;
  alertTotal?: number;
  onNavigate: (view: SessionViewKey) => void;
  onOpenInspector?: (tab: InspectorTab) => void;
};

const coverageColors: Record<string, string> = {
  observed: 'green',
  redacted: 'blue',
  truncated: 'gold',
  permission_denied: 'orange',
  not_observed: 'default',
  unsupported: 'default',
  unknown: 'orange',
  missing: 'orange',
};

function coverageTag(value?: string) {
  if (!value) {
    return (
      <Tag>
        {getIntl().formatMessage({
          id: 'pages.runtime.sessions.overview.notReported',
          defaultMessage: '未上报',
        })}
      </Tag>
    );
  }
  return <Tag color={coverageColors[value] ?? 'default'}>{value}</Tag>;
}

function unknownNumber(value?: number) {
  return typeof value === 'number' && Number.isFinite(value)
    ? value
    : getIntl().formatMessage({
        id: 'pages.runtime.sessions.overview.notReported',
        defaultMessage: '未上报',
      });
}

function recentEvents(events: TraceEvent[], limit = 8) {
  return [...events]
    .sort((left, right) => right.observed_at.localeCompare(left.observed_at))
    .slice(0, limit);
}

function Section({
  title,
  extra,
  children,
}: {
  title: string;
  extra?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="session-overview__section">
      <Flex align="center" justify="space-between" gap="middle" wrap>
        <Typography.Title level={5} className="session-overview__title">
          {title}
        </Typography.Title>
        {extra}
      </Flex>
      {children}
    </section>
  );
}

/**
 * 会话概览。所有统计都来自已采集的 trace、对话覆盖声明和列表行提供的
 * 计数；缺失字段显示“未上报”，不根据正文或事件名推断。
 */
export default function SessionOverview({
  trace,
  session,
  capabilities,
  conversation,
  graphStats,
  alertTotal,
  onNavigate,
  onOpenInspector,
}: Props) {
  const intl = useIntl();
  const profile = primaryProfile(trace);
  const profiles = selectProfiles(trace);
  const stats = useMemo(
    () => graphStats ?? buildGraph(trace).stats,
    [graphStats, trace],
  );

  const turnCount = trace.spans.filter((span) => span.kind === 'turn').length;
  const toolCount = trace.spans.filter((span) => span.kind === 'tool').length;
  const subagentCount = trace.spans.filter(
    (span) => span.kind === 'subagent',
  ).length;
  // 没有 Profile 时不会构建执行区间，这些值不是 0，而是无法确定。
  const graphMetric = (value: number) =>
    profiles.length
      ? value
      : intl.formatMessage({
          id: 'pages.runtime.sessions.overview.notReported',
          defaultMessage: '未上报',
        });
  const unknownEventCount = profiles.length
    ? stats.unknown
    : intl.formatMessage({
        id: 'pages.runtime.sessions.overview.notReported',
        defaultMessage: '未上报',
      });
  const events = useMemo(
    () => recentEvents(trace.events ?? []),
    [trace.events],
  );
  const trust = capabilities?.find((cap) => cap.capability === 'hook:trust');
  const install = capabilities?.find(
    (cap) => cap.capability === 'hook:install',
  );
  const nativeSessionId = trace.session.native_session_id;

  const notReported = intl.formatMessage({
    id: 'pages.runtime.sessions.overview.notReported',
    defaultMessage: '未上报',
  });

  const coverage = conversation?.coverage;
  const coverageRows = [
    {
      key: 'prompt',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.overview.coverage.prompt',
        defaultMessage: '用户输入',
      }),
      state: coverage?.prompt,
      note: coverage?.prompt
        ? undefined
        : intl.formatMessage({
            id: 'pages.runtime.sessions.overview.coverage.fieldMissing',
            defaultMessage: '对话响应未提供该字段',
          }),
    },
    {
      key: 'assistant',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.overview.coverage.assistant',
        defaultMessage: '助手正文',
      }),
      state: coverage?.assistant_text,
      note: coverage?.assistant_text
        ? undefined
        : intl.formatMessage({
            id: 'pages.runtime.sessions.overview.coverage.fieldMissing',
            defaultMessage: '对话响应未提供该字段',
          }),
    },
    {
      key: 'tool_call',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.overview.coverage.toolCall',
        defaultMessage: '工具调用',
      }),
      state: coverage?.tool_io,
      note: coverage?.tool_io
        ? undefined
        : intl.formatMessage({
            id: 'pages.runtime.sessions.overview.coverage.fieldMissing',
            defaultMessage: '对话响应未提供该字段',
          }),
    },
    {
      key: 'tool_result',
      label: intl.formatMessage({
        id: 'pages.runtime.sessions.overview.coverage.toolResult',
        defaultMessage: '工具结果',
      }),
      state: coverage?.tool_result ?? coverage?.tool_output,
      note: intl.formatMessage({
        id: 'pages.runtime.sessions.overview.coverage.resultNotObserved',
        defaultMessage: '结果未观测时只能标记未观测，不能推断成功或失败',
      }),
    },
  ];

  return (
    <div className="session-overview">
      {!profiles.length ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.overview.noProfileTitle',
            defaultMessage: '该产品尚未声明 Trace Profile',
          })}
          description={intl.formatMessage({
            id: 'pages.runtime.sessions.overview.noProfileDescription',
            defaultMessage:
              '不会生成执行图或瀑布区间；原始事件、时间线和事件表仍然可用。没有执行链路不代表没有活动。',
          })}
          action={
            <Button size="small" onClick={() => onNavigate('events')}>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.overview.viewEvents',
                defaultMessage: '查看事件',
              })}
            </Button>
          }
        />
      ) : null}

      <Section
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.overview.summaryTitle',
          defaultMessage: '会话摘要',
        })}
        extra={
          <Space size={4} wrap>
            <Button size="small" onClick={() => onNavigate('conversation')}>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.overview.viewConversation',
                defaultMessage: '查看对话',
              })}
            </Button>
            <Button
              size="small"
              disabled={!profiles.length}
              onClick={() => onNavigate('graph')}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.overview.viewGraph',
                defaultMessage: '查看执行图',
              })}
            </Button>
          </Space>
        }
      >
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2, xl: 3 }}
          items={[
            {
              key: 'purpose',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.purpose',
                defaultMessage: '一句话目的',
              }),
              children:
                session?.title?.trim() ||
                trace.session.title?.trim() ||
                notReported,
              span: { xs: 1, sm: 2, xl: 3 },
            },
            {
              key: 'product',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.agentProduct',
                defaultMessage: 'Agent 产品',
              }),
              children: trace.session.agent_product,
            },
            {
              key: 'surface',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.surface',
                defaultMessage: 'Surface',
              }),
              children: trace.session.surface || notReported,
            },
            {
              key: 'status',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.status',
                defaultMessage: '状态',
              }),
              children: trace.session.status || notReported,
            },
            {
              key: 'terminal',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.terminal',
                defaultMessage: '终端',
              }),
              children: trace.session.endpoint_id || notReported,
            },
            {
              key: 'user',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.osUser',
                defaultMessage: 'OS 用户',
              }),
              children: trace.session.os_user_id || notReported,
            },
            {
              key: 'workspace',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.workspace',
                defaultMessage: '工作目录',
              }),
              children: trace.session.cwd || notReported,
            },
          ]}
        />
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.overview.activityTitle',
          defaultMessage: '活动摘要',
        })}
      >
        <Typography.Paragraph type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.sessions.overview.activityDescription',
            defaultMessage:
              '统计来自已构建的执行区间和原始事件；未采集的数据显示为未上报，不用 0 代替未知。',
          })}
        </Typography.Paragraph>
        <Row gutter={[16, 12]}>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.turns',
                defaultMessage: '轮次',
              })}
              value={graphMetric(turnCount)}
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.toolCalls',
                defaultMessage: '工具调用',
              })}
              value={graphMetric(toolCount)}
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.subagents',
                defaultMessage: '子 Agent',
              })}
              value={graphMetric(subagentCount)}
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.policyDecisions',
                defaultMessage: '策略决定',
              })}
              value={trace.policy_decisions.length}
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.rawEvents',
                defaultMessage: '原始事件',
              })}
              value={trace.events.length}
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.unrecognizedEvents',
                defaultMessage: '未识别事件',
              })}
              value={unknownEventCount}
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.relatedAlerts',
                defaultMessage: '相关告警',
              })}
              value={
                nativeSessionId
                  ? (alertTotal ?? 0)
                  : intl.formatMessage({
                      id: 'pages.runtime.sessions.overview.notLinked',
                      defaultMessage: '未关联',
                    })
              }
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title={intl.formatMessage({
                id: 'pages.runtime.sessions.overview.coverageGaps',
                defaultMessage: '采集缺口',
              })}
              value={unknownNumber(session?.coverage_gap_count)}
            />
          </Col>
        </Row>
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.overview.recentActivity',
          defaultMessage: '最近活动',
        })}
        extra={
          <Button size="small" onClick={() => onNavigate('timeline')}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.overview.viewTimeline',
              defaultMessage: '查看时间线',
            })}
          </Button>
        }
      >
        {events.length ? (
          <Timeline
            items={events.map((event) => ({
              key: event.event_id,
              color:
                event.native_event_name === 'AxivowPolicyDecision'
                  ? 'gray'
                  : 'blue',
              content: (
                <Space size={8} wrap>
                  <Typography.Text strong>
                    {event.native_event_name}
                  </Typography.Text>
                  <Tag>{event.agent_product}</Tag>
                  <Typography.Text type="secondary">
                    {event.surface || notReported} ·{' '}
                    {new Date(event.observed_at).toLocaleString()}
                  </Typography.Text>
                </Space>
              ),
            }))}
          />
        ) : (
          <Empty
            description={intl.formatMessage({
              id: 'pages.runtime.sessions.overview.noEvents',
              defaultMessage: '尚未收到运行时事件；空列表不代表安全通过。',
            })}
          />
        )}
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.overview.profileTitle',
          defaultMessage: '可观测画像',
        })}
      >
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2, xl: 3 }}
          items={[
            {
              key: 'profile',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.profile',
                defaultMessage: 'Profile',
              }),
              children:
                profile?.profile_id ??
                intl.formatMessage({
                  id: 'pages.runtime.sessions.overview.undeclared',
                  defaultMessage: '未声明',
                }),
            },
            {
              key: 'fidelity',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.fidelity',
                defaultMessage: '保真度',
              }),
              children: profile?.fidelity ?? session?.fidelity ?? notReported,
            },
            {
              key: 'verified',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.verified',
                defaultMessage: '实机验证',
              }),
              children: profile
                ? profile.verified
                  ? intl.formatMessage({
                      id: 'pages.runtime.sessions.overview.verifiedYes',
                      defaultMessage: '已验证',
                    })
                  : intl.formatMessage({
                      id: 'pages.runtime.sessions.overview.verifiedNo',
                      defaultMessage: '未实机验证',
                    })
                : notReported,
            },
            {
              key: 'install',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.hookInstall',
                defaultMessage: 'Hook 安装',
              }),
              children: install?.state ?? notReported,
            },
            {
              key: 'trust',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.hookTrust',
                defaultMessage: 'Hook 信任',
              }),
              children: trust?.state ?? notReported,
            },
            {
              key: 'unknown',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.unrecognizedEvents',
                defaultMessage: '未识别事件',
              }),
              children: unknownEventCount,
            },
            {
              key: 'runs',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.runCount',
                defaultMessage: 'Run 数',
              }),
              children: trace.runs ? trace.runs.length : notReported,
            },
            {
              key: 'pairing',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.pairingPolicy',
                defaultMessage: '配对策略',
              }),
              children: profile
                ? `turn ${profile.pairing.turn_boundary} · tool ${profile.pairing.tool_pairing} · subagent ${profile.pairing.subagent_pairing}`
                : notReported,
            },
            {
              key: 'events',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.rawEvents',
                defaultMessage: '原始事件',
              }),
              children: trace.events.length,
            },
          ]}
        />
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.overview.coverageTitle',
          defaultMessage: '覆盖边界',
        })}
        extra={
          <Button size="small" onClick={() => onNavigate('coverage')}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.overview.viewCoverage',
              defaultMessage: '查看覆盖矩阵',
            })}
          </Button>
        }
      >
        <Typography.Paragraph type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.sessions.overview.coverageDescription',
            defaultMessage:
              '覆盖只描述采集能力与实际观测，不代表安全通过。未上报的能力按 unknown 处理。',
          })}
        </Typography.Paragraph>
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2 }}
          items={coverageRows.map((row) => ({
            key: row.key,
            label: row.label,
            children: (
              <Space size={6} wrap>
                {coverageTag(row.state)}
                {row.note ? (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {row.note}
                  </Typography.Text>
                ) : null}
              </Space>
            ),
          }))}
        />
        {!conversation ? (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.sessions.overview.conversationUnavailable',
              defaultMessage: '对话尚未加载或无权读取，覆盖字段无法确认。',
            })}
          </Typography.Text>
        ) : null}
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.overview.riskTitle',
          defaultMessage: '风险提示',
        })}
        extra={
          onOpenInspector ? (
            <Button size="small" onClick={() => onOpenInspector('risk')}>
              {intl.formatMessage({
                id: 'pages.runtime.sessions.overview.viewRiskContext',
                defaultMessage: '查看风险上下文',
              })}
            </Button>
          ) : null
        }
      >
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2, xl: 4 }}
          style={{ marginTop: 12 }}
          items={[
            {
              key: 'risk',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.runtimeRisk',
                defaultMessage: '运行时风险',
              }),
              children: unknownNumber(session?.risk_count),
            },
            {
              key: 'blocked',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.actualBlocked',
                defaultMessage: '实际阻断',
              }),
              children: unknownNumber(session?.blocked_count),
            },
            {
              key: 'gap',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.coverageGaps',
                defaultMessage: '采集缺口',
              }),
              children: unknownNumber(session?.coverage_gap_count),
            },
            {
              key: 'decisions',
              label: intl.formatMessage({
                id: 'pages.runtime.sessions.overview.policyJudgment',
                defaultMessage: '策略判定',
              }),
              children: intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.overview.decisionCount',
                  defaultMessage: '{count} 条（不代表已执行）',
                },
                { count: trace.policy_decisions.length },
              ),
            },
          ]}
        />
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title={intl.formatMessage({
          id: 'pages.runtime.sessions.overview.entryTitle',
          defaultMessage: '相关入口',
        })}
      >
        <Space size={8} wrap>
          {nativeSessionId ? (
            <Button
              size="small"
              href={`/runtime/alerts?session_id=${encodeURIComponent(
                nativeSessionId,
              )}`}
            >
              {intl.formatMessage({
                id: 'pages.runtime.sessions.overview.relatedAlerts',
                defaultMessage: '相关告警',
              })}
              {alertTotal ? ` · ${alertTotal}` : ''}
            </Button>
          ) : (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.runtime.sessions.overview.noNativeSessionId',
                defaultMessage: '该会话未上报原生 session ID，无法关联告警。',
              })}
            </Typography.Text>
          )}
          <Button size="small" onClick={() => onNavigate('policy')}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.overview.policyDecisionsButton',
              defaultMessage: '策略决定',
            })}
          </Button>
          <Button size="small" onClick={() => onNavigate('coverage')}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.overview.coverageButton',
              defaultMessage: '采集覆盖',
            })}
          </Button>
          <Button size="small" onClick={() => onNavigate('events')}>
            {intl.formatMessage({
              id: 'pages.runtime.sessions.overview.eventsEvidenceButton',
              defaultMessage: '事件与证据',
            })}
          </Button>
          <Button
            size="small"
            href={`/runtime/sessions/terminals/${encodeURIComponent(
              trace.session.endpoint_id,
            )}?session=${encodeURIComponent(trace.session.id)}`}
          >
            {intl.formatMessage({
              id: 'pages.runtime.sessions.overview.openTerminal',
              defaultMessage: '打开终端',
            })}
          </Button>
        </Space>
      </Section>
    </div>
  );
}
