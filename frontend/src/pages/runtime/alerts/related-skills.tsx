import { Link, useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  Flex,
  Listy,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useState } from 'react';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import type {
  AlertRelatedSkill,
  AlertRelatedSkills as AlertRelatedSkillsResponse,
  UnmatchedSkillName,
} from '@/services/axivow/skill-linkage';
import { getAlertRelatedSkills } from '@/services/axivow/skill-linkage';
import { formatAlertTime } from './model';

/**
 * 告警 → Skill 的反向关联。匹配必须同时满足：告警会话内确有
 * PreToolUse / tool_name='Skill' 的调用、tool_input.skill 精确同名、且该
 * 端点已观测到该 Skill 资产。同会话出现不是因果证据。
 */
export default function AlertRelatedSkills({ alertId }: { alertId: string }) {
  const intl = useIntl();
  const [data, setData] = useState<AlertRelatedSkillsResponse>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    getAlertRelatedSkills(alertId, 20)
      .then((result) => {
        if (!cancelled) setData(result);
      })
      .catch(() => {
        if (!cancelled)
          setError(
            intl.formatMessage({
              id: 'pages.runtime.alerts.relatedSkills.loadFailed',
              defaultMessage:
                '关联 Skill 加载失败，可能已过保留期或无访问权限。',
            }),
          );
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [alertId, retry, intl]);

  return (
    <Card
      size="small"
      title={intl.formatMessage({
        id: 'pages.runtime.alerts.relatedSkills.title',
        defaultMessage: '关联 Skill 资产',
      })}
      extra={
        <Button
          size="small"
          loading={loading}
          onClick={() => setRetry((n) => n + 1)}
        >
          {intl.formatMessage({
            id: 'pages.runtime.alerts.relatedSkills.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      }
    >
      <Flex vertical gap={12}>
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.alerts.relatedSkills.intro',
            defaultMessage:
              '按告警会话内的 Skill 调用名称，与同一终端上已观测的 Skill 资产做精确匹配；仅作为排查线索。',
          })}
        </Typography.Text>
        {error ? (
          <Alert
            type="warning"
            showIcon
            title={error}
            action={
              <Button onClick={() => setRetry((n) => n + 1)}>
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.relatedSkills.retry',
                  defaultMessage: '重试',
                })}
              </Button>
            }
          />
        ) : null}
        {loading && !data ? (
          <Typography.Text type="secondary" role="status">
            {intl.formatMessage({
              id: 'pages.runtime.alerts.relatedSkills.loading',
              defaultMessage: '正在加载关联 Skill…',
            })}
          </Typography.Text>
        ) : null}
        {data ? (
          <Flex vertical gap={16}>
            <Typography.Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.alerts.relatedSkills.notCausal',
                  defaultMessage: '关联不代表因果。{note}',
                },
                { note: data.note },
              )}
            </Typography.Text>
            <Flex vertical gap={4}>
              <Typography.Text strong>
                {intl.formatMessage({
                  id: 'pages.runtime.alerts.relatedSkills.basis',
                  defaultMessage: '匹配依据',
                })}
              </Typography.Text>
              <Listy
                items={data.basis}
                rowKey={(item) => item}
                itemRender={(item) => <Typography.Text>{item}</Typography.Text>}
              />
            </Flex>
            <Flex vertical gap={8}>
              <Flex justify="space-between" align="center" gap={12} wrap>
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.relatedSkills.matchedTitle',
                    defaultMessage: '已确认的 Skill 资产',
                  })}
                </Typography.Text>
                <Typography.Text type="secondary">
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.alerts.relatedSkills.itemCount',
                      defaultMessage: '{count} 项',
                    },
                    { count: data.matched.length },
                  )}
                </Typography.Text>
              </Flex>
              <Table<AlertRelatedSkill>
                rowKey={(item) => `${item.session_id ?? ''}:${item.asset_id}`}
                size="small"
                loading={loading}
                dataSource={data.matched}
                pagination={false}
                scroll={{ x: 760 }}
                columns={[
                  {
                    title: 'Skill',
                    key: 'skill',
                    render: (_, item) => (
                      <Flex vertical gap={2}>
                        <Space size={4} wrap>
                          <Typography.Text strong>{item.name}</Typography.Text>
                          {item.version ? <Tag>{item.version}</Tag> : null}
                          {item.ambiguous ? (
                            <Tag color="gold">
                              {intl.formatMessage({
                                id: 'pages.runtime.alerts.relatedSkills.ambiguous',
                                defaultMessage: '同名多资产',
                              })}
                            </Tag>
                          ) : null}
                        </Space>
                        {item.source_path ? (
                          <Typography.Text code>
                            {item.source_path}
                          </Typography.Text>
                        ) : (
                          <Typography.Text type="secondary">
                            {intl.formatMessage({
                              id: 'pages.runtime.alerts.relatedSkills.pathNotReported',
                              defaultMessage: '安装路径未上报',
                            })}
                          </Typography.Text>
                        )}
                      </Flex>
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.runtime.alerts.relatedSkills.endpoint',
                      defaultMessage: '终端',
                    }),
                    key: 'endpoint',
                    render: (_, item) => (
                      <Flex vertical gap={0}>
                        <Link
                          to={`/inventory/endpoints?endpoint=${encodeURIComponent(item.endpoint_id)}`}
                        >
                          {item.endpoint_hostname || item.endpoint_id}
                        </Link>
                        <Typography.Text
                          type="secondary"
                          style={{ fontSize: 12 }}
                        >
                          {endpointOwnerText(item.endpoint_owner)
                            ? intl.formatMessage(
                                {
                                  id: 'component.endpointIdentity.owner',
                                  defaultMessage: '归属：{owner}',
                                },
                                {
                                  owner: endpointOwnerText(
                                    item.endpoint_owner,
                                  ),
                                },
                              )
                            : intl.formatMessage({
                                id: 'component.endpointIdentity.unregistered',
                                defaultMessage: '归属：未登记',
                              })}
                        </Typography.Text>
                      </Flex>
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.runtime.alerts.relatedSkills.session',
                      defaultMessage: '会话',
                    }),
                    key: 'session',
                    render: (_, item) =>
                      item.session_id ? (
                        <Link
                          to={`/runtime/sessions/${encodeURIComponent(item.session_id)}`}
                        >
                          {item.native_session_id || item.session_id}
                        </Link>
                      ) : (
                        item.native_session_id ||
                        intl.formatMessage({
                          id: 'pages.runtime.alerts.relatedSkills.noInternalSession',
                          defaultMessage: '未关联内部会话',
                        })
                      ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.runtime.alerts.relatedSkills.invocations',
                      defaultMessage: '调用',
                    }),
                    key: 'invocations',
                    render: (_, item) => (
                      <Flex vertical gap={0}>
                        <Typography.Text>
                          {intl.formatMessage(
                            {
                              id: 'pages.runtime.alerts.relatedSkills.times',
                              defaultMessage: '{count} 次',
                            },
                            { count: item.invocation_count },
                          )}
                        </Typography.Text>
                        <Typography.Text type="secondary">
                          {formatAlertTime(item.last_invoked_at)}
                        </Typography.Text>
                      </Flex>
                    ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.runtime.alerts.relatedSkills.sessionAlerts',
                      defaultMessage: '会话告警',
                    }),
                    dataIndex: 'alert_count',
                    render: (value: number) =>
                      intl.formatMessage(
                        {
                          id: 'pages.runtime.alerts.relatedSkills.alertCount',
                          defaultMessage: '{count} 条',
                        },
                        { count: value },
                      ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.runtime.alerts.relatedSkills.basis',
                      defaultMessage: '匹配依据',
                    }),
                    key: 'evidence',
                    render: (_, item) => (
                      <Flex vertical gap={4}>
                        <Listy
                          items={item.evidence}
                          rowKey={(evidence) => evidence}
                          itemRender={(evidence) => (
                            <Typography.Text code>{evidence}</Typography.Text>
                          )}
                        />
                        {item.ambiguous && item.candidates?.length ? (
                          <Flex vertical gap={2}>
                            <Typography.Text type="warning">
                              {intl.formatMessage({
                                id: 'pages.runtime.alerts.relatedSkills.candidates',
                                defaultMessage: '候选资产（未自动选择）',
                              })}
                            </Typography.Text>
                            <Listy
                              items={item.candidates}
                              rowKey={(candidate) => candidate.asset_id}
                              itemRender={(candidate) => (
                                <Typography.Text code>
                                  {candidate.source_path || candidate.asset_id}
                                </Typography.Text>
                              )}
                            />
                          </Flex>
                        ) : null}
                      </Flex>
                    ),
                  },
                ]}
                locale={{
                  emptyText: intl.formatMessage({
                    id: 'pages.runtime.alerts.relatedSkills.matchedEmpty',
                    defaultMessage:
                      '未找到能确认的 Skill 资产。这不表示会话未调用 Skill，可能是资产未观测、名称不一致或不在当前终端。',
                  }),
                }}
              />
            </Flex>
            <Flex vertical gap={8}>
              <Flex justify="space-between" align="center" gap={12} wrap>
                <Typography.Text strong>
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.relatedSkills.unmatchedTitle',
                    defaultMessage: '未匹配到已观测资产的 Skill 名称',
                  })}
                </Typography.Text>
                <Typography.Text type="secondary">
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.alerts.relatedSkills.itemCount',
                      defaultMessage: '{count} 项',
                    },
                    { count: data.unmatched.length },
                  )}
                </Typography.Text>
              </Flex>
              {data.unmatched.length ? (
                <Table<UnmatchedSkillName>
                  rowKey={(item) => `${item.endpoint_id ?? ''}:${item.name}`}
                  size="small"
                  dataSource={data.unmatched}
                  pagination={false}
                  scroll={{ x: 600 }}
                  columns={[
                    {
                      title: intl.formatMessage({
                        id: 'pages.runtime.alerts.relatedSkills.skillName',
                        defaultMessage: 'Skill 名称',
                      }),
                      dataIndex: 'name',
                    },
                    {
                      title: intl.formatMessage({
                        id: 'pages.runtime.alerts.relatedSkills.endpoint',
                        defaultMessage: '终端',
                      }),
                      key: 'endpoint',
                      render: (_, item) => {
                        const endpoint =
                          item.endpoint_hostname || item.endpoint_id;
                        if (!endpoint) {
                          return intl.formatMessage({
                            id: 'pages.runtime.alerts.common.notReported',
                            defaultMessage: '未上报',
                          });
                        }
                        return (
                          <Flex vertical gap={0}>
                            <span>{endpoint}</span>
                            <Typography.Text
                              type="secondary"
                              style={{ fontSize: 12 }}
                            >
                              {endpointOwnerText(item.endpoint_owner)
                                ? intl.formatMessage(
                                    {
                                      id: 'component.endpointIdentity.owner',
                                      defaultMessage: '归属：{owner}',
                                    },
                                    {
                                      owner: endpointOwnerText(
                                        item.endpoint_owner,
                                      ),
                                    },
                                  )
                                : intl.formatMessage({
                                    id: 'component.endpointIdentity.unregistered',
                                    defaultMessage: '归属：未登记',
                                  })}
                            </Typography.Text>
                          </Flex>
                        );
                      },
                    },
                    {
                      title: intl.formatMessage({
                        id: 'pages.runtime.alerts.relatedSkills.invocations',
                        defaultMessage: '调用',
                      }),
                      key: 'invocations',
                      render: (_, item) => (
                        <Flex vertical gap={0}>
                          <Typography.Text>
                            {intl.formatMessage(
                              {
                                id: 'pages.runtime.alerts.relatedSkills.times',
                                defaultMessage: '{count} 次',
                              },
                              { count: item.invocation_count },
                            )}
                          </Typography.Text>
                          <Typography.Text type="secondary">
                            {formatAlertTime(item.last_invoked_at)}
                          </Typography.Text>
                        </Flex>
                      ),
                    },
                    {
                      title: intl.formatMessage({
                        id: 'pages.runtime.alerts.relatedSkills.unmatchedReason',
                        defaultMessage: '未匹配原因',
                      }),
                      dataIndex: 'reason',
                    },
                  ]}
                  locale={{
                    emptyText: intl.formatMessage({
                      id: 'pages.runtime.alerts.relatedSkills.unmatchedEmpty',
                      defaultMessage: '没有未匹配的 Skill 名称。',
                    }),
                  }}
                />
              ) : (
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.runtime.alerts.relatedSkills.unmatchedEmpty',
                    defaultMessage: '没有未匹配的 Skill 名称。',
                  })}
                </Typography.Text>
              )}
            </Flex>
          </Flex>
        ) : null}
      </Flex>
    </Card>
  );
}
