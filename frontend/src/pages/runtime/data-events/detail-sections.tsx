import { QuestionCircleOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import type { DescriptionsProps } from 'antd';
import { Descriptions, Flex, Tag, Tooltip, Typography } from 'antd';
import { endpointOwnerText } from '@/components/EndpointIdentity';
import { DetailSection } from './detail-common';
import {
  collectionSource,
  formatTime,
  type SensitiveEventView,
  shortId,
} from './shared';

export function AttributionSection({ event }: { event: SensitiveEventView }) {
  const intl = useIntl();
  const items = [
    {
      key: 'time',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.observedAt',
        defaultMessage: '观测时间',
      }),
      children: formatTime(event.observed_at),
    },
    {
      key: 'endpoint',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.endpoint',
        defaultMessage: '终端',
      }),
      children: event.endpoint_id ? (
        <Flex vertical gap={2}>
          <Typography.Text>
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
            ID {shortId(event.endpoint_id)}
          </Typography.Text>
        </Flex>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.unassignedEndpoint',
            defaultMessage: '未归属终端（网关或旧版 Agent）',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'agent',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.agent',
        defaultMessage: 'Agent',
      }),
      children: event.agent_product || (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.common.notReported',
            defaultMessage: '未上报',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'user',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.user',
        defaultMessage: '用户',
      }),
      children: event.user_id ? (
        <Typography.Text>{event.user_id}</Typography.Text>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.userNotReported',
            defaultMessage: '事件未上报用户身份',
          })}
        </Typography.Text>
      ),
    },
    {
      key: 'source',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.collectionSource',
        defaultMessage: '采集来源',
      }),
      children: collectionSource(event.native_event_name, event.agent_product),
    },
    {
      key: 'session',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.session',
        defaultMessage: '会话',
      }),
      span: 'filled',
      children: event.session_id ? (
        <Typography.Text
          code
          copyable={{
            text: event.session_id,
            tooltips: [
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copySessionId',
                defaultMessage: '复制会话 ID',
              }),
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copiedShort',
                defaultMessage: '已复制',
              }),
            ],
          }}
          style={{ wordBreak: 'break-all' }}
        >
          {event.session_id}
        </Typography.Text>
      ) : (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.common.notReported',
            defaultMessage: '未上报',
          })}
        </Typography.Text>
      ),
    },
  ] satisfies NonNullable<DescriptionsProps['items']>;

  return (
    <DetailSection
      title={
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.attributionTitle',
            defaultMessage: '事件归属',
          })}
        </Typography.Text>
      }
    >
      <Descriptions
        bordered
        size="small"
        column={{ xs: 1, md: 2 }}
        items={items}
      />
    </DetailSection>
  );
}

export function PolicyActionSection({ event }: { event: SensitiveEventView }) {
  const intl = useIntl();
  const items = [
    {
      key: 'scrubbed',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.scrubbed',
        defaultMessage: '上报脱敏',
      }),
      children:
        typeof event.scrubbed === 'boolean' ? (
          <Tag color={event.scrubbed ? 'green' : 'default'}>
            {event.scrubbed
              ? intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.scrubbedReported',
                  defaultMessage: '端点已脱敏上报',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.notScrubbed',
                  defaultMessage: '未标记脱敏',
                })}
          </Tag>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.common.notReported',
              defaultMessage: '未上报',
            })}
          </Typography.Text>
        ),
    },
    {
      key: 'applied',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.applied',
        defaultMessage: '改写执行',
      }),
      children:
        typeof event.applied === 'boolean' ? (
          <Tag color={event.applied ? 'blue' : 'default'}>
            {event.applied
              ? intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.appliedDone',
                  defaultMessage: '已执行改写',
                })
              : intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.appliedNotExecuted',
                  defaultMessage: '仅检测，未执行改写',
                })}
          </Tag>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.common.notReported',
              defaultMessage: '未上报',
            })}
          </Typography.Text>
        ),
    },
  ] satisfies NonNullable<DescriptionsProps['items']>;

  return (
    <DetailSection
      title={
        <Flex gap={4} align="center">
          <Typography.Text strong>
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.policyActionTitle',
              defaultMessage: '策略动作与执行结果',
            })}
          </Typography.Text>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.policyActionTooltip',
              defaultMessage:
                '敏感数据命中本身不代表已外发或已阻断，这里只反映端点上报的脱敏与改写标记。',
            })}
          >
            <QuestionCircleOutlined
              aria-label={intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.policyActionAria',
                defaultMessage: '策略动作说明',
              })}
              style={{ color: 'var(--ant-color-text-tertiary)' }}
            />
          </Tooltip>
        </Flex>
      }
    >
      <Descriptions
        size="small"
        column={{ xs: 1, md: 2 }}
        items={items}
        styles={{ label: { width: 96 } }}
      />
    </DetailSection>
  );
}

export function MetadataSection({ event }: { event: SensitiveEventView }) {
  const intl = useIntl();
  const items = [
    {
      key: 'native',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.nativeEvent',
        defaultMessage: '原生事件',
      }),
      children: (
        <Typography.Text code style={{ wordBreak: 'break-all' }}>
          {event.native_event_name}
        </Typography.Text>
      ),
    },
    {
      key: 'event-id',
      label: intl.formatMessage({
        id: 'pages.runtime.dataEvents.detail.eventId',
        defaultMessage: '事件 ID',
      }),
      span: 'filled',
      children: (
        <Typography.Text
          code
          copyable={{
            text: event.event_id,
            tooltips: [
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copyEventId',
                defaultMessage: '复制事件 ID',
              }),
              intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.copiedShort',
                defaultMessage: '已复制',
              }),
            ],
          }}
          style={{ wordBreak: 'break-all' }}
        >
          {event.event_id}
        </Typography.Text>
      ),
    },
    ...(event.asset_id
      ? [
          {
            key: 'asset',
            label: intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.relatedAsset',
              defaultMessage: '关联资产',
            }),
            children: (
              <Typography.Text code style={{ wordBreak: 'break-all' }}>
                {event.asset_id}
              </Typography.Text>
            ),
          },
        ]
      : []),
    ...(event.tool_name
      ? [
          {
            key: 'tool',
            label: intl.formatMessage({
              id: 'pages.runtime.dataEvents.detail.tool',
              defaultMessage: '工具',
            }),
            children: event.tool_name,
          },
        ]
      : []),
    ...(event.tool_input_skill
      ? [
          {
            key: 'skill',
            label: 'Skill',
            children: (
              <Typography.Text style={{ wordBreak: 'break-all' }}>
                {event.tool_input_skill}
              </Typography.Text>
            ),
          },
        ]
      : []),
  ] satisfies NonNullable<DescriptionsProps['items']>;

  return (
    <DetailSection
      title={
        <Typography.Text strong>
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.metadataTitle',
            defaultMessage: '事件元数据',
          })}
        </Typography.Text>
      }
    >
      <Descriptions
        size="small"
        column={{ xs: 1, md: 2 }}
        items={items}
        styles={{ label: { width: 96 } }}
      />
    </DetailSection>
  );
}
