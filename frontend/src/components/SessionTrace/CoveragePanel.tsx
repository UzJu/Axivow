import { Empty, Table, Tag, Typography } from 'antd';
import type { Capability } from '@/services/axivow/runtime';
import { selectProfiles } from './profiles';
import type { SessionTrace } from './types';

type Props = {
  trace: SessionTrace;
  capabilities?: Capability[];
};

function capabilityFor(capabilities: Capability[] | undefined, event: string) {
  if (!capabilities?.length) return undefined;
  return capabilities.find(
    (cap) =>
      cap.capability === `hook:${event}` ||
      cap.capability.endsWith(`:${event}`),
  );
}

export function coverageRowReason(
  observed: number,
  capability?: Capability,
): string {
  const raw = capability?.reason?.trim() ?? '';
  const isProfileSurveyError =
    raw.includes('profile package.json') ||
    raw.includes('Harness profile 目录不存在');
  if (isProfileSurveyError) {
    return observed > 0
      ? '已在会话中观测到（当前未关联到对应 profile 能力状态）'
      : '配置档案未初始化';
  }
  if (!capability) {
    return observed > 0
      ? '已在会话中观测到（端点未上报该事件能力）'
      : '端点未上报该事件能力';
  }
  return raw;
}

const observedColor: Record<string, string> = {
  supported: 'green',
  unsupported: 'default',
  unknown: 'orange',
};

export default function CoveragePanel({ trace, capabilities }: Props) {
  const profiles = selectProfiles(trace);
  if (!profiles.length) {
    return (
      <Empty description="该产品尚未声明 Trace Profile，无法生成能力与覆盖矩阵。事件仍可在「时间线 / 事件」页查看。" />
    );
  }

  const counts = new Map<string, number>();
  for (const event of trace.events) {
    counts.set(
      event.native_event_name,
      (counts.get(event.native_event_name) ?? 0) + 1,
    );
  }

  const rows = profiles.flatMap((profile) =>
    profile.events.map((event) => {
      const capability = capabilityFor(capabilities, event.name);
      const observed = counts.get(event.name) ?? 0;
      return {
        key: `${profile.profile_id}:${event.name}`,
        event: event.name,
        role: event.role,
        kind: event.node_kind,
        observed,
        capability: capability?.state ?? 'unknown',
        reason: coverageRowReason(observed, capability),
      };
    }),
  );

  return (
    <div>
      <Typography.Paragraph type="secondary">
        覆盖来自「Profile 声明 × 端点能力 ×
        实际观测」。未观测不代表未发生；能力未上报时显示 unknown，不按安全处理。
      </Typography.Paragraph>
      <Table
        size="small"
        rowKey="key"
        dataSource={rows}
        pagination={{ pageSize: 12, hideOnSinglePage: true }}
        tableLayout="fixed"
        columns={[
          { title: '事件', dataIndex: 'event', width: 190 },
          { title: '角色', dataIndex: 'role', width: 130 },
          { title: '节点', dataIndex: 'kind', width: 90 },
          {
            title: '观测次数',
            dataIndex: 'observed',
            width: 110,
            render: (value: number) => (value > 0 ? value : '0（未观测）'),
          },
          {
            title: '能力',
            dataIndex: 'capability',
            width: 100,
            render: (value: string) => (
              <Tag color={observedColor[value] ?? 'default'}>{value}</Tag>
            ),
          },
          {
            title: '原因',
            dataIndex: 'reason',
            ellipsis: true,
            render: (value: string) => <span title={value}>{value}</span>,
          },
        ]}
      />
      <Typography.Title level={5} style={{ marginTop: 20 }}>
        端点能力与信任
      </Typography.Title>
      {capabilities?.length ? (
        <Table
          size="small"
          rowKey={(row) => `${row.capability}-${row.surface ?? ''}`}
          dataSource={capabilities}
          pagination={{ pageSize: 10, hideOnSinglePage: true }}
          tableLayout="fixed"
          columns={[
            { title: '能力', dataIndex: 'capability', width: 200 },
            {
              title: '状态',
              dataIndex: 'state',
              width: 110,
              render: (value: string) => (
                <Tag color={observedColor[value] ?? 'default'}>{value}</Tag>
              ),
            },
            {
              title: '动作',
              dataIndex: 'actions',
              width: 160,
              render: (value?: string[]) => value?.join(', ') || '—',
            },
            {
              title: '版本',
              dataIndex: 'product_version',
              width: 110,
              render: (value?: string) => value || '—',
            },
            {
              title: '原因',
              dataIndex: 'reason',
              ellipsis: true,
              render: (value: string) => <span title={value}>{value}</span>,
            },
          ]}
        />
      ) : (
        <Typography.Text type="secondary">
          端点未上报该产品的能力快照。
        </Typography.Text>
      )}
    </div>
  );
}
