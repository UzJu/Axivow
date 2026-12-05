import { ArrowLeftOutlined } from '@ant-design/icons';
import { Alert, Button, Drawer, Empty, Space, Table, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import dayjs from 'dayjs';
import { useCallback, useEffect, useRef, useState } from 'react';
import type {
  SensitiveEvent,
  SensitiveEventPage,
} from '@/services/ant-design-pro/api';
import { listSensitiveEvents } from '@/services/ant-design-pro/api';
import type {
  SensitiveEndpointGroup,
  SensitiveEventFilter,
} from '@/services/axivow/sensitive-events';
import EventEvidence from './event-evidence';
import {
  categoryLabel,
  categoryTone,
  eventName,
  eventSeverity,
  InlineExcerpt,
  severityLabel,
  severityTone,
} from './shared';

const pageSize = 20;

const emptyPage: SensitiveEventPage = {
  items: [],
  total: 0,
  limit: pageSize,
  offset: 0,
  facets: { categories: [], actions: [] },
};

function eventLevel(item: SensitiveEvent) {
  return item.categories.length ? eventSeverity(item.categories) : null;
}

/**
 * 终端抽屉：第一层列出该终端在当前筛选内的敏感事件，第二层展示单条事件证据。
 * 列表继承页面的分类、时间与搜索筛选，条数与终端聚合行保持一致。
 */
export default function EndpointSensitiveDrawer({
  endpoint,
  filters,
  onClose,
}: {
  endpoint: SensitiveEndpointGroup | null;
  filters: SensitiveEventFilter;
  onClose: () => void;
}) {
  const [page, setPage] = useState(1);
  const [results, setResults] = useState<SensitiveEventPage>(emptyPage);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [selectedEvent, setSelectedEvent] = useState<SensitiveEvent | null>(
    null,
  );
  const requestId = useRef(0);
  const endpointId = endpoint?.endpoint_id ?? '';

  const load = useCallback(async () => {
    if (!endpointId) return;
    const id = ++requestId.current;
    setLoading(true);
    try {
      const result = await listSensitiveEvents({
        endpoint_id: endpointId,
        category: filters.category,
        q: filters.q,
        from: filters.from,
        to: filters.to,
        page,
        page_size: pageSize,
      });
      if (id !== requestId.current) return;
      setResults(result);
      setError(null);
    } catch (err) {
      if (id !== requestId.current) return;
      setError(err instanceof Error ? err.message : '加载事件失败');
    } finally {
      if (id === requestId.current) setLoading(false);
    }
  }, [endpointId, filters, page]);

  useEffect(() => {
    load();
  }, [load]);

  const close = () => {
    setSelectedEvent(null);
    setPage(1);
    onClose();
  };

  const selectedIndex = selectedEvent
    ? results.items.findIndex(
        (item) => item.event_id === selectedEvent.event_id,
      )
    : -1;

  const columns: ColumnsType<SensitiveEvent> = [
    {
      title: '时间',
      key: 'time',
      width: 104,
      render: (_, item) => (
        <div className="ev-time">
          <strong>{dayjs(item.observed_at).format('HH:mm:ss')}</strong>
          <span>{dayjs(item.observed_at).format('YYYY-MM-DD')}</span>
        </div>
      ),
    },
    {
      title: '风险',
      key: 'risk',
      width: 76,
      render: (_, item) => {
        const level = eventLevel(item);
        if (!level) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        return (
          <span className={`ev-level ev-tone-${severityTone(level)}`}>
            <i aria-hidden="true" />
            {severityLabel[level]}
          </span>
        );
      },
    },
    {
      title: '事件与命中摘要',
      key: 'event',
      render: (_, item) => {
        const friendly = eventName(item.native_event_name);
        const localized = friendly !== item.native_event_name;
        return (
          <div className="ev-event-cell">
            <div className="ev-event-title">
              <span className="ev-event-label">
                {localized ? friendly : item.native_event_name}
              </span>
              {localized ? (
                <code className="ev-event-native">
                  {item.native_event_name}
                </code>
              ) : null}
            </div>
            {item.excerpts[0] ? (
              <InlineExcerpt
                excerpt={item.excerpts[0]}
                product={item.agent_product}
              />
            ) : (
              <span className="ev-excerpt-empty">
                {item.detections.length
                  ? '仅上报命中坐标，无上下文片段'
                  : '仅上报分类，无字段级片段'}
              </span>
            )}
          </div>
        );
      },
    },
    {
      title: '',
      key: 'action',
      width: 64,
      render: (_, item) => (
        <Button
          type="link"
          size="small"
          className="ev-row-action"
          aria-label={`查看 ${item.event_id} 的详情`}
          onClick={(event) => {
            event.stopPropagation();
            setSelectedEvent(item);
          }}
        >
          详情
        </Button>
      ),
    },
  ];

  return (
    <Drawer
      open={Boolean(endpoint)}
      size={720}
      onClose={close}
      className="evd"
      styles={{ body: { padding: '20px 24px 32px' } }}
      title={
        selectedEvent ? (
          <div className="evd-title">
            <strong>敏感数据证据</strong>
            <span>
              {dayjs(selectedEvent.observed_at).format('YYYY-MM-DD HH:mm:ss')}
            </span>
          </div>
        ) : (
          <div className="evd-title">
            <strong>{endpoint?.hostname || '终端敏感事件'}</strong>
            {endpoint ? <span>{endpoint.event_count} 条命中</span> : null}
          </div>
        )
      }
      extra={
        selectedEvent ? (
          <Space>
            <Button
              size="small"
              icon={<ArrowLeftOutlined />}
              onClick={() => setSelectedEvent(null)}
            >
              返回事件列表
            </Button>
            <Button
              size="small"
              disabled={selectedIndex <= 0}
              onClick={() =>
                selectedIndex > 0 &&
                setSelectedEvent(results.items[selectedIndex - 1])
              }
            >
              上一条
            </Button>
            <Button
              size="small"
              disabled={
                selectedIndex < 0 || selectedIndex >= results.items.length - 1
              }
              onClick={() =>
                selectedIndex >= 0 &&
                selectedIndex < results.items.length - 1 &&
                setSelectedEvent(results.items[selectedIndex + 1])
              }
            >
              下一条
            </Button>
          </Space>
        ) : null
      }
    >
      {selectedEvent ? (
        <EventEvidence event={selectedEvent} />
      ) : endpoint ? (
        <div className="evd-body">
          <section className="evd-endpoint">
            <div className="evd-endpoint__meta">
              <div>
                <span>命中事件</span>
                <b>{endpoint.event_count}</b>
              </div>
              <div>
                <span>涉及分类</span>
                <b>{endpoint.categories.length}</b>
              </div>
              <div>
                <span>最近命中</span>
                <b className="is-text">
                  {dayjs(endpoint.last_seen).format('YYYY-MM-DD HH:mm:ss')}
                </b>
              </div>
            </div>
            <div className="ev-chips">
              {endpoint.categories.map((category) => (
                <span
                  key={category.value}
                  className={`ev-chip ev-tone-${categoryTone(category.value)}`}
                  title={category.value}
                >
                  {categoryLabel(category.value)} ×{category.count}
                </span>
              ))}
            </div>
            <Typography.Text type="secondary">
              事件列表继承当前页面的分类、时间与搜索筛选。
            </Typography.Text>
          </section>

          {error ? (
            <Alert
              type="error"
              showIcon
              title="无法加载该终端的敏感事件"
              description={error}
              action={<Button onClick={load}>重试</Button>}
            />
          ) : (
            <Table<SensitiveEvent>
              rowKey="event_id"
              className="ev-table"
              columns={columns}
              dataSource={results.items}
              loading={loading}
              size="small"
              pagination={{
                current: page,
                pageSize,
                total: results.total,
                showSizeChanger: false,
                size: 'small',
                onChange: (next) => {
                  setSelectedEvent(null);
                  setPage(next);
                },
              }}
              rowClassName={(item) => {
                const level = eventLevel(item);
                return `ev-row ev-tone-${level ? severityTone(level) : 'other'}`;
              }}
              onRow={(item) => ({
                onClick: () => setSelectedEvent(item),
              })}
              locale={{
                emptyText: (
                  <Empty
                    image={Empty.PRESENTED_IMAGE_SIMPLE}
                    description="没有符合筛选条件的命中"
                  />
                ),
              }}
            />
          )}
        </div>
      ) : null}
    </Drawer>
  );
}
