import {
  DatabaseOutlined,
  InfoCircleOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import {
  Alert,
  Button,
  DatePicker,
  Empty,
  Input,
  Popover,
  Segmented,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import dayjs, { type Dayjs } from 'dayjs';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { SecurityPage, StatStrip } from '@/components/SecurityPage';
import type {
  SensitiveEvent,
  SensitiveEventPage,
} from '@/services/ant-design-pro/api';
import { listSensitiveEvents } from '@/services/ant-design-pro/api';
import SensitiveEventDrawer from './detail-drawer';
import {
  categoryLabel,
  categoryTone,
  eventName,
  eventSeverity,
  InlineExcerpt,
  severityLabel,
} from './shared';
import './style.less';

const { RangePicker } = DatePicker;

type AppliedFilters = {
  q?: string;
  category?: string;
  event?: string;
  action?: 'applied' | 'detected';
  from?: string;
  to?: string;
};

const emptyPage: SensitiveEventPage = {
  items: [],
  total: 0,
  limit: 20,
  offset: 0,
  facets: { categories: [], actions: [] },
};

export default function SensitiveEventsPage() {
  const [data, setData] = useState<SensitiveEventPage>(emptyPage);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [filters, setFilters] = useState<AppliedFilters>({});
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [qDraft, setQDraft] = useState('');
  const [eventDraft, setEventDraft] = useState('');
  const [rangeDraft, setRangeDraft] = useState<[Dayjs, Dayjs] | null>(null);
  const [selected, setSelected] = useState<SensitiveEvent | null>(null);
  const requestId = useRef(0);
  const [view, setView] = useState<string>('events');
  const [density, setDensity] = useState<'small' | 'middle'>('middle');

  const load = useCallback(async () => {
    const id = ++requestId.current;
    setLoading(true);
    try {
      const result = await listSensitiveEvents({
        ...filters,
        page,
        page_size: pageSize,
      });
      if (id !== requestId.current) return;
      setData(result);
      setError(null);
    } catch (err) {
      if (id !== requestId.current) return;
      setError(err instanceof Error ? err.message : '加载敏感数据事件失败');
    } finally {
      if (id === requestId.current) setLoading(false);
    }
  }, [filters, page, pageSize]);

  useEffect(() => {
    load();
  }, [load]);

  const applyFilters = () => {
    const next: AppliedFilters = {};
    if (qDraft.trim()) next.q = qDraft.trim();
    if (eventDraft.trim()) next.event = eventDraft.trim();
    if (filters.category) next.category = filters.category;
    if (filters.action) next.action = filters.action;
    if (rangeDraft) {
      next.from = rangeDraft[0].toISOString();
      next.to = rangeDraft[1].toISOString();
    }
    setPage(1);
    setFilters(next);
  };

  const pickCategory = (value?: string) => {
    setPage(1);
    setFilters((prev) => {
      const next: AppliedFilters = { ...prev };
      if (value) next.category = value;
      else delete next.category;
      return next;
    });
  };

  const pickAction = (value?: 'applied' | 'detected') => {
    setPage(1);
    setFilters((prev) => {
      const next: AppliedFilters = { ...prev };
      if (value) next.action = value;
      else delete next.action;
      return next;
    });
  };

  const reset = () => {
    setQDraft('');
    setEventDraft('');
    setRangeDraft(null);
    setPage(1);
    setFilters({});
  };

  const hasFilters =
    Boolean(filters.q) ||
    Boolean(filters.event) ||
    Boolean(filters.category) ||
    Boolean(filters.action) ||
    Boolean(filters.from);

  const rewriteCount =
    data.facets.actions.find((item) => item.value === 'applied')?.count ?? 0;
  const categoryCount = data.facets.categories.length;

  const facets = useMemo(() => {
    const items = data.facets.categories.map((item) => ({ ...item }));
    if (
      filters.category &&
      !items.some((item) => item.value === filters.category)
    ) {
      items.unshift({ value: filters.category, count: 0 });
    }
    return items;
  }, [data.facets.categories, filters.category]);

  const rows = data.items;

  const sessionRows = useMemo(() => {
    const groups = new Map<string, SensitiveEvent[]>();
    rows.forEach((item) => {
      const key = item.session_id
        ? `${item.endpoint_id}:${item.session_id}`
        : item.event_id;
      groups.set(key, [...(groups.get(key) ?? []), item]);
    });
    return [...groups.entries()].map(([key, items]) => ({ key, items }));
  }, [rows]);
  const columns: ColumnsType<SensitiveEvent> = [
    {
      title: '时间',
      key: 'time',
      width: 150,
      render: (_, item) => (
        <>
          <div>{dayjs(item.observed_at).format('HH:mm:ss')}</div>
          <Typography.Text type="secondary">
            {dayjs(item.observed_at).format('YYYY-MM-DD')}
          </Typography.Text>
        </>
      ),
    },
    {
      title: '风险',
      key: 'risk',
      width: 85,
      render: (_, item) => (
        <Tag
          color={
            categoryTone(
              item.categories.find((c) => categoryTone(c) === 'danger') ??
                item.categories[0],
            ) === 'danger'
              ? 'error'
              : 'gold'
          }
        >
          {severityLabel[eventSeverity(item.categories)]}
        </Tag>
      ),
    },
    {
      title: '事件与命中摘要',
      key: 'event',
      width: 380,
      render: (_, item) => (
        <div className="ev-table-summary">
          <Button
            type="link"
            style={{ padding: 0, height: 'auto' }}
            onClick={() => setSelected(item)}
          >
            {eventName(item.native_event_name)}
          </Button>
          <Typography.Text type="secondary">
            {item.native_event_name}
          </Typography.Text>
          <InlineExcerpt
            excerpt={item.excerpts[0]}
            product={item.agent_product}
          />
        </div>
      ),
    },
    {
      title: '终端 / Agent',
      key: 'host',
      width: 190,
      render: (_, item) => (
        <div className="ev-table-summary">
          <Typography.Text ellipsis={{ tooltip: true }}>
            {item.hostname || item.endpoint_id}
          </Typography.Text>
          <Typography.Text type="secondary">
            {item.agent_product || '—'}
          </Typography.Text>
        </div>
      ),
    },
    {
      title: '敏感类型',
      key: 'categories',
      width: 180,
      render: (_, item) => (
        <Space size={[0, 4]} wrap>
          {item.categories.map((c) => (
            <Tag key={c}>{categoryLabel(c)}</Tag>
          ))}
        </Space>
      ),
    },
    {
      title: 'Agent 处置',
      key: 'action',
      width: 130,
      render: (_, item) => (
        <Tag color={item.applied ? 'success' : 'default'}>
          {item.applied ? '已改写' : '仅检测'}
        </Tag>
      ),
    },
    {
      title: '会话',
      key: 'session',
      width: 130,
      render: (_, item) =>
        item.session_id ? (
          <Button
            type="link"
            size="small"
            onClick={() => {
              setQDraft(item.session_id);
              setPage(1);
              setFilters((prev) => ({ ...prev, q: item.session_id }));
            }}
          >
            {item.session_id.slice(0, 8)}
          </Button>
        ) : (
          '—'
        ),
    },
  ];
  const pagination = {
    current: page,
    pageSize,
    total: data.total,
    showSizeChanger: true,
    pageSizeOptions: [10, 20, 50],
    onChange: (next: number, size: number) => {
      setPageSize(size);
      setPage(size !== pageSize ? 1 : next);
    },
  };

  const actionValue = filters.action ?? 'all';

  return (
    <SecurityPage
      icon={<DatabaseOutlined />}
      title="敏感数据事件"
      subtitle="调查敏感信息命中，区分 Agent 处置结果与上报证据的脱敏状态。"
      actions={
        <Popover
          content="命中事实不等于告警或阻断。原始值已在端点脱敏；未出现的字段不等于未检查。"
          trigger="click"
          placement="bottomRight"
        >
          <Button type="text" icon={<InfoCircleOutlined />}>
            判定口径
          </Button>
        </Popover>
      }
    >
      <div className="ev-page">
        <StatStrip
          loading={loading && !data.total}
          items={[
            { key: 'total', label: '匹配事件数', value: data.total },
            { key: 'rewrite', label: '改写已执行', value: rewriteCount },
            { key: 'categories', label: '涉及分类', value: categoryCount },
          ]}
        />

        <section className="ev-toolbar" aria-label="筛选敏感数据事件">
          <div className="ev-toolbar__row">
            <Input
              allowClear
              prefix={<SearchOutlined />}
              placeholder="搜索主机、会话或事件"
              value={qDraft}
              onChange={(event) => setQDraft(event.target.value)}
              onPressEnter={applyFilters}
              className="ev-toolbar__search"
              aria-label="搜索主机、会话或事件"
            />
            <RangePicker
              showTime
              value={rangeDraft}
              onChange={(value) =>
                setRangeDraft(
                  value?.[0] && value[1] ? [value[0], value[1]] : null,
                )
              }
              className="ev-toolbar__range"
            />
            <Button type="primary" onClick={applyFilters}>
              查询
            </Button>
            {hasFilters ? (
              <Button type="text" onClick={reset}>
                清除筛选
              </Button>
            ) : null}
          </div>
          <div className="ev-toolbar__row ev-toolbar__row--filters">
            <Input
              allowClear
              value={eventDraft}
              placeholder="事件名，如 prompt.attachment"
              onChange={(event) => setEventDraft(event.target.value)}
              onPressEnter={applyFilters}
              className="ev-toolbar__event"
              aria-label="按事件名筛选"
            />
            <span className="ev-toolbar__sep" aria-hidden="true" />
            <div className="ev-facets">
              <span className="ev-facets__label">分类</span>
              <Tag.CheckableTag
                checked={!filters.category}
                onChange={() => pickCategory(undefined)}
              >
                全部
              </Tag.CheckableTag>
              {facets.map((item) => (
                <Tag.CheckableTag
                  key={item.value}
                  checked={filters.category === item.value}
                  onChange={(checked) =>
                    pickCategory(checked ? item.value : undefined)
                  }
                >
                  {categoryLabel(item.value)} {item.count}
                </Tag.CheckableTag>
              ))}
            </div>
            <div className="ev-action-filter">
              <Segmented
                size="small"
                value={actionValue}
                onChange={(value) =>
                  pickAction(
                    value === 'all'
                      ? undefined
                      : (value as 'applied' | 'detected'),
                  )
                }
                options={[
                  { value: 'all', label: '全部动作' },
                  { value: 'detected', label: '仅检测' },
                  { value: 'applied', label: '改写已执行' },
                ]}
              />
            </div>
          </div>
        </section>

        <section className="ev-ledger">
          <div className="ev-table-tools">
            <Segmented
              value={view}
              onChange={(value) => setView(String(value))}
              options={[
                { value: 'events', label: '事件' },
                { value: 'sessions', label: '按会话聚合（本页）' },
              ]}
            />
            <Space>
              <Typography.Text type="secondary">
                {data.total} 个匹配事件
              </Typography.Text>
              <Segmented
                value={density}
                onChange={(value) => setDensity(value as 'small' | 'middle')}
                options={[
                  { value: 'middle', label: '舒适' },
                  { value: 'small', label: '紧凑' },
                ]}
              />
            </Space>
          </div>
          {error ? (
            <Alert
              type="error"
              showIcon
              title="无法加载敏感数据事件"
              description={error}
              action={<Button onClick={load}>重试</Button>}
            />
          ) : view === 'events' ? (
            <Table<SensitiveEvent>
              rowKey="event_id"
              columns={columns}
              dataSource={rows}
              loading={loading}
              size={density}
              scroll={{ x: 1240 }}
              pagination={pagination}
              rowClassName={(item) =>
                item.event_id === selected?.event_id ? 'ev-table-selected' : ''
              }
              locale={{
                emptyText: <Empty description="没有符合筛选条件的事件" />,
              }}
            />
          ) : (
            <>
              <Typography.Text type="secondary">
                仅聚合当前分页的事件；翻页可查看其他结果。不同终端的会话分别展示。
              </Typography.Text>
              <Table
                rowKey="key"
                dataSource={sessionRows}
                loading={loading}
                size={density}
                pagination={pagination}
                scroll={{ x: 700 }}
                columns={[
                  {
                    title: '会话',
                    render: (_, group) =>
                      group.items[0].session_id || '无会话 ID',
                  },
                  {
                    title: '终端',
                    render: (_, group) =>
                      group.items[0].hostname || group.items[0].endpoint_id,
                  },
                  {
                    title: '本页事件数',
                    render: (_, group) => group.items.length,
                  },
                  {
                    title: '敏感类型',
                    render: (_, group) => (
                      <Space wrap>
                        {[
                          ...new Set(
                            group.items.flatMap((item) => item.categories),
                          ),
                        ].map((c) => (
                          <Tag key={c}>{categoryLabel(c)}</Tag>
                        ))}
                      </Space>
                    ),
                  },
                ]}
                expandable={{
                  expandedRowRender: (group) => (
                    <Table
                      rowKey="event_id"
                      columns={columns}
                      dataSource={group.items}
                      pagination={false}
                      size="small"
                      scroll={{ x: 1240 }}
                    />
                  ),
                }}
              />
            </>
          )}
        </section>

        <SensitiveEventDrawer
          key={selected?.event_id ?? 'closed'}
          event={selected}
          onClose={() => setSelected(null)}
          previous={
            rows[
              rows.findIndex((item) => item.event_id === selected?.event_id) - 1
            ]
          }
          next={
            rows[
              rows.findIndex((item) => item.event_id === selected?.event_id) + 1
            ]
          }
          onNavigate={setSelected}
        />
      </div>
    </SecurityPage>
  );
}
