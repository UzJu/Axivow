import {
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Descriptions,
  Drawer,
  Flex,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { useWorkbenchStyles } from './styles';
import type { EventSource, EvidenceSelection } from './types';
import {
  COLLECTION_META,
  decisionActionLabel,
  formatDateTime,
  jsonPreview,
  maskPayload,
  receiptColor,
  receiptLabel,
  SEVERITY_META,
  shortId,
} from './utils';

type Props = {
  selection: EvidenceSelection | null;
  onClose: () => void;
};

function eventOf(selection: EvidenceSelection | null): EventSource | undefined {
  if (!selection) return undefined;
  return selection.event;
}

function titleOf(selection: EvidenceSelection | null): string {
  if (!selection) return '证据详情';
  switch (selection.type) {
    case 'item':
      return selection.item.title;
    case 'event':
      return `原始事件 · ${selection.event.nativeEventName}`;
    case 'judgment':
      return selection.judgment.title;
    case 'node':
      return `执行节点 · ${selection.node.data.label}`;
    case 'span':
      return `执行区间 · ${selection.span.name}`;
  }
}

function statusTag(status?: string) {
  if (!status) return null;
  const color =
    status === 'ok'
      ? 'green'
      : status === 'blocked'
        ? 'red'
        : status === 'error'
          ? 'red'
          : status === 'pending'
            ? 'orange'
            : status === 'running'
              ? 'blue'
              : 'default';
  const label =
    status === 'ok'
      ? '完成'
      : status === 'blocked'
        ? '已阻断'
        : status === 'error'
          ? '失败'
          : status === 'pending'
            ? '待回执'
            : status === 'running'
              ? '进行中'
              : status;
  return <Tag color={color}>{label}</Tag>;
}

/** 统一证据抽屉：回放节点、执行图节点、瀑布区间和原始事件共用。 */
export default function EvidenceDrawer({ selection, onClose }: Props) {
  const { styles } = useWorkbenchStyles();
  const [showRaw, setShowRaw] = useState(false);
  const event = eventOf(selection);

  useEffect(() => {
    setShowRaw(false);
  }, [selection]);

  const safePayload = useMemo(
    () => (showRaw ? event?.payload : maskPayload(event?.payload ?? {})),
    [event, showRaw],
  );

  const item = selection?.type === 'item' ? selection.item : undefined;
  const judgment =
    selection?.type === 'judgment' ? selection.judgment : undefined;
  const node = selection?.type === 'node' ? selection.node : undefined;
  const span = selection?.type === 'span' ? selection.span : undefined;
  const decision = item?.decision ?? judgment?.decision;
  const receipt = item?.receipt ?? judgment?.receipt;

  return (
    <Drawer
      title={titleOf(selection)}
      open={Boolean(selection)}
      onClose={onClose}
      size={560}
      destroyOnHidden
    >
      {selection ? (
        <Flex vertical gap={16}>
          <Descriptions
            size="small"
            bordered
            column={1}
            items={[
              {
                key: 'kind',
                label: '证据类型',
                children:
                  selection.type === 'item'
                    ? '回放行为节点'
                    : selection.type === 'event'
                      ? '原始事件'
                      : selection.type === 'judgment'
                        ? 'AI 研判'
                        : selection.type === 'node'
                          ? `执行图节点 · ${selection.node.data.kind}`
                          : `执行区间 · ${selection.span.kind}`,
              },
              ...(item
                ? [
                    {
                      key: 'status',
                      label: '执行结果',
                      children: statusTag(item.status),
                    },
                    {
                      key: 'target',
                      label: '目标',
                      children: item.target ?? '—',
                    },
                  ]
                : []),
              ...(judgment
                ? [
                    {
                      key: 'severity',
                      label: '风险等级',
                      children: (
                        <Tag color={SEVERITY_META[judgment.severity].color}>
                          {SEVERITY_META[judgment.severity].label}
                        </Tag>
                      ),
                    },
                    {
                      key: 'summary',
                      label: '研判摘要',
                      children: judgment.summary,
                    },
                  ]
                : []),
              ...(node
                ? [
                    {
                      key: 'nodeStatus',
                      label: '节点状态',
                      children: node.data.status ?? 'observed',
                    },
                    {
                      key: 'pairing',
                      label: '配对置信度',
                      children: node.data.pairingConfidence,
                    },
                    {
                      key: 'duration',
                      label: '耗时',
                      children:
                        node.data.durationMs == null
                          ? '—'
                          : `${node.data.durationMs}ms`,
                    },
                  ]
                : []),
              ...(span
                ? [
                    {
                      key: 'spanStatus',
                      label: '区间状态',
                      children: span.status,
                    },
                    {
                      key: 'spanStart',
                      label: '开始',
                      children: formatDateTime(span.started_at),
                    },
                    {
                      key: 'spanEnd',
                      label: '结束',
                      children: span.ended_at
                        ? formatDateTime(span.ended_at)
                        : '未观测到结束',
                    },
                  ]
                : []),
              ...(event
                ? [
                    {
                      key: 'observed',
                      label: '观测时间',
                      children: formatDateTime(event.observedAt),
                    },
                    {
                      key: 'product',
                      label: '事件来源',
                      children: `${event.product} · ${event.surface}`,
                    },
                    {
                      key: 'native',
                      label: '原生事件',
                      children: (
                        <Space size={6} wrap>
                          <span className={styles.mono}>
                            {event.nativeEventName}
                          </span>
                          <Tag
                            color={
                              event.recognized
                                ? 'green'
                                : COLLECTION_META.unrecognized.color
                            }
                          >
                            {event.recognized ? '已识别' : '尚未识别'}
                          </Tag>
                        </Space>
                      ),
                    },
                    {
                      key: 'eventId',
                      label: '事件 ID / 序号',
                      children: (
                        <span className={styles.mono}>
                          {event.eventId} · #{event.sequence}
                        </span>
                      ),
                    },
                  ]
                : []),
            ]}
          />

          {decision || receipt ? (
            <div>
              <Typography.Text strong>处置链</Typography.Text>
              <div style={{ marginTop: 8 }}>
                <Space
                  orientation="vertical"
                  size={8}
                  style={{ width: '100%' }}
                >
                  {decision ? (
                    <Space size={6} wrap>
                      <SafetyCertificateOutlined />
                      <Typography.Text>
                        系统决策 · {decisionActionLabel(decision.action)}
                      </Typography.Text>
                      <Tag>{decision.ruleId}</Tag>
                      <Typography.Text type="secondary">
                        {decision.detail}
                      </Typography.Text>
                    </Space>
                  ) : null}
                  {receipt ? (
                    <Space size={6} wrap>
                      {receipt.state === 'confirmed' ? (
                        <CheckCircleOutlined style={{ color: '#389e0d' }} />
                      ) : receipt.state === 'pending' ? (
                        <ClockCircleOutlined style={{ color: '#d46b08' }} />
                      ) : (
                        <CloseCircleOutlined />
                      )}
                      <Typography.Text>
                        执行回执 · {receiptLabel(receipt)}
                      </Typography.Text>
                      <Tag color={receiptColor(receipt.state)}>
                        {receipt.state === 'confirmed'
                          ? '已确认'
                          : receipt.state === 'pending'
                            ? '待确认'
                            : '无需回执'}
                      </Tag>
                      <Typography.Text type="secondary">
                        {receipt.detail}
                      </Typography.Text>
                    </Space>
                  ) : null}
                </Space>
              </div>
            </div>
          ) : null}

          {item?.args ? (
            <div>
              <Typography.Text strong>调用参数</Typography.Text>
              <pre className={styles.drawerJson}>
                {jsonPreview(maskPayload(item.args))}
              </pre>
            </div>
          ) : null}

          {item?.result ? (
            <div>
              <Typography.Text strong>返回值</Typography.Text>
              <pre className={styles.drawerJson}>{item.result}</pre>
            </div>
          ) : null}

          {node?.data.attributes ? (
            <div>
              <Typography.Text strong>节点属性</Typography.Text>
              <pre className={styles.drawerJson}>
                {jsonPreview(maskPayload(node.data.attributes))}
              </pre>
            </div>
          ) : null}

          {span?.attributes ? (
            <div>
              <Typography.Text strong>区间属性</Typography.Text>
              <pre className={styles.drawerJson}>
                {jsonPreview(maskPayload(span.attributes))}
              </pre>
            </div>
          ) : null}

          {event ? (
            <div>
              <Flex align="center" justify="space-between" gap={12}>
                <Typography.Text strong>原始事件</Typography.Text>
                <Space size={6}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    默认脱敏
                  </Typography.Text>
                  <Switch
                    size="small"
                    checked={showRaw}
                    onChange={setShowRaw}
                    checkedChildren="原文"
                    unCheckedChildren="脱敏"
                  />
                </Space>
              </Flex>
              <pre className={styles.drawerJson}>
                {jsonPreview(safePayload)}
              </pre>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                事件 {shortId(event.eventId)} · 敏感字段仅在本地原型中切换显示，
                真实环境需按权限与审计策略控制。
              </Typography.Text>
            </div>
          ) : (
            <Alert type="info" showIcon title="该节点没有关联的原始事件" />
          )}
        </Flex>
      ) : null}
    </Drawer>
  );
}
