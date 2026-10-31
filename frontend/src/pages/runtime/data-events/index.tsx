import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { Alert, Tag, Typography } from 'antd';
import type { SensitiveEvent } from '@/services/ant-design-pro/api';
import { listSensitiveEvents } from '@/services/ant-design-pro/api';

/**
 * 运行时安全 · 敏感数据事件：只展示实际被识别并在上报前脱敏的命中事实。
 * 动作列区分“已检测并脱敏上报”和“策略改写已执行”，不把观察当成阻断。
 */
export default function SensitiveEventsPage() {
  const columns: ProColumns<SensitiveEvent>[] = [
    {
      title: '终端 ID',
      dataIndex: 'endpoint_id',
      hideInTable: true,
      fieldProps: { placeholder: '按 endpoint_id 精确筛选' },
    },
    {
      title: '数据分类',
      dataIndex: 'category',
      hideInTable: true,
      fieldProps: { placeholder: '如 pii.email' },
    },
    {
      title: '发生时间',
      dataIndex: 'observed_at',
      valueType: 'dateTime',
      width: 180,
      search: false,
    },
    {
      title: '终端',
      dataIndex: 'hostname',
      search: false,
      render: (_, r) => (
        <Typography.Text
          copyable={r.endpoint_id ? { text: r.endpoint_id } : false}
        >
          {r.hostname || r.endpoint_id || '未知终端'}
        </Typography.Text>
      ),
    },
    { title: 'Agent', dataIndex: 'agent_product', width: 120, search: false },
    {
      title: '会话',
      dataIndex: 'session_id',
      search: false,
      render: (_, r) =>
        r.session_id ? (
          <Typography.Text
            code
            copyable
            ellipsis={{ tooltip: r.session_id }}
            style={{ maxWidth: 200 }}
          >
            {r.session_id}
          </Typography.Text>
        ) : (
          <Typography.Text type="secondary">未关联</Typography.Text>
        ),
    },
    {
      title: '事件',
      dataIndex: 'native_event_name',
      width: 180,
      search: false,
      render: (_, r) => <Tag>{r.native_event_name}</Tag>,
    },
    {
      title: '命中分类',
      dataIndex: 'categories',
      search: false,
      render: (_, r) =>
        r.categories && r.categories.length > 0
          ? r.categories.map((c) => (
              <Tag key={c} color="geekblue">
                {c}
              </Tag>
            ))
          : '—',
    },
    {
      title: '策略动作',
      dataIndex: 'applied',
      search: false,
      width: 140,
      render: (_, r) =>
        r.applied ? (
          <Tag color="red">改写已执行</Tag>
        ) : (
          <Tag color="blue">仅检测</Tag>
        ),
    },
    {
      title: '上报状态',
      dataIndex: 'scrubbed',
      search: false,
      width: 130,
      render: (_, r) =>
        r.scrubbed ? <Tag color="green">已脱敏上报</Tag> : <Tag>未脱敏</Tag>,
    },
  ];

  return (
    <>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        title="命中事实不等于告警，也不等于阻断"
        description="这里只列出识别命中并在离开端点前脱敏的运行时事件；未出现在列表中不代表字段未被检查，覆盖状态与缺口见“可观测性”和会话详情。告警需要检测或策略依据并按规则聚合，当前告警中心尚未启用。"
      />
      <ProTable<SensitiveEvent>
        headerTitle="敏感数据事件"
        rowKey="event_id"
        columns={columns}
        search={{ labelWidth: 'auto' }}
        pagination={false}
        options={false}
        scroll={{ x: 1100 }}
        request={async (params) => {
          const data = await listSensitiveEvents({
            category: (params as { category?: string }).category || undefined,
            endpoint_id:
              (params as { endpoint_id?: string }).endpoint_id || undefined,
            limit: 200,
          });
          return {
            data: data.items ?? [],
            success: true,
            total: data.items?.length ?? 0,
          };
        }}
        toolBarRender={false}
      />
      <Typography.Text type="secondary">
        最近 200 条；完整检索、时间窗与按规则/动作筛选待后端查询契约补齐。
      </Typography.Text>
    </>
  );
}
