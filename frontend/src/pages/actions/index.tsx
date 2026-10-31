import { ProFormSelect, ProFormText, ProTable, ModalForm } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { useRef } from 'react';
import type { ActionType } from '@ant-design/pro-components';
import { Button, Tag } from 'antd';
import { issueKillSwitch, listActions } from '@/services/ant-design-pro/api';
import type { ControlAction } from '@/services/ant-design-pro/api';

export default function ActionsPage() {
  const actionRef = useRef<ActionType>(undefined);

  const columns: ProColumns<ControlAction>[] = [
    { title: '类型', dataIndex: 'type' },
    { title: '目标', dataIndex: 'target_type' },
    { title: '目标 ID', dataIndex: 'target_id', search: false },
    {
      title: '状态',
      dataIndex: 'status',
      render: (_, r) => {
        const color = r.status === 'succeeded' ? 'green' : r.status === 'unsupported' ? 'red' : 'blue';
        return <Tag color={color}>{r.status}</Tag>;
      },
    },
    { title: '原因', dataIndex: 'reason', search: false },
  ];

  return (
    <ProTable<ControlAction>
      headerTitle="响应操作"
      actionRef={actionRef}
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listActions();
        return { data: data.items, success: true, total: data.items.length };
      }}
      toolBarRender={() => [
        <ModalForm
          key="kill"
          title="发起 Kill Switch"
          trigger={<Button danger type="primary">发起 Kill Switch</Button>}
          onFinish={async (values) => {
            const v = values as { target_type: string; target_id: string; reason: string };
            await issueKillSwitch({ ...v, idempotency_key: `ks-${Date.now()}` });
            actionRef.current?.reload();
            return true;
          }}
        >
          <ProFormSelect
            name="target_type"
            label="目标类型"
            initialValue="endpoint"
            options={[
              { value: 'endpoint', label: '端点' },
              { value: 'agent', label: 'Agent' },
              { value: 'session', label: '会话' },
            ]}
          />
          <ProFormText name="target_id" label="目标 ID" rules={[{ required: true }]} />
          <ProFormText name="reason" label="原因" rules={[{ required: true }]} />
        </ModalForm>,
      ]}
    />
  );
}
