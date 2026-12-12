import type { ProColumns } from '@ant-design/pro-components';
import { ModalForm, ProFormText, ProTable } from '@ant-design/pro-components';
import { Link, useIntl } from '@umijs/max';
import { Alert, Button, Tag } from 'antd';
import { PagedFooter } from '@/components/PagedFooter';
import { pagedFailureNote, usePagedList } from '@/hooks/usePagedList';
import type { Policy } from '@/services/ant-design-pro/api';
import { createPolicy, listPoliciesPage } from '@/services/ant-design-pro/api';

const PAGE_SIZE = 20;

export default function PoliciesPage() {
  const intl = useIntl();
  const paged = usePagedList<Policy>({
    key: '',
    fetcher: (cursor) => listPoliciesPage({ cursor, limit: PAGE_SIZE }),
  });

  const columns: ProColumns<Policy>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.policies.name',
        defaultMessage: '名称',
      }),
      dataIndex: 'name',
      render: (_, r) => (
        <Link to={`/governance/policies/${r.id}`}>{r.name}</Link>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.policies.mode',
        defaultMessage: '模式',
      }),
      dataIndex: 'mode',
      render: (_, r) => (
        <Tag color={r.mode === 'block' ? 'red' : 'blue'}>
          {intl.formatMessage(
            r.mode === 'block'
              ? {
                  id: 'pages.policies.modeBlock',
                  defaultMessage: '拦截',
                }
              : {
                  id: 'pages.policies.modeObserve',
                  defaultMessage: '观察',
                },
          )}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.policies.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      render: (_, r) => <Tag>{r.status}</Tag>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.policies.currentRevision',
        defaultMessage: '当前版本',
      }),
      dataIndex: 'current_revision',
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
            id: 'pages.policies.alert.loadTitle',
            defaultMessage: '策略加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.policies.alert.loadDesc',
              defaultMessage: '{note}当前列表不完整，不代表没有更多策略。',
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
      <ProTable<Policy>
        headerTitle={intl.formatMessage({
          id: 'pages.policies.headerTitle',
          defaultMessage: '策略观察/拦截',
        })}
        rowKey="id"
        search={false}
        options={false}
        loading={paged.loading}
        dataSource={paged.items}
        pagination={false}
        columns={columns}
        toolBarRender={() => [
          <ModalForm
            key="create"
            title={intl.formatMessage({
              id: 'pages.policies.createTitle',
              defaultMessage: '新建策略',
            })}
            trigger={
              <Button type="primary">
                {intl.formatMessage({
                  id: 'pages.policies.createTitle',
                  defaultMessage: '新建策略',
                })}
              </Button>
            }
            onFinish={async (values) => {
              await createPolicy((values as { name: string }).name);
              paged.reload();
              return true;
            }}
          >
            <ProFormText
              name="name"
              label={intl.formatMessage({
                id: 'pages.policies.nameLabel',
                defaultMessage: '策略名称',
              })}
              rules={[{ required: true }]}
            />
          </ModalForm>,
        ]}
      />
      <PagedFooter
        list={paged}
        pageSize={PAGE_SIZE}
        style={{ marginTop: 12 }}
      />
    </>
  );
}
