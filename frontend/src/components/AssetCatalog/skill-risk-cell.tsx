import { useIntl } from '@umijs/max';
import { Space, Tag, Tooltip, Typography } from 'antd';
import {
  riskLevelMetaOf,
  riskSourceLabel,
  sourceEvidenceCount,
} from '@/components/AssetRisk/model';
import { SeverityTag } from '@/components/AssetRisk/SeverityTag';
import type { AssetRiskSummary } from '@/services/axivow/asset-risk';
import { detectionOf } from './skill-model';

/**
 * Risk and detection cell for one Skill row. The highest level and each
 * source's own evidence count are shown; counts from different sources are
 * never added together, and a missing/unknown/unreadable check is never
 * rendered as "no risk".
 */
export function SkillRiskCell({
  summary,
  loading,
  error,
}: {
  summary?: AssetRiskSummary;
  loading?: boolean;
  error?: string;
}) {
  const intl = useIntl();
  if (loading && !summary)
    return (
      <Tag color="processing">
        {intl.formatMessage({
          id: 'component.assetCatalog.riskCell.loading',
          defaultMessage: '风险加载中',
        })}
      </Tag>
    );
  if (error && !summary) {
    return (
      <Tooltip title={error}>
        <Tag color="red">
          {intl.formatMessage({
            id: 'component.assetCatalog.riskCell.unloaded',
            defaultMessage: '风险未加载',
          })}
        </Tag>
      </Tooltip>
    );
  }
  if (!summary) {
    return (
      <Tooltip
        title={intl.formatMessage({
          id: 'component.assetCatalog.detection.notAssessedDescription',
          defaultMessage: '尚未执行检测；未检测不等于安全。',
        })}
      >
        <Tag>
          {intl.formatMessage({
            id: 'component.assetCatalog.detection.notAssessed',
            defaultMessage: '未检测',
          })}
        </Tag>
      </Tooltip>
    );
  }

  const detection = detectionOf(summary);
  if (detection.state !== 'assessed') {
    const unauthorized = summary.unauthorized_sources ?? [];
    return (
      <Tooltip
        title={
          unauthorized.length
            ? intl.formatMessage(
                {
                  id: 'component.assetCatalog.riskCell.unauthorizedTooltip',
                  defaultMessage: '{description} 无权查看的来源：{sources}',
                },
                {
                  description: detection.description,
                  sources: unauthorized.map(riskSourceLabel).join('、'),
                },
              )
            : detection.description
        }
      >
        <Tag color={detection.color}>{detection.label}</Tag>
      </Tooltip>
    );
  }

  const sources = summary.sources ?? [];
  const level = riskLevelMetaOf(summary.risk_level);
  const sourceTags = sources
    .filter(
      (source) =>
        sourceEvidenceCount(source) > 0 ||
        (source.risk_level !== 'none' && source.risk_level !== 'unknown'),
    )
    .map((source) => {
      const label = riskSourceLabel(source.source);
      const count = sourceEvidenceCount(source);
      return (
        <Tooltip
          key={source.source}
          title={intl.formatMessage(
            {
              id: 'component.assetCatalog.riskCell.sourceTooltip',
              defaultMessage: '{label}最高等级：{level}{inferred}',
            },
            {
              label,
              level: riskLevelMetaOf(source.risk_level).label,
              inferred: source.inferred
                ? intl.formatMessage({
                    id: 'component.assetCatalog.riskCell.inferredSuffix',
                    defaultMessage: '；推断关联，非资产级事实',
                  })
                : '',
            },
          )}
        >
          <Tag color={riskLevelMetaOf(source.risk_level).color}>
            {count > 0 ? `${label} ${count}` : label}
          </Tag>
        </Tooltip>
      );
    });

  if (level.rank <= 1) {
    return (
      <Space size={[4, 4]} wrap>
        <Tooltip
          title={intl.formatMessage({
            id: 'component.assetCatalog.riskCell.assessedNoneTooltip',
            defaultMessage:
              '已完成检测，未发现计入风险的问题；这不代表 Skill 绝对安全。',
          })}
        >
          <Tag>
            {intl.formatMessage({
              id: 'component.assetCatalog.detectionFilter.assessedNone',
              defaultMessage: '已检测未发现',
            })}
          </Tag>
        </Tooltip>
      </Space>
    );
  }

  return (
    <Space size={[4, 4]} wrap>
      <Tooltip
        title={intl.formatMessage(
          {
            id: 'component.assetCatalog.riskCell.assessedTooltip',
            defaultMessage: '最高等级：{level}；检测状态：已检测',
          },
          { level: level.label },
        )}
      >
        <span>
          <SeverityTag
            level={summary.risk_level}
            count={
              sources.length === 1 ? sourceEvidenceCount(sources[0]) : undefined
            }
          />
        </span>
      </Tooltip>
      {sources.length > 1 ? sourceTags : null}
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        {intl.formatMessage({
          id: 'component.assetCatalog.riskCell.assessed',
          defaultMessage: '检测完成',
        })}
      </Typography.Text>
    </Space>
  );
}
