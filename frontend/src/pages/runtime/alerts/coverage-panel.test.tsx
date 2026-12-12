import { describe, expect, it } from 'vitest';
import type { RuntimeJudgment } from '@/services/axivow/judgments';
import { coverageView } from './coverage-panel';

function judgment(
  contextCoverage?: Record<string, unknown>,
  missingContext?: string[],
): RuntimeJudgment {
  return {
    judgment_id: 'j-1',
    event_id: 'evt-a',
    status: 'succeeded',
    verdict: 'suspicious',
    risk_score: 60,
    confidence: 0.8,
    categories: [],
    evidence: [],
    trigger_kind: 'policy_decision',
    shadow: false,
    cache_hit: false,
    input_tokens: 1,
    output_tokens: 1,
    latency_ms: 10,
    created_at: '2026-11-01T00:00:00Z',
    updated_at: '2026-11-01T00:00:00Z',
    context_coverage: contextCoverage,
    missing_context: missingContext,
  };
}

describe('coverageView', () => {
  it('reads the nested coverage-3 structure', () => {
    const view = coverageView(
      judgment({
        schema_version: 'coverage-3',
        scope: 'semantic_facts',
        coverage: {
          state: 'complete',
          missing: [],
          truncation_reasons: [],
        },
        facts: 12,
        graph_nodes: 8,
        graph_edges: 9,
        flow_signals: 2,
        pass: 'deep',
        findings: 3,
        dropped_evidence_or_findings: 1,
        path: 'facts.graph',
        trigger: 'policy_decision',
      }),
    );

    expect(view.reported).toBe(true);
    expect(view.version).toBe('coverage-3');
    expect(view.scope).toBe('semantic_facts');
    expect(view.state).toBe('complete');
    expect(view.complete).toBe(true);
    expect(view.missing).toEqual([]);
    expect(view.dropped).toBe(1);
    expect(view.path).toBe('facts.graph');
    expect(view.pass).toBe('deep');
    expect(view.trigger).toBe('policy_decision');
    expect(view.findings).toBe(3);
  });

  it('merges nested and legacy gap fields for partial coverage', () => {
    const view = coverageView(
      judgment(
        {
          schema_version: 'coverage-3',
          scope: 'semantic_facts',
          coverage: {
            state: 'partial',
            missing: ['tool_result'],
            truncation_reasons: ['event_window'],
          },
          missing_fields: ['prompt'],
          truncation_reasons: ['token_budget'],
        },
        ['memory_excerpt'],
      ),
    );

    expect(view.state).toBe('partial');
    expect(view.complete).toBe(false);
    expect(view.missing).toEqual(['tool_result', 'prompt']);
    expect(view.truncationReasons).toEqual(['event_window', 'token_budget']);
    expect(view.modelMissing).toEqual(['memory_excerpt']);
  });

  it('keeps legacy coverage-2 top-level fields working', () => {
    const view = coverageView(
      judgment({
        coverage_complete: true,
        events_selected: 8,
        events_total: 10,
        events_uncovered: 2,
        missing_fields: ['tool_result'],
      }),
    );

    expect(view.state).toBe('complete');
    expect(view.complete).toBe(true);
    expect(view.selected).toBe(8);
    expect(view.total).toBe(10);
    expect(view.uncovered).toBe(2);
    expect(view.missing).toEqual(['tool_result']);
  });

  it('reports missing coverage instead of failing when context_coverage is absent', () => {
    const view = coverageView(judgment(undefined));
    expect(view.reported).toBe(false);
    expect(view.state).toBeUndefined();
    expect(view.complete).toBe(false);
    expect(view.missing).toEqual([]);
  });

  it('reads incremental pass mode and budget route', () => {
    const view = coverageView(
      judgment({
        schema_version: 'coverage-3',
        coverage: { state: 'complete' },
        pass_mode: 'incremental',
        delta_events: 3,
        prior_state: true,
        budget_route: ['soft_limit', 'fast_only'],
      }),
    );

    expect(view.passMode).toBe('incremental');
    expect(view.deltaEvents).toBe(3);
    expect(view.budgetRoute).toEqual(['soft_limit', 'fast_only']);
  });

  it('does not attribute platform gaps to the model', () => {
    const view = coverageView(
      judgment(
        {
          schema_version: 'coverage-3',
          scope: 'semantic_facts',
          coverage: {
            state: 'partial',
            missing: ['user_prompt', 'tool_result_text'],
            truncation_reasons: ['fact_selection_dropped'],
          },
        },
        ['user_prompt', 'credential_boundary'],
      ),
    );

    expect(view.missing).toEqual(['user_prompt', 'tool_result_text']);
    expect(view.truncationReasons).toEqual(['fact_selection_dropped']);
    expect(view.modelMissing).toEqual(['credential_boundary']);
  });

  it('falls back to semantic coverage fields for content visibility', () => {
    const view = coverageView(
      judgment({
        schema_version: 'coverage-3',
        coverage: {
          state: 'complete',
          fields: {
            user_prompt: 'excerpt_included',
            assistant_text: 'excerpt_included',
          },
        },
      }),
    );

    expect(view.visibility).toEqual({
      user_prompt: 'excerpt_included',
      assistant_text: 'excerpt_included',
    });
  });

  it('reads analysis state separately from coverage gaps', () => {
    const view = coverageView(
      judgment({
        schema_version: 'coverage-3',
        scope: 'semantic_facts',
        analyzed: false,
        skipped_gate: true,
        findings: 0,
      }),
    );

    expect(view.analyzed).toBe(false);
    expect(view.skippedGate).toBe(true);
    expect(view.state).toBeUndefined();
  });
});
