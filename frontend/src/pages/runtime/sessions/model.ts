import { productName } from '@/components/AIInventory/model';
import type {
  Capability,
  RuntimeEndpoint,
  RuntimeSession,
  SessionTreeResponse,
} from '@/services/axivow/runtime';

export type AgentNode = {
  key: string;
  product: string;
  instanceId: string;
  version?: string;
  surface?: string;
  sessions: RuntimeSession[];
  sessionCount: number;
  activeCount: number;
  riskCount: number;
  blockedCount: number;
  lastEventAt?: string;
};

export type UserNode = {
  osUserId: string;
  agents: AgentNode[];
  sessionCount: number;
  activeCount: number;
};

export type TerminalNode = {
  endpointId: string;
  hostname: string;
  status: string;
  users: UserNode[];
  sessionCount: number;
  activeCount: number;
  riskCount: number;
  blockedCount: number;
  coverageGapCount: number;
  lastEventAt?: string;
};

export type SessionTree = {
  terminals: TerminalNode[];
  totalSessions: number;
  activeSessions: number;
  riskCount: number;
  blockedCount: number;
};

function later(a?: string, b?: string) {
  if (!a) return b;
  if (!b) return a;
  return a > b ? a : b;
}

function capabilityFor(
  endpoint: RuntimeEndpoint | undefined,
  product: string,
): Capability | undefined {
  if (!endpoint?.capabilities?.length) return undefined;
  const exact = endpoint.capabilities.find(
    (cap) => cap.agent_product === product && cap.product_version,
  );
  return (
    exact ?? endpoint.capabilities.find((cap) => cap.agent_product === product)
  );
}

export function buildSessionTree(
  endpoints: RuntimeEndpoint[],
  sessions: RuntimeSession[],
): SessionTree {
  const endpointById = new Map(endpoints.map((ep) => [ep.id, ep]));
  const terminals = new Map<string, TerminalNode>();
  let activeSessions = 0;

  for (const session of sessions) {
    const endpoint = endpointById.get(session.endpoint_id);
    const terminalId = session.endpoint_id || 'unknown-endpoint';
    let terminal = terminals.get(terminalId);
    if (!terminal) {
      terminal = {
        endpointId: terminalId,
        hostname: endpoint?.hostname ?? '未知终端',
        status: endpoint?.status ?? 'unknown',
        users: [],
        sessionCount: 0,
        activeCount: 0,
        riskCount: 0,
        blockedCount: 0,
        coverageGapCount: 0,
      };
      terminals.set(terminalId, terminal);
    }

    const userId = session.os_user_id || 'unknown-user';
    let user = terminal.users.find((item) => item.osUserId === userId);
    if (!user) {
      user = { osUserId: userId, agents: [], sessionCount: 0, activeCount: 0 };
      terminal.users.push(user);
    }

    const agentKey = `${session.agent_product}::${session.agent_instance_id}`;
    let agent = user.agents.find((item) => item.key === agentKey);
    if (!agent) {
      const capability = capabilityFor(endpoint, session.agent_product);
      agent = {
        key: agentKey,
        product: session.agent_product,
        instanceId: session.agent_instance_id,
        version: capability?.product_version ?? session.product_version,
        surface: capability?.surface ?? session.surface,
        sessions: [],
        sessionCount: 0,
        activeCount: 0,
        riskCount: 0,
        blockedCount: 0,
      };
      user.agents.push(agent);
    }

    agent.sessions.push(session);
    agent.sessionCount += 1;
    agent.lastEventAt = later(
      agent.lastEventAt,
      session.last_event_at ?? session.started_at,
    );

    user.sessionCount += 1;
    terminal.sessionCount += 1;

    // active 与 resumed 都是“未观察到结束”，统计口径必须和 Backend 树一致。
    if (session.status === 'active' || session.status === 'resumed') {
      activeSessions += 1;
      agent.activeCount += 1;
      user.activeCount += 1;
      terminal.activeCount += 1;
    }
  }

  for (const terminal of terminals.values()) {
    terminal.users.sort((a, b) => b.sessionCount - a.sessionCount);
    for (const user of terminal.users) {
      user.agents.sort((a, b) => b.sessionCount - a.sessionCount);
      for (const agent of user.agents) {
        agent.sessions.sort((a, b) =>
          (b.last_event_at ?? b.started_at).localeCompare(
            a.last_event_at ?? a.started_at,
          ),
        );
      }
    }
  }

  const sorted = [...terminals.values()].sort(
    (a, b) =>
      b.sessionCount - a.sessionCount || a.hostname.localeCompare(b.hostname),
  );

  return {
    terminals: sorted,
    totalSessions: sessions.length,
    activeSessions,
    riskCount: 0,
    blockedCount: 0,
  };
}

export function filterSessionTree(
  tree: SessionTree,
  query: string,
): SessionTree {
  const q = query.trim().toLowerCase();
  if (!q) return tree;

  const terminals: TerminalNode[] = [];
  for (const terminal of tree.terminals) {
    const terminalMatch = terminal.hostname.toLowerCase().includes(q);
    const users: UserNode[] = [];
    for (const user of terminal.users) {
      const userMatch = user.osUserId.toLowerCase().includes(q);
      const agents: AgentNode[] = [];
      for (const agent of user.agents) {
        const agentMatch = `${agent.product} ${productName(agent.product)}`
          .toLowerCase()
          .includes(q);
        const sessions = agent.sessions.filter(
          (session) =>
            terminalMatch ||
            userMatch ||
            agentMatch ||
            session.id.toLowerCase().includes(q) ||
            (session.cwd ?? '').toLowerCase().includes(q),
        );
        if (terminalMatch || userMatch || agentMatch || sessions.length) {
          agents.push({
            ...agent,
            sessions: sessions.length ? sessions : agent.sessions,
            sessionCount: sessions.length
              ? sessions.length
              : agent.sessionCount,
          });
        }
      }
      if (terminalMatch || userMatch || agents.length) {
        users.push({ ...user, agents });
      }
    }
    if (terminalMatch || users.length) {
      terminals.push({ ...terminal, users });
    }
  }
  return {
    terminals,
    totalSessions: terminals.reduce((sum, t) => sum + t.sessionCount, 0),
    activeSessions: terminals.reduce((sum, t) => sum + t.activeCount, 0),
    riskCount: terminals.reduce((sum, t) => sum + t.riskCount, 0),
    blockedCount: terminals.reduce((sum, t) => sum + t.blockedCount, 0),
  };
}

/** Convert the server-side aggregated tree into the UI tree, enriching
 *  product version/surface from the endpoint capability snapshot. */
export function fromApiSessionTree(
  api: SessionTreeResponse,
  endpoints: RuntimeEndpoint[],
): SessionTree {
  const endpointById = new Map(
    endpoints.map((endpoint) => [endpoint.id, endpoint]),
  );
  const terminals = api.endpoints.map((terminal) => ({
    endpointId: terminal.endpoint_id,
    hostname:
      terminal.hostname ||
      endpointById.get(terminal.endpoint_id)?.hostname ||
      '未知终端',
    status:
      terminal.status ||
      endpointById.get(terminal.endpoint_id)?.status ||
      'unknown',
    sessionCount: terminal.session_count,
    activeCount: terminal.active_count,
    riskCount: terminal.risk_count ?? 0,
    blockedCount: terminal.blocked_count ?? 0,
    coverageGapCount: terminal.coverage_gap_count ?? 0,
    users: terminal.users.map((user) => ({
      osUserId: user.os_user_id || 'unknown-user',
      sessionCount: user.session_count,
      activeCount: user.active_count,
      agents: user.agents.map((agent) => {
        const capability = capabilityFor(
          endpointById.get(terminal.endpoint_id),
          agent.agent_product,
        );
        return {
          key: `${agent.agent_product}::${agent.agent_instance_id}`,
          product: agent.agent_product,
          instanceId: agent.agent_instance_id,
          version: capability?.product_version,
          surface: capability?.surface,
          sessions: agent.sessions ?? [],
          sessionCount: agent.session_count,
          activeCount: agent.active_count,
          riskCount: agent.risk_count ?? 0,
          blockedCount: agent.blocked_count ?? 0,
        };
      }),
    })),
  }));
  const seen = new Set(terminals.map((terminal) => terminal.endpointId));
  // A terminal with no observed sessions is still a terminal the operator
  // needs to see; include it rather than letting the session tree hide it.
  for (const endpoint of endpoints) {
    if (seen.has(endpoint.id)) continue;
    terminals.push({
      endpointId: endpoint.id,
      hostname: endpoint.hostname || '未知终端',
      status: endpoint.status || 'unknown',
      sessionCount: 0,
      activeCount: 0,
      riskCount: 0,
      blockedCount: 0,
      coverageGapCount: 0,
      users: [],
    });
  }
  return {
    terminals,
    totalSessions: api.total_sessions,
    activeSessions: api.active_sessions,
    riskCount: api.risk_count ?? 0,
    blockedCount: api.blocked_count ?? 0,
  };
}
