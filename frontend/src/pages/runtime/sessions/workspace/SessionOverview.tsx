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
import { useMemo, type ReactNode } from 'react';
import type {
  Capability,
  ConversationPage,
  SessionTrace,
  TraceEvent,
} from '@/services/axivow/runtime';
import { buildGraph } from '@/components/SessionTrace/graph/buildGraph';
import { primaryProfile, selectProfiles } from '@/components/SessionTrace/profiles';
import type { BuildGraphStats } from '@/components/SessionTrace/types';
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
    return <Tag>未上报</Tag>;
  }
  return <Tag color={coverageColors[value] ?? 'default'}>{value}</Tag>;
}

function unknownNumber(value?: number) {
  return typeof value === 'number' && Number.isFinite(value)
    ? value
    : '未上报';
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
    profiles.length ? value : '未上报';
  const unknownEventCount = profiles.length ? stats.unknown : '未上报';
  const events = useMemo(
    () => recentEvents(trace.events ?? []),
    [trace.events],
  );
  const trust = capabilities?.find((cap) => cap.capability === 'hook:trust');
  const install = capabilities?.find((cap) => cap.capability === 'hook:install');
  const nativeSessionId = trace.session.native_session_id;

  const coverage = conversation?.coverage;
  const coverageRows = [
    {
      key: 'prompt',
      label: '用户输入',
      state: coverage?.prompt,
      note: coverage?.prompt ? undefined : '对话响应未提供该字段',
    },
    {
      key: 'assistant',
      label: '助手正文',
      state: coverage?.assistant_text,
      note: coverage?.assistant_text ? undefined : '对话响应未提供该字段',
    },
    {
      key: 'tool_call',
      label: '工具调用',
      state: coverage?.tool_io,
      note: coverage?.tool_io ? undefined : '对话响应未提供该字段',
    },
    {
      key: 'tool_result',
      label: '工具结果',
      state: coverage?.tool_result ?? coverage?.tool_output,
      note: '结果未观测时只能标记未观测，不能推断成功或失败',
    },
  ];

  return (
    <div className="session-overview">
      {!profiles.length ? (
        <Alert
          type="warning"
          showIcon
          title="该产品尚未声明 Trace Profile"
          description="不会生成执行图或瀑布区间；原始事件、时间线和事件表仍然可用。没有执行链路不代表没有活动。"
          action={
            <Button size="small" onClick={() => onNavigate('events')}>
              查看事件
            </Button>
          }
        />
      ) : null}

      <Section
        title="会话摘要"
        extra={
          <Space size={4} wrap>
            <Button size="small" onClick={() => onNavigate('conversation')}>
              查看对话
            </Button>
            <Button
              size="small"
              disabled={!profiles.length}
              onClick={() => onNavigate('graph')}
            >
              查看执行图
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
              label: '一句话目的',
              children:
                session?.title?.trim() ||
                trace.session.title?.trim() ||
                '未上报',
              span: { xs: 1, sm: 2, xl: 3 },
            },
            {
              key: 'product',
              label: 'Agent 产品',
              children: trace.session.agent_product,
            },
            {
              key: 'surface',
              label: 'Surface',
              children: trace.session.surface || '未上报',
            },
            {
              key: 'status',
              label: '状态',
              children: trace.session.status || '未上报',
            },
            {
              key: 'terminal',
              label: '终端',
              children: trace.session.endpoint_id || '未上报',
            },
            {
              key: 'user',
              label: 'OS 用户',
              children: trace.session.os_user_id || '未上报',
            },
            {
              key: 'workspace',
              label: '工作目录',
              children: trace.session.cwd || '未上报',
            },
          ]}
        />
      </Section>

      <Divider className="session-overview__divider" />

      <Section title="活动摘要">
        <Typography.Paragraph type="secondary">
          统计来自已构建的执行区间和原始事件；未采集的数据显示为未上报，不用
          0 代替未知。
        </Typography.Paragraph>
        <Row gutter={[16, 12]}>
          <Col xs={12} sm={8} lg={6}>
            <Statistic title="轮次" value={graphMetric(turnCount)} />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic title="工具调用" value={graphMetric(toolCount)} />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic title="子 Agent" value={graphMetric(subagentCount)} />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic title="策略决定" value={trace.policy_decisions.length} />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic title="原始事件" value={trace.events.length} />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic title="未识别事件" value={unknownEventCount} />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title="相关告警"
              value={nativeSessionId ? (alertTotal ?? 0) : '未关联'}
            />
          </Col>
          <Col xs={12} sm={8} lg={6}>
            <Statistic
              title="采集缺口"
              value={unknownNumber(session?.coverage_gap_count)}
            />
          </Col>
        </Row>
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title="最近活动"
        extra={
          <Button size="small" onClick={() => onNavigate('timeline')}>
            查看时间线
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
                    {event.surface || '未上报'} ·{' '}
                    {new Date(event.observed_at).toLocaleString()}
                  </Typography.Text>
                </Space>
              ),
            }))}
          />
        ) : (
          <Empty description="尚未收到运行时事件；空列表不代表安全通过。" />
        )}
      </Section>

      <Divider className="session-overview__divider" />

      <Section title="可观测画像">
        <Descriptions
          size="small"
          column={{ xs: 1, sm: 2, xl: 3 }}
          items={[
            {
              key: 'profile',
              label: 'Profile',
              children: profile?.profile_id ?? '未声明',
            },
            {
              key: 'fidelity',
              label: '保真度',
              children: profile?.fidelity ?? session?.fidelity ?? '未上报',
            },
            {
              key: 'verified',
              label: '实机验证',
              children: profile
                ? profile.verified
                  ? '已验证'
                  : '未实机验证'
                : '未上报',
            },
            {
              key: 'install',
              label: 'Hook 安装',
              children: install?.state ?? '未上报',
            },
            {
              key: 'trust',
              label: 'Hook 信任',
              children: trust?.state ?? '未上报',
            },
            {
              key: 'unknown',
              label: '未识别事件',
              children: unknownEventCount,
            },
            {
              key: 'runs',
              label: 'Run 数',
              children: trace.runs ? trace.runs.length : '未上报',
            },
            {
              key: 'pairing',
              label: '配对策略',
              children: profile
                ? `turn ${profile.pairing.turn_boundary} · tool ${profile.pairing.tool_pairing} · subagent ${profile.pairing.subagent_pairing}`
                : '未上报',
            },
            {
              key: 'events',
              label: '原始事件',
              children: trace.events.length,
            },
          ]}
        />
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title="覆盖边界"
        extra={
          <Button size="small" onClick={() => onNavigate('coverage')}>
            查看覆盖矩阵
          </Button>
        }
      >
        <Typography.Paragraph type="secondary">
          覆盖只描述采集能力与实际观测，不代表安全通过。未上报的能力按 unknown
          处理。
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
            对话尚未加载或无权读取，覆盖字段无法确认。
          </Typography.Text>
        ) : null}
      </Section>

      <Divider className="session-overview__divider" />

      <Section
        title="风险提示"
        extra={
          onOpenInspector ? (
            <Button size="small" onClick={() => onOpenInspector('risk')}>
              查看风险上下文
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
              label: '运行时风险',
              children: unknownNumber(session?.risk_count),
            },
            {
              key: 'blocked',
              label: '实际阻断',
              children: unknownNumber(session?.blocked_count),
            },
            {
              key: 'gap',
              label: '采集缺口',
              children: unknownNumber(session?.coverage_gap_count),
            },
            {
              key: 'decisions',
              label: '策略判定',
              children: `${trace.policy_decisions.length} 条（不代表已执行）`,
            },
          ]}
        />
      </Section>

      <Divider className="session-overview__divider" />

      <Section title="相关入口">
        <Space size={8} wrap>
          {nativeSessionId ? (
            <Button
              size="small"
              href={`/runtime/alerts?session_id=${encodeURIComponent(
                nativeSessionId,
              )}`}
            >
              相关告警{alertTotal ? ` · ${alertTotal}` : ''}
            </Button>
          ) : (
            <Typography.Text type="secondary">
              该会话未上报原生 session ID，无法关联告警。
            </Typography.Text>
          )}
          <Button size="small" onClick={() => onNavigate('policy')}>
            策略决定
          </Button>
          <Button size="small" onClick={() => onNavigate('coverage')}>
            采集覆盖
          </Button>
          <Button size="small" onClick={() => onNavigate('events')}>
            事件与证据
          </Button>
          <Button
            size="small"
            href={`/runtime/sessions/terminals/${encodeURIComponent(
              trace.session.endpoint_id,
            )}?session=${encodeURIComponent(trace.session.id)}`}
          >
            打开终端
          </Button>
        </Space>
      </Section>
    </div>
  );
}
