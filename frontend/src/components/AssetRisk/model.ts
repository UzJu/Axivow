import { getIntl } from '@umijs/max';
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
const riskLevelColors: Record<AssetRiskLevel, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'blue',
  info: 'default',
  none: 'default',
  unknown: 'default',
};

const riskLevelRanks: Record<AssetRiskLevel, number> = {
  critical: 6,
  high: 5,
  medium: 4,
  low: 3,
  info: 2,
  none: 1,
  unknown: 0,
};

const riskLevelMessages: Record<
  AssetRiskLevel,
  { id: string; defaultMessage: string }
> = {
  critical: {
    id: 'component.assetRisk.level.critical',
    defaultMessage: '严重',
  },
  high: { id: 'component.assetRisk.level.high', defaultMessage: '高危' },
  medium: { id: 'component.assetRisk.level.medium', defaultMessage: '中危' },
  low: { id: 'component.assetRisk.level.low', defaultMessage: '低危' },
  info: { id: 'component.assetRisk.level.info', defaultMessage: '提示' },
  none: { id: 'component.assetRisk.level.none', defaultMessage: '未发现' },
  unknown: { id: 'component.assetRisk.level.unknown', defaultMessage: '未知' },
};

export function riskLevelMetaOf(level?: string): RiskMeta {
  const intl = getIntl();
  if (!level)
    return {
      label: intl.formatMessage(riskLevelMessages.unknown),
      color: riskLevelColors.unknown,
      rank: riskLevelRanks.unknown,
    };
  const message = riskLevelMessages[level as AssetRiskLevel];
  if (message)
    return {
      label: intl.formatMessage(message),
      color: riskLevelColors[level as AssetRiskLevel],
      rank: riskLevelRanks[level as AssetRiskLevel],
    };
  return {
    label: intl.formatMessage(
      {
        id: 'component.assetRisk.level.unrecognized',
        defaultMessage: '{level}（未识别）',
      },
      { level },
    ),
    color: riskLevelColors.unknown,
    rank: riskLevelRanks.unknown,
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

const riskStateColors: Record<AssetRiskState, string> = {
  assessed: 'default',
  not_assessed: 'default',
  unknown: 'orange',
  not_authorized: 'gold',
};

const riskStateMessages: Record<
  AssetRiskState,
  { label: { id: string; defaultMessage: string }; description: { id: string; defaultMessage: string } }
> = {
  assessed: {
    label: { id: 'component.assetRisk.state.assessed', defaultMessage: '已检测' },
    description: {
      id: 'component.assetRisk.state.assessedDescription',
      defaultMessage: '至少一个来源已完成检查',
    },
  },
  not_assessed: {
    label: {
      id: 'component.assetRisk.state.notAssessed',
      defaultMessage: '未检测',
    },
    description: {
      id: 'component.assetRisk.state.notAssessedDescription',
      defaultMessage: '来源尚未执行；未检测不等于安全',
    },
  },
  unknown: {
    label: { id: 'component.assetRisk.state.unknown', defaultMessage: '结论未知' },
    description: {
      id: 'component.assetRisk.state.unknownDescription',
      defaultMessage: '来源执行过，但结论不完整、失败或无可判定数据',
    },
  },
  not_authorized: {
    label: {
      id: 'component.assetRisk.state.notAuthorized',
      defaultMessage: '无权查看',
    },
    description: {
      id: 'component.assetRisk.state.notAuthorizedDescription',
      defaultMessage:
        '所有请求来源都被权限过滤；无权查看不代表没有风险',
    },
  },
};

export function riskStateMetaOf(state?: string): RiskStateMeta {
  const intl = getIntl();
  const key = (state || 'unknown') as AssetRiskState;
  const message = riskStateMessages[key];
  if (!message) {
    const fallback = riskStateMessages.unknown;
    return {
      label: intl.formatMessage(
        {
          id: 'component.assetRisk.state.unrecognized',
          defaultMessage: '{state}（未识别）',
        },
        { state },
      ),
      color: riskStateColors.unknown,
      description: intl.formatMessage(fallback.description),
    };
  }
  return {
    label: intl.formatMessage(message.label),
    color: riskStateColors[key],
    description: intl.formatMessage(message.description),
  };
}

const riskSourceMessages: Record<
  AssetRiskSource,
  { id: string; defaultMessage: string }
> = {
  skill_findings: {
    id: 'component.assetRisk.source.skillFindings',
    defaultMessage: '检测',
  },
  mcp_config: {
    id: 'component.assetRisk.source.mcpConfig',
    defaultMessage: 'MCP 配置',
  },
  runtime_alerts: {
    id: 'component.assetRisk.source.runtimeAlerts',
    defaultMessage: '运行时',
  },
  sensitive_events: {
    id: 'component.assetRisk.source.sensitiveEvents',
    defaultMessage: '敏感事件',
  },
};

export function riskSourceLabel(source?: string): string {
  const intl = getIntl();
  if (!source)
    return intl.formatMessage({
      id: 'component.assetRisk.source.unknown',
      defaultMessage: '未知来源',
    });
  const message = riskSourceMessages[source as AssetRiskSource];
  return message ? intl.formatMessage(message) : source;
}

const riskLinkBasisMessages: Record<
  AssetRiskLinkBasis,
  { id: string; defaultMessage: string }
> = {
  asset_id: {
    id: 'component.assetRisk.linkBasis.assetId',
    defaultMessage: '资产 ID 直接关联',
  },
  skill_name_endpoint: {
    id: 'component.assetRisk.linkBasis.skillNameEndpoint',
    defaultMessage: '按 Skill 名称与终端推断',
  },
  session_endpoint: {
    id: 'component.assetRisk.linkBasis.sessionEndpoint',
    defaultMessage: '按会话与终端推断',
  },
  endpoint: {
    id: 'component.assetRisk.linkBasis.endpoint',
    defaultMessage: '按终端推断',
  },
  none: {
    id: 'component.assetRisk.linkBasis.none',
    defaultMessage: '无关联依据',
  },
};

export function riskLinkBasisLabel(basis?: string): string {
  const intl = getIntl();
  if (!basis)
    return intl.formatMessage({
      id: 'component.assetRisk.linkBasis.missing',
      defaultMessage: '关联依据未上报',
    });
  const message = riskLinkBasisMessages[basis as AssetRiskLinkBasis];
  return message ? intl.formatMessage(message) : basis;
}

const assessmentStateMessages: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  not_run: {
    id: 'component.assetRisk.assessmentState.notRun',
    defaultMessage: '未执行',
  },
  queued: {
    id: 'component.assetRisk.assessmentState.queued',
    defaultMessage: '排队中',
  },
  running: {
    id: 'component.assetRisk.assessmentState.running',
    defaultMessage: '检测中',
  },
  completed: {
    id: 'component.assetRisk.assessmentState.completed',
    defaultMessage: '已完成',
  },
  failed: {
    id: 'component.assetRisk.assessmentState.failed',
    defaultMessage: '执行失败',
  },
  inconclusive: {
    id: 'component.assetRisk.assessmentState.inconclusive',
    defaultMessage: '结论不完整',
  },
  unknown: {
    id: 'component.assetRisk.assessmentState.unknown',
    defaultMessage: '状态未知',
  },
};

export function assessmentStateLabel(state?: string): string {
  const intl = getIntl();
  if (!state)
    return intl.formatMessage({
      id: 'component.assetRisk.assessmentState.missing',
      defaultMessage: '状态未上报',
    });
  const message = assessmentStateMessages[state];
  return message ? intl.formatMessage(message) : state;
}

const limitationMessages: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  latest_version_not_assessed: {
    id: 'component.assetRisk.limitation.latestVersionNotAssessed',
    defaultMessage: '最新资产版本未检测，当前展示历史版本的检测证据。',
  },
};

export function limitationLabel(limitation: string): string {
  const message = limitationMessages[limitation];
  return message ? getIntl().formatMessage(message) : limitation;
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
