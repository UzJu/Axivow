import { DesktopOutlined } from '@ant-design/icons';
import { getIntl, getLocale, Link, useIntl } from '@umijs/max';
import { Alert, Button, Space, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { productName } from '@/components/AIInventory/model';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import type {
  SkillRuntimeInvocation,
  SkillRuntimeInvocationPage,
} from '@/services/axivow/skill-linkage';
import { listSkillRuntimeInvocations } from '@/services/axivow/skill-linkage';
import styles from './style.module.less';

function formatTime(value?: string) {
  if (!value) return '—';
  return new Date(value).toLocaleString(getLocale(), { hour12: false });
}

function statusTag(status: string) {
  const intl = getIntl();
  const messages: Record<string, { id: string; defaultMessage: string }> = {
    active: {
      id: 'pages.skills.detail.session.active',
      defaultMessage: '进行中',
    },
    resumed: {
      id: 'pages.skills.detail.session.resumed',
      defaultMessage: '已恢复',
    },
    ended: {
      id: 'pages.skills.detail.session.ended',
      defaultMessage: '已结束',
    },
  };
  const message = messages[status];
  const label = message
    ? intl.formatMessage(message)
    : status ||
      intl.formatMessage({
        id: 'pages.skills.detail.session.unknown',
        defaultMessage: '未知',
      });
  if (status === 'active' || status === 'resumed') {
    return <Tag color="green">{label}</Tag>;
  }
  if (status === 'ended') return <Tag>{label}</Tag>;
  return <Tag color="blue">{label}</Tag>;
}

/**
 * Skill 详情的运行时调用记录。只展示能确认的证据：该 Skill 已在终端被
 * 观测到（state=observed），且事件 tool_input.skill 与名称精确相等。
 * 空态不能解读为“未使用”。
 */
export default function RuntimeInvocations({ assetId }: { assetId: string }) {
  const intl = useIntl();
  const [data, setData] = useState<SkillRuntimeInvocationPage>();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(5);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    setPage(1);
  }, [assetId]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    listSkillRuntimeInvocations(assetId, {
      limit: pageSize,
      offset: (page - 1) * pageSize,
    })
      .then((result) => {
        if (!cancelled) setData(result);
      })
      .catch(() => {
        if (!cancelled)
          setError(
            getIntl().formatMessage({
              id: 'pages.skills.detail.invocationsLoadFailed',
              defaultMessage: '运行时调用记录加载失败',
            }),
          );
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [assetId, page, pageSize, retry]);

  const items = data?.items ?? [];
  const total = data?.total ?? 0;

  return (
    <section className={styles.panel}>
      <div className={styles.panelHead}>
        <h2>
          {intl.formatMessage({
            id: 'pages.skills.detail.runtimeInvocations',
            defaultMessage: '运行时调用记录',
          })}
        </h2>
        <span>
          {loading
            ? intl.formatMessage({
                id: 'pages.skills.detail.loadingShort',
                defaultMessage: '加载中',
              })
            : intl.formatMessage(
                {
                  id: 'pages.skills.detail.sessionTotal',
                  defaultMessage: '{total} 个会话',
                },
                { total },
              )}
        </span>
      </div>
      <div className={styles.panelBody}>
        <Typography.Paragraph type="secondary" style={{ marginTop: 0 }}>
          {intl.formatMessage({
            id: 'pages.skills.detail.invocationsNote',
            defaultMessage:
              '仅统计该 Skill 已在终端被观测到时发生的调用；未观测或已移除的终端不参与匹配，同会话出现也不代表调用成功。',
          })}
        </Typography.Paragraph>
        {error ? (
          <Alert
            type="warning"
            showIcon
            title={error}
            action={
              <Button onClick={() => setRetry((value) => value + 1)}>
                {intl.formatMessage({
                  id: 'pages.skills.detail.retry',
                  defaultMessage: '重试',
                })}
              </Button>
            }
          />
        ) : null}
        {!loading && !error && total === 0 ? (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.skills.detail.noInvocations',
              defaultMessage: '未发现可确认的运行时调用，不代表未使用。',
            })}
          </Typography.Text>
        ) : null}
        {total > 0 || loading ? (
          <Table<SkillRuntimeInvocation>
            rowKey="session_id"
            size="small"
            loading={loading}
            dataSource={items}
            scroll={{ x: 640 }}
            pagination={{
              current: page,
              pageSize,
              total,
              showSizeChanger: false,
              onChange: (nextPage, nextPageSize) => {
                setPage(nextPage);
                setPageSize(nextPageSize);
              },
            }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'component.assetObservations.col.endpoint',
                  defaultMessage: '终端',
                }),
                key: 'endpoint',
                render: (_, item) => (
                  <Space orientation="vertical" size={0}>
                    <Link
                      to={`/inventory/endpoints?endpoint=${encodeURIComponent(item.endpoint_id)}`}
                    >
                      <DesktopOutlined />{' '}
                      {item.endpoint_hostname || item.endpoint_id}
                    </Link>
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {endpointOwnerText(item.endpoint_owner)
                        ? intl.formatMessage(
                            {
                              id: 'component.endpointIdentity.owner',
                              defaultMessage: '归属：{owner}',
                            },
                            { owner: endpointOwnerText(item.endpoint_owner) },
                          )
                        : intl.formatMessage({
                            id: 'component.endpointIdentity.unregistered',
                            defaultMessage: '归属：未登记',
                          })}
                    </Typography.Text>
                  </Space>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.skills.detail.col.agentProduct',
                  defaultMessage: 'Agent 产品',
                }),
                dataIndex: 'agent_product',
                render: (value?: string) =>
                  value
                    ? productName(value)
                    : intl.formatMessage({
                        id: 'pages.skills.detail.productMissing',
                        defaultMessage: '产品未上报',
                      }),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.skills.detail.col.session',
                  defaultMessage: '会话',
                }),
                key: 'session',
                render: (_, item) => (
                  <Link
                    to={`/runtime/sessions/${encodeURIComponent(item.session_id)}`}
                  >
                    {item.native_session_id || item.session_id}
                  </Link>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.skills.detail.col.status',
                  defaultMessage: '状态',
                }),
                dataIndex: 'session_status',
                render: (value: string) => statusTag(value),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.skills.detail.col.lastInvocation',
                  defaultMessage: '最近调用',
                }),
                dataIndex: 'last_invoked_at',
                render: formatTime,
              },
              {
                title: intl.formatMessage({
                  id: 'pages.skills.detail.col.invocations',
                  defaultMessage: '调用次数',
                }),
                key: 'invocation',
                render: (_, item) => (
                  <Space size={4} wrap>
                    <Tag color="success">
                      {intl.formatMessage(
                        {
                          id: 'pages.skills.detail.loadedCount',
                          defaultMessage: '已加载 {count}',
                        },
                        { count: item.invocation_count ?? 0 },
                      )}
                    </Tag>
                    {item.failed_count ? (
                      <Tag color="error">
                        {intl.formatMessage(
                          {
                            id: 'pages.skills.detail.failedCount',
                            defaultMessage: '失败 {count}',
                          },
                          { count: item.failed_count },
                        )}
                      </Tag>
                    ) : null}
                    {item.attempted_count ? (
                      <Tag>
                        {intl.formatMessage(
                          {
                            id: 'pages.skills.detail.attemptedCount',
                            defaultMessage: '尝试 {count}',
                          },
                          { count: item.attempted_count },
                        )}
                      </Tag>
                    ) : null}
                  </Space>
                ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.skills.detail.col.alerts',
                  defaultMessage: '告警',
                }),
                dataIndex: 'alert_count',
                render: (value: number, item) => {
                  if (!value) return 0;
                  const target = item.native_session_id
                    ? `/runtime/alerts?session_id=${encodeURIComponent(item.native_session_id)}`
                    : `/runtime/alerts?endpoint_id=${encodeURIComponent(item.endpoint_id)}`;
                  return (
                    <Link to={target}>
                      {intl.formatMessage(
                        {
                          id: 'pages.skills.detail.alertCount',
                          defaultMessage: '{count} 条',
                        },
                        { count: value },
                      )}
                    </Link>
                  );
                },
              },
            ]}
            locale={{
              emptyText: intl.formatMessage({
                id: 'pages.skills.detail.emptyInvocations',
                defaultMessage: '当前页没有可确认的运行时调用。',
              }),
            }}
          />
        ) : null}
      </div>
    </section>
  );
}
