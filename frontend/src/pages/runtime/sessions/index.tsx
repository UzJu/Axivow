import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { Link } from '@umijs/max';
import { Tag } from 'antd';
import { listSessions } from '@/services/ant-design-pro/api';
import type { Session } from '@/services/ant-design-pro/api';

const statusColor: Record<string, string> = { active: 'green', resumed: 'blue', ended: 'default', stale: 'orange' };

export default function RuntimeSessionsPage() {
  const columns: ProColumns<Session>[] = [
    {
      title: '会话',
      dataIndex: 'id',
      render: (_, r) => <Link to={`/runtime/sessions/${r.id}`}>{r.id.slice(0, 8)}</Link>,
    },
    { title: '产品', dataIndex: 'agent_product' },
    { title: '状态', dataIndex: 'status', render: (_, r) => <Tag color={statusColor[r.status] ?? 'default'}>{r.status}</Tag> },
    { title: 'OS 用户', dataIndex: 'os_user_id', search: false },
    { title: '工作目录', dataIndex: 'cwd', search: false },
    { title: '开始时间', dataIndex: 'started_at', valueType: 'dateTime', search: false },
  ];

  return (
    <ProTable<Session>
      headerTitle="Runtime Session"
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listSessions();
        return { data: data.items, success: true, total: data.items.length };
      }}
    />
  );
}
