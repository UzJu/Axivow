import { definePluginEntry } from "openclaw/plugin-sdk/plugin-entry";
import { spawn } from "node:child_process";
import { readFileSync, renameSync, writeFileSync } from "node:fs";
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
  // 旧版兼容（2026.4.x 没有 before_agent_run）。这些事件只做观察，
  // 不参与同步门禁；未知事件名由各版本自行忽略或抛错，注册循环逐项隔离。
  "before_agent_start",
  "before_prompt_build",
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

// bridge.json 的 gatewayVersion 是安装时快照。网关（或 systemd 服务）自身的
// 版本以 OPENCLAW_SERVICE_VERSION 最准确；读不到时再从运行入口向上找
// openclaw 的 package.json。这样升级/回退后即使没有重装也能上报真实版本。
function detectGatewayVersion() {
  const fromEnv = typeof process.env.OPENCLAW_SERVICE_VERSION === "string"
    ? process.env.OPENCLAW_SERVICE_VERSION.trim()
    : "";
  if (fromEnv) return fromEnv;
  try {
    let dir = process.argv[1] ? dirname(process.argv[1]) : "";
    for (let depth = 0; depth < 4 && dir && dir !== dirname(dir); depth += 1, dir = dirname(dir)) {
      try {
        const pkg = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
        if (pkg && pkg.name === "openclaw" && typeof pkg.version === "string") return pkg.version;
      } catch {
        // 继续向上找。
      }
    }
  } catch {
    // 读不到就回退到安装时快照。
  }
  return "";
}

const HOST_VERSION = detectGatewayVersion();

// 把实际版本写回 bridge.json，供 Go hook 进程与诊断共用；插件以用户身份
// 运行，文件本就归该用户所有，系统服务无法写家目录时也不受影响。
function syncBridgeVersion() {
  if (!HOST_VERSION || !bridge || bridge.gatewayVersion === HOST_VERSION) return;
  try {
    const path = join(HERE, "bridge.json");
    const next = { ...bridge, gatewayVersion: HOST_VERSION };
    const tmp = `${path}.tmp`;
    writeFileSync(tmp, `${JSON.stringify(next, null, 2)}\n`, { mode: 0o600 });
    renameSync(tmp, path);
    bridge.gatewayVersion = HOST_VERSION;
  } catch {
    // 只读环境保持旧快照；事件信封仍使用实时版本。
  }
}
syncBridgeVersion();

function eventGatewayVersion() {
  return HOST_VERSION || bridge?.gatewayVersion || "";
}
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
    gateway_version: eventGatewayVersion(),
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
  // 与注册给宿主的 hook timeout 使用同一预算：handler 内 await flushObserve
  // 不能超过宿主等待时间，否则宿主先行放弃、flush 仍在后台占着一次 POST。
  const result = await postHelper(
    "/v1/events/openclaw",
    payload,
    bridge?.timeoutMs ?? DEFAULT_TIMEOUT_MS,
  );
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
    const handler = async (eventName, event, rawCtx) => {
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
    };
    const failed = [];
    for (const eventName of HOOKS) {
      // 不同 OpenClaw 版本认识的事件名不同：一个事件注册失败不能中断
      // 其余事件的注册（例如新版可能对未知类型化 hook 直接抛错）。
      try {
        api.on(
          eventName,
          (event, rawCtx) => handler(eventName, event, rawCtx),
          { priority: 50, timeoutMs: bridge?.timeoutMs ?? DEFAULT_TIMEOUT_MS },
        );
      } catch {
        failed.push(eventName);
      }
    }
    if (failed.length) {
      // 记录在 Gateway 日志里；能力与采集缺口由 Agent 侧按实际收到的事件判断。
      console.warn(
        `[axivow-security] 当前 OpenClaw 版本未注册 hook：${failed.join(", ")}`,
      );
    }
  },
});
