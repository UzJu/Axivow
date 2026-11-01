import {
  InfoCircleOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import {
  Button,
  DatePicker,
  Input,
  Pagination,
  Popover,
  Select,
  Skeleton,
  Tag,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useCallback, useEffect, useRef, useState } from 'react';
import type {
  SensitiveEvent,
  SensitiveEventPage,
} from '@/services/ant-design-pro/api';
import { listSensitiveEvents } from '@/services/ant-design-pro/api';
import SensitiveEventDrawer from './detail-drawer';
import { categoryColor, categoryTone, InlineExcerpt } from './shared';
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
  const [categoryDraft, setCategoryDraft] = useState<string>();
  const [actionDraft, setActionDraft] = useState<'applied' | 'detected'>();
  const [rangeDraft, setRangeDraft] = useState<[Dayjs, Dayjs] | null>(null);
  const [selected, setSelected] = useState<SensitiveEvent | null>(null);
  const requestId = useRef(0);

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
    if (categoryDraft) next.category = categoryDraft;
    if (actionDraft) next.action = actionDraft;
    if (rangeDraft) {
      next.from = rangeDraft[0].toISOString();
      next.to = rangeDraft[1].toISOString();
    }
    setPage(1);
    setFilters(next);
  };

  const reset = () => {
    setQDraft('');
    setEventDraft('');
    setCategoryDraft(undefined);
    setActionDraft(undefined);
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
  const categoryOptions = data.facets.categories.map((item) => ({
    value: item.value,
    label: `${item.value} · ${item.count}`,
  }));

  const rows = data.items;

  return (
    <div className="dlp-page">
      <header className="dlp-head">
        <div className="dlp-head__title">
          <h1>敏感数据事件</h1>
          <Popover
            content="命中事实不等于告警或阻断。原始值已在端点脱敏；未出现的字段不等于未检查。"
            trigger="click"
            placement="bottomLeft"
          >
            <Button
              type="text"
              size="small"
              icon={<InfoCircleOutlined />}
              aria-label="判定口径"
            />
          </Popover>
        </div>
        <div className="dlp-head__stats">
          <span>
            <b>{data.total}</b> 命中
          </span>
          <span>
            <b>{rewriteCount}</b> 改写
          </span>
          <span>
            <b>{categoryCount}</b> 分类
          </span>
        </div>
      </header>

      <section className="dlp-toolbar" aria-label="筛选敏感数据事件">
        <div className="dlp-toolbar__row">
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="搜索主机、会话或事件"
            value={qDraft}
            onChange={(event) => setQDraft(event.target.value)}
            onPressEnter={applyFilters}
            className="dlp-toolbar__search"
          />
          <RangePicker
            showTime
            value={rangeDraft}
            onChange={(value) =>
              setRangeDraft(
                value?.[0] && value[1] ? [value[0], value[1]] : null,
              )
            }
            className="dlp-toolbar__range"
          />
          <Button type="primary" onClick={applyFilters}>
            查询
          </Button>
        </div>
        <div className="dlp-toolbar__row dlp-toolbar__row--secondary">
          <Select
            allowClear
            value={categoryDraft}
            placeholder="数据分类"
            options={categoryOptions}
            onChange={setCategoryDraft}
            className="dlp-toolbar__select"
            notFoundContent="暂无分类"
          />
          <Select
            allowClear
            value={actionDraft}
            placeholder="策略动作"
            options={[
              { value: 'detected', label: '仅检测' },
              { value: 'applied', label: '改写已执行' },
            ]}
            onChange={setActionDraft}
            className="dlp-toolbar__select dlp-toolbar__select--short"
          />
          <Input
            allowClear
            value={eventDraft}
            placeholder="事件名，如 prompt.attachment"
            onChange={(event) => setEventDraft(event.target.value)}
            onPressEnter={applyFilters}
            className="dlp-toolbar__event"
          />
          {hasFilters ? (
            <Button type="text" onClick={reset}>
              清除筛选
            </Button>
          ) : null}
        </div>
      </section>

      {error ? (
        <div className="dlp-error">
          <strong>无法加载敏感数据事件</strong>
          <span>{error}</span>
          <Button size="small" onClick={load}>
            重试
          </Button>
        </div>
      ) : (
        <section className="dlp-ledger" aria-busy={loading}>
          <div className="dlp-ledger__head" aria-hidden="true">
            <span>时间</span>
            <span>事件</span>
            <span>结果</span>
          </div>
          {loading && rows.length === 0 ? (
            <div className="dlp-skeleton">
              {[0, 1, 2, 3].map((key) => (
                <Skeleton key={key} active paragraph={{ rows: 1 }} />
              ))}
            </div>
          ) : rows.length === 0 ? (
            <div className="dlp-empty">
              <SafetyCertificateOutlined />
              <h3>没有命中</h3>
              <p>调整筛选条件，或到会话详情查看覆盖范围。</p>
              {hasFilters ? <Button onClick={reset}>清除筛选</Button> : null}
            </div>
          ) : (
            <div className={loading ? 'dlp-rows is-loading' : 'dlp-rows'}>
              {rows.map((item) => (
                <button
                  key={item.event_id}
                  type="button"
                  className={`dlp-row dlp-row--${categoryTone(item.categories[0])}`}
                  onClick={() => setSelected(item)}
                >
                  <span className="dlp-row__time">
                    <strong>
                      {dayjs(item.observed_at).format('HH:mm:ss')}
                    </strong>
                    <span>{dayjs(item.observed_at).format('MM-DD')}</span>
                  </span>
                  <span className="dlp-row__body">
                    <span className="dlp-row__meta">
                      <span className="dlp-event">
                        {item.native_event_name}
                      </span>
                      <span className="dlp-host">
                        {item.hostname || item.endpoint_id}
                      </span>
                      {item.session_id ? (
                        <span className="dlp-session">
                          {item.session_id.slice(0, 8)}
                        </span>
                      ) : null}
                    </span>
                    <InlineExcerpt excerpt={item.excerpts[0]} />
                  </span>
                  <span className="dlp-row__result">
                    <span className="dlp-cats">
                      {item.categories.slice(0, 3).map((category) => (
                        <Tag
                          key={category}
                          color={categoryColor(category)}
                          variant="filled"
                        >
                          {category}
                        </Tag>
                      ))}
                    </span>
                    <span
                      className={`dlp-state ${
                        item.applied ? 'is-rewrite' : 'is-detect'
                      }`}
                    >
                      <i />
                      {item.applied ? '改写已执行' : '仅检测'}
                    </span>
                  </span>
                </button>
              ))}
            </div>
          )}

          <footer className="dlp-pager">
            <span>{data.total} 条</span>
            <Pagination
              size="small"
              current={page}
              pageSize={pageSize}
              total={data.total}
              showSizeChanger
              pageSizeOptions={[10, 20, 50]}
              onChange={(nextPage, nextSize) => {
                if (nextSize !== pageSize) {
                  setPageSize(nextSize);
                  setPage(1);
                  return;
                }
                setPage(nextPage);
              }}
            />
          </footer>
        </section>
      )}

      <SensitiveEventDrawer
        event={selected}
        onClose={() => setSelected(null)}
      />
    </div>
  );
}
