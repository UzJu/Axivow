import dayjs from 'dayjs';
import type {
  AssetRiskLevel,
  AssetRiskLinkBasis,
  AssetRiskSource,
  AssetRiskSourceSummary,
  AssetRiskState,
  AssetRiskSummary,
} from '@/services/axivow/asset-risk';

/** Asset types that can carry a risk source. Plugins, prompts, hooks and
 * model endpoints have no detector in this phase; requesting risk for them
 * only adds latency and produces an "unknown" row that means nothing. */
const RISK_ASSET_TYPES = new Set(['skill', 'mcp_server']);

export function assetHasRiskSource(assetType?: string): boolean {
  return Boolean(assetType && RISK_ASSET_TYPES.has(assetType));
}

/** De-duplicated IDs of assets that can have a risk source. */
export function riskApplicableIDs(
  assets: Array<{ asset_id: string; asset_type?: string }>,
): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const asset of assets) {
    if (!asset.asset_id || seen.has(asset.asset_id)) continue;
    if (!assetHasRiskSource(asset.asset_type)) continue;
    seen.add(asset.asset_id);
    out.push(asset.asset_id);
  }
  return out;
}

export type RiskMeta = {
  label: string;
  color: string;
  rank: number;
};

/**
 * The single severity/color mapping for asset risk views. Existing finding
 * tables already use these antd color tokens; new UI must import this map
 * instead of defining another one.
 */
export const riskLevelMeta: Record<AssetRiskLevel, RiskMeta> = {
  critical: { label: '严重', color: 'red', rank: 6 },
  high: { label: '高危', color: 'volcano', rank: 5 },
  medium: { label: '中危', color: 'orange', rank: 4 },
  low: { label: '低危', color: 'blue', rank: 3 },
  info: { label: '提示', color: 'default', rank: 2 },
  none: { label: '未发现', color: 'default', rank: 1 },
  unknown: { label: '未知', color: 'default', rank: 0 },
};

export function riskLevelMetaOf(level?: string): RiskMeta {
  if (!level) return riskLevelMeta.unknown;
  return riskLevelMeta[level as AssetRiskLevel] ?? {
    ...riskLevelMeta.unknown,
    label: `${level}（未识别）`,
  };
}

export function riskLevelRank(level?: string): number {
  return riskLevelMetaOf(level).rank;
}

/** Highest level without ever turning an unknown result into "none". */
export function maxRiskLevel(levels: AssetRiskLevel[]): AssetRiskLevel {
  let best: AssetRiskLevel = 'unknown';
  for (const level of levels) {
    if (riskLevelRank(level) > riskLevelRank(best)) best = level;
  }
  return best;
}

export type RiskStateMeta = {
  label: string;
  color: string;
  description: string;
};

export const riskStateMeta: Record<AssetRiskState, RiskStateMeta> = {
  assessed: {
    label: '已检测',
    color: 'default',
    description: '至少一个来源已完成检查',
  },
  not_assessed: {
    label: '未检测',
    color: 'default',
    description: '来源尚未执行；未检测不等于安全',
  },
  unknown: {
    label: '结论未知',
    color: 'orange',
    description: '来源执行过，但结论不完整、失败或无可判定数据',
  },
  not_authorized: {
    label: '无权查看',
    color: 'gold',
    description: '所有请求来源都被权限过滤；无权查看不代表没有风险',
  },
};

export function riskStateMetaOf(state?: string): RiskStateMeta {
  if (!state) return riskStateMeta.unknown;
  return (
    riskStateMeta[state as AssetRiskState] ?? {
      ...riskStateMeta.unknown,
      label: `${state}（未识别）`,
    }
  );
}

export const riskSourceLabels: Record<AssetRiskSource, string> = {
  skill_findings: '检测',
  mcp_config: 'MCP 配置',
  runtime_alerts: '运行时',
  sensitive_events: '敏感事件',
};

export function riskSourceLabel(source?: string): string {
  if (!source) return '未知来源';
  return riskSourceLabels[source as AssetRiskSource] ?? source;
}

export const riskLinkBasisLabels: Record<AssetRiskLinkBasis, string> = {
  asset_id: '资产 ID 直接关联',
  skill_name_endpoint: '按 Skill 名称与终端推断',
  session_endpoint: '按会话与终端推断',
  endpoint: '按终端推断',
  none: '无关联依据',
};

export function riskLinkBasisLabel(basis?: string): string {
  if (!basis) return '关联依据未上报';
  return riskLinkBasisLabels[basis as AssetRiskLinkBasis] ?? basis;
}

const assessmentStateLabels: Record<string, string> = {
  not_run: '未执行',
  queued: '排队中',
  running: '检测中',
  completed: '已完成',
  failed: '执行失败',
  inconclusive: '结论不完整',
  unknown: '状态未知',
};

export function assessmentStateLabel(state?: string): string {
  if (!state) return '状态未上报';
  return assessmentStateLabels[state] ?? state;
}

const limitationLabels: Record<string, string> = {
  latest_version_not_assessed: '最新资产版本未检测，当前展示历史版本的检测证据。',
};

export function limitationLabel(limitation: string): string {
  return limitationLabels[limitation] ?? limitation;
}

/** Evidence count that belongs to one source, never summed across sources. */
export function sourceEvidenceCount(source: AssetRiskSourceSummary): number {
  switch (source.source) {
    case 'runtime_alerts':
      return source.alert_count ?? 0;
    case 'sensitive_events':
      return source.event_count ?? 0;
    default:
      return source.finding_count ?? 0;
  }
}

export function formatRiskTime(value?: string | null): string {
  if (!value) return '—';
  const time = dayjs(value);
  return time.isValid() ? time.format('YYYY-MM-DD HH:mm:ss') : value;
}

export type AggregatedRiskSource = {
  source: AssetRiskSource | string;
  level: AssetRiskLevel;
  /** Same-source evidence count across the aggregated assets. */
  count: number;
  inferred: boolean;
  unauthorized: boolean;
};

export type AssetRiskAggregate = {
  state: AssetRiskState;
  level: AssetRiskLevel;
  sources: AggregatedRiskSource[];
  unauthorized_sources: (AssetRiskSource | string)[];
};

/**
 * Aggregate per-asset summaries for a product or endpoint row. Levels take the
 * maximum across assets; counts are summed per source only and are never added
 * across different sources. Unauthorized sources stay visible as such.
 */
export function aggregateAssetRisks(
  summaries: AssetRiskSummary[],
): AssetRiskAggregate {
  const sources = new Map<
    string,
    { level: AssetRiskLevel; count: number; inferred: boolean }
  >();
  const unauthorized = new Set<string>();
  let anyAssessed = false;
  let anyUnknown = false;
  let anyAuthorized = false;
  for (const summary of summaries) {
    if (summary.risk_state === 'assessed') {
      anyAssessed = true;
      anyAuthorized = true;
    } else if (summary.risk_state === 'unknown') {
      anyUnknown = true;
      anyAuthorized = true;
    }
    for (const source of summary.sources ?? []) {
      anyAuthorized = true;
      const current = sources.get(source.source);
      const level = maxRiskLevel([
        current?.level ?? 'unknown',
        source.risk_level,
      ]);
      const count = (current?.count ?? 0) + sourceEvidenceCount(source);
      sources.set(source.source, {
        level,
        count,
        inferred: (current?.inferred ?? true) && Boolean(source.inferred),
      });
    }
    for (const source of summary.unauthorized_sources ?? []) {
      unauthorized.add(source);
    }
  }

  let state: AssetRiskState = 'not_assessed';
  if (anyAssessed) state = 'assessed';
  else if (anyUnknown) state = 'unknown';
  else if (!anyAuthorized && unauthorized.size > 0) state = 'not_authorized';

  const levels = [...sources.values()]
    .map((source) => source.level)
    .filter((level) => level !== 'none' && level !== 'unknown');
  const level = levels.length ? maxRiskLevel(levels) : anyAssessed ? 'none' : 'unknown';

  return {
    state,
    level,
    sources: [
      ...[...sources.entries()].map(([source, value]) => ({
        source,
        level: value.level,
        count: value.count,
        inferred: value.inferred,
        unauthorized: false,
      })),
      ...[...unauthorized]
        .filter((source) => !sources.has(source))
        .map((source) => ({
          source,
          level: 'unknown' as AssetRiskLevel,
          count: 0,
          inferred: false,
          unauthorized: true,
        })),
    ],
    unauthorized_sources: [...unauthorized],
  };
}
