import { QuestionCircleOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Empty,
  Flex,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import type { SensitiveEventListPage } from '@/services/axivow/sensitive-events';
import {
  categoryColor,
  categoryLabel,
  eventName,
  eventSeverity,
  InlineExcerpt,
  riskColor,
  type SensitiveEventView,
  severityLabel,
  shortId,
} from './shared';

function HitSummary({ event }: { event: SensitiveEventView }) {
  const intl = useIntl();
  const excerpt = event.excerpts[0];
  if (excerpt) {
    return <InlineExcerpt excerpt={excerpt} product={event.agent_product} />;
  }
  if (event.detections.length) {
    const fields = event.detections
      .map((item) => item.field)
      .filter(Boolean)
      .slice(0, 2);
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.runtime.dataEvents.hitPositionOnly',
          defaultMessage: '仅上报命中位置',
        })}
        {fields.length
          ? intl.formatMessage(
              {
                id: 'pages.runtime.dataEvents.hitFields',
                defaultMessage: '：{fields}',
              },
              {
                fields: fields.join(
                  intl.formatMessage({
                    id: 'pages.runtime.dataEvents.listSeparator',
                    defaultMessage: '、',
                  }),
                ),
              },
            )
          : ''}
      </Typography.Text>
    );
  }
  return (
    <Typography.Text type="secondary">
      {event.categories.length
        ? intl.formatMessage({
            id: 'pages.runtime.dataEvents.categoriesOnly',
            defaultMessage: '仅上报分类，无字段级片段',
          })
        : intl.formatMessage({
            id: 'pages.runtime.dataEvents.noHitDetail',
            defaultMessage: '未上报命中详情',
          })}
    </Typography.Text>
  );
}

function EventNameCell({ event }: { event: SensitiveEventView }) {
  const friendly = eventName(event.native_event_name);
  const mapped = friendly !== event.native_event_name;
  return (
    <Flex vertical gap={2} className="ev-event-cell">
      <Flex gap={6} wrap align="center">
        <Typography.Text strong>
          {mapped ? friendly : event.native_event_name}
        </Typography.Text>
        {mapped ? (
          <Typography.Text type="secondary" code>
            {event.native_event_name}
          </Typography.Text>
        ) : null}
      </Flex>
      <HitSummary event={event} />
    </Flex>
  );
}

function EndpointCell({ event }: { event: SensitiveEventView }) {
  const intl = useIntl();
  if (!event.endpoint_id) {
    return (
      <Flex vertical gap={2}>
        <Typography.Text>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.unassignedEndpoint',
            defaultMessage: '未归属终端',
          })}
        </Typography.Text>
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.unassignedEndpointNote',
            defaultMessage: '网关或旧版 Agent，不计入终端汇总',
          })}
        </Typography.Text>
      </Flex>
    );
  }
  return (
    <Flex vertical gap={2}>
      <Typography.Text strong>
        {event.hostname ||
          intl.formatMessage({
            id: 'pages.runtime.dataEvents.unnamedEndpoint',
            defaultMessage: '未命名终端',
          })}
      </Typography.Text>
      <Typography.Text type="secondary">
        {endpointOwnerText(event.endpoint_owner)
          ? intl.formatMessage(
              {
                id: 'component.endpointIdentity.owner',
                defaultMessage: '归属：{owner}',
              },
              { owner: endpointOwnerText(event.endpoint_owner) },
            )
          : intl.formatMessage({
              id: 'component.endpointIdentity.unregistered',
              defaultMessage: '归属：未登记',
            })}
      </Typography.Text>
      <Typography.Text type="secondary">
        ID {shortId(event.endpoint_id)} ·{' '}
        {event.agent_product ||
          intl.formatMessage({
            id: 'pages.runtime.dataEvents.agentNotReported',
            defaultMessage: 'Agent 未上报',
          })}
      </Typography.Text>
    </Flex>
  );
}

export default function EventList({
  page,
  pageNumber,
  loading,
  error,
  onRetry,
  onOpen,
  onPageChange,
}: {
  page: SensitiveEventListPage;
  pageNumber: number;
  loading: boolean;
  error: string | null;
  onRetry: () => void;
  onOpen: (event: SensitiveEventView) => void;
  onPageChange: (page: number, pageSize: number) => void;
}) {
  const intl = useIntl();
  const columns: ColumnsType<SensitiveEventView> = [
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.column.time',
        defaultMessage: '时间',
      }),
      key: 'time',
      width: 172,
      render: (_, event) => (
        <Tooltip title={dayjs(event.observed_at).format('YYYY-MM-DD HH:mm:ss')}>
          <Typography.Text
            style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}
          >
            {dayjs(event.observed_at).format('MM-DD HH:mm:ss')}
          </Typography.Text>
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.column.categories',
        defaultMessage: '敏感分类',
      }),
      key: 'categories',
      width: 190,
      render: (_, event) =>
        event.categories.length ? (
          <Space size={[4, 4]} wrap>
            {event.categories.map((category) => (
              <Tooltip key={category} title={category}>
                <Tag color={categoryColor(category)}>
                  {categoryLabel(category)}
                </Tag>
              </Tooltip>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.uncategorized',
              defaultMessage: '未分类',
            })}
          </Typography.Text>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.column.event',
        defaultMessage: '事件与命中位置',
      }),
      key: 'event',
      render: (_, event) => <EventNameCell event={event} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.column.endpoint',
        defaultMessage: '终端 / Agent',
      }),
      key: 'endpoint',
      width: 230,
      render: (_, event) => <EndpointCell event={event} />,
    },
    {
      title: (
        <Space size={4}>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.column.risk',
            defaultMessage: '风险',
          })}
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.runtime.dataEvents.riskTooltip',
              defaultMessage:
                '按命中分类的最高默认级别推导；策略携带 severity 后以服务端值为准。',
            })}
          >
            <QuestionCircleOutlined />
          </Tooltip>
        </Space>
      ),
      key: 'risk',
      width: 86,
      render: (_, event) => {
        if (!event.categories.length) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        const level = eventSeverity(event.categories);
        return (
          <Tag color={riskColor(event.categories)}>{severityLabel[level]}</Tag>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.column.action',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 92,
      render: (_, event) => (
        <Button type="link" size="small" onClick={() => onOpen(event)}>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.viewEvidence',
            defaultMessage: '查看证据',
          })}
        </Button>
      ),
    },
  ];

  if (error) {
    return (
      <Alert
        type="error"
        showIcon
        title={intl.formatMessage({
          id: 'pages.runtime.dataEvents.queryFailedTitle',
          defaultMessage: '敏感事件查询失败',
        })}
        description={error}
        action={
          <Button onClick={onRetry}>
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.retry',
              defaultMessage: '重试',
            })}
          </Button>
        }
      />
    );
  }

  return (
    <Flex vertical gap={8}>
      <Table<SensitiveEventView>
        rowKey="event_id"
        size="small"
        columns={columns}
        dataSource={page.items}
        loading={loading}
        scroll={{ x: 1040 }}
        pagination={{
          current: pageNumber,
          pageSize: page.limit,
          total: page.total,
          showSizeChanger: true,
          pageSizeOptions: [10, 20, 50, 100],
          showTotal: (total) =>
            intl.formatMessage(
              {
                id: 'pages.runtime.dataEvents.totalEvents',
                defaultMessage: '共 {total} 条事件',
              },
              { total },
            ),
          onChange: onPageChange,
        }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description={intl.formatMessage({
                id: 'pages.runtime.dataEvents.empty',
                defaultMessage: '没有符合筛选条件的敏感事件',
              })}
            />
          ),
        }}
      />
      <Typography.Text type="secondary">
        {intl.formatMessage(
          {
            id: 'pages.runtime.dataEvents.footer',
            defaultMessage: '按最近命中排序，共 {total} 条事件。',
          },
          { total: page.total },
        )}
      </Typography.Text>
    </Flex>
  );
}
