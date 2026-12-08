import type { ActionType, ProColumns } from '@ant-design/pro-components';
import { ModalForm, ProFormText, ProTable } from '@ant-design/pro-components';
import { Link, useIntl } from '@umijs/max';
import { Button, Tag } from 'antd';
import { useRef } from 'react';
import type { Policy } from '@/services/ant-design-pro/api';
import { createPolicy, listPolicies } from '@/services/ant-design-pro/api';

export default function PoliciesPage() {
  const intl = useIntl();
  const actionRef = useRef<ActionType>(undefined);

  const columns: ProColumns<Policy>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.policies.name',
        defaultMessage: '名称',
      }),
      dataIndex: 'name',
      render: (_, r) => (
        <Link to={`/governance/policies/${r.id}`}>{r.name}</Link>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.policies.mode',
        defaultMessage: '模式',
      }),
      dataIndex: 'mode',
      render: (_, r) => (
        <Tag color={r.mode === 'block' ? 'red' : 'blue'}>
          {intl.formatMessage(
            r.mode === 'block'
              ? {
                  id: 'pages.policies.modeBlock',
                  defaultMessage: '拦截',
                }
              : {
                  id: 'pages.policies.modeObserve',
                  defaultMessage: '观察',
                },
          )}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.policies.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      render: (_, r) => <Tag>{r.status}</Tag>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.policies.currentRevision',
        defaultMessage: '当前版本',
      }),
      dataIndex: 'current_revision',
      search: false,
    },
  ];

  return (
    <ProTable<Policy>
      headerTitle={intl.formatMessage({
        id: 'pages.policies.headerTitle',
        defaultMessage: '策略观察/拦截',
      })}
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
          title={intl.formatMessage({
            id: 'pages.policies.createTitle',
            defaultMessage: '新建策略',
          })}
          trigger={
            <Button type="primary">
              {intl.formatMessage({
                id: 'pages.policies.createTitle',
                defaultMessage: '新建策略',
              })}
            </Button>
          }
          onFinish={async (values) => {
            await createPolicy((values as { name: string }).name);
            actionRef.current?.reload();
            return true;
          }}
        >
          <ProFormText
            name="name"
            label={intl.formatMessage({
              id: 'pages.policies.nameLabel',
              defaultMessage: '策略名称',
            })}
            rules={[{ required: true }]}
          />
        </ModalForm>,
      ]}
    />
  );
}
