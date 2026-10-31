import { ProCard, ProDescriptions } from '@ant-design/pro-components';
import { useModel, useParams } from '@umijs/max';
import { Alert, Empty, Spin, Table, Tag, Timeline, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { getSessionTrace } from '@/services/ant-design-pro/api';
import type { PolicyDecision, RuntimeEvent, SessionTrace } from '@/services/ant-design-pro/api';

const actionColor: Record<string, string> = {
  denied: 'red',
  would_block: 'orange',
  redacted: 'volcano',
  would_redact: 'gold',
  detected: 'blue',
};

function EventDetail({ event, sensitive }: { event: RuntimeEvent; sensitive: boolean }) {
  if (!sensitive) {
    return <Typography.Text type="secondary">正文字段需 runtime:read_sensitive 权限</Typography.Text>;
  }
  return (
    <pre className="trace-fields">{JSON.stringify(event.normalized_fields ?? {}, null, 2)}</pre>
  );
}

export default function SessionTracePage() {
  const { id } = useParams<{ id: string }>();
  const { initialState } = useModel('@@initialState');
  const sensitive = (initialState?.currentUser?.permissions ?? []).includes('runtime:read_sensitive');
  const [trace, setTrace] = useState<SessionTrace | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!id) return;
    let cancelled = false;
    getSessionTrace(id)
      .then((data) => {
        if (!cancelled) setTrace(data);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : '加载会话失败');
      });
    return () => {
      cancelled = true;
    };
  }, [id]);

  if (error) {
    return <Alert type="error" showIcon title={error} />;
  }
  if (!trace) {
    return <Spin size="large" />;
  }

  const decisionColumns = [
    { title: '动作', dataIndex: 'action', render: (a: string) => <Tag color={actionColor[a] ?? 'default'}>{a}</Tag> },
    { title: '规则', dataIndex: 'rule_id' },
    { title: '控制点', dataIndex: 'control_point' },
    { title: '执行状态', dataIndex: 'execution_status' },
    { title: '原因', dataIndex: 'reason' },
    { title: '时间', dataIndex: 'observed_at', render: (t: string) => new Date(t).toLocaleString() },
  ];

  const { session } = trace;

  return (
    <div className="trace-page">
      <ProCard title="会话" variant="outlined">
        <ProDescriptions
          column={3}
          dataSource={session}
          columns={[
            { title: '产品', dataIndex: 'agent_product' },
            { title: '状态', dataIndex: 'status' },
            { title: 'OS 用户', dataIndex: 'os_user_id' },
            { title: '会话来源', dataIndex: 'session_id_source' },
            { title: '工作目录', dataIndex: 'cwd', span: 2 },
            { title: '开始时间', dataIndex: 'started_at', valueType: 'dateTime' },
          ]}
        />
      </ProCard>

      <ProCard title="事件时间线" variant="outlined" style={{ marginTop: 16 }}>
        {trace.events.length === 0 ? (
          <Empty description="尚未收到该会话的运行时事件。事件经 Agent 上报后出现在这里，空列表不代表安全通过。" />
        ) : (
          <Timeline
            items={trace.events.map((ev) => ({
              key: ev.event_id,
              color: ev.native_event_name === 'AxivowPolicyDecision' ? 'gray' : 'blue',
              children: (
                <div>
                  <Typography.Text strong>{ev.native_event_name}</Typography.Text>{' '}
                  <Typography.Text type="secondary">
                    {ev.agent_product} · {ev.surface} · {new Date(ev.observed_at).toLocaleString()}
                  </Typography.Text>
                  <div>
                    <EventDetail event={ev} sensitive={sensitive} />
                  </div>
                </div>
              ),
            }))}
          />
        )}
      </ProCard>

      <ProCard title="策略判定" variant="outlined" style={{ marginTop: 16 }}>
        {trace.policy_decisions.length === 0 ? (
          <Empty description="该会话没有策略判定记录。Observe 模式只记录不改变行为；Block 仅在同步控制点生效。" />
        ) : (
          <Table<PolicyDecision>
            rowKey={(r) => `${r.event_id}-${r.rule_id}-${r.observed_at}`}
            size="small"
            pagination={false}
            dataSource={trace.policy_decisions}
            columns={decisionColumns}
          />
        )}
      </ProCard>
    </div>
  );
}
