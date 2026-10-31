import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { useRef, useState } from 'react';
import type { ActionType } from '@ant-design/pro-components';
import { App, Button, Input, Modal, Tag } from 'antd';
import { createEnrollmentToken, listEndpoints } from '@/services/ant-design-pro/api';
import type { Endpoint } from '@/services/ant-design-pro/api';

const osNames: Record<string, string> = { darwin: 'macOS', windows: 'Windows', linux: 'Linux' };

export default function EndpointsPage() {
  const actionRef = useRef<ActionType>(undefined);
  const { message } = App.useApp();
  const [token, setToken] = useState('');
  const [open, setOpen] = useState(false);

  const columns: ProColumns<Endpoint>[] = [
    { title: '主机名', dataIndex: 'hostname' },
    { title: 'OS', dataIndex: 'os', render: (_, r) => osNames[r.os] ?? r.os },
    { title: '架构', dataIndex: 'architecture' },
    { title: '状态', dataIndex: 'status', render: (_, r) => <Tag color={r.status === 'online' ? 'green' : 'blue'}>{r.status}</Tag> },
    { title: 'Agent 版本', dataIndex: 'agent_version' },
    { title: '策略版本', dataIndex: 'policy_version', search: false },
  ];

  return (
    <>
      <ProTable<Endpoint>
        headerTitle="端点"
        actionRef={actionRef}
        rowKey="id"
        search={false}
        pagination={false}
        columns={columns}
        request={async () => {
          const data = await listEndpoints();
          return { data: data.items, success: true, total: data.items.length };
        }}
        toolBarRender={() => [
          <Button
            key="token"
            type="primary"
            onClick={async () => {
              const resp = await createEnrollmentToken({});
              setToken(resp.code);
              setOpen(true);
              message.success('已生成一次性注册码');
            }}
          >
            生成注册码
          </Button>,
        ]}
      />
      <Modal title="一次性注册码" open={open} onOk={() => setOpen(false)} onCancel={() => setOpen(false)}>
        <p>该注册码仅显示一次，15 分钟内有效，仅可注册一台设备：</p>
        <Input.TextArea value={token} readOnly autoSize />
      </Modal>
    </>
  );
}
