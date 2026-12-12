import { useIntl } from '@umijs/max';
import {
  Button,
  Card,
  DatePicker,
  Divider,
  Flex,
  Form,
  Input,
  Select,
  Space,
  Typography,
} from 'antd';
import type {
  SensitiveEventSummary,
  SensitiveFacet,
} from '@/services/axivow/sensitive-events';
import { CategoryFilter, SelectedFilters } from './filter-categories';
import FilterLabel from './filter-label';
import StatsRow from './filter-stats';
import type { AppliedFilters } from './filters';
import { eventName } from './shared';

const { RangePicker } = DatePicker;

type Option = { value: string; label: string };

export type FilterPanelProps = {
  summary: SensitiveEventSummary;
  summaryLoading: boolean;
  summaryError: string | null;
  filters: AppliedFilters;
  qDraft: string;
  categoryFacets: SensitiveFacet[];
  scopeTotal?: number;
  endpointOptions: Option[];
  agentProductOptions: Option[];
  eventSelectOptions: Option[];
  activeCount: number;
  endpointLabel: string;
  onQDraftChange: (value: string) => void;
  onSubmit: () => void;
  onUpdate: (patch: Partial<AppliedFilters>) => void;
  onReset: () => void;
  onEndpointChange: (value?: string) => void;
  onClearEndpointLabel: () => void;
};

export default function FilterPanel({
  summary,
  summaryLoading,
  summaryError,
  filters,
  qDraft,
  categoryFacets,
  scopeTotal,
  endpointOptions,
  agentProductOptions,
  eventSelectOptions,
  activeCount,
  endpointLabel,
  onQDraftChange,
  onSubmit,
  onUpdate,
  onReset,
  onEndpointChange,
  onClearEndpointLabel,
}: FilterPanelProps) {
  const intl = useIntl();
  return (
    <Card size="small" variant="outlined" styles={{ body: { padding: 14 } }}>
      <Flex vertical gap={12}>
        <StatsRow
          summary={summary}
          loading={summaryLoading}
          hasError={Boolean(summaryError)}
        />
        <Divider className="ev-filter-divider" />
        <Form layout="inline" onFinish={onSubmit} className="ev-filter-form">
          <Flex vertical gap={12} style={{ width: '100%' }}>
            <Flex gap={12} wrap align="center">
              <Form.Item
                label={
                  <FilterLabel
                    text={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.keyword',
                      defaultMessage: '关键词',
                    })}
                    tooltip={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.keywordTooltip',
                      defaultMessage:
                        '后端搜索覆盖终端名、用户、会话 ID 与原生事件名。',
                    })}
                  />
                }
                style={{ margin: 0, flex: '1 1 240px', minWidth: 220 }}
              >
                <Input.Search
                  allowClear
                  value={qDraft}
                  placeholder={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.filter.keywordPlaceholder',
                    defaultMessage: '搜索终端名、用户、会话或事件名',
                  })}
                  onChange={(event) => {
                    const value = event.target.value;
                    onQDraftChange(value);
                    if (!value && filters.q) onUpdate({ q: '' });
                  }}
                  onSearch={() => onSubmit()}
                />
              </Form.Item>
              <Form.Item
                label={intl.formatMessage({
                  id: 'pages.runtime.dataEvents.filter.time',
                  defaultMessage: '时间',
                })}
                style={{ margin: 0 }}
              >
                <RangePicker
                  showTime
                  value={filters.range}
                  style={{ width: 'min(360px, 76vw)' }}
                  onChange={(value) => {
                    if (value?.[0] && value[1]) {
                      onUpdate({ range: [value[0], value[1]] });
                    } else {
                      onUpdate({ range: null });
                    }
                  }}
                />
              </Form.Item>
              <Form.Item style={{ margin: 0, marginInlineStart: 'auto' }}>
                <Space size={8}>
                  <Button type="primary" htmlType="submit">
                    {intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.search',
                      defaultMessage: '查询',
                    })}
                  </Button>
                  {activeCount ? (
                    <Button onClick={onReset}>
                      {intl.formatMessage({
                        id: 'pages.runtime.dataEvents.filter.clear',
                        defaultMessage: '清除筛选',
                      })}
                    </Button>
                  ) : null}
                </Space>
              </Form.Item>
            </Flex>
            <Flex gap={12} wrap align="center">
              <Form.Item
                label={
                  <FilterLabel
                    text={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.endpoint',
                      defaultMessage: '终端',
                    })}
                    tooltip={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.endpointTooltip',
                      defaultMessage:
                        '候选来自最近命中的终端；同名终端以 ID 区分。',
                    })}
                  />
                }
                style={{ margin: 0, flex: '1 1 220px', minWidth: 200 }}
              >
                <Select
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  value={filters.endpointId || undefined}
                  placeholder={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.filter.allEndpoints',
                    defaultMessage: '全部终端',
                  })}
                  style={{ width: '100%' }}
                  options={endpointOptions}
                  onChange={onEndpointChange}
                />
              </Form.Item>
              <Form.Item
                label={intl.formatMessage({
                  id: 'pages.runtime.dataEvents.filter.agent',
                  defaultMessage: 'Agent',
                })}
                style={{ margin: 0, flex: '0 1 180px', minWidth: 160 }}
              >
                <Select
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  value={filters.agentProduct || undefined}
                  placeholder={intl.formatMessage({
                    id: 'pages.runtime.dataEvents.filter.allAgents',
                    defaultMessage: '全部 Agent',
                  })}
                  style={{ width: '100%' }}
                  options={agentProductOptions}
                  onChange={(value) => onUpdate({ agentProduct: value ?? '' })}
                />
              </Form.Item>
              <Form.Item
                label={
                  <FilterLabel
                    text={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.eventType',
                      defaultMessage: '事件类型',
                    })}
                    tooltip={intl.formatMessage({
                      id: 'pages.runtime.dataEvents.filter.eventTypeTooltip',
                      defaultMessage:
                        '按原生事件名精确匹配；计数为不含事件类型筛选时的当前范围。',
                    })}
                  />
                }
                style={{ margin: 0, flex: '1 1 280px', minWidth: 240 }}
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
                  style={{ width: '100%' }}
                  options={eventSelectOptions}
                  onChange={(value) => onUpdate({ event: value ?? '' })}
                />
              </Form.Item>
            </Flex>
          </Flex>
        </Form>
        <CategoryFilter
          facets={categoryFacets}
          selected={filters.category}
          scopeTotal={scopeTotal}
          onSelect={(value) => onUpdate({ category: value })}
        />
        <SelectedFilters
          filters={filters}
          activeCount={activeCount}
          endpointLabel={endpointLabel}
          onUpdate={onUpdate}
          onQDraftChange={onQDraftChange}
          onClearEndpointLabel={onClearEndpointLabel}
        />
      </Flex>
    </Card>
  );
}
