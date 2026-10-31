import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { listAudit } from '@/services/ant-design-pro/api';
import type { AuditRecord } from '@/services/ant-design-pro/api';

export default function AuditPage() {
  const columns: ProColumns<AuditRecord>[] = [
    { title: '动作', dataIndex: 'action' },
    { title: '目标类型', dataIndex: 'target_type' },
    { title: '目标', dataIndex: 'target_id', search: false },
    { title: '执行者', dataIndex: 'actor_id', search: false },
    { title: '结果', dataIndex: 'result', search: false },
    { title: '时间', dataIndex: 'created_at', valueType: 'dateTime', search: false },
  ];

  return (
    <ProTable<AuditRecord>
      headerTitle="审计"
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listAudit();
        return { data: data.items, success: true, total: data.items.length };
      }}
    />
  );
}
