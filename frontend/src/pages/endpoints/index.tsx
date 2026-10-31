import { ProTable, ModalForm, ProFormText } from '@ant-design/pro-components';
import type { ProColumns, ActionType } from '@ant-design/pro-components';
import { useRef, useState } from 'react';
import { App, Button, Tag } from 'antd';
import {
  createUninstallJob,
  createUpgradeJob,
  listEndpoints,
  revokeEndpoint,
} from '@/services/ant-design-pro/api';
import type { Endpoint } from '@/services/ant-design-pro/api';
import InstallAgentDrawer from './install-drawer';

const osNames: Record<string, string> = { darwin: 'macOS', windows: 'Windows', linux: 'Linux' };

const statusColor: Record<string, string> = {
  online: 'green',
  offline: 'default',
  revoked: 'red',
  uninstalling: 'orange',
  upgrading: 'blue',
};

export default function EndpointsPage() {
  const actionRef = useRef<ActionType>(undefined);
  const { message } = App.useApp();
  const [installOpen, setInstallOpen] = useState(false);

  const columns: ProColumns<Endpoint>[] = [
    { title: '主机名', dataIndex: 'hostname' },
    { title: 'OS', dataIndex: 'os', render: (_, r) => osNames[r.os] ?? r.os },
    { title: '架构', dataIndex: 'architecture', search: false },
    {
      title: '状态',
      dataIndex: 'status',
      render: (_, r) => <Tag color={statusColor[r.status] ?? 'blue'}>{r.status}</Tag>,
    },
    { title: 'Agent 版本', dataIndex: 'agent_version', search: false },
    { title: '最后心跳', dataIndex: 'last_heartbeat_at', valueType: 'dateTime', search: false },
    { title: 'Spool', dataIndex: 'spool_depth', search: false },
    {
      title: '操作',
      valueType: 'option',
      render: (_, r) => [
        <ModalForm
          key="upgrade"
          title="升级端点"
          trigger={<a>升级</a>}
          onFinish={async (values) => {
            await createUpgradeJob(r.id, (values as { release_version: string }).release_version);
            message.success('升级任务已下发（pending）');
            actionRef.current?.reload();
            return true;
          }}
        >
          <ProFormText name="release_version" label="目标版本" rules={[{ required: true }]} />
        </ModalForm>,
        <a
          key="uninstall"
          onClick={async () => {
            await createUninstallJob(r.id, '管理员下发卸载');
            message.success('卸载任务已下发（pending）');
            actionRef.current?.reload();
          }}
        >
          卸载
        </a>,
        <a
          key="revoke"
          style={{ color: '#c0392b' }}
          onClick={async () => {
            await revokeEndpoint(r.id, '管理员撤销');
            message.success('已撤销设备证书');
            actionRef.current?.reload();
          }}
        >
          撤销
        </a>,
      ],
    },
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
          <Button key="install" type="primary" onClick={() => setInstallOpen(true)}>
            注册并安装 Agent
          </Button>,
        ]}
      />
      <InstallAgentDrawer open={installOpen} onClose={() => setInstallOpen(false)} />
    </>
  );
}
