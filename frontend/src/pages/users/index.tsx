import { ProFormSelect, ProFormText, ProTable, ModalForm } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { useRef } from 'react';
import type { ActionType } from '@ant-design/pro-components';
import { App, Button, Modal, Tag } from 'antd';
import { createUser, listUsers } from '@/services/ant-design-pro/api';
import type { User } from '@/services/ant-design-pro/api';

const roleColors: Record<string, string> = {
  platform_admin: 'geekblue',
  security_admin: 'purple',
  security_analyst: 'blue',
  endpoint_admin: 'cyan',
  viewer: 'default',
};

const roleNames: Record<string, string> = {
  platform_admin: '平台管理员',
  security_admin: '安全管理员',
  security_analyst: '安全分析员',
  endpoint_admin: '端点管理员',
  viewer: '只读查看者',
};

export default function UsersPage() {
  const actionRef = useRef<ActionType>(undefined);
  const { message } = App.useApp();

  const columns: ProColumns<User>[] = [
    { title: '用户名', dataIndex: 'username' },
    { title: '显示名', dataIndex: 'display_name' },
    { title: '角色', dataIndex: 'role', render: (_, r) => <Tag color={roleColors[r.role]}>{roleNames[r.role] ?? r.role}</Tag> },
    { title: '状态', dataIndex: 'disabled', render: (_, r) => (r.disabled ? <Tag color="red">已禁用</Tag> : <Tag color="green">启用</Tag>) },
    { title: '强制改密', dataIndex: 'must_change_password', render: (_, r) => (r.must_change_password ? <Tag>待改密</Tag> : '-') },
    { title: '创建时间', dataIndex: 'created_at', valueType: 'dateTime', search: false },
  ];

  return (
    <ProTable<User>
      headerTitle="用户与 RBAC"
      actionRef={actionRef}
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listUsers();
        return { data: data.items, success: true, total: data.items.length };
      }}
      toolBarRender={() => [
        <ModalForm
          key="create"
          title="新建用户"
          trigger={<Button type="primary">新建用户</Button>}
          onFinish={async (values) => {
            const resp = await createUser(values as { username: string; display_name?: string; role: string });
            actionRef.current?.reload();
            Modal.success({
              title: '用户已创建',
              content: `一次性初始密码（仅显示一次）：${resp.initial_password}`,
            });
            return true;
          }}
        >
          <ProFormText name="username" label="用户名" rules={[{ required: true }]} />
          <ProFormText name="display_name" label="显示名" />
          <ProFormSelect
            name="role"
            label="角色"
            initialValue="viewer"
            rules={[{ required: true }]}
            options={Object.entries(roleNames).map(([value, label]) => ({ value, label }))}
          />
        </ModalForm>,
      ]}
    />
  );
}
