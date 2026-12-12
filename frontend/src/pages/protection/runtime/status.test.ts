import { describe, expect, it } from 'vitest';
import { protectionState } from './status';

const base = {
  semantic_detection_enabled: true,
  async_enabled: true,
  enabled: true,
  shadow: false,
  detection_plan: { mode: 'primary' as const },
};

describe('protectionState', () => {
  it('is off when the semantic engine is off', () => {
    expect(
      protectionState({ ...base, semantic_detection_enabled: false }),
    ).toBe('off');
  });
  it('is async when only asynchronous judgment is on', () => {
    expect(protectionState({ ...base, enabled: false })).toBe('async');
  });
  it('is sync when only synchronous judgment is on', () => {
    expect(
      protectionState({ ...base, async_enabled: false, shadow: true }),
    ).toBe('sync');
  });
  it('is sync_async when both run without blocking', () => {
    expect(protectionState({ ...base, shadow: true })).toBe('sync_async');
  });
  it('is protect when synchronous judgment can block', () => {
    expect(protectionState(base)).toBe('protect');
  });
});
