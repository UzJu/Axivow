import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { Link } from '@umijs/max';
import { Tag } from 'antd';
import { listFindings } from '@/services/ant-design-pro/api';
import type { Finding } from '@/services/ant-design-pro/api';

const severityColor: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'cyan',
  info: 'default',
};

export default function FindingsPage() {
  const columns: ProColumns<Finding>[] = [
    { title: '类别', dataIndex: 'category' },
    { title: '严重度', dataIndex: 'severity', render: (_, r) => <Tag color={severityColor[r.severity]}>{r.severity}</Tag> },
    { title: '检测器', dataIndex: 'detector' },
    {
      title: '证据位置',
      dataIndex: 'file',
      render: (_, r) => (
        <Link to={`/skills/${r.asset_id}`}>
          {r.file}
          {r.line ? `:${r.line}` : ''}
        </Link>
      ),
    },
    { title: '状态', dataIndex: 'state' },
    { title: '影响', dataIndex: 'impact', search: false },
  ];

  return (
    <ProTable<Finding>
      headerTitle="检测发现"
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listFindings();
        return { data: data.items, success: true, total: data.items.length };
      }}
    />
  );
}
