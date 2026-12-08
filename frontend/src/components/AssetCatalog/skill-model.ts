import { getIntl } from '@umijs/max';
import { riskLevelMetaOf, riskLevelRank } from '@/components/AssetRisk/model';
import type { AssetRiskSummary } from '@/services/axivow/asset-risk';
import { formatFullTime, formatShortDate } from '@/utils/format';

/** Strip codex/plugin prefixes; the row shows the Skill name only. */
export function skillName(asset: { name: string }): string {
  const cleaned = asset.name.replace(/^(codex:)?skill:/, '');
  const parts = cleaned.split('/').filter(Boolean);
  return parts[parts.length - 1] ?? cleaned;
}

export const shortDate = formatShortDate;
export const fullTime = formatFullTime;

export type SkillDetectionState =
  | 'not_assessed'
  | 'running'
  | 'failed'
  | 'unknown'
  | 'assessed'
  | 'not_authorized';

export type DetectionMeta = {
  state: SkillDetectionState;
  label: string;
  color: string;
  description: string;
};

function detectionMetaFor(state: SkillDetectionState): DetectionMeta {
  const intl = getIntl();
  switch (state) {
    case 'not_assessed':
      return {
        state,
        label: intl.formatMessage({
          id: 'component.assetCatalog.detection.notAssessed',
          defaultMessage: '未检测',
        }),
        color: 'default',
        description: intl.formatMessage({
          id: 'component.assetCatalog.detection.notAssessedDescription',
          defaultMessage: '尚未执行检测；未检测不等于安全。',
        }),
      };
    case 'running':
      return {
        state,
        label: intl.formatMessage({
          id: 'component.assetCatalog.detection.running',
          defaultMessage: '检测中',
        }),
        color: 'processing',
        description: intl.formatMessage({
          id: 'component.assetCatalog.detection.runningDescription',
          defaultMessage: '检测任务仍在排队或执行中，当前没有最终结论。',
        }),
      };
    case 'failed':
      return {
        state,
        label: intl.formatMessage({
          id: 'component.assetCatalog.detection.failed',
          defaultMessage: '检测失败',
        }),
        color: 'red',
        description: intl.formatMessage({
          id: 'component.assetCatalog.detection.failedDescription',
          defaultMessage: '检测执行失败，不能据此判断 Skill 安全。',
        }),
      };
    case 'unknown':
      return {
        state,
        label: intl.formatMessage({
          id: 'component.assetCatalog.detection.unknown',
          defaultMessage: '结论未知',
        }),
        color: 'orange',
        description: intl.formatMessage({
          id: 'component.assetCatalog.detection.unknownDescription',
          defaultMessage: '检测已执行，但结论不完整或缺少可判定数据。',
        }),
      };
    case 'assessed':
      return {
        state,
        label: intl.formatMessage({
          id: 'component.assetCatalog.detection.assessed',
          defaultMessage: '已检测',
        }),
        color: 'default',
        description: intl.formatMessage({
          id: 'component.assetCatalog.detection.assessedDescription',
          defaultMessage: '至少一个风险来源已完成检测。',
        }),
      };
    default:
      return {
        state,
        label: intl.formatMessage({
          id: 'component.assetCatalog.detection.notAuthorized',
          defaultMessage: '无权查看',
        }),
        color: 'gold',
        description: intl.formatMessage({
          id: 'component.assetCatalog.detection.notAuthorizedDescription',
          defaultMessage:
            '当前账号没有读取风险来源的权限；无权查看不代表没有风险。',
        }),
      };
  }
}

/**
 * Derive one detection state from the risk summary. Source assessment states
 * are more specific than the aggregate risk_state, so running/failed checks
 * stay distinguishable from "never checked".
 */
export function detectionOf(summary?: AssetRiskSummary): DetectionMeta {
  if (!summary) return detectionMetaFor('not_assessed');
  if (summary.risk_state === 'not_authorized')
    return detectionMetaFor('not_authorized');
  const states = (summary.sources ?? []).map(
    (source) => source.assessment_state,
  );
  if (states.some((state) => state === 'queued' || state === 'running'))
    return detectionMetaFor('running');
  if (summary.risk_state === 'assessed') return detectionMetaFor('assessed');
  if (states.some((state) => state === 'failed'))
    return detectionMetaFor('failed');
  if (
    summary.risk_state === 'unknown' ||
    states.some((state) => state === 'inconclusive')
  )
    return detectionMetaFor('unknown');
  return detectionMetaFor('not_assessed');
}

export type RiskFilter =
  | 'all'
  | 'has_risk'
  | 'critical'
  | 'high'
  | 'medium'
  | 'low';

export function riskFilterOptions(): {
  value: RiskFilter;
  label: string;
}[] {
  const intl = getIntl();
  return [
    {
      value: 'all',
      label: intl.formatMessage({
        id: 'component.assetCatalog.riskFilter.all',
        defaultMessage: '全部风险',
      }),
    },
    {
      value: 'has_risk',
      label: intl.formatMessage({
        id: 'component.assetCatalog.riskFilter.hasRisk',
        defaultMessage: '有风险',
      }),
    },
    {
      value: 'critical',
      label: intl.formatMessage({
        id: 'component.assetCatalog.riskFilter.critical',
        defaultMessage: '严重及以上',
      }),
    },
    {
      value: 'high',
      label: intl.formatMessage({
        id: 'component.assetCatalog.riskFilter.high',
        defaultMessage: '高危及以上',
      }),
    },
    {
      value: 'medium',
      label: intl.formatMessage({
        id: 'component.assetCatalog.riskFilter.medium',
        defaultMessage: '中危及以上',
      }),
    },
    {
      value: 'low',
      label: intl.formatMessage({
        id: 'component.assetCatalog.riskFilter.low',
        defaultMessage: '低危及以上',
      }),
    },
  ];
}

/** Filtering is client-side on the loaded page until the API supports it. */
export function matchesRiskFilter(
  summary: AssetRiskSummary | undefined,
  filter: RiskFilter,
): boolean {
  if (filter === 'all') return true;
  if (!summary) return false;
  const level = summary.risk_level;
  if (filter === 'has_risk')
    return ['critical', 'high', 'medium', 'low', 'info'].includes(level);
  return riskLevelRank(level) >= riskLevelRank(filter);
}

export type DetectionFilter =
  | 'all'
  | 'not_assessed'
  | 'running'
  | 'failed'
  | 'unknown'
  | 'assessed'
  | 'assessed_none';

export function detectionFilterOptions(): {
  value: DetectionFilter;
  label: string;
}[] {
  const intl = getIntl();
  return [
    {
      value: 'all',
      label: intl.formatMessage({
        id: 'component.assetCatalog.detectionFilter.all',
        defaultMessage: '全部检测状态',
      }),
    },
    {
      value: 'not_assessed',
      label: intl.formatMessage({
        id: 'component.assetCatalog.detection.notAssessed',
        defaultMessage: '未检测',
      }),
    },
    {
      value: 'running',
      label: intl.formatMessage({
        id: 'component.assetCatalog.detection.running',
        defaultMessage: '检测中',
      }),
    },
    {
      value: 'failed',
      label: intl.formatMessage({
        id: 'component.assetCatalog.detection.failed',
        defaultMessage: '检测失败',
      }),
    },
    {
      value: 'unknown',
      label: intl.formatMessage({
        id: 'component.assetCatalog.detection.unknown',
        defaultMessage: '结论未知',
      }),
    },
    {
      value: 'assessed',
      label: intl.formatMessage({
        id: 'component.assetCatalog.detection.assessed',
        defaultMessage: '已检测',
      }),
    },
    {
      value: 'assessed_none',
      label: intl.formatMessage({
        id: 'component.assetCatalog.detectionFilter.assessedNone',
        defaultMessage: '已检测未发现',
      }),
    },
  ];
}

export function matchesDetectionFilter(
  summary: AssetRiskSummary | undefined,
  filter: DetectionFilter,
): boolean {
  if (filter === 'all') return true;
  const detection = detectionOf(summary);
  if (filter === 'assessed_none')
    return (
      detection.state === 'assessed' &&
      riskLevelMetaOf(summary?.risk_level).rank <= 1
    );
  return detection.state === filter;
}

/** Highest confirmed level, never turning unknown into "none". */
export function riskTone(summary?: AssetRiskSummary) {
  if (!summary) return riskLevelMetaOf('unknown');
  return riskLevelMetaOf(summary.risk_level);
}
