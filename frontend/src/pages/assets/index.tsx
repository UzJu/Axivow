import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { useRef } from 'react';
import type { ActionType } from '@ant-design/pro-components';
import { Link } from '@umijs/max';
import { Button, Tag } from 'antd';
import { approveAsset, listAssets } from '@/services/ant-design-pro/api';
import type { Asset } from '@/services/ant-design-pro/api';

export default function AssetsPage() {
  const actionRef = useRef<ActionType>(undefined);

  const columns: ProColumns<Asset>[] = [
    {
      title: '名称',
      dataIndex: 'name',
      render: (_, r) => (r.asset_type === 'skill' ? <Link to={`/skills/${r.id}`}>{r.name}</Link> : r.name),
    },
    { title: '类型', dataIndex: 'asset_type', render: (_, r) => <Tag>{r.asset_type}</Tag> },
    { title: '观测', dataIndex: 'observed', render: (_, r) => (r.observed ? <Tag color="green">已观测</Tag> : <Tag>未观测</Tag>) },
    {
      title: '审批',
      dataIndex: 'approved',
      render: (_, r) => (
        <Button
          size="small"
          onClick={async () => {
            await approveAsset(r.id, !r.approved);
            actionRef.current?.reload();
          }}
        >
          {r.approved ? '撤销审批' : '批准'}
        </Button>
      ),
    },
  ];

  return (
    <ProTable<Asset>
      headerTitle="AI Agent 资产"
      actionRef={actionRef}
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listAssets();
        return { data: data.items, success: true, total: data.items.length };
      }}
    />
  );
}
