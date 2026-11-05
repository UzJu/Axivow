import { describe, expect, it } from 'vitest';
import type {
  AssetRiskSourceSummary,
  AssetRiskSummary,
} from '@/services/axivow/asset-risk';
import {
  aggregateAssetRisks,
  maxRiskLevel,
  riskLinkBasisLabel,
  riskSourceLabel,
  riskStateMetaOf,
  sourceEvidenceCount,
} from './model';

function source(
  overrides: Partial<AssetRiskSourceSummary> = {},
): AssetRiskSourceSummary {
  return {
    source: 'skill_findings',
    risk_level: 'high',
    finding_count: 2,
    open_finding_count: 1,
    alert_count: 0,
    event_count: 0,
    coverage_gap_count: 0,
    by_severity: { critical: 0, high: 2, medium: 0, low: 0, info: 0 },
    last_seen_at: null,
    last_assessed_at: null,
    assessment_state: 'completed',
    link_basis: 'asset_id',
    inferred: false,
    limitations: [],
    ...overrides,
  };
}

function summary(
  overrides: Partial<AssetRiskSummary> = {},
): AssetRiskSummary {
  return {
    asset_id: 'asset-1',
    asset_type: 'skill',
    name: 'skill',
    agent_product: 'claude-code',
    risk_state: 'assessed',
    risk_level: 'high',
    sources: [source()],
    unauthorized_sources: [],
    limitations: [],
    ...overrides,
  };
}

describe('risk levels', () => {
  it('never turns an all-unknown set into none', () => {
    expect(maxRiskLevel(['unknown', 'unknown'])).toBe('unknown');
  });

  it('prefers an assessed none over unknown evidence', () => {
    expect(maxRiskLevel(['unknown', 'none'])).toBe('none');
  });
});

describe('aggregateAssetRisks', () => {
  it('keeps source counts separate instead of adding them', () => {
    const aggregate = aggregateAssetRisks([
      summary(),
      summary({
        asset_id: 'asset-2',
        sources: [
          source({
            source: 'runtime_alerts',
            risk_level: 'medium',
            finding_count: 0,
            alert_count: 1,
            link_basis: 'session_endpoint',
            inferred: true,
          }),
        ],
      }),
    ]);

    expect(aggregate.level).toBe('high');
    expect(aggregate.state).toBe('assessed');
    const bySource = new Map(
      aggregate.sources.map((item) => [item.source, item]),
    );
    expect(bySource.get('skill_findings')?.count).toBe(2);
    expect(bySource.get('runtime_alerts')?.count).toBe(1);
    expect(bySource.get('runtime_alerts')?.inferred).toBe(true);
  });

  it('reports not_authorized when every source was filtered', () => {
    const aggregate = aggregateAssetRisks([
      summary({
        risk_state: 'not_authorized',
        risk_level: 'unknown',
        sources: [],
        unauthorized_sources: ['runtime_alerts'],
      }),
    ]);

    expect(aggregate.state).toBe('not_authorized');
    expect(aggregate.level).toBe('unknown');
    expect(aggregate.sources).toEqual([
      {
        source: 'runtime_alerts',
        level: 'unknown',
        count: 0,
        inferred: false,
        unauthorized: true,
      },
    ]);
  });

  it('reports not_assessed for assets with no evidence', () => {
    const aggregate = aggregateAssetRisks([
      summary({
        risk_state: 'not_assessed',
        risk_level: 'unknown',
        sources: [],
      }),
    ]);

    expect(aggregate.state).toBe('not_assessed');
    expect(aggregate.level).toBe('unknown');
  });
});

describe('labels and counts', () => {
  it('maps source evidence to the matching counter', () => {
    expect(sourceEvidenceCount(source({ source: 'skill_findings' }))).toBe(2);
    expect(
      sourceEvidenceCount(
        source({ source: 'runtime_alerts', alert_count: 3 }),
      ),
    ).toBe(3);
    expect(
      sourceEvidenceCount(
        source({ source: 'sensitive_events', event_count: 4 }),
      ),
    ).toBe(4);
  });

  it('keeps unauthorized as its own state', () => {
    expect(riskStateMetaOf('not_authorized').label).toBe('无权查看');
    expect(riskStateMetaOf('not_assessed').label).toBe('未检测');
  });

  it('labels sources and inferred link bases in Chinese', () => {
    expect(riskSourceLabel('runtime_alerts')).toBe('运行时');
    expect(riskLinkBasisLabel('skill_name_endpoint')).toContain('推断');
  });
});
