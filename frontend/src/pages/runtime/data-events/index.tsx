import { DatabaseOutlined, QuestionCircleOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Card,
  DatePicker,
  Flex,
  Form,
  Input,
  Select,
  Space,
  Statistic,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { Dayjs } from 'dayjs';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { SecurityPage } from '@/components/SecurityPage';
import {
  getSensitiveEventSummary,
  listSensitiveEvents,
  type SensitiveEndpointGroup,
  type SensitiveEventListPage,
  type SensitiveEventSummary,
} from '@/services/axivow/sensitive-events';
import EndpointSummary from './endpoint-summary';
import EventDetailDrawer from './event-detail-drawer';
import EventList from './event-list';
import {
  categoryLabel,
  eventName,
  type SensitiveEventView,
  shortId,
} from './shared';
import './style.less';

const { RangePicker } = DatePicker;

type TabKey = 'events' | 'endpoints';

type AppliedFilters = {
  q: string;
  category: string;
  event: string;
  agentProduct: string;
  endpointId: string;
  range: [Dayjs, Dayjs] | null;
};

const emptyFilters: AppliedFilters = {
  q: '',
  category: '',
  event: '',
  agentProduct: '',
  endpointId: '',
  range: null,
};

const emptySummary: SensitiveEventSummary = {
  total: 0,
  categories: [],
  endpoint_count: 0,
  unassigned_count: 0,
  endpoint_limit: 50,
  endpoint_offset: 0,
  endpoints: [],
};

const emptyPage: SensitiveEventListPage = {
  items: [],
  total: 0,
  limit: 20,
  offset: 0,
  facets: { categories: [], actions: [], events: [] },
};

function errorText(error: unknown, fallback: string) {
  return error instanceof Error ? error.message : fallback;
}

function rangeLabel(range: [Dayjs, Dayjs]) {
  return `${range[0].format('YYYY-MM-DD HH:mm')} ~ ${range[1].format(
    'YYYY-MM-DD HH:mm',
  )}`;
}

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

  const [summary, setSummary] = useState<SensitiveEventSummary>(emptySummary);
  const [summaryLoading, setSummaryLoading] = useState(true);
  const [summaryError, setSummaryError] = useState<string | null>(null);
  const [categoryScope, setCategoryScope] =
    useState<SensitiveEventSummary>(emptySummary);
  const [categoryScopeError, setCategoryScopeError] = useState(false);
  const [endpointDirectory, setEndpointDirectory] =
    useState<SensitiveEventSummary>(emptySummary);
  const [eventScope, setEventScope] =
    useState<SensitiveEventListPage>(emptyPage);
  const [eventScopeError, setEventScopeError] = useState(false);
  const [eventsPage, setEventsPage] =
    useState<SensitiveEventListPage>(emptyPage);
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
        <Card
          size="small"
          variant="outlined"
          styles={{ body: { padding: 14 } }}
        >
          <Flex gap={48} wrap align="center">
            <Statistic
              title={
                <Space size={4}>
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.stats.events',
                    defaultMessage: '事件数',
                  })}
                  <Tooltip
                    title={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.stats.eventsTooltip',
                      defaultMessage:
                        '当前筛选范围内的命中事件条数；与事件列表总数一致。',
                    })}
                  >
                    <QuestionCircleOutlined />
                  </Tooltip>
                </Space>
              }
              value={summaryError ? '—' : summary.total}
              loading={summaryLoading}
              styles={{ content: { fontSize: 22 } }}
            />
            <Statistic
              title={
                <Space size={4}>
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.stats.endpoints',
                    defaultMessage: '涉及终端数',
                  })}
                  <Tooltip
                    title={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.stats.endpointsTooltip',
                      defaultMessage:
                        '当前范围内不同终端 ID 的数量。未归属终端的事件计入事件数，但不计入终端数。',
                    })}
                  >
                    <QuestionCircleOutlined />
                  </Tooltip>
                </Space>
              }
              value={summaryError ? '—' : summary.endpoint_count}
              loading={summaryLoading}
              styles={{ content: { fontSize: 22 } }}
            />
            <Statistic
              title={
                <Space size={4}>
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.stats.categories',
                    defaultMessage: '敏感分类数',
                  })}
                  <Tooltip
                    title={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.stats.categoriesTooltip',
                      defaultMessage:
                        '当前范围内出现过的敏感分类去重数量。单条事件可同时命中多个分类。',
                    })}
                  >
                    <QuestionCircleOutlined />
                  </Tooltip>
                </Space>
              }
              value={summaryError ? '—' : summary.categories.length}
              loading={summaryLoading}
              styles={{ content: { fontSize: 22 } }}
            />
          </Flex>
        </Card>

        <Card
          size="small"
          variant="outlined"
          styles={{ body: { padding: 16 } }}
        >
          <Flex vertical gap={12}>
            <Form
              layout="inline"
              onFinish={() => applySearch(qDraft)}
              style={{ rowGap: 12 }}
            >
              <Form.Item
                label={
                  <Space size={4}>
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.keyword',
                      defaultMessage: '关键词',
                    })}
                    <Tooltip
                      title={intl.formatMessage({
                        id: 'pages.runtime.dataEvents.filter.keywordTooltip',
                        defaultMessage:
                          '后端搜索覆盖终端名、用户、会话 ID 与原生事件名。',
                      })}
                    >
                      <QuestionCircleOutlined />
                    </Tooltip>
                  </Space>
                }
              >
                <Input.Search
                  allowClear
                  value={qDraft}
                  placeholder={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.filter.keywordPlaceholder',
                    defaultMessage: '搜索终端名、用户、会话或事件名',
                  })}
                  style={{ width: 280 }}
                  onChange={(event) => {
                    const value = event.target.value;
                    setQDraft(value);
                    if (!value && filters.q) updateFilters({ q: '' });
                  }}
                  onSearch={applySearch}
                />
              </Form.Item>
              <Form.Item
                label={intl.formatMessage({
                  id: 'pages.runtime.dataEvents.filter.time',
                  defaultMessage: '时间',
                })}
              >
                <RangePicker
                  showTime
                  value={filters.range}
                  onChange={(value) => {
                    if (value?.[0] && value[1]) {
                      updateFilters({ range: [value[0], value[1]] });
                    } else {
                      updateFilters({ range: null });
                    }
                  }}
                />
              </Form.Item>
              <Form.Item
                label={
                  <Space size={4}>
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.endpoint',
                      defaultMessage: '终端',
                    })}
                    <Tooltip
                      title={intl.formatMessage({
                        id: 'pages.runtime.dataEvents.filter.endpointTooltip',
                        defaultMessage:
                          '候选来自最近命中的终端；同名终端以 ID 区分。',
                      })}
                    >
                      <QuestionCircleOutlined />
                    </Tooltip>
                  </Space>
                }
              >
                <Select
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  value={filters.endpointId || undefined}
                  placeholder={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.filter.allEndpoints',
                    defaultMessage: '全部终端',
                  })}
                  style={{ width: 260 }}
                  options={endpointSelectOptions}
                  onChange={handleEndpointChange}
                />
              </Form.Item>
              <Form.Item
                label={intl.formatMessage({
                  id: 'pages.runtime.dataEvents.filter.agent',
                  defaultMessage: 'Agent',
                })}
              >
                <Select
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  value={filters.agentProduct || undefined}
                  placeholder={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.filter.allAgents',
                    defaultMessage: '全部 Agent',
                  })}
                  style={{ width: 180 }}
                  options={agentProductOptions}
                  onChange={(value) =>
                    updateFilters({ agentProduct: value ?? '' })
                  }
                />
              </Form.Item>
              <Form.Item
                label={
                  <Space size={4}>
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.eventType',
                      defaultMessage: '事件类型',
                    })}
                    <Tooltip
                      title={intl.formatMessage({
                        id: 'pages.runtime.dataEvents.filter.eventTypeTooltip',
                        defaultMessage:
                          '按原生事件名精确匹配；计数为不含事件类型筛选时的当前范围。',
                      })}
                    >
                      <QuestionCircleOutlined />
                    </Tooltip>
                  </Space>
                }
              >
                <Select
                  allowClear
                  showSearch={{
                    filterOption: (input, option) =>
                      String(option?.value ?? '')
                        .toLowerCase()
                        .includes(input.toLowerCase()) ||
                      eventName(String(option?.value ?? ''))
                        .toLowerCase()
                        .includes(input.toLowerCase()),
                  }}
                  optionRender={(option) => {
                    const nativeName = String(option.value ?? '');
                    const friendly = eventName(nativeName);
                    return (
                      <Space size={6}>
                        <span>{friendly}</span>
                        {friendly !== nativeName ? (
                          <Typography.Text
                            type="secondary"
                            code
                            style={{ fontSize: 12 }}
                          >
                            {nativeName}
                          </Typography.Text>
                        ) : null}
                      </Space>
                    );
                  }}
                  value={filters.event || undefined}
                  placeholder={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.filter.allEventTypes',
                    defaultMessage: '全部事件类型',
                  })}
                  style={{ width: 320 }}
                  options={eventSelectOptions}
                  onChange={(value) => updateFilters({ event: value ?? '' })}
                />
              </Form.Item>
              <Form.Item>
                <Space>
                  <Button type="primary" htmlType="submit">
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.search',
                      defaultMessage: '查询',
                    })}
                  </Button>
                  {activeCount ? (
                    <Button type="link" onClick={reset}>
                      {intl.formatMessage({
                        id: 'pages.runtime.dataEvents.filter.clear',
                        defaultMessage: '清除筛选',
                      })}
                    </Button>
                  ) : null}
                </Space>
              </Form.Item>
            </Form>

            <Flex gap={6} wrap align="center">
              <Space size={4}>
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.facets.categories',
                    defaultMessage: '敏感分类',
                  })}
                </Typography.Text>
                <Tooltip
                  title={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.facets.categoriesTooltip',
                    defaultMessage:
                      '计数为不含分类筛选时的当前范围；同一事件可命中多个分类，分类合计可能大于事件数。',
                  })}
                >
                  <QuestionCircleOutlined />
                </Tooltip>
              </Space>
              <Tag.CheckableTag
                checked={!filters.category}
                onChange={() => updateFilters({ category: '' })}
              >
                {intl.formatMessage({
                  id: 'pages.runtime.dataEvents.facets.all',
                  defaultMessage: '全部',
                })}
                {scopeTotal === undefined ? '' : ` ${scopeTotal}`}
              </Tag.CheckableTag>
              {categoryFacets.map((item) => (
                <Tag.CheckableTag
                  key={item.value}
                  checked={filters.category === item.value}
                  onChange={(checked) =>
                    updateFilters({ category: checked ? item.value : '' })
                  }
                >
                  {categoryLabel(item.value)} {item.count}
                </Tag.CheckableTag>
              ))}
            </Flex>

            <Flex gap={6} wrap align="center">
              <Typography.Text type="secondary">
                {intl.formatMessage({
                  id: 'pages.runtime.dataEvents.facets.selected',
                  defaultMessage: '已选条件',
                })}
              </Typography.Text>
              {filters.q ? (
                <Tag
                  closable
                  onClose={() => {
                    setQDraft('');
                    updateFilters({ q: '' });
                  }}
                >
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.dataEvents.facets.keywordTag',
                      defaultMessage: '关键词：{value}',
                    },
                    { value: filters.q },
                  )}
                </Tag>
              ) : null}
              {filters.range ? (
                <Tag closable onClose={() => updateFilters({ range: null })}>
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.dataEvents.facets.timeTag',
                      defaultMessage: '时间：{value}',
                    },
                    { value: rangeLabel(filters.range) },
                  )}
                </Tag>
              ) : null}
              {filters.category ? (
                <Tag closable onClose={() => updateFilters({ category: '' })}>
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.dataEvents.facets.categoryTag',
                      defaultMessage: '分类：{value}',
                    },
                    { value: categoryLabel(filters.category) },
                  )}
                </Tag>
              ) : null}
              {filters.event ? (
                <Tooltip title={filters.event}>
                  <Tag closable onClose={() => updateFilters({ event: '' })}>
                    {intl.formatMessage(
                      {
                        id: 'pages.runtime.dataEvents.facets.eventTag',
                        defaultMessage: '事件类型：{value}',
                      },
                      { value: eventName(filters.event) },
                    )}
                  </Tag>
                </Tooltip>
              ) : null}
              {filters.agentProduct ? (
                <Tag
                  closable
                  onClose={() => updateFilters({ agentProduct: '' })}
                >
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.dataEvents.facets.agentTag',
                      defaultMessage: 'Agent：{value}',
                    },
                    { value: filters.agentProduct },
                  )}
                </Tag>
              ) : null}
              {filters.endpointId ? (
                <Tag
                  closable
                  onClose={() => {
                    updateFilters({ endpointId: '' });
                    setSelectedEndpointLabel('');
                  }}
                >
                  {intl.formatMessage(
                    {
                      id: 'pages.runtime.dataEvents.facets.endpointTag',
                      defaultMessage: '终端：{value}',
                    },
                    {
                      value: endpointLabel || shortId(filters.endpointId),
                    },
                  )}
                </Tag>
              ) : null}
              {!activeCount ? (
                <Typography.Text type="secondary">
                  {intl.formatMessage({
                    id: 'pages.runtime.dataEvents.facets.allEvents',
                    defaultMessage: '全部事件',
                  })}
                </Typography.Text>
              ) : null}
            </Flex>
          </Flex>
        </Card>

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
