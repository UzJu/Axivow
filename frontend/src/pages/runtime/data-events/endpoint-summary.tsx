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
import type {
  SensitiveEndpointGroup,
  SensitiveEventSummary,
} from '@/services/axivow/sensitive-events';
import { categoryColor, categoryLabel, shortId } from './shared';

function EndpointCell({ group }: { group: SensitiveEndpointGroup }) {
  const intl = useIntl();
  return (
    <Flex vertical gap={2}>
      <Typography.Text strong>
        {group.hostname ||
          intl.formatMessage({
            id: 'pages.runtime.dataEvents.unnamedEndpoint',
            defaultMessage: '未命名终端',
          })}
      </Typography.Text>
      <Typography.Text type="secondary">
        {endpointOwnerText(group.endpoint_owner)
          ? intl.formatMessage(
              {
                id: 'component.endpointIdentity.owner',
                defaultMessage: '归属：{owner}',
              },
              { owner: endpointOwnerText(group.endpoint_owner) },
            )
          : intl.formatMessage({
              id: 'component.endpointIdentity.unregistered',
              defaultMessage: '归属：未登记',
            })}
      </Typography.Text>
      <Typography.Text type="secondary">
        ID {shortId(group.endpoint_id)}
        {group.agent_products.length
          ? ` · ${group.agent_products.join(' · ')}`
          : ` · ${intl.formatMessage({
              id: 'pages.runtime.dataEvents.agentNotReported',
              defaultMessage: 'Agent 未上报',
            })}`}
      </Typography.Text>
    </Flex>
  );
}

function CategoryTags({ group }: { group: SensitiveEndpointGroup }) {
  const intl = useIntl();
  if (!group.categories.length) {
    return (
      <Typography.Text type="secondary">
        {intl.formatMessage({
          id: 'pages.runtime.dataEvents.uncategorized',
          defaultMessage: '未分类',
        })}
      </Typography.Text>
    );
  }
  return (
    <Space size={[4, 4]} wrap>
      {group.categories.map((category) => (
        <Tooltip key={category.value} title={category.value}>
          <Tag color={categoryColor(category.value)}>
            {categoryLabel(category.value)} ×{category.count}
          </Tag>
        </Tooltip>
      ))}
    </Space>
  );
}

export default function EndpointSummary({
  summary,
  loading,
  error,
  page,
  pageSize,
  onRetry,
  onPageChange,
  onViewEvents,
}: {
  summary: SensitiveEventSummary;
  loading: boolean;
  error: string | null;
  page: number;
  pageSize: number;
  onRetry: () => void;
  onPageChange: (page: number, pageSize: number) => void;
  onViewEvents: (group: SensitiveEndpointGroup) => void;
}) {
  const intl = useIntl();
  const columns: ColumnsType<SensitiveEndpointGroup> = [
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.column.endpoint',
        defaultMessage: '终端 / Agent',
      }),
      key: 'endpoint',
      render: (_, group) => <EndpointCell group={group} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.endpointSummary.hitCount',
        defaultMessage: '命中事件数',
      }),
      key: 'count',
      width: 120,
      render: (_, group) => (
        <Typography.Text strong style={{ fontVariantNumeric: 'tabular-nums' }}>
          {group.event_count}
        </Typography.Text>
      ),
    },
    {
      title: (
        <Flex gap={4} align="center">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.endpointSummary.categoryDistribution',
            defaultMessage: '敏感分类分布',
          })}
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.runtime.dataEvents.endpointSummary.categoryTooltip',
              defaultMessage: '同一事件可命中多个分类，分类计数会重复累计。',
            })}
          >
            <QuestionCircleOutlined
              aria-label={intl.formatMessage({
                id: 'pages.runtime.dataEvents.endpointSummary.categoryTooltipAria',
                defaultMessage: '分类计数说明',
              })}
              style={{ color: 'var(--ant-color-text-tertiary)' }}
            />
          </Tooltip>
        </Flex>
      ),
      key: 'categories',
      render: (_, group) => <CategoryTags group={group} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.endpointSummary.lastSeen',
        defaultMessage: '最近命中',
      }),
      key: 'last_seen',
      width: 170,
      render: (_, group) => (
        <Flex vertical gap={2}>
          <Typography.Text
            style={{ fontVariantNumeric: 'tabular-nums', whiteSpace: 'nowrap' }}
          >
            {dayjs(group.last_seen).format('YYYY-MM-DD')}
          </Typography.Text>
          <Typography.Text type="secondary">
            {dayjs(group.last_seen).format('HH:mm:ss')}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.runtime.dataEvents.column.action',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 96,
      render: (_, group) => (
        <Button
          type="link"
          size="small"
          onClick={(event) => {
            event.currentTarget.blur();
            onViewEvents(group);
          }}
        >
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.endpointSummary.viewEvents',
            defaultMessage: '查看事件',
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
          id: 'pages.runtime.dataEvents.endpointSummary.queryFailedTitle',
          defaultMessage: '终端汇总查询失败',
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
    <Table<SensitiveEndpointGroup>
      rowKey="endpoint_id"
      size="small"
      columns={columns}
      dataSource={summary.endpoints}
      loading={loading}
      title={() => (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.endpointSummary.title',
            defaultMessage: '按终端聚合；同名终端以终端 ID 区分。',
          })}
        </Typography.Text>
      )}
      pagination={{
        current: page,
        pageSize,
        total: summary.endpoint_count,
        showSizeChanger: true,
        pageSizeOptions: [10, 20, 50],
        showTotal: (total) =>
          intl.formatMessage(
            {
              id: 'pages.runtime.dataEvents.endpointSummary.total',
              defaultMessage: '共 {total} 个终端',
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
              id: 'pages.runtime.dataEvents.endpointSummary.empty',
              defaultMessage: '没有符合筛选条件的终端命中',
            })}
          />
        ),
      }}
    />
  );
}
