import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { listSessions } from '@/services/ant-design-pro/api';
import type { Session } from '@/services/ant-design-pro/api';

export default function RuntimePage() {
  const columns: ProColumns<Session>[] = [
    { title: '产品', dataIndex: 'agent_product' },
    { title: '状态', dataIndex: 'status' },
    { title: 'OS 用户', dataIndex: 'os_user_id' },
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
