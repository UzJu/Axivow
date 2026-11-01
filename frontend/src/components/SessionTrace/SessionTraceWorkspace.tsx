import {
  Card,
  Collapse,
  Descriptions,
  Empty,
  Flex,
  Space,
  Table,
  Tabs,
  Tag,
  Timeline,
  Typography,
} from 'antd';
import { useMemo, useState } from 'react';
import { ProductTag } from '@/components/AIInventory';
import type {
  Capability,
  RuntimeEndpoint,
  SessionTrace,
} from '@/services/axivow/runtime';
import CoveragePanel from './CoveragePanel';
import { buildGraph } from './graph/buildGraph';
import TraceCanvas from './graph/TraceCanvas';
import { selectProfiles } from './profiles';
import TraceDetailDrawer from './TraceDetailDrawer';
import type { GraphNode } from './types';
import Waterfall from './Waterfall';

type Props = {
  trace: SessionTrace;
  endpoint?: RuntimeEndpoint;
  capabilities?: Capability[];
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

export default function SessionTraceWorkspace({ trace, capabilities }: Props) {
  const [selected, setSelected] = useState<GraphNode | null>(null);
  const profile = selectProfiles(trace)[0];
  const { session } = trace;
  const graphNodes = useMemo(() => buildGraph(trace).nodes, [trace]);
  const trust = findCapability(capabilities, 'hook:trust');
  const install = findCapability(capabilities, 'hook:install');
  const versionCap = capabilities?.find(
    (cap) => cap.agent_product === session.agent_product && cap.product_version,
  );
  const productVersion = displayVersion(
    versionCap?.product_version ??
      (session as { product_version?: string }).product_version,
  );

  const graphTab = <TraceCanvas trace={trace} onSelect={setSelected} />;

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
    <Timeline
      items={trace.events.map((event) => ({
        key: event.event_id,
        color:
          event.native_event_name === 'AxivowPolicyDecision' ? 'gray' : 'blue',
        children: (
          <div>
            <Space size={8} wrap>
              <Typography.Text strong>
                {event.native_event_name}
              </Typography.Text>
              <Tag>{event.agent_product}</Tag>
              <Typography.Text type="secondary">
                {event.surface} · {new Date(event.observed_at).toLocaleString()}
              </Typography.Text>
            </Space>
            <pre className="trace-fields">
              {JSON.stringify(eventFields(event), null, 2)}
            </pre>
          </div>
        ),
      }))}
    />
  ) : (
    <Empty description="尚未收到该会话的运行时事件；空列表不代表安全通过。" />
  );

  const eventsTab = (
    <Table
      size="small"
      rowKey="event_id"
      dataSource={trace.events}
      pagination={{ pageSize: 20, hideOnSinglePage: true }}
      tableLayout="fixed"
      columns={[
        { title: '事件', dataIndex: 'native_event_name', width: 180 },
        { title: '产品', dataIndex: 'agent_product', width: 130 },
        { title: '表面', dataIndex: 'surface', width: 110 },
        {
          title: '时间',
          dataIndex: 'observed_at',
          width: 180,
          render: (value: string) => new Date(value).toLocaleString(),
        },
        {
          title: '原生工具 ID',
          dataIndex: 'native_tool_id',
          width: 150,
          render: (value?: string) => value || '—',
        },
        {
          title: '结构化字段',
          dataIndex: 'normalized_fields',
          ellipsis: true,
          render: (value?: Record<string, unknown>) =>
            value ? JSON.stringify(value) : '—',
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
                  color={session.status === 'active' ? 'processing' : 'default'}
                >
                  {session.status === 'active'
                    ? '进行中'
                    : session.status === 'ended'
                      ? '已结束'
                      : session.status}
                </Tag>
                <Typography.Text type="secondary">
                  {trace.events.length} 条事件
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
          items={[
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
      />
    </Flex>
  );
}
