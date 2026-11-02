// Session/run identity for the Axivow DeepSeek Harness bridge.
//
// A Session is a persistent conversation; a Run is one live Agent from
// registration to release. The tracker keeps that distinction in memory:
// WeakMaps for the native Agent/Session objects, plus a bounded session-id
// index so `session/created` and the following `agent/created` can share the
// same run even when they arrive with different wrapper objects.
//
// The module never reads chat history and never fabricates a native start:
// events that arrive without a prior `agent/created` open a partial run marked
// `start_observed=false`.

import { randomUUID } from "node:crypto";

const PENDING_MAX = 256;
const LIVE_SESSION_MAX = 256;

function str(value) {
  return typeof value === "string" ? value : "";
}

function cwdOf(holder) {
  return str(holder?.header?.cwd);
}

export function createSessionTracker({
  newId = () => randomUUID(),
  now = () => Date.now(),
} = {}) {
  const runtimeId = newId();
  const byAgent = new WeakMap();
  const bySession = new WeakMap();
  // session id -> run context, bounded: shared between session/created and
  // agent/created when the native objects differ.
  const pending = new Map();
  // session id -> number of live agents; >1 is ambiguous attribution.
  const liveAgents = new Map();
  let sourceSeq = 0;

  function nextSeq() {
    sourceSeq += 1;
    return sourceSeq;
  }

  function newRunContext(sessionId, cwd, startObserved) {
    return {
      sessionId,
      runId: newId(),
      cwd,
      startObserved,
      incomplete: !startObserved,
      closed: false,
      // counted 表示该上下文对应一个已登记的 live Agent；释放时用它保证
      // 计数只减一次，session/disposed 先到时也不泄漏。
      counted: false,
      // A run created by session/created is a pending context: the next
      // agent/created adopts it, a second live Agent opens its own run.
      claimed: false,
      openedAt: now(),
    };
  }

  function rememberSession(sessionId, ctx) {
    pending.set(sessionId, ctx);
    if (pending.size > PENDING_MAX) {
      const oldest = pending.keys().next().value;
      if (oldest !== undefined && oldest !== sessionId) pending.delete(oldest);
    }
  }

  function contextForSessionId(sessionId, cwd) {
    if (!sessionId) return null;
    const existing = pending.get(sessionId);
    if (existing && !existing.closed) {
      if (!existing.cwd && cwd) existing.cwd = cwd;
      return existing;
    }
    const ctx = newRunContext(sessionId, cwd, false);
    rememberSession(sessionId, ctx);
    return ctx;
  }

  // agentRun adopts an unclaimed pending context (created by session/created),
  // otherwise opens a new run: each live Agent is its own run, even when it
  // shares a Session.
  function agentRun(sessionId, cwd) {
    if (!sessionId) return null;
    const existing = pending.get(sessionId);
    if (existing && !existing.closed && !existing.claimed) {
      if (!existing.cwd && cwd) existing.cwd = cwd;
      return existing;
    }
    const ctx = newRunContext(sessionId, cwd, false);
    rememberSession(sessionId, ctx);
    return ctx;
  }

  function sessionIdOf(session) {
    return str(session?.id);
  }

  function agentSessionId(agent) {
    return str(agent?.session?.id);
  }

  function countLive(sessionId, delta) {
    if (!sessionId) return 0;
    const current = liveAgents.get(sessionId) ?? 0;
    const next = Math.max(0, current + delta);
    if (next === 0) {
      liveAgents.delete(sessionId);
    } else {
      liveAgents.set(sessionId, next);
      if (liveAgents.size > LIVE_SESSION_MAX) {
        const oldest = liveAgents.keys().next().value;
        if (oldest !== undefined && oldest !== sessionId) liveAgents.delete(oldest);
      }
    }
    return next;
  }

  function project(ctx, agentId) {
    if (!ctx) {
      return { session_id: "", agent_id: str(agentId), cwd: "" };
    }
    return {
      session_id: ctx.sessionId,
      agent_id: str(agentId),
      cwd: ctx.cwd,
      run_id: ctx.runId,
      start_observed: ctx.startObserved,
      lifecycle_incomplete: ctx.incomplete,
      ambiguous_live_agents: (liveAgents.get(ctx.sessionId) ?? 0) > 1,
    };
  }

  // annotate adds the once-per-plugin runtime identity and a monotonic source
  // sequence. It is applied at emit time, not at context creation, so batched
  // retries keep their original envelope instead of re-sequencing.
  function annotate(ctx) {
    return { ...(ctx ?? {}), runtime_id: runtimeId, source_seq: nextSeq() };
  }

  return {
    runtimeId,
    annotate,

    sessionCreated(session) {
      const sessionId = sessionIdOf(session);
      if (!sessionId) return null;
      let ctx = bySession.get(session);
      if (!ctx || ctx.closed) {
        // session/created may arrive before the Agent is published; reuse the
        // pending run so agent/created does not open a second one.
        ctx = contextForSessionId(sessionId, cwdOf(session));
        bySession.set(session, ctx);
      }
      return project(ctx, "");
    },

    agentCreated(agent) {
      const sessionId = agentSessionId(agent);
      if (!sessionId) return null;
      const existing = byAgent.get(agent);
      if (existing && !existing.closed) return project(existing, agent?.id);
      let ctx = agentRun(sessionId, cwdOf(agent?.session));
      ctx.claimed = true;
      ctx.startObserved = true;
      ctx.incomplete = false;
      byAgent.set(agent, ctx);
      bySession.set(agent.session, ctx);
      rememberSession(sessionId, ctx);
      countLive(sessionId, 1);
      ctx.counted = true;
      return project(ctx, agent?.id);
    },

    // agentContext is used by interception points and outcome correlation.
    // Events that arrive without a registered Agent open a partial run.
    agentContext(agent) {
      const sessionId = agentSessionId(agent);
      let ctx = agent && byAgent.get(agent);
      if (!ctx || ctx.closed) {
        if (!sessionId) return project(null, agent?.id);
        ctx = contextForSessionId(sessionId, cwdOf(agent?.session));
        if (agent) byAgent.set(agent, ctx);
      }
      return project(ctx, agent?.id);
    },

    sessionContext(session) {
      const sessionId = sessionIdOf(session);
      let ctx = session && bySession.get(session);
      if (!ctx || ctx.closed) {
        if (!sessionId) return project(null, "");
        ctx = contextForSessionId(sessionId, cwdOf(session));
        if (session) bySession.set(session, ctx);
      }
      return project(ctx, "");
    },

    agentDisposed(agent) {
      const ctx = agent ? byAgent.get(agent) : undefined;
      if (ctx) {
        // 即使上下文已被 session/disposed 关闭，也必须沿用原 run：
        // 否则 agent/disposed 的结束事实会落到一个不存在的 run 上。
        const projected = project(ctx, agent?.id);
        if (ctx.counted) {
          countLive(ctx.sessionId, -1);
          ctx.counted = false;
        }
        ctx.closed = true;
        return projected;
      }
      const target = contextForSessionId(
        agentSessionId(agent),
        cwdOf(agent?.session),
      );
      const projected = project(target, agent?.id);
      if (target) target.closed = true;
      return projected;
    },

    sessionDisposed(session) {
      const sessionId = sessionIdOf(session);
      const ctx = session ? bySession.get(session) ?? pending.get(sessionId) : pending.get(sessionId);
      const projected = ctx ? project(ctx, "") : { session_id: sessionId, agent_id: "", cwd: "" };
      if (ctx) {
        // 该挂载上下文随 store 一起离开：live 计数在此归还，随后到达的
        // agent/disposed 仍沿用同一 run 且不会重复减计数。
        if (ctx.counted) {
          countLive(ctx.sessionId, -1);
          ctx.counted = false;
        }
        ctx.closed = true;
      }
      if (sessionId) pending.delete(sessionId);
      return projected;
    },

    // gapContext carries runtime identity for delivery gaps that have no
    // session yet.
    gapContext() {
      return { session_id: "", agent_id: "", cwd: "" };
    },
  };
}
