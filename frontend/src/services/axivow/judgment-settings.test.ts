import { describe, expect, it } from 'vitest';
import {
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
