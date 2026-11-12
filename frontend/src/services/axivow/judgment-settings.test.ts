import { describe, expect, it } from 'vitest';
import {
  buildDetectionPlanSnapshot,
  defaultJudgmentSettings,
  normalizeJudgmentSettings,
} from './judgment-settings';

describe('judgment settings default', () => {
  it('defaults detection_plan.benign_confidence to 0.7', () => {
    expect(defaultJudgmentSettings.detection_plan.benign_confidence).toBe(0.7);
  });

  it('fills benign_confidence when an older server omits it', () => {
    const legacyPlan: Partial<
      typeof defaultJudgmentSettings.detection_plan
    > = {
      ...defaultJudgmentSettings.detection_plan,
    };
    delete legacyPlan.benign_confidence;

    const normalized = normalizeJudgmentSettings({
      detection_plan: legacyPlan as typeof defaultJudgmentSettings.detection_plan,
    });

    expect(normalized.detection_plan.benign_confidence).toBe(0.7);
  });

  it('keeps a server-provided benign_confidence', () => {
    const normalized = normalizeJudgmentSettings({
      detection_plan: {
        ...defaultJudgmentSettings.detection_plan,
        benign_confidence: 0.55,
      },
    });

    expect(normalized.detection_plan.benign_confidence).toBe(0.55);
  });
});

describe('judgment settings product plans', () => {
  it('defaults detection_product_plans to an empty map', () => {
    expect(defaultJudgmentSettings.detection_product_plans).toEqual({});
  });

  it('fills an empty map when an older server omits the field', () => {
    const normalized = normalizeJudgmentSettings({
      detection_plan: defaultJudgmentSettings.detection_plan,
    });
    expect(normalized.detection_product_plans).toEqual({});
  });

  it('normalizes keys and completes partial plan snapshots', () => {
    const normalized = normalizeJudgmentSettings({
      detection_product_plans: {
        ' Claude-Code ': {
          mode: 'primary',
          min_confidence: 0.7,
        } as typeof defaultJudgmentSettings.detection_plan,
      },
    });
    const plan = normalized.detection_product_plans['claude-code'];
    expect(plan).toBeDefined();
    expect(plan.mode).toBe('primary');
    expect(plan.min_confidence).toBe(0.7);
    // 缺失字段补默认值，避免表单出现 undefined。
    expect(plan.sampling_percent).toBe(
      defaultJudgmentSettings.detection_plan.sampling_percent,
    );
  });

  it('drops empty keys and non-object entries', () => {
    const normalized = normalizeJudgmentSettings({
      detection_product_plans: {
        '  ': defaultJudgmentSettings.detection_plan,
        codex: null as unknown as typeof defaultJudgmentSettings.detection_plan,
      },
    });
    expect(normalized.detection_product_plans).toEqual({});
  });

  it('keeps a complete override unchanged', () => {
    const override = {
      ...defaultJudgmentSettings.detection_plan,
      mode: 'primary' as const,
      max_tokens_per_session: 5000,
    };
    const normalized = normalizeJudgmentSettings({
      detection_product_plans: { openclaw: override },
    });
    expect(normalized.detection_product_plans.openclaw).toEqual(override);
  });
});

describe('buildDetectionPlanSnapshot', () => {
  it('uses the current base plan for fields the editor does not change', () => {
    const base = {
      ...defaultJudgmentSettings.detection_plan,
      semantic_taint: false,
      counterfactual_max_flows: 7,
    };
    const snapshot = buildDetectionPlanSnapshot(base, {
      mode: 'primary',
      sampling_percent: 25,
    });
    expect(snapshot.mode).toBe('primary');
    expect(snapshot.sampling_percent).toBe(25);
    expect(snapshot.semantic_taint).toBe(false);
    expect(snapshot.counterfactual_max_flows).toBe(7);
  });

  it('falls back to the default plan without a base', () => {
    expect(buildDetectionPlanSnapshot(undefined, { mode: 'shadow' })).toEqual({
      ...defaultJudgmentSettings.detection_plan,
      mode: 'shadow',
    });
  });
});
