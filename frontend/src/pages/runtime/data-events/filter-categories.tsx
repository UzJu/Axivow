import { useIntl } from '@umijs/max';
import { Button, Flex, Tag, Tooltip, Typography } from 'antd';
import { useMemo, useState } from 'react';
import type { SensitiveFacet } from '@/services/axivow/sensitive-events';
import FilterLabel from './filter-label';
import { type AppliedFilters, rangeLabel } from './filters';
import { categoryLabel, eventName, shortId } from './shared';

const CATEGORY_PREVIEW_LIMIT = 10;

export function CategoryFilter({
  facets,
  selected,
  scopeTotal,
  onSelect,
}: {
  facets: SensitiveFacet[];
  selected: string;
  scopeTotal?: number;
  onSelect: (value: string) => void;
}) {
  const intl = useIntl();
  const [expanded, setExpanded] = useState(false);
  const visible = useMemo(() => {
    if (expanded || facets.length <= CATEGORY_PREVIEW_LIMIT) return facets;
    const active = facets.filter((item) => item.value === selected);
    const rest = facets.filter((item) => item.value !== selected);
    return [
      ...active,
      ...rest.slice(0, Math.max(0, CATEGORY_PREVIEW_LIMIT - active.length)),
    ];
  }, [expanded, facets, selected]);
  const hidden = facets.length - visible.length;

  return (
    <Flex gap={6} wrap align="center">
      <FilterLabel
        text={intl.formatMessage({
          id: 'pages.runtime.dataEvents.facets.categories',
          defaultMessage: '敏感分类',
        })}
        tooltip={intl.formatMessage({
          id: 'pages.runtime.dataEvents.facets.categoriesTooltip',
          defaultMessage:
            '计数为不含分类筛选时的当前范围；同一事件可命中多个分类，分类合计可能大于事件数。',
        })}
      />
      <Tag.CheckableTag checked={!selected} onChange={() => onSelect('')}>
        {intl.formatMessage({
          id: 'pages.runtime.dataEvents.facets.all',
          defaultMessage: '全部',
        })}
        {scopeTotal === undefined ? '' : ` ${scopeTotal}`}
      </Tag.CheckableTag>
      {visible.map((item) => (
        <Tag.CheckableTag
          key={item.value}
          checked={selected === item.value}
          onChange={(checked) => onSelect(checked ? item.value : '')}
        >
          {categoryLabel(item.value)} {item.count}
        </Tag.CheckableTag>
      ))}
      {facets.length > CATEGORY_PREVIEW_LIMIT ? (
        <Button
          type="link"
          size="small"
          onClick={() => setExpanded((value) => !value)}
        >
          {expanded
            ? intl.formatMessage({
                id: 'pages.runtime.dataEvents.facets.collapse',
                defaultMessage: '收起分类',
              })
            : intl.formatMessage(
                {
                  id: 'pages.runtime.dataEvents.facets.expandMore',
                  defaultMessage: '展开全部分类 +{count}',
                },
                { count: hidden },
              )}
        </Button>
      ) : null}
    </Flex>
  );
}

export function SelectedFilters({
  filters,
  activeCount,
  endpointLabel,
  onUpdate,
  onQDraftChange,
  onClearEndpointLabel,
}: {
  filters: AppliedFilters;
  activeCount: number;
  endpointLabel: string;
  onUpdate: (patch: Partial<AppliedFilters>) => void;
  onQDraftChange: (value: string) => void;
  onClearEndpointLabel: () => void;
}) {
  const intl = useIntl();
  return (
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
            onQDraftChange('');
            onUpdate({ q: '' });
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
        <Tag closable onClose={() => onUpdate({ range: null })}>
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
        <Tag closable onClose={() => onUpdate({ category: '' })}>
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
          <Tag closable onClose={() => onUpdate({ event: '' })}>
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
        <Tag closable onClose={() => onUpdate({ agentProduct: '' })}>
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
            onUpdate({ endpointId: '' });
            onClearEndpointLabel();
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
  );
}
