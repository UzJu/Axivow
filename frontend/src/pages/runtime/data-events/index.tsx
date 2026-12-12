import { DatabaseOutlined, QuestionCircleOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Alert, Button, Tabs, Tooltip } from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { SecurityPage } from '@/components/SecurityPage';
import {
  getSensitiveEventSummary,
  listSensitiveEvents,
  type SensitiveEndpointGroup,
} from '@/services/axivow/sensitive-events';
import EndpointSummary from './endpoint-summary';
import EventDetailDrawer from './event-detail-drawer';
import EventList from './event-list';
import FilterPanel from './filter-panel';
import {
  type AppliedFilters,
  emptyFilters,
  emptyPage,
  emptySummary,
  errorText,
  type TabKey,
} from './filters';
import { eventName, type SensitiveEventView, shortId } from './shared';
import './style.less';

export default function SensitiveEventsPage() {
  const intl = useIntl();
  const [tab, setTab] = useState<TabKey>('events');
  const [filters, setFilters] = useState<AppliedFilters>(emptyFilters);
  const [qDraft, setQDraft] = useState('');
  const [selectedEndpointLabel, setSelectedEndpointLabel] = useState('');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [endpointPage, setEndpointPage] = useState(1);
  const [endpointPageSize, setEndpointPageSize] = useState(10);

  const [summary, setSummary] = useState(emptySummary);
  const [summaryLoading, setSummaryLoading] = useState(true);
  const [summaryError, setSummaryError] = useState<string | null>(null);
  const [categoryScope, setCategoryScope] = useState(emptySummary);
  const [categoryScopeError, setCategoryScopeError] = useState(false);
  const [endpointDirectory, setEndpointDirectory] = useState(emptySummary);
  const [eventScope, setEventScope] = useState(emptyPage);
  const [eventScopeError, setEventScopeError] = useState(false);
  const [eventsPage, setEventsPage] = useState(emptyPage);
  const [eventsLoading, setEventsLoading] = useState(true);
  const [eventsError, setEventsError] = useState<string | null>(null);
  const [selectedEvent, setSelectedEvent] = useState<SensitiveEventView | null>(
    null,
  );

  const summaryRequest = useRef(0);
  const categoryRequest = useRef(0);
  const directoryRequest = useRef(0);
  const eventScopeRequest = useRef(0);
  const eventsRequest = useRef(0);

  const filteredParams = useMemo(
    () => ({
      endpoint_id: filters.endpointId || undefined,
      agent_product: filters.agentProduct || undefined,
      category: filters.category || undefined,
      event: filters.event || undefined,
      q: filters.q || undefined,
      from: filters.range?.[0].toISOString(),
      to: filters.range?.[1].toISOString(),
    }),
    [filters],
  );

  const summaryParams = useMemo(
    () => ({
      ...filteredParams,
      endpoint_page: endpointPage,
      endpoint_page_size: endpointPageSize,
    }),
    [filteredParams, endpointPage, endpointPageSize],
  );

  const categoryScopeParams = useMemo(
    () => ({ ...filteredParams, category: undefined }),
    [filteredParams],
  );

  const eventScopeParams = useMemo(
    () => ({ ...filteredParams, event: undefined, page: 1, page_size: 1 }),
    [filteredParams],
  );

  const loadSummary = useCallback(async () => {
    const id = ++summaryRequest.current;
    setSummaryLoading(true);
    try {
      const result = await getSensitiveEventSummary(summaryParams);
      if (id !== summaryRequest.current) return;
      setSummary(result);
      setSummaryError(null);
    } catch (err) {
      if (id !== summaryRequest.current) return;
      setSummaryError(
        errorText(
          err,
          intl.formatMessage({
            id: 'pages.runtime.dataEvents.summaryLoadFailed',
            defaultMessage: '加载敏感事件汇总失败',
          }),
        ),
      );
    } finally {
      if (id === summaryRequest.current) setSummaryLoading(false);
    }
  }, [summaryParams, intl]);

  useEffect(() => {
    loadSummary();
  }, [loadSummary]);

  useEffect(() => {
    const id = ++categoryRequest.current;
    getSensitiveEventSummary(categoryScopeParams)
      .then((result) => {
        if (id !== categoryRequest.current) return;
        setCategoryScope(result);
        setCategoryScopeError(false);
      })
      .catch(() => {
        if (id !== categoryRequest.current) return;
        setCategoryScopeError(true);
      });
  }, [categoryScopeParams]);

  useEffect(() => {
    const id = ++directoryRequest.current;
    getSensitiveEventSummary({ endpoint_page_size: 200 })
      .then((result) => {
        if (id !== directoryRequest.current) return;
        setEndpointDirectory(result);
      })
      .catch(() => {
        if (id !== directoryRequest.current) return;
        setEndpointDirectory(emptySummary);
      });
  }, []);

  useEffect(() => {
    const id = ++eventScopeRequest.current;
    listSensitiveEvents(eventScopeParams)
      .then((result) => {
        if (id !== eventScopeRequest.current) return;
        setEventScope(result);
        setEventScopeError(false);
      })
      .catch(() => {
        if (id !== eventScopeRequest.current) return;
        setEventScopeError(true);
      });
  }, [eventScopeParams]);

  const loadEvents = useCallback(async () => {
    const id = ++eventsRequest.current;
    setEventsLoading(true);
    try {
      const result = await listSensitiveEvents({
        ...filteredParams,
        page,
        page_size: pageSize,
      });
      if (id !== eventsRequest.current) return;
      setEventsPage(result);
      setEventsError(null);
    } catch (err) {
      if (id !== eventsRequest.current) return;
      setEventsError(
        errorText(
          err,
          intl.formatMessage({
            id: 'pages.runtime.dataEvents.eventsLoadFailed',
            defaultMessage: '加载敏感事件失败',
          }),
        ),
      );
    } finally {
      if (id === eventsRequest.current) setEventsLoading(false);
    }
  }, [filteredParams, page, pageSize, intl]);

  useEffect(() => {
    loadEvents();
  }, [loadEvents]);

  const updateFilters = useCallback((patch: Partial<AppliedFilters>) => {
    setFilters((prev) => ({ ...prev, ...patch }));
    setPage(1);
    setEndpointPage(1);
  }, []);

  const applySearch = (value: string) => {
    setQDraft(value);
    updateFilters({ q: value.trim() });
  };

  const reset = () => {
    setFilters(emptyFilters);
    setQDraft('');
    setSelectedEndpointLabel('');
    setPage(1);
    setEndpointPage(1);
  };

  const unnamedEndpoint = intl.formatMessage({
    id: 'pages.runtime.dataEvents.unnamedEndpoint',
    defaultMessage: '未命名终端',
  });

  const endpointOptions = useMemo(() => {
    const map = new Map<string, string>();
    for (const group of endpointDirectory.endpoints) {
      map.set(group.endpoint_id, group.hostname || unnamedEndpoint);
    }
    for (const group of summary.endpoints) {
      map.set(group.endpoint_id, group.hostname || unnamedEndpoint);
    }
    return Array.from(map, ([value, label]) => ({
      value,
      label: `${label} · ${shortId(value)}`,
    }));
  }, [endpointDirectory, summary, unnamedEndpoint]);

  const categoryFacets = useMemo(() => {
    const source = categoryScopeError
      ? summary.categories
      : categoryScope.categories;
    const items = source.map((item) => ({ ...item }));
    if (
      filters.category &&
      !items.some((item) => item.value === filters.category)
    ) {
      items.unshift({ value: filters.category, count: 0 });
    }
    return items;
  }, [categoryScopeError, categoryScope, summary, filters.category]);

  const agentProductOptions = useMemo(() => {
    const products = new Set<string>();
    for (const group of endpointDirectory.endpoints) {
      for (const product of group.agent_products) {
        if (product) products.add(product);
      }
    }
    for (const group of summary.endpoints) {
      for (const product of group.agent_products) {
        if (product) products.add(product);
      }
    }
    if (filters.agentProduct) products.add(filters.agentProduct);
    return Array.from(products)
      .sort()
      .map((value) => ({ value, label: value }));
  }, [endpointDirectory, summary, filters.agentProduct]);

  const eventFacets = useMemo(() => {
    const source = eventScopeError
      ? eventsPage.facets.events
      : eventScope.facets.events;
    const items = source.map((item) => ({ ...item }));
    if (filters.event && !items.some((item) => item.value === filters.event)) {
      items.unshift({ value: filters.event, count: 0 });
    }
    return items;
  }, [eventScopeError, eventScope, eventsPage, filters.event]);

  const eventSelectOptions = useMemo(
    () =>
      eventFacets.map((item) => ({
        value: item.value,
        label: eventName(item.value),
      })),
    [eventFacets],
  );

  const scopeTotal = categoryScopeError ? undefined : categoryScope.total;
  const endpointLabel = filters.endpointId
    ? selectedEndpointLabel ||
      endpointOptions.find((item) => item.value === filters.endpointId)
        ?.label ||
      shortId(filters.endpointId)
    : '';
  const endpointSelectOptions = useMemo(() => {
    if (
      filters.endpointId &&
      !endpointOptions.some((item) => item.value === filters.endpointId)
    ) {
      return [
        { value: filters.endpointId, label: endpointLabel },
        ...endpointOptions,
      ];
    }
    return endpointOptions;
  }, [endpointOptions, endpointLabel, filters.endpointId]);

  const activeCount = [
    filters.q,
    filters.category,
    filters.event,
    filters.agentProduct,
    filters.endpointId,
    filters.range,
  ].filter(Boolean).length;

  const handleEndpointChange = (value?: string) => {
    const option = endpointOptions.find((item) => item.value === value);
    setSelectedEndpointLabel(option?.label ?? '');
    updateFilters({ endpointId: value ?? '' });
  };

  const handleViewEvents = (group: SensitiveEndpointGroup) => {
    setSelectedEndpointLabel(
      `${group.hostname || unnamedEndpoint} · ${shortId(group.endpoint_id)}`,
    );
    updateFilters({ endpointId: group.endpoint_id });
    setTab('events');
  };

  const handlePageChange = (next: number, size: number) => {
    setPageSize(size);
    setPage(size === pageSize ? next : 1);
  };

  const handleEndpointPageChange = (next: number, size: number) => {
    if (size !== endpointPageSize) {
      setEndpointPageSize(size);
      setEndpointPage(1);
      return;
    }
    setEndpointPage(next);
  };

  return (
    <SecurityPage
      icon={<DatabaseOutlined />}
      title={intl.formatMessage({
        id: 'pages.runtime.dataEvents.page.title',
        defaultMessage: '敏感数据事件',
      })}
      subtitle={intl.formatMessage({
        id: 'pages.runtime.dataEvents.page.subtitle',
        defaultMessage: '查看端点上报的敏感信息命中、脱敏片段与终端分布。',
      })}
      actions={
        <Tooltip
          title={intl.formatMessage({
            id: 'pages.runtime.dataEvents.page.judgmentTooltip',
            defaultMessage:
              '命中事实来自端点检测与脱敏上报，不代表已外发或已阻断。未归属终端的事件来自网关或旧版 Agent，仍可在事件列表查询。',
          })}
        >
          <Button type="text" icon={<QuestionCircleOutlined />}>
            {intl.formatMessage({
              id: 'pages.runtime.dataEvents.page.judgmentCriteria',
              defaultMessage: '判定口径',
            })}
          </Button>
        </Tooltip>
      }
    >
      <div className="ev-page">
        <FilterPanel
          summary={summary}
          summaryLoading={summaryLoading}
          summaryError={summaryError}
          filters={filters}
          qDraft={qDraft}
          categoryFacets={categoryFacets}
          scopeTotal={scopeTotal}
          endpointOptions={endpointSelectOptions}
          agentProductOptions={agentProductOptions}
          eventSelectOptions={eventSelectOptions}
          activeCount={activeCount}
          endpointLabel={endpointLabel}
          onQDraftChange={setQDraft}
          onSubmit={() => applySearch(qDraft)}
          onUpdate={updateFilters}
          onReset={reset}
          onEndpointChange={handleEndpointChange}
          onClearEndpointLabel={() => setSelectedEndpointLabel('')}
        />

        {summaryError ? (
          <Alert
            type="error"
            showIcon
            title={intl.formatMessage({
              id: 'pages.runtime.dataEvents.summaryErrorTitle',
              defaultMessage: '筛选汇总查询失败',
            })}
            description={intl.formatMessage(
              {
                id: 'pages.runtime.dataEvents.summaryErrorDescription',
                defaultMessage:
                  '{error}。统计与终端汇总暂不可用，事件列表仍可独立查询。',
              },
              { error: summaryError },
            )}
            action={
              <Button onClick={loadSummary}>
                {intl.formatMessage({
                  id: 'pages.runtime.dataEvents.retry',
                  defaultMessage: '重试',
                })}
              </Button>
            }
          />
        ) : null}

        <Tabs
          activeKey={tab}
          onChange={(key) => setTab(key as TabKey)}
          items={[
            {
              key: 'events',
              label: intl.formatMessage({
                id: 'pages.runtime.dataEvents.tab.events',
                defaultMessage: '事件列表',
              }),
              children: (
                <EventList
                  page={eventsPage}
                  pageNumber={page}
                  loading={eventsLoading}
                  error={eventsError}
                  onRetry={loadEvents}
                  onOpen={setSelectedEvent}
                  onPageChange={handlePageChange}
                />
              ),
            },
            {
              key: 'endpoints',
              label: intl.formatMessage({
                id: 'pages.runtime.dataEvents.tab.endpoints',
                defaultMessage: '终端汇总',
              }),
              children: (
                <EndpointSummary
                  summary={summary}
                  loading={summaryLoading}
                  error={summaryError}
                  page={endpointPage}
                  pageSize={endpointPageSize}
                  onPageChange={handleEndpointPageChange}
                  onRetry={loadSummary}
                  onViewEvents={handleViewEvents}
                />
              ),
            },
          ]}
        />

        <EventDetailDrawer
          event={selectedEvent}
          onClose={() => setSelectedEvent(null)}
        />
      </div>
    </SecurityPage>
  );
}
