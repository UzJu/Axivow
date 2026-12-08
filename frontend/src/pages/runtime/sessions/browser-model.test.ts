import { describe, expect, it } from 'vitest';
import {
  applyBrowserPatch,
  browserPageCount,
  browserStateToSearch,
  browserTotal,
  clampMaxPage,
  DEFAULT_SESSION_BROWSER_STATE,
  formatCount,
  formatDuration,
  formatRelativeTime,
  groupSessions,
  parseBrowserState,
  quickFilterOf,
  quickFilterPatch,
} from './browser-model';
import type { SessionPage, SessionPageItem } from './types';

function session(overrides: Partial<SessionPageItem> = {}): SessionPageItem {
  return {
    id: 'session-1',
    endpoint_id: 'endpoint-1',
    os_user_id: 'kye',
    agent_instance_id: 'instance-1',
    agent_product: 'claude-code',
    status: 'ended',
    started_at: '2026-12-04T09:00:00.000Z',
    last_event_at: '2026-12-04T09:05:00.000Z',
    ...overrides,
  };
}

function page(overrides: Partial<SessionPage> = {}): SessionPage {
  return {
    items: [],
    page: 1,
    page_size: 20,
    approx_total: 125_000,
    page_count: 6,
    max_page: 200,
    truncated: false,
    count_precision: 'approx',
    as_of: '2026-12-04T10:00:00.000Z',
    has_newer: false,
    query_id: 'q-1',
    server_time: '2026-12-04T10:00:00.000Z',
    ...overrides,
  };
}

describe('parseBrowserState', () => {
  it('restores every shareable URL parameter', () => {
    const state = parseBrowserState(
      '?session=s-1&endpoint=ep-1&product=codex&user=kye&status=active&risk=gap&range=7d&order=oldest&q=auth&page=3&page_size=50&view=terminals',
    );

    expect(state).toEqual({
      session: 's-1',
      endpoint: 'ep-1',
      product: 'codex',
      user: 'kye',
      status: 'active',
      risk: 'gap',
      range: '7d',
      order: 'oldest',
      q: 'auth',
      page: 3,
      pageSize: 50,
      view: 'terminals',
    });
  });

  it('falls back to defaults for invalid values and clamps pages', () => {
    const state = parseBrowserState(
      '?range=2d&status=weird&risk=blocked&order=up&page=-2&page_size=33&view=grid',
    );

    expect(state).toEqual(DEFAULT_SESSION_BROWSER_STATE);
  });

  it('clamps page numbers to the 200-page browse limit', () => {
    expect(parseBrowserState('?page=900').page).toBe(200);
  });
});

describe('browserStateToSearch', () => {
  it('keeps only non-default values so links stay compact', () => {
    expect(browserStateToSearch(DEFAULT_SESSION_BROWSER_STATE)).toBe('');
    expect(
      browserStateToSearch({
        ...DEFAULT_SESSION_BROWSER_STATE,
        session: 's-1',
        range: '30d',
        page: 4,
        pageSize: 100,
        view: 'terminals',
      }),
    ).toBe('session=s-1&range=30d&page=4&page_size=100&view=terminals');
  });
});

describe('applyBrowserPatch', () => {
  const base = { ...DEFAULT_SESSION_BROWSER_STATE, page: 5 };

  it('returns to page 1 when filters, range, order or page size change', () => {
    expect(applyBrowserPatch(base, { q: 'auth' }).page).toBe(1);
    expect(applyBrowserPatch(base, { status: 'active' }).page).toBe(1);
    expect(applyBrowserPatch(base, { range: '7d' }).page).toBe(1);
    expect(applyBrowserPatch(base, { order: 'oldest' }).page).toBe(1);
    expect(applyBrowserPatch(base, { pageSize: 50 }).page).toBe(1);
  });

  it('keeps the page when only the selected session or view changes', () => {
    expect(applyBrowserPatch(base, { session: 's-1' }).page).toBe(5);
    expect(applyBrowserPatch(base, { view: 'terminals' }).page).toBe(5);
    expect(applyBrowserPatch(base, { page: 2 }).page).toBe(2);
  });
});

describe('quick filters', () => {
  it('maps chips to exclusive status/risk combinations', () => {
    expect(quickFilterPatch('all')).toEqual({ status: 'all', risk: 'all' });
    expect(quickFilterPatch('active')).toEqual({
      status: 'active',
      risk: 'all',
    });
    expect(quickFilterPatch('ended')).toEqual({
      status: 'ended',
      risk: 'all',
    });
    expect(quickFilterPatch('risk')).toEqual({
      status: 'all',
      risk: 'risk',
    });
    expect(quickFilterPatch('gap')).toEqual({ status: 'all', risk: 'gap' });
  });

  it('derives the active chip from URL state', () => {
    expect(
      quickFilterOf({ ...DEFAULT_SESSION_BROWSER_STATE, status: 'resumed' }),
    ).toBe('active');
    expect(
      quickFilterOf({ ...DEFAULT_SESSION_BROWSER_STATE, risk: 'gap' }),
    ).toBe('gap');
    expect(
      quickFilterOf({ ...DEFAULT_SESSION_BROWSER_STATE, status: 'ended' }),
    ).toBe('ended');
  });
});

describe('formatCount', () => {
  it('compresses large counts and keeps missing values explicit', () => {
    expect(formatCount(3120)).toBe('3,120');
    expect(formatCount(125_000)).toBe('12.5 万');
    expect(formatCount(120_000_000)).toBe('1.2 亿');
    expect(formatCount(undefined)).toBe('—');
  });
});

describe('time formatting', () => {
  const now = new Date(2026, 11, 4, 12, 0, 0);

  it('formats durations from start and end timestamps', () => {
    expect(
      formatDuration(
        new Date(2026, 11, 4, 9, 0, 0).toISOString(),
        new Date(2026, 11, 4, 9, 2, 5).toISOString(),
      ),
    ).toBe('2 分 5 秒');
    expect(
      formatDuration(
        new Date(2026, 11, 4, 9, 0, 0).toISOString(),
        new Date(2026, 11, 4, 11, 3, 0).toISOString(),
      ),
    ).toBe('2 小时 3 分');
  });

  it('formats recent activity relative to the current time', () => {
    expect(
      formatRelativeTime(new Date(2026, 11, 4, 11, 59, 30).toISOString(), now),
    ).toBe('刚刚');
    expect(
      formatRelativeTime(new Date(2026, 11, 4, 11, 40, 0).toISOString(), now),
    ).toBe('20 分钟前');
    expect(
      formatRelativeTime(new Date(2026, 11, 4, 10, 0, 0).toISOString(), now),
    ).toBe('2 小时前');
    expect(
      formatRelativeTime(new Date(2026, 11, 3, 8, 30, 0).toISOString(), now),
    ).toBe('昨天 08:30');
    expect(
      formatRelativeTime(new Date(2026, 10, 20, 8, 30, 0).toISOString(), now),
    ).toBe('11-20 08:30');
  });
});

describe('groupSessions', () => {
  const serverTime = new Date(2026, 11, 4, 12, 0, 0).toISOString();
  const items = [
    session({
      id: 'active',
      status: 'active',
      last_event_at: new Date(2026, 11, 4, 11, 50, 0).toISOString(),
    }),
    session({
      id: 'today',
      status: 'ended',
      last_event_at: new Date(2026, 11, 4, 8, 0, 0).toISOString(),
    }),
    session({
      id: 'yesterday',
      status: 'ended',
      last_event_at: new Date(2026, 11, 3, 8, 0, 0).toISOString(),
    }),
    session({
      id: 'earlier',
      status: 'ended',
      last_event_at: new Date(2026, 11, 1, 8, 0, 0).toISOString(),
    }),
  ];

  it('groups only the current page by server_time, in fixed order', () => {
    const groups = groupSessions(items, serverTime);
    expect(groups.map((group) => group.key)).toEqual([
      'active',
      'today',
      'yesterday',
      'earlier',
    ]);
    expect(groups.map((group) => group.items.map((item) => item.id))).toEqual([
      ['active'],
      ['today'],
      ['yesterday'],
      ['earlier'],
    ]);
  });

  it('omits empty groups', () => {
    expect(groupSessions([items[0]], serverTime)).toHaveLength(1);
  });
});

describe('pagination limits', () => {
  it('never exposes more than max_page or the hard 200-page limit', () => {
    expect(clampMaxPage(undefined)).toBe(200);
    expect(clampMaxPage(500)).toBe(200);
    expect(clampMaxPage(50)).toBe(50);
    expect(browserPageCount(page())).toBe(6);
    expect(browserTotal(page())).toBe(4000);
  });

  it('caps total at max_page * page_size', () => {
    const huge = page({
      approx_total: 10_000_000,
      page_count: 500,
      max_page: 200,
    });
    expect(browserPageCount(huge)).toBe(200);
    expect(browserTotal(huge)).toBe(4000);

    const narrow = page({
      approx_total: 100_000,
      page_count: 100,
      max_page: 50,
    });
    expect(browserPageCount(narrow)).toBe(50);
    expect(browserTotal(narrow)).toBe(1000);
  });
});
