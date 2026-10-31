import { definePluginEntry } from "openclaw/plugin-sdk/plugin-entry";
import { spawn } from "node:child_process";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const PLUGIN_VERSION = "0.1.0";
const DEFAULT_MAX_OBSERVE_INFLIGHT = 16;
const DEFAULT_TIMEOUT_MS = 5000;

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

function loadBridge() {
  try {
    return JSON.parse(readFileSync(join(HERE, "bridge.json"), "utf8"));
  } catch {
    return null;
  }
}

const bridge = loadBridge();
let observeInflight = 0;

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
  const limit = bridge?.maxObserveInflight ?? DEFAULT_MAX_OBSERVE_INFLIGHT;
  if (observeInflight >= limit) {
    return;
  }
  observeInflight += 1;
  runHook(eventName, event, ctx).finally(() => {
    observeInflight -= 1;
  });
}

export default definePluginEntry({
  id: "axivow-security",
  name: "Axivow Security",
  description: "Axivow OpenClaw bridge plugin",
  register(api) {
    for (const eventName of HOOKS) {
      api.on(
        eventName,
        async (event, ctx) => {
          if (GATE_HOOKS.has(eventName)) {
            return await runHook(eventName, event, ctx);
          }
          observe(eventName, event, ctx);
          return undefined;
        },
        { priority: 50, timeoutMs: bridge?.timeoutMs ?? DEFAULT_TIMEOUT_MS },
      );
    }
  },
});
