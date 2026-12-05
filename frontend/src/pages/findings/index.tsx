import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { Link, useIntl } from '@umijs/max';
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
  const intl = useIntl();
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
      render: (_, r) => <Tag color={severityColor[r.severity]}>{r.severity}</Tag>,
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
    <ProTable<Finding>
      headerTitle={intl.formatMessage({
        id: 'pages.findings.title',
        defaultMessage: '检测发现',
      })}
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
