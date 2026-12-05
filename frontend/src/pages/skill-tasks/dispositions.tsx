import { useIntl } from '@umijs/max';
import { Empty, Table, Tag } from 'antd';
import type { Disposition } from '@/services/axivow/assessments';
import {
  categoryName,
  findingStateLabels,
} from '../skills/detail/presentation';
export default function Dispositions({ items }: { items: Disposition[] }) {
  const intl = useIntl();
  return (
    <Table<Disposition>
      rowKey="id"
      dataSource={items}
      pagination={{ pageSize: 10, showSizeChanger: false }}
      scroll={{ x: 850 }}
      locale={{
        emptyText: (
          <Empty
            description={intl.formatMessage({
              id: 'pages.skillTasks.dispositions.empty',
              defaultMessage: '尚无处置记录',
            })}
          />
        ),
      }}
      columns={[
        {
          title: intl.formatMessage({
            id: 'pages.skillTasks.dispositions.time',
            defaultMessage: '时间',
          }),
          width: 180,
          render: (_, item) =>
            new Date(item.created_at).toLocaleString(intl.locale),
        },
        {
          title: intl.formatMessage({
            id: 'pages.skillTasks.dispositions.actor',
            defaultMessage: '操作人',
          }),
          dataIndex: 'actor_name',
          width: 120,
        },
        {
          title: intl.formatMessage({
            id: 'pages.skillTasks.dispositions.risk',
            defaultMessage: '风险',
          }),
          render: (_, item) => categoryName(item.category),
        },
        {
          title: intl.formatMessage({
            id: 'pages.skillTasks.dispositions.result',
            defaultMessage: '处理结果',
          }),
          width: 130,
          render: (_, item) => (
            <Tag>
              {findingStateLabels[item.state] ||
                intl.formatMessage({
                  id: 'pages.skillTasks.dispositions.updateNote',
                  defaultMessage: '更新说明',
                })}
            </Tag>
          ),
        },
        {
          title: intl.formatMessage({
            id: 'pages.skillTasks.dispositions.assignee',
            defaultMessage: '负责人',
          }),
          dataIndex: 'assignee_name',
          width: 120,
          render: (value) => value || '—',
        },
        {
          title: intl.formatMessage({
            id: 'pages.skillTasks.dispositions.comment',
            defaultMessage: '处理说明',
          }),
          dataIndex: 'comment',
        },
      ]}
    />
  );
}
