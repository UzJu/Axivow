import { describe, expect, it } from 'vitest';
import type { ConversationItem, ConversationPage } from '@/services/axivow/runtime';
import {
  appendConversationPage,
  conversationDistanceToBottom,
  conversationStateFromPage,
  conversationUnavailable,
  coverageEntries,
  coverageHasPermissionDenied,
  formatDuration,
  isCoverageIncomplete,
  policyColor,
  shouldAutoLoadConversation,
  textStateLabel,
  visibleConversationText,
} from './model';

function item(overrides: Partial<ConversationItem>): ConversationItem {
  return {
    id: 'user:e1',
    kind: 'user_message',
    observed_at: '2026-11-01T08:00:00Z',
    ...overrides,
  };
}

describe('conversation text state mapping', () => {
  it('maps every text_state to the required label', () => {
    expect(textStateLabel('observed')).toBeUndefined();
    expect(textStateLabel('redacted')).toBe('已脱敏');
    expect(textStateLabel('permission_denied')).toBe('已按权限隐藏');
    expect(textStateLabel('not_observed')).toBe('未采集');
    expect(textStateLabel('truncated')).toBe('已截断');
  });

  it('returns undefined for missing or unknown state', () => {
    expect(textStateLabel(undefined)).toBeUndefined();
    expect(textStateLabel('something_new')).toBeUndefined();
  });

  it('does not render text for permission_denied or not_observed', () => {
    expect(
      visibleConversationText(
        item({ text: 'secret', text_state: 'permission_denied' }),
      ),
    ).toBeUndefined();
    expect(
      visibleConversationText(
        item({ text: 'missing', text_state: 'not_observed' }),
      ),
    ).toBeUndefined();
    expect(
      visibleConversationText(item({ text: 'secret', text_state: 'redacted' })),
    ).toBe('secret');
    expect(
      visibleConversationText(item({ text: 'cut', text_state: 'truncated' })),
    ).toBe('cut');
  });
});

describe('conversation coverage', () => {
  it('keeps known fields first and labels unknown fields by key', () => {
    expect(
      coverageEntries({
        tool_io: 'observed',
        prompt: 'permission_denied',
        assistant_text: 'partial',
        extra: 'unknown',
      }),
    ).toEqual([
      { key: 'prompt', label: '用户输入', state: 'permission_denied', stateLabel: '无权限' },
      { key: 'assistant_text', label: '助手正文', state: 'partial', stateLabel: '部分采集' },
      { key: 'tool_io', label: '工具调用', state: 'observed', stateLabel: '已采集' },
      { key: 'extra', label: 'extra', state: 'unknown', stateLabel: 'unknown' },
    ]);
  });

  it('flags partial/truncated coverage as incomplete', () => {
    expect(isCoverageIncomplete({ assistant_text: 'partial' })).toBe(true);
    expect(isCoverageIncomplete({ tool_io: 'truncated' })).toBe(true);
    expect(isCoverageIncomplete({ prompt: 'observed' })).toBe(false);
    expect(isCoverageIncomplete(undefined)).toBe(false);
  });

  it('detects permission-denied coverage', () => {
    expect(coverageHasPermissionDenied({ prompt: 'permission_denied' })).toBe(
      true,
    );
    expect(coverageHasPermissionDenied({ prompt: 'observed' })).toBe(false);
  });

  it('treats missing or not_observed prompt coverage as unavailable', () => {
    expect(conversationUnavailable(undefined)).toBe(true);
    expect(conversationUnavailable({ prompt: 'not_observed' })).toBe(true);
    expect(conversationUnavailable({ prompt: 'observed' })).toBe(false);
  });
});

describe('conversation pagination', () => {
  const first: ConversationPage = {
    session_id: 's1',
    items: [item({ id: 'user:e1' }), item({ id: 'assistant:m1' })],
    next_cursor: 'cursor-2',
  };

  it('initializes from a page and keeps the cursor', () => {
    expect(conversationStateFromPage(first)).toEqual({
      items: first.items,
      nextCursor: 'cursor-2',
    });
    expect(conversationStateFromPage(null)).toEqual({
      items: [],
      nextCursor: null,
    });
  });

  it('appends the next page, updates the cursor and deduplicates by id', () => {
    const state = conversationStateFromPage(first);
    const next = appendConversationPage(state, {
      session_id: 's1',
      items: [
        item({ id: 'assistant:m1' }),
        item({ id: 'tool:t1', kind: 'tool_call' }),
      ],
      next_cursor: null,
    });
    expect(next.items.map((entry) => entry.id)).toEqual([
      'user:e1',
      'assistant:m1',
      'tool:t1',
    ]);
    expect(next.nextCursor).toBeNull();
  });
});

describe('conversation auto-load gating', () => {
  it('measures the distance to the bottom of the scroll container', () => {
    expect(conversationDistanceToBottom(1000, 400, 500)).toBe(100);
    expect(conversationDistanceToBottom(500, 0, 500)).toBe(0);
  });

  it('auto-loads only when near bottom with no in-flight or failed request', () => {
    const base = {
      hasNext: true,
      loading: false,
      failed: false,
      nearBottom: true,
      cursorRequested: false,
    };
    expect(shouldAutoLoadConversation(base)).toBe(true);
    expect(shouldAutoLoadConversation({ ...base, hasNext: false })).toBe(false);
    expect(shouldAutoLoadConversation({ ...base, loading: true })).toBe(false);
    expect(shouldAutoLoadConversation({ ...base, failed: true })).toBe(false);
    expect(shouldAutoLoadConversation({ ...base, nearBottom: false })).toBe(
      false,
    );
    expect(
      shouldAutoLoadConversation({ ...base, cursorRequested: true }),
    ).toBe(false);
  });
});

describe('conversation helpers', () => {
  it('formats durations without inventing values', () => {
    expect(formatDuration(420)).toBe('420ms');
    expect(formatDuration(1500)).toBe('1.5s');
    expect(formatDuration(undefined)).toBeUndefined();
    expect(formatDuration(Number.NaN)).toBeUndefined();
  });

  it('colors policy actions by meaning', () => {
    expect(policyColor('denied')).toBe('red');
    expect(policyColor('would_block')).toBe('gold');
    expect(policyColor('redacted')).toBe('gold');
    expect(policyColor('allowed')).toBe('green');
    expect(policyColor('other')).toBe('default');
  });
});
