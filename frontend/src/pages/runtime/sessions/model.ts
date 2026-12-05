import { getIntl } from '@umijs/max';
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

/** 后端查询时投影的会话标题；空白标题回退到现有 UUID 展示。 */
export function sessionTitle(session: RuntimeSession): string | undefined {
  const title = session.title?.trim();
  return title ? title : undefined;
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
        hostname:
          endpoint?.hostname ??
          getIntl().formatMessage({
            id: 'pages.runtime.sessions.model.unknownTerminal',
            defaultMessage: '未知终端',
          }),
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
            (session.title ?? '').toLowerCase().includes(q) ||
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
      getIntl().formatMessage({
        id: 'pages.runtime.sessions.model.unknownTerminal',
        defaultMessage: '未知终端',
      }),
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
      hostname:
        endpoint.hostname ||
        getIntl().formatMessage({
          id: 'pages.runtime.sessions.model.unknownTerminal',
          defaultMessage: '未知终端',
        }),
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

/** 侧栏分页键：同一 Agent 实例在不同终端/OS 用户下必须分开累计。 */
export function agentSessionKey(
  endpointId: string,
  osUserId: string,
  product: string,
  instanceId: string,
): string {
  return [endpointId, osUserId, product, instanceId].join('::');
}

function sessionActivity(session: RuntimeSession): number {
  const value = Date.parse(session.last_event_at ?? session.started_at);
  return Number.isFinite(value) ? value : 0;
}

/** 合并分页结果：按会话 id 去重，保留已有顺序，只追加新会话。 */
export function mergeSessionPages(
  existing: RuntimeSession[],
  incoming: RuntimeSession[],
): RuntimeSession[] {
  const seen = new Set(existing.map((session) => session.id));
  const appended: RuntimeSession[] = [];
  for (const session of incoming) {
    if (seen.has(session.id)) continue;
    seen.add(session.id);
    appended.push(session);
  }
  return appended.length ? [...existing, ...appended] : existing;
}

/**
 * `order=recent` 的游标是当前列表最后一个会话；按最近活动排序后取最旧的一条，
 * 避免列表展示排序与游标口径不一致导致跳过会话。
 */
export function sessionPageCursor(
  sessions: RuntimeSession[],
): string | undefined {
  if (!sessions.length) return undefined;
  const oldest = [...sessions].sort(
    (left, right) => sessionActivity(right) - sessionActivity(left),
  )[sessions.length - 1];
  return oldest?.id;
}

export type LoadedSessionMap = Record<string, RuntimeSession[]>;

/** 把按实例分页加载的会话合并回树；sessionCount 保留服务端总数。 */
export function mergeLoadedSessions(
  tree: SessionTree,
  loaded: LoadedSessionMap,
): SessionTree {
  if (!Object.keys(loaded).length) return tree;

  let changed = false;
  const terminals = tree.terminals.map((terminal) => {
    const users = terminal.users.map((user) => {
      const agents = user.agents.map((agent) => {
        const extra =
          loaded[
            agentSessionKey(
              terminal.endpointId,
              user.osUserId,
              agent.product,
              agent.instanceId,
            )
          ];
        if (!extra?.length) return agent;
        const sessions = mergeSessionPages(agent.sessions, extra);
        if (sessions === agent.sessions) return agent;
        changed = true;
        return { ...agent, sessions };
      });
      const userChanged = agents.some(
        (agent, index) => agent !== user.agents[index],
      );
      return userChanged ? { ...user, agents } : user;
    });
    const terminalChanged = users.some(
      (user, index) => user !== terminal.users[index],
    );
    return terminalChanged ? { ...terminal, users } : terminal;
  });

  return changed ? { ...tree, terminals } : tree;
}

/** 已加载会话数小于服务端总数且未确认耗尽时才显示“加载更多”。 */
export function canLoadMoreSessions(
  loadedCount: number,
  totalCount: number,
  exhausted = false,
): boolean {
  return !exhausted && loadedCount < totalCount;
}
