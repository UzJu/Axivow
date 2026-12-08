import { getIntl } from '@umijs/max';
import type {
  SensitiveDetector,
  SensitiveProtectionMode,
  SensitiveProtectionSnapshot,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';

export type DraftContent = {
  mode: SensitiveProtectionMode;
  detectors: SensitiveDetector[];
  rules: SensitiveRule[];
  capture_original: boolean;
};

export type ChangeKind = 'added' | 'modified' | 'removed' | 'disabled';

export type DetectorChange = {
  kind: ChangeKind;
  category: string;
  draft?: SensitiveDetector;
  published?: SensitiveDetector;
};

export type RuleChange = {
  kind: ChangeKind;
  id: string;
  draft?: SensitiveRule;
  published?: SensitiveRule;
};

function detectorEqual(a: SensitiveDetector, b: SensitiveDetector): boolean {
  return (
    a.name === b.name &&
    a.description === b.description &&
    a.pattern === b.pattern &&
    a.validator === b.validator &&
    a.enabled === b.enabled &&
    (a.sample ?? '') === (b.sample ?? '') &&
    (a.counter_example ?? '') === (b.counter_example ?? '')
  );
}

function ruleEqual(a: SensitiveRule, b: SensitiveRule): boolean {
  return (
    a.priority === b.priority &&
    a.event === b.event &&
    a.field === b.field &&
    a.detector === b.detector &&
    a.action === b.action &&
    (a.replacement ?? '') === (b.replacement ?? '') &&
    (a.mode ?? '') === (b.mode ?? '')
  );
}

export function diffDetectors(
  published: SensitiveDetector[] = [],
  draft: SensitiveDetector[] = [],
): DetectorChange[] {
  const publishedByCategory = new Map(
    published.map((detector) => [detector.category, detector]),
  );
  const draftByCategory = new Map(
    draft.map((detector) => [detector.category, detector]),
  );
  const changes: DetectorChange[] = [];
  for (const detector of draft) {
    const previous = publishedByCategory.get(detector.category);
    if (!previous) {
      changes.push({
        kind: 'added',
        category: detector.category,
        draft: detector,
      });
      continue;
    }
    if (!detectorEqual(previous, detector)) {
      changes.push({
        kind: previous.enabled && !detector.enabled ? 'disabled' : 'modified',
        category: detector.category,
        draft: detector,
        published: previous,
      });
    }
  }
  for (const detector of published) {
    if (!draftByCategory.has(detector.category)) {
      changes.push({
        kind: 'removed',
        category: detector.category,
        published: detector,
      });
    }
  }
  return changes.sort((a, b) => a.category.localeCompare(b.category));
}

export function diffRules(
  published: SensitiveRule[] = [],
  draft: SensitiveRule[] = [],
): RuleChange[] {
  const publishedById = new Map(published.map((rule) => [rule.id, rule]));
  const draftById = new Map(draft.map((rule) => [rule.id, rule]));
  const changes: RuleChange[] = [];
  for (const rule of draft) {
    const previous = publishedById.get(rule.id);
    if (!previous) {
      changes.push({ kind: 'added', id: rule.id, draft: rule });
      continue;
    }
    if (!ruleEqual(previous, rule)) {
      changes.push({
        kind: 'modified',
        id: rule.id,
        draft: rule,
        published: previous,
      });
    }
  }
  for (const rule of published) {
    if (!draftById.has(rule.id)) {
      changes.push({ kind: 'removed', id: rule.id, published: rule });
    }
  }
  return changes.sort((a, b) => {
    const left = a.draft ?? a.published;
    const right = b.draft ?? b.published;
    return (
      (left?.priority ?? 0) - (right?.priority ?? 0) || a.id.localeCompare(b.id)
    );
  });
}

/** 草稿与已发布快照是否完全一致（顺序无关）。 */
export function sameAsPublished(
  published: SensitiveProtectionSnapshot | null | undefined,
  draft: DraftContent,
): boolean {
  if (!published) return false;
  if (published.mode !== draft.mode) return false;
  if (published.capture_original !== draft.capture_original) return false;
  return (
    diffDetectors(published.detectors, draft.detectors).length === 0 &&
    diffRules(published.rules, draft.rules).length === 0
  );
}

export function sameContent(a: DraftContent | null, b: DraftContent): boolean {
  if (!a) return false;
  if (a.mode !== b.mode) return false;
  if (a.capture_original !== b.capture_original) return false;
  return (
    diffDetectors(a.detectors, b.detectors).length === 0 &&
    diffRules(a.rules, b.rules).length === 0
  );
}

export function changeKindLabel(kind: ChangeKind): string {
  const intl = getIntl();
  switch (kind) {
    case 'added':
      return intl.formatMessage({
        id: 'pages.protection.sensitiveData.change.added',
        defaultMessage: '新增',
      });
    case 'modified':
      return intl.formatMessage({
        id: 'pages.protection.sensitiveData.change.modified',
        defaultMessage: '修改',
      });
    case 'disabled':
      return intl.formatMessage({
        id: 'pages.protection.sensitiveData.change.disabled',
        defaultMessage: '停用',
      });
    case 'removed':
      return intl.formatMessage({
        id: 'pages.protection.sensitiveData.change.disabled',
        defaultMessage: '停用',
      });
    default:
      return kind;
  }
}
