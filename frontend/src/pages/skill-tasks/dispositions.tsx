import { Empty, Table, Tag } from 'antd';
import type { Disposition } from '@/services/axivow/assessments';
import {
  categoryName,
  findingStateLabels,
} from '../skills/detail/presentation';
export default function Dispositions({ items }: { items: Disposition[] }) {
  return (
    <Table<Disposition>
      rowKey="id"
      dataSource={items}
      pagination={{ pageSize: 10, showSizeChanger: false }}
      scroll={{ x: 850 }}
      locale={{ emptyText: <Empty description="尚无处置记录" /> }}
      columns={[
        {
          title: '时间',
          width: 180,
          render: (_, item) =>
            new Date(item.created_at).toLocaleString('zh-CN'),
        },
        { title: '操作人', dataIndex: 'actor_name', width: 120 },
        { title: '风险', render: (_, item) => categoryName(item.category) },
        {
          title: '处理结果',
          width: 130,
          render: (_, item) => (
            <Tag>{findingStateLabels[item.state] || '更新说明'}</Tag>
          ),
        },
        {
          title: '负责人',
          dataIndex: 'assignee_name',
          width: 120,
          render: (value) => value || '—',
        },
        { title: '处理说明', dataIndex: 'comment' },
      ]}
    />
  );
}
