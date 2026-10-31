import { ProFormText, ProTable, ModalForm } from '@ant-design/pro-components';
import { Link } from '@umijs/max';
import type { ProColumns } from '@ant-design/pro-components';
import { useRef } from 'react';
import type { ActionType } from '@ant-design/pro-components';
import { Button, Tag } from 'antd';
import { createPolicy, listPolicies } from '@/services/ant-design-pro/api';
import type { Policy } from '@/services/ant-design-pro/api';

export default function PoliciesPage() {
  const actionRef = useRef<ActionType>(undefined);

  const columns: ProColumns<Policy>[] = [
    {
      title: '名称',
      dataIndex: 'name',
      render: (_, r) => <Link to={`/governance/policies/${r.id}`}>{r.name}</Link>,
    },
    { title: '模式', dataIndex: 'mode', render: (_, r) => <Tag color={r.mode === 'block' ? 'red' : 'blue'}>{r.mode === 'block' ? 'Block' : 'Observe'}</Tag> },
    { title: '状态', dataIndex: 'status', render: (_, r) => <Tag>{r.status}</Tag> },
    { title: '当前版本', dataIndex: 'current_revision', search: false },
  ];

  return (
    <ProTable<Policy>
      headerTitle="策略 Observe/Block"
      actionRef={actionRef}
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listPolicies();
        return { data: data.items, success: true, total: data.items.length };
      }}
      toolBarRender={() => [
        <ModalForm
          key="create"
          title="新建策略"
          trigger={<Button type="primary">新建策略</Button>}
          onFinish={async (values) => {
            await createPolicy((values as { name: string }).name);
            actionRef.current?.reload();
            return true;
          }}
        >
          <ProFormText name="name" label="策略名称" rules={[{ required: true }]} />
        </ModalForm>,
      ]}
    />
  );
}
