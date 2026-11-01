import { describe, expect, it } from 'vitest';
import type {
  RuntimeEndpoint,
  RuntimeSession,
  SessionTreeResponse,
} from '@/services/axivow/runtime';
import {
  buildSessionTree,
  filterSessionTree,
  fromApiSessionTree,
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
