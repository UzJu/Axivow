import { useIntl } from '@umijs/max';
import { Space, Tag, Tooltip } from 'antd';
import {
  type AssetRiskAggregate,
  riskLevelMetaOf,
  riskSourceLabel,
} from '@/components/AssetRisk/model';
import { SeverityTag, RiskStateTag } from '@/components/AssetRisk/SeverityTag';

/**
 * Compact risk badge for list rows.
 *
 * The highest level is shown once, then each source is listed separately with
 * its own evidence count (e.g. 检测 2 / 运行时 1). Counts from different
 * sources are never added together, and a missing or unauthorized source is
 * never rendered as "no risk".
 */
export function AssetRiskBadge({
  aggregate,
  loading,
  error,
  applicable = true,
}: {
  aggregate?: AssetRiskAggregate;
  loading?: boolean;
  error?: string;
  /** False when the row contains no asset type that has a risk source. */
  applicable?: boolean;
}) {
  const intl = useIntl();
  if (loading && !aggregate) {
    return (
      <Tag color="processing">
        {intl.formatMessage({
          id: 'component.assetRisk.badge.loading',
          defaultMessage: '风险加载中',
        })}
      </Tag>
    );
  }
  if (error && !aggregate) {
    return (
      <Tooltip title={error}>
        <Tag color="red">
          {intl.formatMessage({
            id: 'component.assetRisk.badge.unloaded',
            defaultMessage: '风险未加载',
          })}
        </Tag>
      </Tooltip>
    );
  }
  if (!aggregate) {
    return applicable ? (
      <Tag>
        {intl.formatMessage({
          id: 'component.assetRisk.state.notAssessed',
          defaultMessage: '未检测',
        })}
      </Tag>
    ) : (
      <span className="inventory-muted">—</span>
    );
  }

  const sourceTags = aggregate.sources
    .filter(
      (source) =>
        source.unauthorized ||
        source.count > 0 ||
        (source.level !== 'none' && source.level !== 'unknown'),
    )
    .map((source) => {
      const label = riskSourceLabel(source.source);
      if (source.unauthorized) {
        return (
          <Tag
            key={source.source}
            color="gold"
            title={intl.formatMessage({
              id: 'component.assetRisk.badge.unauthorizedTooltip',
              defaultMessage:
                '当前账号无权读取该风险来源；无权查看不等于没有风险',
            })}
          >
            {intl.formatMessage(
              {
                id: 'component.assetRisk.badge.unauthorizedSource',
                defaultMessage: '{label} 无权查看',
              },
              { label },
            )}
          </Tag>
        );
      }
      const meta = riskLevelMetaOf(source.level);
      const text = source.count > 0 ? `${label} ${source.count}` : label;
      return (
        <Tag
          key={source.source}
          color={meta.color}
          title={intl.formatMessage(
            {
              id: 'component.assetRisk.badge.sourceTooltip',
              defaultMessage: '{label}最高等级：{level}{inferred}',
            },
            {
              label,
              level: meta.label,
              inferred: source.inferred
                ? intl.formatMessage({
                    id: 'component.assetRisk.inferredSuffix',
                    defaultMessage: '；推断关联，非资产级事实',
                  })
                : '',
            },
          )}
        >
          {text}
        </Tag>
      );
    });

  return (
    <Space size={[4, 4]} wrap>
      {aggregate.state === 'assessed' ? (
        <SeverityTag
          level={aggregate.level}
          count={
            aggregate.sources.length === 1
              ? aggregate.sources[0].count
              : undefined
          }
        />
      ) : (
        <RiskStateTag state={aggregate.state} />
      )}
      {sourceTags}
    </Space>
  );
}
