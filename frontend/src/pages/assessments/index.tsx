import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Alert, Button, Tag } from 'antd';
import { PagedFooter } from '@/components/PagedFooter';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { AssessmentRun } from '@/services/ant-design-pro/api';
import { listAssessmentsPage } from '@/services/ant-design-pro/api';

const PAGE_SIZE = 20;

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
  const paged = usePagedList<AssessmentRun>({
    key: '',
    fetcher: (cursor) => listAssessmentsPage({ cursor, limit: PAGE_SIZE }),
  });
  const columns: ProColumns<AssessmentRun>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.assessments.col.state',
        defaultMessage: '状态',
      }),
      dataIndex: 'state',
      render: (_, r) => (
        <Tag color={stateColor[r.state] ?? 'default'}>{r.state}</Tag>
      ),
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
    <>
      {paged.error ? (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 12 }}
          title={intl.formatMessage({
            id: 'pages.assessments.alert.loadTitle',
            defaultMessage: '评估任务加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.assessments.alert.loadDesc',
              defaultMessage: '{note}当前列表不完整，不代表没有更多任务。',
            },
            { note: pagedFailureNote(paged.error, paged.lastSuccessAt) },
          )}
          action={
            <Button size="small" onClick={paged.reload}>
              {intl.formatMessage({
                id: 'common.action.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
        />
      ) : null}
      <ProTable<AssessmentRun>
        headerTitle={intl.formatMessage({
          id: 'pages.assessments.title',
          defaultMessage: '评估任务',
        })}
        rowKey="id"
        search={false}
        options={false}
        loading={paged.loading}
        dataSource={paged.items}
        pagination={false}
        columns={columns}
      />
      <PagedFooter
        list={paged}
        pageSize={PAGE_SIZE}
        style={{ marginTop: 12 }}
      />
    </>
  );
}
