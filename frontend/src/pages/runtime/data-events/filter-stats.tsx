import { useIntl } from '@umijs/max';
import { Divider, Flex, Statistic, Typography } from 'antd';
import type { SensitiveEventSummary } from '@/services/axivow/sensitive-events';
import FilterLabel from './filter-label';

export default function StatsRow({
  summary,
  loading,
  hasError,
}: {
  summary: SensitiveEventSummary;
  loading: boolean;
  hasError: boolean;
}) {
  const intl = useIntl();
  const valueOrDash = (value: number) => (hasError ? '—' : value);
  return (
    <Flex wrap gap={24} align="center" className="ev-stats">
      <Statistic
        title={
          <FilterLabel
            text={intl.formatMessage({
              id: 'pages.runtime.dataEvents.stats.events',
              defaultMessage: '事件数',
            })}
            tooltip={intl.formatMessage({
              id: 'pages.runtime.dataEvents.stats.eventsTooltip',
              defaultMessage:
                '当前筛选范围内的命中事件条数；与事件列表总数一致。',
            })}
          />
        }
        value={valueOrDash(summary.total)}
        loading={loading}
        styles={{ content: { fontSize: 22, fontWeight: 600 } }}
      />
      <Divider orientation="vertical" className="ev-stat-divider" />
      <Statistic
        title={
          <FilterLabel
            text={intl.formatMessage({
              id: 'pages.runtime.dataEvents.stats.endpoints',
              defaultMessage: '涉及终端数',
            })}
            tooltip={intl.formatMessage({
              id: 'pages.runtime.dataEvents.stats.endpointsTooltip',
              defaultMessage:
                '当前范围内不同终端 ID 的数量。未归属终端的事件计入事件数，但不计入终端数。',
            })}
          />
        }
        value={valueOrDash(summary.endpoint_count)}
        loading={loading}
        styles={{ content: { fontSize: 22, fontWeight: 600 } }}
      />
      <Divider orientation="vertical" className="ev-stat-divider" />
      <Statistic
        title={
          <FilterLabel
            text={intl.formatMessage({
              id: 'pages.runtime.dataEvents.stats.categories',
              defaultMessage: '敏感分类数',
            })}
            tooltip={intl.formatMessage({
              id: 'pages.runtime.dataEvents.stats.categoriesTooltip',
              defaultMessage:
                '当前范围内出现过的敏感分类去重数量。单条事件可同时命中多个分类。',
            })}
          />
        }
        value={valueOrDash(summary.categories.length)}
        loading={loading}
        styles={{ content: { fontSize: 22, fontWeight: 600 } }}
      />
      {!hasError && summary.unassigned_count ? (
        <Typography.Text type="secondary" className="ev-stat-note">
          {intl.formatMessage(
            {
              id: 'pages.runtime.dataEvents.stats.unassignedNote',
              defaultMessage: '{count} 条事件无终端归属',
            },
            { count: summary.unassigned_count },
          )}
        </Typography.Text>
      ) : null}
    </Flex>
  );
}
