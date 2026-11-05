import {
  SafetyCertificateOutlined,
  ToolOutlined,
} from '@ant-design/icons';
import { Link } from '@umijs/max';
import {
  Alert,
  Button,
  Collapse,
  Flex,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useState, type ReactNode } from 'react';
import {
  getSessionEvent,
  type ConversationItem,
  type TraceEvent,
} from '@/services/axivow/runtime';
import AssistantMarkdown from './AssistantMarkdown';
import {
  conversationToolDuration,
  formatConversationTime,
  formatDuration,
  policyActionLabel,
  policyColor,
  systemEventLabel,
  textStateColor,
  textStateLabel,
  toolStatusColor,
  toolStatusLabel,
  visibleConversationText,
} from './model';

type Props = {
  item: ConversationItem;
  sessionId: string;
  /** 当前执行图窗口是否包含该条目的原始事件。 */
  jumpable?: boolean;
  onJumpToGraph?: () => void;
  onOpenPolicies?: () => void;
};

function Timestamp({ value }: { value?: string }) {
  return (
    <Typography.Text type="secondary" className="conversation-time">
      {formatConversationTime(value)}
    </Typography.Text>
  );
}

function StateTag({ state }: { state?: string }) {
  const label = textStateLabel(state);
  if (!label) return null;
  return <Tag color={textStateColor(state)}>{label}</Tag>;
}

function PermissionHint() {
  return (
    <span>
      已按权限隐藏。可在
      <Link to="/system/roles">角色管理</Link>
      申请 <Typography.Text code>runtime:read_sensitive</Typography.Text> 权限。
    </span>
  );
}

function MissingText({ state }: { state?: string }) {
  if (state === 'permission_denied') {
    return (
      <div className="conversation-placeholder">
        <Typography.Text strong>已按权限隐藏</Typography.Text>
        <div>
          <PermissionHint />
        </div>
      </div>
    );
  }
  if (state === 'not_observed') {
    return (
      <div className="conversation-placeholder">
        <Typography.Text strong>未采集</Typography.Text>
        <div>该条目没有可展示的正文；未采集不代表没有发生。</div>
      </div>
    );
  }
  return (
    <div className="conversation-placeholder">
      <Typography.Text strong>{textStateLabel(state) ?? '未采集'}</Typography.Text>
      <div>没有可展示的正文。</div>
    </div>
  );
}

function UserText({ item }: { item: ConversationItem }) {
  const [expanded, setExpanded] = useState(false);
  const text = visibleConversationText(item);
  if (!text) {
    return <MissingText state={item.text_state} />;
  }
  const lines = text.split('\n').length;
  const isLong = text.length > 600 || lines > 10;
  return (
    <div className="conversation-user">
      <span className="conversation-user__prefix" aria-hidden="true">
        ❯
      </span>
      <div className="conversation-user__body">
        <pre
          className={`conversation-user__text${
            isLong && !expanded ? ' is-clamped' : ''
          }`}
        >
          {text}
        </pre>
        {isLong ? (
          <Button
            size="small"
            type="link"
            onClick={() => setExpanded((value) => !value)}
          >
            {expanded ? '收起' : '展开全文'}
          </Button>
        ) : null}
      </div>
    </div>
  );
}

function AssistantText({ item }: { item: ConversationItem }) {
  const text = visibleConversationText(item);
  if (!text) {
    return <MissingText state={item.text_state} />;
  }
  return <AssistantMarkdown text={text} />;
}

function RawEventButton({
  sessionId,
  eventId,
}: {
  sessionId: string;
  eventId: string;
}) {
  const [raw, setRaw] = useState<TraceEvent | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = async () => {
    if (loading) return;
    setLoading(true);
    try {
      setRaw(await getSessionEvent(sessionId, eventId));
      setError(null);
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : '加载原始事件失败');
    } finally {
      setLoading(false);
    }
  };

  return (
    <Flex vertical gap={8}>
      <Space size={8} wrap>
        <Button size="small" type="link" loading={loading} onClick={load}>
          原始事件 {eventId}
        </Button>
      </Space>
      {raw ? (
        <pre className="conversation-pre conversation-pre--raw">
          {JSON.stringify(
            raw.native_payload ?? raw.normalized_fields ?? raw,
            null,
            2,
          )}
        </pre>
      ) : null}
      {error ? (
        <Alert type="error" showIcon title={error} variant="filled" />
      ) : null}
    </Flex>
  );
}

function ToolCallCard({ item, sessionId }: Props) {
  const tool = item.tool;
  const status = tool?.status;
  const duration = formatDuration(conversationToolDuration(item));
  const eventIds = item.event_ids ?? [];
  const label = (
    <Space size={6} wrap>
      <ToolOutlined />
      <Typography.Text code>{tool?.name || '工具'}</Typography.Text>
      {tool?.input_summary ? (
        <Typography.Text
          type="secondary"
          ellipsis
          className="conversation-tool__summary"
          title={tool.input_summary}
        >
          {tool.input_summary}
        </Typography.Text>
      ) : null}
      <Tag color={toolStatusColor(status)}>{toolStatusLabel(status)}</Tag>
      <StateTag state={item.text_state} />
      {duration ? (
        <Typography.Text type="secondary">{duration}</Typography.Text>
      ) : null}
    </Space>
  );
  return (
    <Collapse
      size="small"
      className="conversation-tool"
      items={[
        {
          key: item.id,
          label,
          children: (
            <Flex vertical gap="middle">
              {item.text_state === 'permission_denied' ? (
                <div className="conversation-placeholder">
                  <Typography.Text strong>工具输入/输出已按权限隐藏</Typography.Text>
                  <div>
                    <PermissionHint />
                  </div>
                </div>
              ) : (
                <>
                  <section>
                    <Typography.Text type="secondary">输入摘要</Typography.Text>
                    <pre className="conversation-pre">
                      {tool?.input_summary || '未采集输入摘要'}
                    </pre>
                  </section>
                  <section>
                    <Typography.Text type="secondary">输出摘要</Typography.Text>
                    <pre className="conversation-pre">
                      {tool?.output_summary || '结果未观测'}
                    </pre>
                  </section>
                  <section>
                    <Typography.Text type="secondary">耗时</Typography.Text>
                    <div>{duration ?? '未上报'}</div>
                  </section>
                </>
              )}
              {item.text_state !== 'permission_denied' && eventIds.length ? (
                <section>
                  <Typography.Text type="secondary">原始事件</Typography.Text>
                  <Flex vertical gap={8} style={{ marginTop: 6 }}>
                    {eventIds.slice(0, 3).map((eventId) => (
                      <RawEventButton
                        key={eventId}
                        sessionId={sessionId}
                        eventId={eventId}
                      />
                    ))}
                    {eventIds.length > 3 ? (
                      <Typography.Text type="secondary">
                        另有 {eventIds.length - 3} 条关联事件，可在「事件」页查看。
                      </Typography.Text>
                    ) : null}
                  </Flex>
                </section>
              ) : null}
            </Flex>
          ),
        },
      ]}
    />
  );
}

export default function ConversationItemView(props: Props) {
  const { item, jumpable, onJumpToGraph, onOpenPolicies } = props;
  const itemText = visibleConversationText(item);
  const jump = jumpable && onJumpToGraph ? (
    <Button size="small" type="link" onClick={onJumpToGraph}>
      跳到执行图
    </Button>
  ) : null;

  let content: ReactNode;
  switch (item.kind) {
    case 'user_message':
      content = (
        <div className="conversation-item conversation-item--user">
          <div className="conversation-item__head">
            <Typography.Text strong>用户</Typography.Text>
            <StateTag state={item.text_state} />
            <Timestamp value={item.observed_at} />
            {jump}
          </div>
          <UserText item={item} />
        </div>
      );
      break;
    case 'assistant_message':
      content = (
        <div className="conversation-item conversation-item--assistant">
          <div className="conversation-item__head">
            <Typography.Text strong>助手</Typography.Text>
            <StateTag state={item.text_state} />
            <Timestamp value={item.observed_at} />
            {itemText ? (
              <Typography.Text
                copyable={{
                  text: itemText,
                  tooltips: ['复制 Markdown', '已复制'],
                }}
                type="secondary"
              />
            ) : null}
            {jump}
          </div>
          <AssistantText item={item} />
        </div>
      );
      break;
    case 'tool_call':
      content = (
        <div className="conversation-item conversation-item--tool">
          <div className="conversation-item__head">
            <Typography.Text type="secondary">工具调用</Typography.Text>
            <Timestamp value={item.observed_at} />
            {jump}
          </div>
          <ToolCallCard {...props} />
        </div>
      );
      break;
    case 'policy': {
      const action = policyActionLabel(item);
      content = (
        <div className="conversation-item conversation-item--policy">
          <div className="conversation-item__head">
            <Button
              size="small"
              type="text"
              className="conversation-policy"
              onClick={onOpenPolicies}
            >
              <SafetyCertificateOutlined />
              <Tag color={policyColor(action)}>{action}</Tag>
              策略判定
            </Button>
            <Timestamp value={item.observed_at} />
          </div>
          {item.text?.trim() && item.text.trim() !== action ? (
            <Typography.Paragraph className="conversation-policy__reason">
              {item.text}
            </Typography.Paragraph>
          ) : null}
        </div>
      );
      break;
    }
    default:
      content = (
        <div className="conversation-item conversation-item--system">
          <Collapse
            size="small"
            className="conversation-system"
            items={[
              {
                key: item.id,
                label: (
                  <Space size={8} wrap>
                    <Typography.Text type="secondary">系统事件</Typography.Text>
                    <Typography.Text>{systemEventLabel(item)}</Typography.Text>
                    <Timestamp value={item.observed_at} />
                    {jump}
                  </Space>
                ),
                children: visibleConversationText(item) ? (
                  <pre className="conversation-pre">
                    {visibleConversationText(item)}
                  </pre>
                ) : (
                  <MissingText state={item.text_state} />
                ),
              },
            ]}
          />
        </div>
      );
  }

  return <li className="conversation-entry">{content}</li>;
}
