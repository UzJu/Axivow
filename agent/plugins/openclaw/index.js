import { definePluginEntry } from "openclaw/plugin-sdk/plugin-entry";
import { spawn } from "node:child_process";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const PLUGIN_VERSION = "0.1.0";
const DEFAULT_TIMEOUT_MS = 5000;
const DEFAULT_MAX_OBSERVE_INFLIGHT = 16;
const OBSERVE_FLUSH_MS = 250;
const OBSERVE_BATCH_SIZE = 50;
const OBSERVE_QUEUE_MAX = 500;

const HOOKS = [
  "session_start",
  "session_end",
  "before_agent_run",
  "llm_input",
  "llm_output",
  "before_tool_call",
  "after_tool_call",
  "agent_end",
  "message_received",
  "message_sent",
  "before_compaction",
  "after_compaction",
  "subagent_spawned",
  "subagent_ended",
];

const GATE_HOOKS = new Set(["before_tool_call", "before_agent_run"]);
const FLUSH_NOW_HOOKS = new Set(["after_tool_call", "llm_output", "agent_end", "session_end"]);

function loadBridge() {
  try {
    return JSON.parse(readFileSync(join(HERE, "bridge.json"), "utf8"));
  } catch {
    return null;
  }
}

const bridge = loadBridge();
const workspaceBySession = new Map();
const MAX_WORKSPACE_CACHE = 500;
// Some gateway events (message_received in 2026.12.3) omit sessionId and only
// carry the stable sessionKey. Cache sessionKey -> sessionId from events that
// do carry it so inbound messages join the native session instead of creating
// a synthetic one.
const sessionIdBySessionKey = new Map();
const MAX_SESSION_CACHE = 500;
let observeInflight = 0;
const observeQueue = [];
let flushTimer = null;

// The helper rewrites its URL after each restart, so read its state per call.
function loadHelper() {
  const statePath = bridge?.helperStatePath;
  if (!statePath) {
    return null;
  }
  try {
    const state = JSON.parse(readFileSync(statePath, "utf8"));
    return state?.url && state?.capability ? state : null;
  } catch {
    return null;
  }
}

function sessionKeys(ctx) {
  return [ctx?.sessionKey, ctx?.sessionId, ctx?.runId].filter(Boolean);
}

// correlateSession fills a missing ctx.sessionId from the sessionKey observed
// on earlier events. The Go adapter uses sessionId for the native session
// identity; without this, message_received would land in a synthetic session.
function correlateSession(event, ctx) {
  const sessionKey = ctx?.sessionKey;
  const sessionId = event?.sessionId ?? ctx?.sessionId;
  if (sessionKey && sessionId) {
    sessionIdBySessionKey.delete(sessionKey);
    sessionIdBySessionKey.set(sessionKey, sessionId);
    while (sessionIdBySessionKey.size > MAX_SESSION_CACHE) {
      sessionIdBySessionKey.delete(sessionIdBySessionKey.keys().next().value);
    }
  }
  if (sessionId || !sessionKey) {
    return ctx;
  }
  const known = sessionIdBySessionKey.get(sessionKey);
  return known ? { ...ctx, sessionId: known } : ctx;
}

// before_tool_call 的 ctx 不携带 workspaceDir；从同一会话的
// before_agent_run / llm_input 缓存补上，规则才能判断工作区边界。
function rememberWorkspace(ctx) {
  if (!ctx?.workspaceDir) return;
  for (const key of sessionKeys(ctx)) {
    workspaceBySession.delete(key);
    workspaceBySession.set(key, ctx.workspaceDir);
  }
  while (workspaceBySession.size > MAX_WORKSPACE_CACHE) {
    workspaceBySession.delete(workspaceBySession.keys().next().value);
  }
}

function effectiveCtx(ctx) {
  if (ctx?.workspaceDir) return ctx;
  for (const key of sessionKeys(ctx)) {
    const workspaceDir = workspaceBySession.get(key);
    if (workspaceDir) return { ...ctx, workspaceDir };
  }
  return ctx;
}

function envelope(eventName, event, ctx) {
  return JSON.stringify({
    schema: "axivow.openclaw.bridge/v1",
    event_name: eventName,
    gateway_version: bridge?.gatewayVersion ?? "",
    plugin_version: PLUGIN_VERSION,
    received_at_ms: Date.now(),
    event,
    ctx,
  });
}

// budgetHeaderMS 从客户端 Hook 超时推导探针预算，必须严格小于客户端超时。
function budgetHeaderMS(clientTimeoutMs) {
  const t = Number(clientTimeoutMs);
  if (!Number.isFinite(t) || t <= 0) return 0;
  const reserve = Math.max(50, Math.min(200, Math.floor(t / 10)));
  let ms = Math.floor(t) - reserve;
  if (ms < 170) ms = 170;
  if (ms >= t) ms = Math.floor(t) - 1;
  if (ms < 1) return 0;
  return Math.min(15000, ms);
}

async function postHelper(pathName, payload, timeoutMs) {
  const helper = loadHelper();
  if (!helper) {
    return { ok: false };
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const headers = {
      "content-type": "application/json",
      "x-axivow-capability": helper.capability,
      "x-axivow-agent-product": "openclaw",
    };
    const budgetMS = budgetHeaderMS(timeoutMs);
    if (budgetMS > 0) headers["x-axivow-budget-ms"] = String(budgetMS);
    const resp = await fetch(helper.url + pathName, {
      method: "POST",
      headers,
      body: payload,
      signal: controller.signal,
    });
    if (!resp.ok) {
      return { ok: false };
    }
    return { ok: true, text: await resp.text() };
  } catch {
    return { ok: false };
  } finally {
    clearTimeout(timer);
  }
}

async function decide(eventName, event, ctx) {
  const timeoutMs = bridge?.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  const result = await postHelper("/v1/hook/openclaw", envelope(eventName, event, ctx), timeoutMs);
  if (result.ok) {
    const text = result.text.trim();
    if (!text) {
      return undefined;
    }
    try {
      return JSON.parse(text);
    } catch {
      return undefined;
    }
  }
  return await runHook(eventName, event, ctx);
}

function runHook(eventName, event, ctx) {
  if (!bridge?.agentBinary || !bridge?.axivowConfigPath) {
    return Promise.resolve(undefined);
  }
  return new Promise((resolve) => {
    const args = [
      "hook",
      "--config",
      bridge.axivowConfigPath,
      "--agent",
      "openclaw",
      "--event",
      eventName,
      "--no-helper",
    ];
    const child = spawn(bridge.agentBinary, args, {
      stdio: ["pipe", "pipe", "ignore"],
      timeout: bridge.timeoutMs ?? DEFAULT_TIMEOUT_MS,
    });
    let out = "";
    let settled = false;
    const done = (value) => {
      if (!settled) {
        settled = true;
        resolve(value);
      }
    };
    child.stdout.setEncoding("utf8");
    child.stdout.on("data", (chunk) => {
      out += chunk;
    });
    child.on("error", () => done(undefined));
    child.on("close", (code) => {
      if (code !== 0) {
        done(undefined);
        return;
      }
      const text = out.trim();
      if (!text) {
        done(undefined);
        return;
      }
      try {
        done(JSON.parse(text));
      } catch {
        done(undefined);
      }
    });
    child.stdin.on("error", () => {});
    child.stdin.end(envelope(eventName, event, ctx));
  });
}

function observe(eventName, event, ctx) {
  if (observeQueue.length >= OBSERVE_QUEUE_MAX) {
    observeQueue.shift();
  }
  observeQueue.push({ eventName, event, ctx });
  if (!flushTimer) {
    flushTimer = setTimeout(flushObserve, OBSERVE_FLUSH_MS);
  }
}

async function flushObserve() {
  flushTimer = null;
  const batch = observeQueue.splice(0, OBSERVE_BATCH_SIZE);
  if (!batch.length) {
    return;
  }
  if (observeQueue.length && !flushTimer) {
    flushTimer = setTimeout(flushObserve, 0);
  }
  const payload = JSON.stringify({
    schema: "axivow.openclaw.bridge/v1",
    events: batch.map((item) => JSON.parse(envelope(item.eventName, item.event, item.ctx))),
  });
  const result = await postHelper("/v1/events/openclaw", payload, DEFAULT_TIMEOUT_MS);
  if (result.ok) {
    return;
  }
  const limit = bridge?.maxObserveInflight ?? DEFAULT_MAX_OBSERVE_INFLIGHT;
  for (const item of batch) {
    if (observeInflight >= limit) {
      break;
    }
    observeInflight += 1;
    runHook(item.eventName, item.event, item.ctx).finally(() => {
      observeInflight -= 1;
    });
  }
}

export default definePluginEntry({
  id: "axivow-security",
  name: "Axivow Security",
  description: "Axivow OpenClaw bridge plugin",
  register(api) {
    for (const eventName of HOOKS) {
      api.on(
        eventName,
        async (event, rawCtx) => {
          const ctx = correlateSession(event, rawCtx);
          rememberWorkspace(ctx);
          const hookCtx = effectiveCtx(ctx);
          if (GATE_HOOKS.has(eventName)) {
            return await decide(eventName, event, hookCtx);
          }
          observe(eventName, event, hookCtx);
          if (FLUSH_NOW_HOOKS.has(eventName)) {
            await flushObserve();
          }
          return undefined;
        },
        { priority: 50, timeoutMs: bridge?.timeoutMs ?? DEFAULT_TIMEOUT_MS },
      );
    }
  },
});
