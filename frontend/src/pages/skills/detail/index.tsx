import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { useParams } from '@umijs/max';
import { Tag } from 'antd';
import { listFindings } from '@/services/ant-design-pro/api';
import type { Finding } from '@/services/ant-design-pro/api';

const severityColors: Record<string, string> = {
  critical: '#c0392b',
  high: '#d35400',
  medium: '#b7791f',
  low: '#0e7c7b',
  info: '#7f8c8d',
};

export default function SkillDetailPage() {
  const { id } = useParams<{ id: string }>();

  const columns: ProColumns<Finding>[] = [
    { title: '类别', dataIndex: 'category' },
    { title: '严重度', dataIndex: 'severity', render: (_, r) => <Tag color={severityColors[r.severity]}>{r.severity}</Tag> },
    { title: '检测器', dataIndex: 'detector' },
    { title: '文件', dataIndex: 'file' },
    { title: '状态', dataIndex: 'state' },
    { title: '影响', dataIndex: 'impact', search: false },
  ];

  return (
    <ProTable<Finding>
      headerTitle={`Skill 检测结果（${id ?? ''}）`}
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      params={{ id }}
      request={async (params) => {
        const data = await listFindings(params.id);
        return { data: data.items, success: true, total: data.items.length };
      }}
    />
  );
}
