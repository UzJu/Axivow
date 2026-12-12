import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { Link, useIntl } from '@umijs/max';
import { Alert, Button, Tag } from 'antd';
import { PagedFooter } from '@/components/PagedFooter';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { Finding } from '@/services/ant-design-pro/api';
import { listFindingsPage } from '@/services/ant-design-pro/api';

const PAGE_SIZE = 20;

const severityColor: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'cyan',
  info: 'default',
};

export default function FindingsPage() {
  const intl = useIntl();
  const paged = usePagedList<Finding>({
    key: '',
    fetcher: (cursor) => listFindingsPage({ cursor, limit: PAGE_SIZE }),
  });
  const columns: ProColumns<Finding>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.findings.col.category',
        defaultMessage: '类别',
      }),
      dataIndex: 'category',
    },
    {
      title: intl.formatMessage({
        id: 'pages.findings.col.severity',
        defaultMessage: '严重度',
      }),
      dataIndex: 'severity',
      render: (_, r) => (
        <Tag color={severityColor[r.severity]}>{r.severity}</Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.findings.col.detector',
        defaultMessage: '检测器',
      }),
      dataIndex: 'detector',
    },
    {
      title: intl.formatMessage({
        id: 'pages.findings.col.evidenceLocation',
        defaultMessage: '证据位置',
      }),
      dataIndex: 'file',
      render: (_, r) => (
        <Link to={`/skills/${r.asset_id}`}>
          {r.file}
          {r.line ? `:${r.line}` : ''}
        </Link>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.findings.col.state',
        defaultMessage: '状态',
      }),
      dataIndex: 'state',
    },
    {
      title: intl.formatMessage({
        id: 'pages.findings.col.impact',
        defaultMessage: '影响',
      }),
      dataIndex: 'impact',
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
            id: 'pages.findings.alert.loadTitle',
            defaultMessage: '检测发现加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.findings.alert.loadDesc',
              defaultMessage: '{note}当前列表不完整，不代表没有更多发现。',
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
      <ProTable<Finding>
        headerTitle={intl.formatMessage({
          id: 'pages.findings.title',
          defaultMessage: '检测发现',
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
