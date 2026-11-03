import { describe, expect, it } from 'vitest';
import type {
  RuntimeEndpoint,
  RuntimeSession,
  SessionTreeResponse,
} from '@/services/axivow/runtime';
import {
  agentSessionKey,
  buildSessionTree,
  canLoadMoreSessions,
  filterSessionTree,
  fromApiSessionTree,
  mergeLoadedSessions,
  mergeSessionPages,
  sessionPageCursor,
  sessionTitle,
} from './model';

const endpoints: RuntimeEndpoint[] = [
  {
    id: 'ep1',
    hostname: 'macbook',
    os: 'darwin',
    architecture: 'arm64',
    status: 'online',
    capabilities: [
      {
        agent_product: 'claude-code',
        product_version: '2.1.3',
        surface: 'cli',
        capability: 'hook:PreToolUse',
        state: 'supported',
      },
    ],
  },
  {
    id: 'ep2',
    hostname: 'win-dev',
    os: 'windows',
    architecture: 'amd64',
    status: 'offline',
  },
];

function session(overrides: Partial<RuntimeSession>): RuntimeSession {
  return {
    id: 's1',
    endpoint_id: 'ep1',
    os_user_id: 'kye',
    agent_instance_id: 'claude-a',
    agent_product: 'claude-code',
    status: 'active',
    started_at: '2026-11-01T08:00:00Z',
    last_event_at: '2026-11-01T08:10:00Z',
    ...overrides,
  };
}

const sessions: RuntimeSession[] = [
  session({ id: 's1' }),
  session({
    id: 's2',
    agent_product: 'codex',
    agent_instance_id: 'codex-b',
    status: 'ended',
  }),
  session({
    id: 's3',
    os_user_id: 'bob',
    agent_instance_id: 'claude-c',
    status: 'ended',
  }),
  session({
    id: 's4',
    endpoint_id: 'ep2',
    agent_instance_id: 'claude-d',
    status: 'active',
  }),
];

describe('buildSessionTree', () => {
  it('groups terminal -> user -> product instance -> session', () => {
    const tree = buildSessionTree(endpoints, sessions);
    expect(tree.totalSessions).toBe(4);
    expect(tree.activeSessions).toBe(2);

    const mac = tree.terminals.find((item) => item.endpointId === 'ep1');
    expect(mac?.hostname).toBe('macbook');
    expect(mac?.sessionCount).toBe(3);
    expect(mac?.users).toHaveLength(2);

    const kye = mac?.users.find((item) => item.osUserId === 'kye');
    expect(kye?.agents).toHaveLength(2);
    const claude = kye?.agents.find((item) => item.product === 'claude-code');
    expect(claude?.version).toBe('2.1.3');
    expect(claude?.sessions.map((item) => item.id)).toEqual(['s1']);
  });

  it('sorts sessions by last activity', () => {
    const tree = buildSessionTree(endpoints, sessions);
    const mac = tree.terminals.find((item) => item.endpointId === 'ep1');
    const bob = mac?.users.find((item) => item.osUserId === 'bob');
    expect(bob?.agents[0].sessions[0].id).toBe('s3');
  });
});

describe('filterSessionTree', () => {
  it('keeps the hierarchy while filtering by product', () => {
    const tree = buildSessionTree(endpoints, sessions);
    const filtered = filterSessionTree(tree, 'codex');
    expect(filtered.terminals).toHaveLength(1);
    const mac = filtered.terminals[0];
    expect(mac.endpointId).toBe('ep1');
    expect(mac.users[0].agents[0].product).toBe('codex');
    expect(mac.users[0].agents[0].sessions).toHaveLength(1);
  });

  it('filters by OS user and session id', () => {
    const tree = buildSessionTree(endpoints, sessions);
    const byUser = filterSessionTree(tree, 'bob');
    expect(byUser.terminals[0].users).toHaveLength(1);
    expect(byUser.terminals[0].users[0].osUserId).toBe('bob');

    const byId = filterSessionTree(tree, 's4');
    expect(byId.terminals).toHaveLength(1);
    expect(byId.terminals[0].endpointId).toBe('ep2');
  });

  it('returns the original tree for an empty query', () => {
    const tree = buildSessionTree(endpoints, sessions);
    expect(filterSessionTree(tree, '  ')).toBe(tree);
  });
});

describe('session title projection', () => {
  it('maps the projected title into session nodes and trims it', () => {
    const titled = session({ id: 's5', title: '  检查 /tmp 目录  ' });
    const tree = buildSessionTree(endpoints, [titled]);
    expect(
      tree.terminals[0].users[0].agents[0].sessions[0].title,
    ).toBe('  检查 /tmp 目录  ');
    expect(sessionTitle(titled)).toBe('检查 /tmp 目录');
    expect(sessionTitle(session({ id: 's6', title: '   ' }))).toBeUndefined();
    expect(sessionTitle(session({ id: 's7' }))).toBeUndefined();
  });

  it('filters sessions by projected title', () => {
    const tree = buildSessionTree(endpoints, [
      session({ id: 's8', title: '部署脚本检查' }),
    ]);
    expect(filterSessionTree(tree, '部署').terminals).toHaveLength(1);
  });
});

describe('fromApiSessionTree', () => {
  it('maps the server aggregate and enriches product version', () => {
    const api: SessionTreeResponse = {
      total_sessions: 1,
      active_sessions: 1,
      risk_count: 2,
      blocked_count: 1,
      generated_at: '2026-11-01T09:00:00Z',
      endpoints: [
        {
          endpoint_id: 'ep1',
          hostname: 'macbook',
          status: 'online',
          session_count: 1,
          active_count: 1,
          risk_count: 2,
          blocked_count: 1,
          coverage_gap_count: 3,
          users: [
            {
              os_user_id: 'kye',
              session_count: 1,
              active_count: 1,
              agents: [
                {
                  agent_product: 'claude-code',
                  agent_instance_id: 'claude-a',
                  session_count: 1,
                  active_count: 1,
                  risk_count: 2,
                  blocked_count: 1,
                  sessions: [sessions[0]],
                },
              ],
            },
          ],
        },
      ],
    };
    const tree = fromApiSessionTree(api, endpoints);
    expect(tree.totalSessions).toBe(1);
    expect(tree.riskCount).toBe(2);
    expect(tree.terminals[0].hostname).toBe('macbook');
    expect(tree.terminals[0].riskCount).toBe(2);
    expect(tree.terminals[0].blockedCount).toBe(1);
    expect(tree.terminals[0].coverageGapCount).toBe(3);
    expect(tree.terminals[0].users[0].agents[0].product).toBe('claude-code');
    expect(tree.terminals[0].users[0].agents[0].riskCount).toBe(2);
    expect(tree.terminals[0].users[0].agents[0].version).toBe('2.1.3');
    expect(tree.terminals[0].users[0].agents[0].sessions).toHaveLength(1);
    expect(
      tree.terminals.find((item) => item.endpointId === 'ep2'),
    ).toMatchObject({ hostname: 'win-dev', sessionCount: 0, users: [] });
  });
});

function apiTree(
  agents: {
    product: string;
    instanceId: string;
    sessionCount: number;
    sessions: RuntimeSession[];
  }[],
): SessionTreeResponse {
  const total = agents.reduce((sum, agent) => sum + agent.sessionCount, 0);
  return {
    total_sessions: total,
    active_sessions: 0,
    generated_at: '2026-11-02T00:00:00Z',
    endpoints: [
      {
        endpoint_id: 'ep1',
        hostname: 'macbook',
        status: 'online',
        session_count: total,
        active_count: 0,
        users: [
          {
            os_user_id: 'kye',
            session_count: total,
            active_count: 0,
            agents: agents.map((agent) => ({
              agent_product: agent.product,
              agent_instance_id: agent.instanceId,
              session_count: agent.sessionCount,
              active_count: 0,
              sessions: agent.sessions,
            })),
          },
        ],
      },
    ],
  };
}

describe('session paging', () => {
  it('partitions loaded pages by terminal, user and agent instance', () => {
    const base = agentSessionKey('ep1', 'kye', 'claude-code', 'claude-a');
    expect(agentSessionKey('ep2', 'kye', 'claude-code', 'claude-a')).not.toBe(
      base,
    );
    expect(agentSessionKey('ep1', 'bob', 'claude-code', 'claude-a')).not.toBe(
      base,
    );
    expect(agentSessionKey('ep1', 'kye', 'codex', 'claude-a')).not.toBe(base);
    expect(agentSessionKey('ep1', 'kye', 'claude-code', 'claude-b')).not.toBe(
      base,
    );
  });

  it('merges pages by session id without reordering loaded sessions', () => {
    const first = [session({ id: 's1' }), session({ id: 's2' })];
    const merged = mergeSessionPages(first, [
      session({ id: 's2' }),
      session({ id: 's3' }),
      session({ id: 's3' }),
    ]);
    expect(merged.map((item) => item.id)).toEqual(['s1', 's2', 's3']);
    expect(mergeSessionPages(first, [session({ id: 's1' })])).toBe(first);
  });

  it('uses the oldest loaded session as the recent-order cursor', () => {
    expect(sessionPageCursor([])).toBeUndefined();
    expect(
      sessionPageCursor([
        session({ id: 'newest', last_event_at: '2026-11-02T08:00:00Z' }),
        session({ id: 'oldest', last_event_at: '2026-10-30T08:00:00Z' }),
        session({ id: 'middle', last_event_at: '2026-11-01T08:00:00Z' }),
      ]),
    ).toBe('oldest');
  });

  it('merges loaded sessions into the matching instance and keeps totals', () => {
    const tree = fromApiSessionTree(
      apiTree([
        {
          product: 'claude-code',
          instanceId: 'claude-a',
          sessionCount: 5,
          sessions: [session({ id: 's1' })],
        },
        {
          product: 'codex',
          instanceId: 'codex-b',
          sessionCount: 2,
          sessions: [
            session({
              id: 'c1',
              agent_product: 'codex',
              agent_instance_id: 'codex-b',
            }),
          ],
        },
      ]),
      endpoints,
    );
    const merged = mergeLoadedSessions(tree, {
      [agentSessionKey('ep1', 'kye', 'claude-code', 'claude-a')]: [
        session({ id: 's1' }),
        session({ id: 's0', last_event_at: '2026-10-30T08:00:00Z' }),
      ],
    });
    const claude = merged.terminals[0].users[0].agents.find(
      (agent) => agent.instanceId === 'claude-a',
    );
    expect(claude?.sessions.map((item) => item.id)).toEqual(['s1', 's0']);
    expect(claude?.sessionCount).toBe(5);
    const codex = merged.terminals[0].users[0].agents.find(
      (agent) => agent.instanceId === 'codex-b',
    );
    expect(codex?.sessions.map((item) => item.id)).toEqual(['c1']);
    // 合并返回新树，不修改原树。
    expect(
      tree.terminals[0].users[0].agents.find(
        (agent) => agent.instanceId === 'claude-a',
      )?.sessions,
    ).toHaveLength(1);
  });

  it('decides load-more visibility from loaded count and server total', () => {
    expect(canLoadMoreSessions(1, 5)).toBe(true);
    expect(canLoadMoreSessions(4, 5)).toBe(true);
    expect(canLoadMoreSessions(5, 5)).toBe(false);
    expect(canLoadMoreSessions(4, 5, true)).toBe(false);
  });
});
