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
  if (loading && !aggregate) {
    return <Tag color="processing">风险加载中</Tag>;
  }
  if (error && !aggregate) {
    return (
      <Tooltip title={error}>
        <Tag color="red">风险未加载</Tag>
      </Tooltip>
    );
  }
  if (!aggregate) {
    return applicable ? (
      <Tag>未检测</Tag>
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
            title="当前账号无权读取该风险来源；无权查看不等于没有风险"
          >
            {label} 无权查看
          </Tag>
        );
      }
      const meta = riskLevelMetaOf(source.level);
      const text = source.count > 0 ? `${label} ${source.count}` : label;
      return (
        <Tag
          key={source.source}
          color={meta.color}
          title={`${label}最高等级：${meta.label}${
            source.inferred ? '；推断关联，非资产级事实' : ''
          }`}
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
