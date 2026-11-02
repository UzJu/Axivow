import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { createSessionTracker } from "./session.js";

// Axivow bridge for DeepSeek Harness. This plugin only projects Cordis events,
// forwards them to the local Axivow helper (or the CLI fallback), and applies
// the returned decision. It never talks to the Backend network directly.

const HERE = dirname(fileURLToPath(import.meta.url));
const PLUGIN_VERSION = "0.2.0";
const SCHEMA = "axivow.deepseek-harness.bridge/v2";
const DEFAULT_TIMEOUT_MS = 5000;
const DEFAULT_MAX_INFLIGHT = 16;
const FLUSH_MS = 250;
const BATCH_SIZE = 50;
const QUEUE_MAX_ITEMS = 500;
const QUEUE_MAX_BYTES = 32 * 1024 * 1024;
const MAX_ENVELOPE_BYTES = 512 * 1024;

const GATE_EVENTS = new Set(["agent/pre-step", "tools/pre-execute"]);
// Lifecycle events (agent/created, agent/disposed, agent/status,
// session/disposed) describe the live Agent run, not a persistent Session
// end. They are observed only, never blockable.
const OBSERVED_SESSION_EVENTS = new Set([
  "turn/start",
  "turn/end",
  "step/start",
  "step/end",
  "user/message",
  "assistant/message",
  "tool/call",
  "tool/result",
]);
const FLUSH_NOW_EVENTS = new Set(["turn/end", "tool/result"]);

function loadJSON(path) {
  try {
    return JSON.parse(readFileSync(path, "utf8"));
  } catch {
    return null;
  }
}

const bridge = loadJSON(join(HERE, "bridge.json")) ?? {};
const sessions = createSessionTracker();
const timeoutMs = Number(bridge.timeoutMs) > 0 ? Number(bridge.timeoutMs) : DEFAULT_TIMEOUT_MS;
const maxInflight = Number(bridge.maxObserveInflight) > 0 ? Number(bridge.maxObserveInflight) : DEFAULT_MAX_INFLIGHT;
const failClosed = bridge.failClosed === true;

let observeInflight = 0;
let droppedEvents = 0;
let queuedBytes = 0;
const observeQueue = [];
let flushTimer = null;
// Gate decisions keyed by call id (falling back to the execution token); the
// monotonic guard consumes them so a later waterfall listener cannot turn a
// denial back into an allow.
const guardDecisions = new Map();
// Calls whose gate decision carried a policy rule, keyed by call id, so
// tools/result can record how the call actually settled.
const ruleDecisions = new Map();

// The helper rewrites its URL after each restart, so its state is read per call.
// Only a loopback URL is accepted: endpoint events must never be proxied to a
// remote host by editing helper state.
function loadHelper() {
  const statePath = bridge.helperStatePath;
  if (!statePath) return null;
  const state = loadJSON(statePath);
  if (!state?.url || !state?.capability) return null;
  if (!isLoopbackURL(state.url)) return null;
  return state;
}

function isLoopbackURL(value) {
  try {
    const url = new URL(value);
    if (url.protocol !== "http:") return false;
    return url.hostname === "127.0.0.1" || url.hostname === "[::1]" || url.hostname === "localhost";
  } catch {
    return false;
  }
}

function str(value) {
  return typeof value === "string" ? value : "";
}

function nullSafe(value) {
  if (value === undefined) return undefined;
  try {
    return JSON.parse(
      JSON.stringify(value, (_key, item) => {
        if (typeof item === "function" || typeof item === "symbol" || typeof item === "bigint") {
          return undefined;
        }
        return item;
      }),
    );
  } catch {
    return undefined;
  }
}

// bridgeContext attaches installation values and the per-emission runtime
// identity. The session/run fields come from the tracker, never from guessing
// an Agent id to be a Session id.
function bridgeContext(projected) {
  return sessions.annotate({
    ...(projected ?? {}),
    profile: str(bridge.profile),
    harness_home: str(bridge.harnessHome),
  });
}

// agentFrom tolerates both documented Agent event shapes: a raw Agent object
// or an envelope that carries it as `agent`.
function agentFrom(payload) {
  return payload?.agent ?? payload;
}

function execEvent(exec) {
  return {
    call_id: str(exec?.callId),
    name: str(exec?.name),
    arguments: nullSafe(exec?.arguments),
    root_call_id: str(exec?.rootCallId),
  };
}

function projectStep(payload) {
  const messages = Array.isArray(payload?.messages)
    ? payload.messages.map((message) => ({
        id: str(message?.id),
        content: nullSafe(message?.content),
        source: nullSafe(message?.source),
      }))
    : [];
  return { messages, turn: payload?.turn, step: payload?.step };
}

// projectDurable flattens the durable event data so the Agent can map each
// native event without re-implementing the Session envelope. The assistant
// stream is dropped: it is not security evidence and can be several MB.
function projectDurable(event) {
  const data = nullSafe(event?.data) ?? {};
  if (event?.type === "assistant/message") {
    delete data.stream;
  }
  return {
    seq: event?.seq,
    time: event?.time,
    ...data,
  };
}

// boundedEnvelope serializes one envelope. When it would exceed the cap it
// keeps only identities and sets payload_truncated; gate callers must treat
// that as "no decision", never as an allow.
// withNativeEvidence keeps the upstream source time/sequence where the event
// actually carries them (durable session events). Gate events have no source
// time and must stay without one so the Agent records an honest gap.
function withNativeEvidence(ctx, event) {
  const next = { ...(ctx ?? {}) };
  if (next.native_time === undefined) {
    const time = event?.time;
    if (typeof time === "number" && Number.isFinite(time) && time > 0) {
      next.native_time = time;
    }
  }
  if (next.native_seq === undefined) {
    const seq = event?.seq;
    if (typeof seq === "number") next.native_seq = seq;
  }
  return next;
}

function boundedEnvelope(eventName, event, ctx, eventID) {
  const fullCtx = withNativeEvidence(ctx, event);
  const base = {
    schema: SCHEMA,
    event_id: eventID ?? randomUUID(),
    event_name: eventName,
    harness_version: str(bridge.harnessVersion),
    plugin_version: PLUGIN_VERSION,
    profile: str(bridge.profile),
    received_at_ms: Date.now(),
  };
  const text = JSON.stringify({ ...base, event: event ?? {}, ctx: fullCtx });
  if (Buffer.byteLength(text) <= MAX_ENVELOPE_BYTES) {
    return { text, truncated: false };
  }
  return {
    text: JSON.stringify({
      ...base,
      event: {
        seq: event?.seq,
        call_id: event?.call_id,
        callId: event?.callId,
        session_id: event?.session_id,
        name: event?.name,
        // 工具身份与成败在 message 内：截断也必须保留，否则大输出会把
        // 失败工具闭合成别的调用或显示成成功。
        message: event?.message
          ? {
              toolCallId: str(event.message.toolCallId),
              isError: event.message.isError === true,
            }
          : undefined,
        payload_truncated: true,
      },
      ctx: fullCtx,
    }),
    truncated: true,
  };
}

async function postHelper(pathName, payload, timeout) {
  const helper = loadHelper();
  if (!helper) return { ok: false };
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeout);
  try {
    const resp = await fetch(helper.url + pathName, {
      method: "POST",
      headers: {
        "content-type": "application/json",
        "x-axivow-capability": helper.capability,
        "x-axivow-agent-product": "deepseek-harness",
      },
      body: payload,
      signal: controller.signal,
    });
    if (!resp.ok) return { ok: false };
    return { ok: true, text: await resp.text() };
  } catch {
    return { ok: false };
  } finally {
    clearTimeout(timer);
  }
}

function runCli(eventName, payload) {
  if (!bridge.agentBinary || !bridge.axivowConfigPath) return Promise.resolve(null);
  return new Promise((resolve) => {
    const args = [
      "hook",
      "--config",
      bridge.axivowConfigPath,
      "--agent",
      "deepseek-harness",
      "--event",
      eventName,
      "--no-helper",
    ];
    const child = spawn(bridge.agentBinary, args, {
      stdio: ["pipe", "pipe", "ignore"],
      timeout: timeoutMs,
    });
    let out = "";
    let settled = false;
    const done = (value) => {
      if (settled) return;
      settled = true;
      resolve(value);
    };
    child.stdout.setEncoding("utf8");
    child.stdout.on("data", (chunk) => {
      out += chunk;
    });
    child.on("error", () => done(null));
    child.on("close", (code) => done(code === 0 ? out : null));
    child.stdin.on("error", () => {});
    child.stdin.end(payload);
  });
}

// parseDecision returns null when the caller produced no decision at all.
// Empty output is "no decision" (for example the Agent gate skipped a stale
// entry), never an allow: fail_closed must still be able to deny.
function parseDecision(text) {
  const trimmed = (text ?? "").trim();
  if (!trimmed) return null;
  try {
    const value = JSON.parse(trimmed);
    if (!value || typeof value !== "object") return null;
    if (value.action !== "allow" && value.action !== "deny") return null;
    return {
      action: value.action,
      reason: str(value.reason),
      rule_id: str(value.rule_id),
      would_action: str(value.would_action),
    };
  } catch {
    return null;
  }
}

async function evaluate(eventName, event, ctx) {
  // One identity per evaluation: the helper attempt and the CLI fallback send
  // the same envelope, so a retry cannot create a second business event.
  const { text, truncated } = boundedEnvelope(eventName, event, ctx, randomUUID());
  if (truncated) {
    reportGap("payload_truncated", eventName);
    return null;
  }
  const helper = await postHelper("/v1/hook/deepseek-harness", text, timeoutMs);
  if (helper.ok) {
    const decision = parseDecision(helper.text);
    if (decision) return decision;
  }
  const cli = await runCli(eventName, text);
  if (cli !== null) {
    const decision = parseDecision(cli);
    if (decision) return decision;
  }
  return null;
}

// gate returns { deny, reason, decision }. A missing decision follows the
// documented fail-open default and records a coverage gap; fail_closed applies
// only to the two verified synchronous control points and is itself recorded.
async function gate(eventName, event, ctx) {
  const decision = await evaluate(eventName, event, ctx);
  if (decision) return { deny: decision.action === "deny", reason: decision.reason, decision };
  if (failClosed && GATE_EVENTS.has(eventName)) {
    reportGap("fail_closed_denied", eventName);
    return { deny: true, reason: "Axivow 无法取得决策（fail_closed）", decision: null };
  }
  reportGap("helper_and_cli_unavailable", eventName);
  return { deny: false, reason: "", decision: null };
}

function reportGap(reason, eventName) {
  // A delivery gap is endpoint-level evidence: it carries the runtime identity
  // and source sequence, but no session it cannot prove.
  observe(
    "AxivowCoverageGap",
    { reason, native_event: eventName },
    bridgeContext(sessions.gapContext()),
    false,
  );
}

function observe(eventName, event, ctx, flushNow) {
  // The envelope (including event_id) is serialized once, before the queue.
  // Helper, fallback CLI and batch retries reuse this exact text.
  const { text } = boundedEnvelope(eventName, event, ctx, randomUUID());
  const size = Buffer.byteLength(text);
  if (observeQueue.length >= QUEUE_MAX_ITEMS || queuedBytes + size > QUEUE_MAX_BYTES) {
    const dropped = observeQueue.shift();
    if (dropped) {
      queuedBytes -= dropped.size;
      droppedEvents += 1;
    }
  }
  if (size > QUEUE_MAX_BYTES) {
    droppedEvents += 1;
    return;
  }
  observeQueue.push({ eventName, text, size });
  queuedBytes += size;
  if (flushNow) {
    void flushObserve();
    return;
  }
  if (!flushTimer) flushTimer = setTimeout(() => void flushObserve(), FLUSH_MS);
}

async function flushObserve() {
  if (flushTimer) {
    clearTimeout(flushTimer);
    flushTimer = null;
  }
  if (!observeQueue.length) return;
  const batch = observeQueue.splice(0, BATCH_SIZE);
  for (const item of batch) {
    queuedBytes -= item.size;
  }
  if (observeQueue.length) {
    flushTimer = setTimeout(() => void flushObserve(), 0);
  }
  const events = batch.map((item) => JSON.parse(item.text));
  const result = await postHelper(
    "/v1/events/deepseek-harness",
    JSON.stringify({ schema: SCHEMA, events }),
    timeoutMs,
  );
  if (result.ok) {
    // The helper reports per-index rejections; they are dropped observations,
    // not silent successes.
    try {
      const outcome = JSON.parse(result.text);
      if (Array.isArray(outcome?.rejected) && outcome.rejected.length > 0) {
        droppedEvents += outcome.rejected.length;
      }
    } catch {
      // A missing body does not change the accepted count.
    }
    await flushDroppedGap();
    return;
  }
  for (const item of batch) {
    if (observeInflight >= maxInflight) {
      droppedEvents += 1;
      continue;
    }
    observeInflight += 1;
    runCli(item.eventName, item.text)
      .then((out) => {
        if (out === null) droppedEvents += 1;
      })
      .finally(() => {
        observeInflight -= 1;
      });
  }
}

async function flushDroppedGap() {
  if (droppedEvents === 0) return;
  const count = droppedEvents;
  droppedEvents = 0;
  const event = { reason: "observe_queue_overflow", dropped: count };
  const { text } = boundedEnvelope(
    "AxivowCoverageGap",
    event,
    bridgeContext(sessions.gapContext()),
    randomUUID(),
  );
  const result = await postHelper(
    "/v1/events/deepseek-harness",
    JSON.stringify({ schema: SCHEMA, events: [JSON.parse(text)] }),
    timeoutMs,
  );
  if (!result.ok) {
    await runCli("AxivowCoverageGap", text);
  }
}

// remember bounds a per-call map. Expired entries are pruned on every insert;
// when capacity is still exhausted the caller must not silently lose a denial.
const DECISION_TTL_MS = 60_000;
const DECISION_MAX = 2048;

function remember(map, key, value) {
  if (!key) return false;
  const now = Date.now();
  if (map.size >= 256) {
    for (const [entryKey, entry] of map) {
      if (now - entry.at > DECISION_TTL_MS) map.delete(entryKey);
    }
  }
  if (map.size >= DECISION_MAX) return false;
  map.set(key, { ...value, at: now });
  return true;
}

function recall(map, key) {
  if (!key) return undefined;
  const entry = map.get(key);
  if (!entry) return undefined;
  map.delete(key);
  return entry;
}

// decisionKeys covers both identities the pipeline exposes. Storing under both
// means the guard finds the denial whether its execution object carries the
// call id, the token, or both.
// decisionKey scopes a rule decision to the run that produced it. Without the
// run prefix, a resumed run reusing call-1 would consume the old decision.
function decisionKey(ctx, callId) {
  if (!callId) return "";
  return `${str(ctx?.run_id)}\x00${callId}`;
}

function decisionKeys(exec) {
  const keys = [];
  const callId = str(exec?.callId);
  if (callId) keys.push(callId);
  if (typeof exec?.token === "symbol") keys.push(exec.token);
  return keys;
}

function rememberForExec(map, exec, value) {
  let stored = false;
  for (const key of decisionKeys(exec)) {
    stored = remember(map, key, value) || stored;
  }
  return stored;
}

function recallForExec(map, exec) {
  let found;
  // Consume every stored key for this execution; leaving the second identity
  // behind would make a later guard call deny the same call again.
  for (const key of decisionKeys(exec)) {
    const entry = recall(map, key);
    if (entry && !found) found = entry;
  }
  return found;
}

function warn(context, message) {
  try {
    context?.logger?.("axivow-security")?.warn?.(message);
  } catch {
    // Logging must never change a decision.
  }
}

export const name = "axivow-security";
export const inject = ["tools"];

// buildBridgeEnvelope serializes one bridge envelope. It is exported so the
// bundle contract tests can prove that a retry reuses the same envelope text
// (and therefore the same event_id) instead of re-encoding a new identity.
export function buildBridgeEnvelope(eventName, event, ctx, eventID) {
  return boundedEnvelope(eventName, event, ctx, eventID);
}

export function apply(ctx) {
  ctx.on("agent/pre-step", async (payload, next) => {
    try {
      const event = projectStep(payload);
      const decision = await gate(
        "agent/pre-step",
        event,
        bridgeContext(sessions.agentContext(payload?.agent)),
      );
      if (decision.deny) {
        // agent/pre-step has no reason channel: returning reject is the only
        // way to stop the step before it reaches the model.
        return { kind: "reject" };
      }
    } catch (error) {
      warn(ctx, "Axivow pre-step bridge failed: " + String(error));
      reportGap("pre_step_listener_failed", "agent/pre-step");
      if (failClosed) return { kind: "reject" };
    }
    return next();
  });

  ctx.on("tools/pre-execute", async (exec, next) => {
    try {
      const event = execEvent(exec);
      const ctx = bridgeContext(sessions.agentContext(exec?.agent));
      const decision = await gate("tools/pre-execute", event, ctx);
      if (decision.decision?.rule_id) {
        // Decisions are scoped by run + call id: a bare call id would let a
        // resumed run consume the previous run's rule decision.
        remember(ruleDecisions, decisionKey(ctx, event.call_id), decision.decision);
      }
      if (decision.deny) {
        const reason = decision.reason || "被 Axivow 策略拒绝";
        // Recorded for the monotonic guard below; delegate so other listeners
        // can run and still not turn the denial back into an allow. When the
        // denial cannot be stored (full map or no call identity), deny this
        // call directly: an unstored policy denial must never become an allow.
        if (!rememberForExec(guardDecisions, exec, { reason })) {
          reportGap("gate_decision_unstored", "tools/pre-execute");
          return { kind: "deny", reason };
        }
      }
    } catch (error) {
      warn(ctx, "Axivow tool gate bridge failed: " + String(error));
      reportGap("tool_gate_listener_failed", "tools/pre-execute");
      if (failClosed) {
        const reason = "Axivow 无法取得决策（fail_closed）";
        if (!rememberForExec(guardDecisions, exec, { reason })) {
          reportGap("gate_decision_unstored", "tools/pre-execute");
          return { kind: "deny", reason };
        }
      }
    }
    return next();
  });

  ctx.effect(() => ctx.tools.guard((exec) => {
    const decision = recallForExec(guardDecisions, exec);
    return decision ? decision.reason : undefined;
  }));

  // 正常卸载/HMR 时尽力把仍在队列里的尾部事件发出去。强杀不在此承诺内；
  // 单次 flush 受现有 helper/CLI 超时预算约束，不做无限重试。
  ctx.effect(() => () => {
    if (flushTimer) {
      clearTimeout(flushTimer);
      flushTimer = null;
    }
    void flushObserve();
  });

  // tools/result is not observed as its own event: the durable tool/result
  // session event already carries the outcome. It only correlates a policy-hit
  // call with what actually settled.
  ctx.on("tools/result", (exec, result) => {
    try {
      const callId = str(exec?.callId);
      const context = bridgeContext(sessions.agentContext(exec?.agent));
      const decision = recall(ruleDecisions, decisionKey(context, callId));
      if (!decision) return;
      observe(
        "AxivowToolOutcome",
        {
          call_id: callId,
          name: str(exec?.name),
          tool_status: result?.isError === true ? "error" : "ok",
          action: decision.action,
          would_action: decision.would_action,
          rule_id: decision.rule_id,
        },
        context,
        true,
      );
    } catch (error) {
      warn(ctx, "Axivow result bridge failed: " + String(error));
    }
  });

  ctx.on("session/created", (session) => {
    try {
      observe(
        "session/created",
        { session_id: str(session?.id), cwd: str(session?.header?.cwd) },
        bridgeContext(sessions.sessionCreated(session)),
        true,
      );
    } catch (error) {
      warn(ctx, "Axivow session bridge failed: " + String(error));
    }
  });

  // session/disposed means the Session left this process store. It is a
  // release fact for the mounted run, not a deletion of the persistent record.
  ctx.on("session/disposed", (session) => {
    try {
      observe(
        "session/disposed",
        { session_id: str(session?.id), cwd: str(session?.header?.cwd) },
        bridgeContext(sessions.sessionDisposed(session)),
        true,
      );
    } catch (error) {
      warn(ctx, "Axivow session dispose bridge failed: " + String(error));
    }
  });

  ctx.on("agent/created", (payload) => {
    try {
      const agent = agentFrom(payload);
      observe(
        "agent/created",
        { session_id: str(agent?.session?.id), source: str(payload?.source) },
        bridgeContext(sessions.agentCreated(agent)),
        true,
      );
    } catch (error) {
      warn(ctx, "Axivow agent create bridge failed: " + String(error));
    }
  });

  ctx.on("agent/disposed", (payload) => {
    try {
      const agent = agentFrom(payload);
      observe(
        "agent/disposed",
        { session_id: str(agent?.session?.id) },
        bridgeContext(sessions.agentDisposed(agent)),
        true,
      );
    } catch (error) {
      warn(ctx, "Axivow agent dispose bridge failed: " + String(error));
    }
  });

  // agent/status reports the current driver (idle/running). It never closes a
  // run and therefore never ends the Session.
  ctx.on("agent/status", (payload) => {
    try {
      const agent = agentFrom(payload);
      observe(
        "agent/status",
        { status: str(payload?.status), session_id: str(agent?.session?.id) },
        bridgeContext(sessions.agentContext(agent)),
        false,
      );
    } catch (error) {
      warn(ctx, "Axivow agent status bridge failed: " + String(error));
    }
  });

  ctx.on("session/event", (session, event) => {
    try {
      const type = str(event?.type);
      if (!OBSERVED_SESSION_EVENTS.has(type)) return;
      observe(
        type,
        projectDurable(event),
        bridgeContext(sessions.sessionContext(session)),
        FLUSH_NOW_EVENTS.has(type),
      );
    } catch (error) {
      warn(ctx, "Axivow session event bridge failed: " + String(error));
    }
  });
}
