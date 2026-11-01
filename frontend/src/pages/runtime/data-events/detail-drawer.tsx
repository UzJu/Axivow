import {
  ArrowRightOutlined,
  CopyOutlined,
  SafetyCertificateOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { App, Button, Drawer, Empty, Space, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import type { SensitiveEvent } from '@/services/ant-design-pro/api';
import { categoryColor, RedactedText } from './shared';

function MetaItem({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <div className="dlp-meta-item">
      <span>{label}</span>
      <strong>{children}</strong>
    </div>
  );
}

export default function SensitiveEventDrawer({
  event,
  onClose,
}: {
  event: SensitiveEvent | null;
  onClose: () => void;
}) {
  const { message } = App.useApp();
  const copySession = async () => {
    if (!event?.session_id) return;
    await navigator.clipboard.writeText(event.session_id);
    message.success('已复制会话 ID');
  };

  return (
    <Drawer
      open={Boolean(event)}
      size={760}
      onClose={onClose}
      className="dlp-drawer"
      title={
        <div className="dlp-drawer__title">
          <span>敏感数据证据</span>
          {event ? (
            <Typography.Text type="secondary">
              {dayjs(event.observed_at).format('YYYY-MM-DD HH:mm:ss')}
            </Typography.Text>
          ) : null}
        </div>
      }
    >
      {event ? (
        <div className="dlp-drawer__body">
          <div className="dlp-verdict">
            <div
              className={`dlp-verdict__icon ${
                event.applied ? 'is-rewrite' : 'is-detect'
              }`}
            >
              {event.applied ? (
                <WarningOutlined />
              ) : (
                <SafetyCertificateOutlined />
              )}
            </div>
            <div className="dlp-verdict__copy">
              <strong>
                {event.applied ? '策略改写已执行' : '已检测并脱敏上报'}
              </strong>
              <span>
                {event.applied
                  ? '命中内容已按规则改写，不代表已阻断。'
                  : '仅观察，未改变 Agent 行为。'}
              </span>
            </div>
            <Tag color={event.scrubbed ? 'green' : 'default'}>
              {event.scrubbed ? '已脱敏' : '未确认脱敏'}
            </Tag>
          </div>

          <div className="dlp-meta-grid">
            <MetaItem label="终端">
              {event.hostname || event.endpoint_id || '未知终端'}
            </MetaItem>
            <MetaItem label="AI Agent">{event.agent_product || '—'}</MetaItem>
            <MetaItem label="原生事件">
              <Typography.Text code>{event.native_event_name}</Typography.Text>
            </MetaItem>
            <MetaItem label="会话">
              {event.session_id ? (
                <span className="dlp-session-copy">
                  <Typography.Text code>
                    {event.session_id.slice(0, 12)}…
                  </Typography.Text>
                  <Button
                    type="text"
                    size="small"
                    icon={<CopyOutlined />}
                    aria-label="复制会话 ID"
                    onClick={copySession}
                  />
                </span>
              ) : (
                '未关联'
              )}
            </MetaItem>
          </div>

          <section className="dlp-section">
            <div className="dlp-section__head">
              <h3>命中坐标</h3>
              <span>
                {event.detections.length || event.categories.length} 处
              </span>
            </div>
            {event.detections.length ? (
              <div className="dlp-hit-list">
                {event.detections.map((detection) => (
                  <div
                    key={`${detection.field}-${detection.category}`}
                    className="dlp-hit"
                  >
                    <span className="dlp-hit__field">
                      {detection.field || '未知字段'}
                    </span>
                    <Tag
                      color={categoryColor(detection.category)}
                      variant="filled"
                    >
                      {detection.category}
                    </Tag>
                    <span className="dlp-hit__count">
                      {detection.count > 1 ? `${detection.count} 处` : '1 处'}
                    </span>
                  </div>
                ))}
              </div>
            ) : (
              <Space wrap>
                {event.categories.map((category) => (
                  <Tag key={category} color={categoryColor(category)}>
                    {category}
                  </Tag>
                ))}
                <Typography.Text type="secondary">
                  旧版 Agent 只上报了分类
                </Typography.Text>
              </Space>
            )}
          </section>

          <section className="dlp-section">
            <div className="dlp-section__head">
              <h3>证据片段</h3>
              <span>原文已脱敏</span>
            </div>
            {event.excerpts.length ? (
              <div className="dlp-evidence">
                {event.excerpts.map((excerpt) => (
                  <div
                    key={`${excerpt.field}-${excerpt.text.slice(0, 24)}`}
                    className="dlp-evidence__item"
                  >
                    <div className="dlp-evidence__field">
                      <span>{excerpt.field || '事件内容'}</span>
                      <span>已脱敏上下文</span>
                    </div>
                    <RedactedText text={excerpt.text} />
                  </div>
                ))}
              </div>
            ) : (
              <Empty
                image={Empty.PRESENTED_IMAGE_SIMPLE}
                description="没有可展示的片段"
              />
            )}
          </section>

          <div className="dlp-footnote">
            <ArrowRightOutlined />
            <span>原文已在端点不可逆替换，这里只能看到脱敏后的上下文。</span>
          </div>
        </div>
      ) : null}
    </Drawer>
  );
}
