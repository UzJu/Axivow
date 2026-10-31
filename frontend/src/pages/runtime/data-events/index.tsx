import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import {
  Alert,
  Badge,
  Button,
  Descriptions,
  Drawer,
  Empty,
  Space,
  Tag,
  Typography,
} from 'antd';
import dayjs from 'dayjs';
import { useMemo, useState } from 'react';
import type {
  SensitiveDetection,
  SensitiveEvent,
} from '@/services/ant-design-pro/api';
import { listSensitiveEvents } from '@/services/ant-design-pro/api';
import './style.less';

type TableParams = {
  current?: number;
  pageSize?: number;
  q?: string;
  category?: string;
  event?: string;
  action?: 'applied' | 'detected';
  endpoint_id?: string;
  time_range?: [string, string];
};

const categoryColor = (category: string) => {
  if (category.startsWith('secret.')) return 'red';
  if (category.startsWith('credential.')) return 'volcano';
  if (category.startsWith('pii.')) return 'geekblue';
  return 'purple';
};

/**
 * 将脱敏占位符渲染成醒目标记，其余文本保持普通上下文。原文已被端点不可逆
 * 替换，这里展示的是安全事件中唯一允许保留的上下文。
 */
function RedactedText({ text }: { text: string }) {
  let offset = 0;
  const parts = text.split(/(\[已脱敏:[^\]]+\])/g).map((part) => {
    const key = `${offset}:${part.length}`;
    offset += part.length;
    return { part, key };
  });
  return (
    <Typography.Paragraph className="sensitive-excerpt">
      {parts.map(({ part, key }) => {
        const match = part.match(/^\[已脱敏:([^\]]+)\]$/);
        if (match) {
          return (
            <Tag key={key} color="red" bordered={false}>
              已脱敏 · {match[1]}
            </Tag>
          );
        }
        return <span key={key}>{part}</span>;
      })}
    </Typography.Paragraph>
  );
}

function HitFields({ detections }: { detections: SensitiveDetection[] }) {
  if (!detections.length) {
    return (
      <Typography.Text type="secondary">
        该事件只上报了分类，没有字段级详情
      </Typography.Text>
    );
  }
  return (
    <Space wrap size={[6, 6]}>
      {detections.map((item) => (
        <Tag
          key={`${item.field}-${item.category}`}
          color={categoryColor(item.category)}
        >
          {item.field || '未知字段'} · {item.category}
          {item.count > 1 ? ` ×${item.count}` : ''}
        </Tag>
      ))}
    </Space>
  );
}

export default function SensitiveEventsPage() {
  const [selected, setSelected] = useState<SensitiveEvent | null>(null);

  const columns: ProColumns<SensitiveEvent>[] = [
    {
      title: '时间范围',
      dataIndex: 'time_range',
      valueType: 'dateTimeRange',
      hideInTable: true,
    },
    {
      title: '关键词',
      dataIndex: 'q',
      hideInTable: true,
      fieldProps: { placeholder: '主机名、会话 ID 或事件名' },
    },
    {
      title: '终端 ID',
      dataIndex: 'endpoint_id',
      hideInTable: true,
      fieldProps: { placeholder: '精确匹配 endpoint_id' },
    },
    {
      title: '数据分类',
      dataIndex: 'category',
      hideInTable: true,
      fieldProps: { placeholder: '如 pii.phone' },
    },
    {
      title: '事件名',
      dataIndex: 'event',
      hideInTable: true,
      fieldProps: { placeholder: '如 UserPromptSubmit' },
    },
    {
      title: '策略动作',
      dataIndex: 'action',
      hideInTable: true,
      valueType: 'select',
      valueEnum: {
        applied: { text: '改写已执行' },
        detected: { text: '仅检测' },
      },
    },
    {
      title: '发生时间',
      dataIndex: 'observed_at',
      valueType: 'dateTime',
      width: 170,
      search: false,
      render: (_, r) => (
        <Typography.Text className="sensitive-time">
          {dayjs(r.observed_at).format('MM-DD HH:mm:ss')}
        </Typography.Text>
      ),
    },
    {
      title: '终端',
      dataIndex: 'hostname',
      width: 180,
      search: false,
      render: (_, r) => (
        <Space orientation="vertical" size={0}>
          <Typography.Text
            ellipsis={{ tooltip: r.hostname }}
            style={{ maxWidth: 170 }}
          >
            {r.hostname || '未知终端'}
          </Typography.Text>
          <Typography.Text type="secondary" className="sensitive-mono">
            {r.endpoint_id?.slice(0, 8)}
          </Typography.Text>
        </Space>
      ),
    },
    {
      title: 'Agent',
      dataIndex: 'agent_product',
      width: 110,
      search: false,
      render: (_, r) => <Tag>{r.agent_product || '—'}</Tag>,
    },
    {
      title: '事件',
      dataIndex: 'native_event_name',
      width: 190,
      search: false,
      render: (_, r) => (
        <Typography.Text code>{r.native_event_name}</Typography.Text>
      ),
    },
    {
      title: '命中分类',
      dataIndex: 'categories',
      search: false,
      render: (_, r) =>
        r.categories.length ? (
          <Space wrap size={[4, 4]}>
            {r.categories.map((category) => (
              <Tag
                key={category}
                color={categoryColor(category)}
                bordered={false}
              >
                {category}
              </Tag>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">未知</Typography.Text>
        ),
    },
    {
      title: '命中字段',
      dataIndex: 'detections',
      width: 140,
      search: false,
      render: (_, r) => {
        const fields = Array.from(
          new Set(r.detections.map((item) => item.field).filter(Boolean)),
        );
        if (!fields.length) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        return (
          <Space orientation="vertical" size={0}>
            <Typography.Text
              ellipsis={{ tooltip: fields.join(', ') }}
              style={{ maxWidth: 130 }}
            >
              {fields.join(', ')}
            </Typography.Text>
            <Typography.Text type="secondary" className="sensitive-mono">
              {r.detections.reduce((sum, item) => sum + item.count, 0)} 处
            </Typography.Text>
          </Space>
        );
      },
    },
    {
      title: '结果',
      dataIndex: 'applied',
      width: 150,
      search: false,
      render: (_, r) => (
        <Space orientation="vertical" size={2}>
          <Tag color={r.applied ? 'red' : 'blue'}>
            {r.applied ? '改写已执行' : '仅检测'}
          </Tag>
          <Badge
            status={r.scrubbed ? 'success' : 'default'}
            text={r.scrubbed ? '已脱敏上报' : '未脱敏'}
          />
        </Space>
      ),
    },
    {
      title: '',
      valueType: 'option',
      width: 90,
      render: (_, r) => [
        <Button
          key="detail"
          type="link"
          size="small"
          onClick={() => setSelected(r)}
        >
          详情
        </Button>,
      ],
    },
  ];

  const detections = useMemo(() => selected?.detections ?? [], [selected]);

  return (
    <>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        title="命中事实不等于告警，也不等于阻断"
        description="这里列出识别命中并在离开端点前脱敏的运行时事件。原始值已被不可逆替换，详情中看到的是脱敏后的字段与上下文；未出现的字段不代表未被检查，覆盖缺口见会话详情。"
      />
      <ProTable<SensitiveEvent>
        headerTitle="敏感数据事件"
        rowKey="event_id"
        columns={columns}
        search={{ labelWidth: 'auto', defaultCollapsed: false }}
        options={false}
        scroll={{ x: 1380 }}
        pagination={{
          defaultPageSize: 20,
          showSizeChanger: true,
          showTotal: (total) => `共 ${total} 条命中`,
        }}
        request={async (params) => {
          const values = params as TableParams;
          const data = await listSensitiveEvents({
            q: values.q,
            category: values.category,
            event: values.event,
            action: values.action,
            endpoint_id: values.endpoint_id,
            from: values.time_range?.[0]
              ? dayjs(values.time_range[0]).toISOString()
              : undefined,
            to: values.time_range?.[1]
              ? dayjs(values.time_range[1]).toISOString()
              : undefined,
            page: values.current,
            page_size: values.pageSize,
          });
          return {
            data: data.items ?? [],
            total: data.total ?? 0,
            success: true,
          };
        }}
        toolBarRender={false}
      />

      <Drawer
        open={Boolean(selected)}
        width={720}
        onClose={() => setSelected(null)}
        title={
          <Space>
            <span>敏感数据命中</span>
            {selected?.categories.slice(0, 2).map((category) => (
              <Tag key={category} color={categoryColor(category)}>
                {category}
              </Tag>
            ))}
          </Space>
        }
      >
        {selected ? (
          <Space orientation="vertical" size={20} style={{ width: '100%' }}>
            <Descriptions column={2} size="small" bordered>
              <Descriptions.Item label="发生时间">
                {dayjs(selected.observed_at).format('YYYY-MM-DD HH:mm:ss')}
              </Descriptions.Item>
              <Descriptions.Item label="终端">
                {selected.hostname || selected.endpoint_id}
              </Descriptions.Item>
              <Descriptions.Item label="Agent">
                {selected.agent_product || '—'}
              </Descriptions.Item>
              <Descriptions.Item label="原生事件">
                <Typography.Text code>
                  {selected.native_event_name}
                </Typography.Text>
              </Descriptions.Item>
              <Descriptions.Item label="会话" span={2}>
                {selected.session_id ? (
                  <Typography.Text code copyable>
                    {selected.session_id}
                  </Typography.Text>
                ) : (
                  '未关联'
                )}
              </Descriptions.Item>
              <Descriptions.Item label="策略结果" span={2}>
                <Space wrap>
                  <Tag color={selected.applied ? 'red' : 'blue'}>
                    {selected.applied ? '改写已执行' : '仅检测'}
                  </Tag>
                  <Tag color={selected.scrubbed ? 'green' : 'default'}>
                    {selected.scrubbed ? '上报前已脱敏' : '未确认脱敏'}
                  </Tag>
                </Space>
              </Descriptions.Item>
            </Descriptions>

            <div>
              <Typography.Title level={5}>命中字段</Typography.Title>
              <HitFields detections={detections} />
            </div>

            <div>
              <Typography.Title level={5}>脱敏内容片段</Typography.Title>
              {selected.excerpts.length ? (
                <Space
                  orientation="vertical"
                  size={12}
                  style={{ width: '100%' }}
                >
                  {selected.excerpts.map((excerpt) => (
                    <div
                      key={`${excerpt.field}-${excerpt.text.slice(0, 24)}`}
                      className="sensitive-excerpt-card"
                    >
                      <Typography.Text
                        type="secondary"
                        className="sensitive-mono"
                      >
                        {excerpt.field || '事件内容'}
                      </Typography.Text>
                      <RedactedText text={excerpt.text} />
                    </div>
                  ))}
                </Space>
              ) : (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description="该事件没有可展示的脱敏片段（旧版 Agent 只上报了分类）"
                />
              )}
            </div>

            <Alert
              type="warning"
              showIcon
              title="原文不可恢复"
              description="敏感值在端点离开前已被替换为分类占位符，控制台只能看到脱敏后的上下文。需要原文时请通过受控的 Skill/AI BOM 内容流程获取，而不是事件流。"
            />
          </Space>
        ) : null}
      </Drawer>
    </>
  );
}
