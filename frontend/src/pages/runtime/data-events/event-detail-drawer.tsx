import { LinkOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Button, Drawer, Flex, Tag, Tooltip, Typography } from 'antd';
import { CategoryTag } from './detail-common';
import EventDetailBody from './event-detail-body';
import {
  eventName,
  eventSeverity,
  formatTime,
  riskColor,
  type SensitiveEventView,
  severityLabel,
} from './shared';

/** 单条敏感事件抽屉：命中证据、处理状态与事件归属。 */
export default function EventDetailDrawer({
  event,
  onClose,
}: {
  event: SensitiveEventView | null;
  onClose: () => void;
}) {
  const intl = useIntl();
  const friendly = event ? eventName(event.native_event_name) : '';
  const mapped = event ? friendly !== event.native_event_name : false;
  const level = event?.categories.length
    ? eventSeverity(event.categories)
    : null;
  const sessionLink = event?.session_id
    ? `/runtime/sessions/${encodeURIComponent(event.session_id)}?event=${encodeURIComponent(event.event_id)}`
    : null;

  return (
    <Drawer
      open={Boolean(event)}
      size="min(860px, 94vw)"
      onClose={onClose}
      styles={{ body: { padding: 24 } }}
      title={
        event ? (
          <Flex vertical gap={6}>
            <Flex gap={8} wrap align="baseline">
              <Typography.Text strong style={{ fontSize: 16 }}>
                {mapped ? friendly : event.native_event_name}
              </Typography.Text>
              {mapped ? (
                <Typography.Text type="secondary" code>
                  {event.native_event_name}
                </Typography.Text>
              ) : null}
            </Flex>
            <Flex gap={6} wrap align="center">
              {event.categories.length ? (
                event.categories.map((category) => (
                  <CategoryTag key={category} category={category} />
                ))
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.categoryNotReported',
                    defaultMessage: '分类未上报',
                  })}
                </Tag>
              )}
              {level ? (
                <Tag color={riskColor(event.categories)}>
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.dataEvents.detail.riskTag',
                      defaultMessage: '风险 {level}',
                    },
                    { level: severityLabel[level] },
                  )}
                </Tag>
              ) : (
                <Tag>
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.detail.riskNotReported',
                    defaultMessage: '风险未上报',
                  })}
                </Tag>
              )}
              <Typography.Text type="secondary">
                {formatTime(event.observed_at)}
              </Typography.Text>
            </Flex>
          </Flex>
        ) : null
      }
      extra={
        event ? (
          sessionLink ? (
            <Button size="small" icon={<LinkOutlined />} href={sessionLink}>
              {intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.viewSession',
                defaultMessage: '查看关联会话',
              })}
            </Button>
          ) : (
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.runtime.dataEvents.detail.noSessionTooltip',
                defaultMessage: '该事件未上报会话 ID',
              })}
            >
              <Button size="small" icon={<LinkOutlined />} disabled>
                {intl.formatMessage({
                  id: 'pages.runtime.dataEvents.detail.viewSession',
                  defaultMessage: '查看关联会话',
                })}
              </Button>
            </Tooltip>
          )
        ) : null
      }
    >
      {event ? <EventDetailBody key={event.event_id} event={event} /> : null}
    </Drawer>
  );
}
