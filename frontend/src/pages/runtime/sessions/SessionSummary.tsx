import { getIntl, useIntl } from '@umijs/max';
import { Card, Flex, Statistic, Tag } from 'antd';
import type { ReactNode } from 'react';
import { formatCount } from './browser-model';
import type { SessionSummary as SessionSummaryData } from './types';

type Props = {
  summary?: SessionSummaryData;
  loading?: boolean;
};

function titleWithApprox(title: string, approx: boolean): ReactNode {
  if (!approx) return title;
  return (
    <span className="session-browser-summary-title">
      {title}
      <Tag className="session-browser-summary-approx" color="default">
        {getIntl().formatMessage({
          id: 'pages.runtime.sessions.summary.approx',
          defaultMessage: '近似',
        })}
      </Tag>
    </span>
  );
}

/**
 * 当前筛选下的近似会话计数。计数由后端独立查询，列表分页或快照变化
 * 不会让它跳到别的范围；缺失字段明确显示“—”，不渲染成 0。
 */
export default function SessionSummaryPanel({ summary, loading }: Props) {
  const intl = useIntl();
  const approx = summary?.count_precision === 'approx';
  const value = (count?: number) => (summary ? formatCount(count) : '—');

  return (
    <Card
      className="session-browser-summary"
      size="small"
      variant="outlined"
      loading={Boolean(loading && !summary)}
    >
      <Flex align="center" gap={16} justify="space-between" wrap>
        <Statistic
          title={titleWithApprox(
            intl.formatMessage({
              id: 'pages.runtime.sessions.summary.total',
              defaultMessage: '会话总数',
            }),
            approx,
          )}
          value={value(summary?.approx_total)}
        />
        <Statistic
          title={titleWithApprox(
            intl.formatMessage({
              id: 'pages.runtime.sessions.summary.active',
              defaultMessage: '进行中',
            }),
            approx,
          )}
          value={value(summary?.approx_active)}
        />
        <Statistic
          title={titleWithApprox(
            intl.formatMessage({
              id: 'pages.runtime.sessions.summary.risky',
              defaultMessage: '命中运行时策略',
            }),
            approx,
          )}
          value={value(summary?.approx_risky)}
        />
        <Statistic
          title={titleWithApprox(
            intl.formatMessage({
              id: 'pages.runtime.sessions.summary.coverageGaps',
              defaultMessage: '采集缺口',
            }),
            approx,
          )}
          value={value(summary?.approx_coverage_gaps)}
        />
        <Statistic
          title={intl.formatMessage({
            id: 'pages.runtime.sessions.summary.onlineEndpoints',
            defaultMessage: '在线终端',
          })}
          value={
            summary
              ? `${formatCount(summary.online_endpoints)} / ${formatCount(summary.total_endpoints)}`
              : '—'
          }
        />
      </Flex>
    </Card>
  );
}
