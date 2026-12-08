import { useIntl } from '@umijs/max';
import { Tag } from 'antd';
import {
  riskLevelMetaOf,
  riskStateMetaOf,
} from '@/components/AssetRisk/model';

/**
 * Shared severity tag for asset risk. Labels/colors come from the single
 * mapping in AssetRisk/model.ts; do not add per-page color maps.
 */
export function SeverityTag({
  level,
  count,
}: {
  level?: string;
  count?: number;
}) {
  const intl = useIntl();
  const meta = riskLevelMetaOf(level);
  const text =
    typeof count === 'number' && count > 0
      ? `${meta.label} ${count}`
      : meta.label;
  return (
    <Tag
      color={meta.color}
      title={
        level
          ? intl.formatMessage(
              {
                id: 'component.assetRisk.rawLevel',
                defaultMessage: '原始等级：{level}',
              },
              { level },
            )
          : undefined
      }
    >
      {text}
    </Tag>
  );
}

/** Aggregate state tag: 已检测 / 未检测 / 结论未知 / 无权查看. */
export function RiskStateTag({ state }: { state?: string }) {
  const meta = riskStateMetaOf(state);
  return (
    <Tag color={meta.color} title={meta.description}>
      {meta.label}
    </Tag>
  );
}
