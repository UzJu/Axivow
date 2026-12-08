import { useIntl } from '@umijs/max';
import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { Tag } from 'antd';
import { listAssessments } from '@/services/ant-design-pro/api';
import type { AssessmentRun } from '@/services/ant-design-pro/api';

const stateColor: Record<string, string> = {
  queued: 'default',
  static_running: 'processing',
  ai_running: 'processing',
  sandbox_pending: 'processing',
  sandbox_running: 'processing',
  completed: 'green',
  partial: 'orange',
  inconclusive: 'gold',
  failed: 'red',
  cancelled: 'default',
};

export default function AssessmentsPage() {
  const intl = useIntl();
  const columns: ProColumns<AssessmentRun>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.assessments.col.state',
        defaultMessage: '状态',
      }),
      dataIndex: 'state',
      render: (_, r) => <Tag color={stateColor[r.state] ?? 'default'}>{r.state}</Tag>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.assessments.col.detectors',
        defaultMessage: '检测器',
      }),
      dataIndex: 'detectors',
      render: (_, r) => (r.detectors ?? []).map((d) => <Tag key={d}>{d}</Tag>),
    },
    {
      title: intl.formatMessage({
        id: 'pages.assessments.col.assetVersion',
        defaultMessage: '资产版本',
      }),
      dataIndex: 'asset_version_id',
      copyable: true,
      ellipsis: true,
      search: false,
    },
    { title: 'Provider', dataIndex: 'provider', search: false },
    {
      title: intl.formatMessage({
        id: 'pages.assessments.col.createdAt',
        defaultMessage: '创建时间',
      }),
      dataIndex: 'created_at',
      valueType: 'dateTime',
      search: false,
    },
    {
      title: intl.formatMessage({
        id: 'pages.assessments.col.completedAt',
        defaultMessage: '完成时间',
      }),
      dataIndex: 'completed_at',
      valueType: 'dateTime',
      search: false,
    },
  ];

  return (
    <ProTable<AssessmentRun>
      headerTitle={intl.formatMessage({
        id: 'pages.assessments.title',
        defaultMessage: '评估任务',
      })}
      rowKey="id"
      search={false}
      pagination={false}
      columns={columns}
      request={async () => {
        const data = await listAssessments();
        return { data: data.items, success: true, total: data.items.length };
      }}
    />
  );
}
