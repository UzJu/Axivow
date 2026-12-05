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
  Table,
  Tag,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import dayjs, { type Dayjs } from 'dayjs';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { SecurityPage, StatStrip } from '@/components/SecurityPage';
import {
  getSensitiveEventSummary,
  type SensitiveEndpointGroup,
  type SensitiveEventFilter,
  type SensitiveEventSummary,
} from '@/services/axivow/sensitive-events';
import EndpointSensitiveDrawer from './endpoint-drawer';
import {
  categoryLabel,
  categoryTone,
  eventSeverity,
  severityTone,
} from './shared';
import './style.less';

const { RangePicker } = DatePicker;

const emptySummary: SensitiveEventSummary = {
  total: 0,
  categories: [],
  endpoint_count: 0,
  unassigned_count: 0,
  endpoints: [],
};

function endpointTone(group: SensitiveEndpointGroup) {
  if (!group.categories.length) return 'other';
  return severityTone(
    eventSeverity(group.categories.map((item) => item.value)),
  );
}

export default function SensitiveEventsPage() {
  const [summary, setSummary] = useState<SensitiveEventSummary>(emptySummary);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [filters, setFilters] = useState<SensitiveEventFilter>({});
  const [qDraft, setQDraft] = useState('');
  const [rangeDraft, setRangeDraft] = useState<[Dayjs, Dayjs] | null>(null);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [selected, setSelected] = useState<SensitiveEndpointGroup | null>(null);
  const requestId = useRef(0);

  const load = useCallback(async () => {
    const id = ++requestId.current;
    setLoading(true);
    try {
      const result = await getSensitiveEventSummary(filters);
      if (id !== requestId.current) return;
      setSummary(result);
      setError(null);
    } catch (err) {
      if (id !== requestId.current) return;
      setError(err instanceof Error ? err.message : '加载敏感事件汇总失败');
    } finally {
      if (id === requestId.current) setLoading(false);
    }
  }, [filters]);

  useEffect(() => {
    load();
  }, [load]);

  const applyFilters = () => {
    const next: SensitiveEventFilter = {};
    if (qDraft.trim()) next.q = qDraft.trim();
    if (filters.category) next.category = filters.category;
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
      const next: SensitiveEventFilter = { ...prev };
      if (value) next.category = value;
      else delete next.category;
      return next;
    });
  };

  const reset = () => {
    setQDraft('');
    setRangeDraft(null);
    setPage(1);
    setFilters({});
  };

  const hasFilters =
    Boolean(filters.q) || Boolean(filters.category) || Boolean(filters.from);

  const facets = useMemo(() => {
    const items = summary.categories.map((item) => ({ ...item }));
    if (
      filters.category &&
      !items.some((item) => item.value === filters.category)
    ) {
      items.unshift({ value: filters.category, count: 0 });
    }
    return items;
  }, [summary.categories, filters.category]);

  const columns: ColumnsType<SensitiveEndpointGroup> = [
    {
      title: '终端 / Agent',
      key: 'endpoint',
      render: (_, group) => (
        <div className="ev-endpoint-cell">
          <span className="ev-endpoint-name">
            {group.hostname || '未命名终端'}
          </span>
          <span className="ev-agent">
            {group.agent_products.join(' · ') || '—'}
          </span>
        </div>
      ),
    },
    {
      title: '命中',
      key: 'count',
      width: 88,
      render: (_, group) => (
        <span className="ev-count">{group.event_count}</span>
      ),
    },
    {
      title: '敏感构成',
      key: 'categories',
      width: 460,
      render: (_, group) => (
        <div className="ev-chips">
          {group.categories.length ? (
            group.categories.map((category) => (
              <span
                key={category.value}
                className={`ev-chip ev-tone-${categoryTone(category.value)}`}
                title={category.value}
              >
                {categoryLabel(category.value)} ×{category.count}
              </span>
            ))
          ) : (
            <Typography.Text type="secondary">未分类</Typography.Text>
          )}
        </div>
      ),
    },
    {
      title: '最近命中',
      key: 'last_seen',
      width: 140,
      render: (_, group) => (
        <div className="ev-time">
          <strong>{dayjs(group.last_seen).format('HH:mm:ss')}</strong>
          <span>{dayjs(group.last_seen).format('YYYY-MM-DD')}</span>
        </div>
      ),
    },
    {
      title: '',
      key: 'action',
      width: 104,
      render: (_, group) => (
        <Button
          type="link"
          size="small"
          className="ev-row-action"
          onClick={() => setSelected(group)}
        >
          查看事件
        </Button>
      ),
    },
  ];

  return (
    <SecurityPage
      icon={<DatabaseOutlined />}
      title="敏感数据事件"
      subtitle="按终端汇总敏感信息命中；点终端在抽屉中查看该终端的每条命中证据。"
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
          loading={loading && !summary.total}
          error={error ?? undefined}
          items={[
            {
              key: 'total',
              label: '命中事件',
              value: summary.total,
              note: '当前筛选范围内',
            },
            {
              key: 'endpoints',
              label: '涉及终端',
              value: summary.endpoint_count,
              note: '未归属终端的事件不计入',
            },
            {
              key: 'categories',
              label: '涉及分类',
              value: summary.categories.length,
              note: '按命中分类去重',
            },
          ]}
        />

        <section className="ev-toolbar" aria-label="筛选敏感数据事件">
          <div className="ev-toolbar__row">
            <Input
              allowClear
              prefix={<SearchOutlined />}
              placeholder="搜索终端、会话或事件"
              value={qDraft}
              onChange={(event) => setQDraft(event.target.value)}
              onPressEnter={applyFilters}
              className="ev-toolbar__search"
              aria-label="搜索终端、会话或事件"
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
            <div className="ev-facets">
              <span className="ev-facets__label">敏感分类</span>
              <Tag.CheckableTag
                checked={!filters.category}
                onChange={() => pickCategory(undefined)}
                className="ev-facet-tag"
              >
                全部
                <span className="ev-facet-tag__count">{summary.total}</span>
              </Tag.CheckableTag>
              {facets.map((item) => (
                <Tag.CheckableTag
                  key={item.value}
                  checked={filters.category === item.value}
                  onChange={(checked) =>
                    pickCategory(checked ? item.value : undefined)
                  }
                  className="ev-facet-tag"
                >
                  <i
                    className={`ev-facet-tag__dot ev-tone-${categoryTone(item.value)}`}
                    aria-hidden="true"
                  />
                  {categoryLabel(item.value)}
                  <span className="ev-facet-tag__count">{item.count}</span>
                </Tag.CheckableTag>
              ))}
            </div>
          </div>
        </section>

        <section className="ev-ledger">
          <div className="ev-table-tools">
            <div className="ev-table-tools__title">
              <strong>终端命中分布</strong>
              <Typography.Text type="secondary">
                {summary.endpoint_count} 个终端 · {summary.total} 条命中
              </Typography.Text>
            </div>
          </div>
          <div className="ev-ledger__body">
            {error ? (
              <Alert
                type="error"
                showIcon
                title="无法加载敏感事件汇总"
                description={error}
                action={<Button onClick={load}>重试</Button>}
              />
            ) : (
              <>
                <Table<SensitiveEndpointGroup>
                  rowKey="endpoint_id"
                  className="ev-table"
                  columns={columns}
                  dataSource={summary.endpoints}
                  loading={loading}
                  size="middle"
                  pagination={{
                    current: page,
                    pageSize,
                    total: summary.endpoints.length,
                    showSizeChanger: true,
                    pageSizeOptions: [10, 20, 50],
                    onChange: (next, size) => {
                      setPageSize(size);
                      setPage(size !== pageSize ? 1 : next);
                    },
                  }}
                  rowClassName={(group) =>
                    `ev-row ev-tone-${endpointTone(group)}${
                      group.endpoint_id === selected?.endpoint_id
                        ? ' is-selected'
                        : ''
                    }`
                  }
                  onRow={(group) => ({
                    onClick: () => setSelected(group),
                  })}
                  locale={{
                    emptyText: (
                      <Empty
                        image={Empty.PRESENTED_IMAGE_SIMPLE}
                        description="没有符合筛选条件的敏感事件"
                      />
                    ),
                  }}
                />
                {summary.unassigned_count > 0 ? (
                  <p className="ev-unassigned">
                    另有 {summary.unassigned_count} 条命中未归属终端（网关或旧版
                    Agent），不参与终端分组。
                  </p>
                ) : null}
                {summary.endpoint_count > summary.endpoints.length ? (
                  <p className="ev-unassigned">
                    终端较多，仅展示命中最多的 {summary.endpoints.length}{' '}
                    个终端；可缩小时间范围或点击分类进一步筛选。
                  </p>
                ) : null}
              </>
            )}
          </div>
        </section>

        <EndpointSensitiveDrawer
          endpoint={selected}
          filters={filters}
          onClose={() => setSelected(null)}
        />
      </div>
    </SecurityPage>
  );
}
