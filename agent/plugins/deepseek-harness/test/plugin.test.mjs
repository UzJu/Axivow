// Plugin contract tests. Run with: node --test agent/plugins/deepseek-harness/test
//
// The tests exercise the security-relevant behaviour without a Harness
// installation: the monotonic guard, fail_closed at the two synchronous control
// points, helper protocol use, and the single AxivowToolOutcome correlation.

import assert from "node:assert/strict";
import { createServer } from "node:http";
import { copyFile, mkdtemp, readFile, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { test } from "node:test";

const HERE = dirname(fileURLToPath(import.meta.url));
const PLUGIN_ENTRY = join(HERE, "..", "index.js");

function fakeContext() {
  const handlers = new Map();
  const guards = [];
  const ctx = {
    on(name, fn) {
      handlers.set(name, fn);
      return () => handlers.delete(name);
    },
    tools: {
      guard(fn) {
        guards.push(fn);
        return () => {};
      },
    },
    effect(fn) {
      return fn();
    },
    logger() {
      return { warn() {} };
    },
  };
  return { ctx, handlers, guards };
}

function fakeExec(callId, command) {
  return {
    token: Symbol(callId),
    callId,
    name: "bash",
    arguments: { command },
    agent: {
      id: "agent-1",
      session: { id: "session-1", header: { cwd: "/workspace" } },
    },
  };
}

const BUNDLE_FILES = ["index.js", "session.js", "inventory.js", "control.js"];

async function loadPlugin(bridge) {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-"));
  // Copy every module the entry imports: an installed bundle that misses
  // session.js fails at load time.
  for (const file of BUNDLE_FILES) {
    await copyFile(join(HERE, "..", file), join(dir, file));
  }
  await writeFile(join(dir, "bridge.json"), JSON.stringify(bridge));
  return import(pathToFileURL(join(dir, "index.js")).href);
}

async function startHelper(handle) {
  const requests = [];
  const server = createServer((req, res) => {
    let body = "";
    req.on("data", (chunk) => {
      body += chunk;
    });
    req.on("end", () => {
      const payload = body ? JSON.parse(body) : {};
      requests.push({ path: req.url, payload });
      res.setHeader("content-type", "application/json");
      if (req.url === "/v1/events/deepseek-harness") {
        res.end(JSON.stringify({ accepted: payload.events?.length ?? 0 }));
        return;
      }
      const answer = handle(payload);
      if (answer && typeof answer === "object" && "__raw" in answer) {
        res.end(answer.__raw);
        return;
      }
      res.end(JSON.stringify(answer));
    });
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address();
  return {
    url: `http://127.0.0.1:${port}`,
    requests,
    close: () => new Promise((resolve) => server.close(resolve)),
  };
}

async function helperState(dir, url) {
  const path = join(dir, "helper.json");
  await writeFile(path, JSON.stringify({ url, capability: "cap-test" }));
  return path;
}

test("fail_closed denies when neither helper nor CLI answers", async () => {
  const plugin = await loadPlugin({ failClosed: true, timeoutMs: 200 });
  const { ctx, handlers, guards } = fakeContext();
  plugin.apply(ctx);

  const exec = fakeExec("call-1", "rm -rf /");
  const pre = await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
  assert.deepEqual(pre, { kind: "allow" });
  const reason = guards[0](exec);
  assert.match(reason, /fail_closed/);

  const step = await handlers.get("agent/pre-step")(
    {
      agent: { id: "agent-1", session: { id: "session-1", header: {} } },
      messages: [{ id: "m1", content: [{ type: "text", text: "hi" }] }],
      turn: 1,
      step: 1,
    },
    async () => ({ kind: "enter", messages: [] }),
  );
  assert.deepEqual(step, { kind: "reject" });
});

test("default fail-open allows and keeps the guard clean", async () => {
  const plugin = await loadPlugin({ failClosed: false, timeoutMs: 200 });
  const { ctx, handlers, guards } = fakeContext();
  plugin.apply(ctx);

  const exec = fakeExec("call-2", "ls");
  await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
  assert.equal(guards[0](exec), undefined);
});

test("helper denial is enforced by the guard after other listeners run", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const helper = await startHelper((payload) => {
    if (payload.event_name === "tools/pre-execute") {
      return { action: "deny", reason: "blocked by policy", rule_id: "rule-1" };
    }
    return { action: "allow" };
  });
  try {
    const plugin = await loadPlugin({
      failClosed: false,
      timeoutMs: 1000,
      helperStatePath: await helperState(dir, helper.url),
    });
    const { ctx, handlers, guards } = fakeContext();
    plugin.apply(ctx);

    const exec = fakeExec("call-3", "curl");
    // A later listener returning allow must not undo the denial: the guard is
    // evaluated after the waterfall.
    const pre = await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
    assert.deepEqual(pre, { kind: "allow" });
    assert.equal(guards[0](exec), "blocked by policy");
    assert.equal(guards[0](exec), undefined);

    const hookCalls = helper.requests.filter((r) => r.path === "/v1/hook/deepseek-harness");
    assert.equal(hookCalls.length, 1);
    assert.equal(hookCalls[0].payload.event_name, "tools/pre-execute");
  } finally {
    await helper.close();
  }
});

test("an empty helper response is no decision, never an allow", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const helper = await startHelper(() => ({ __raw: "" }));
  try {
    const plugin = await loadPlugin({
      failClosed: true,
      timeoutMs: 500,
      helperStatePath: await helperState(dir, helper.url),
    });
    const { ctx, handlers, guards } = fakeContext();
    plugin.apply(ctx);

    const exec = fakeExec("call-empty", "rm -rf /");
    await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
    assertEqualsDecision(guards[0](exec));
    // Coverage gaps use the bounded flush timer (250 ms).
    await new Promise((resolve) => setTimeout(resolve, 450));

    const events = helper.requests
      .filter((r) => r.path === "/v1/events/deepseek-harness")
      .flatMap((r) => r.payload.events ?? []);
    const gaps = events.filter((e) => e.event_name === "AxivowCoverageGap");
    assert.ok(gaps.some((e) => e.event.reason === "fail_closed_denied"));
  } finally {
    await helper.close();
  }
});

test("an oversize gate payload is never evaluated as allow", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const helper = await startHelper(() => ({ action: "allow" }));
  try {
    const plugin = await loadPlugin({
      failClosed: true,
      timeoutMs: 500,
      helperStatePath: await helperState(dir, helper.url),
    });
    const { ctx, handlers, guards } = fakeContext();
    plugin.apply(ctx);

    const exec = fakeExec("call-big", "x".repeat(600 * 1024));
    await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
    assertEqualsDecision(guards[0](exec));
    const hooks = helper.requests.filter((r) => r.path === "/v1/hook/deepseek-harness");
    assert.equal(hooks.length, 0, "a truncated gate payload must not be evaluated");
  } finally {
    await helper.close();
  }
});

test("a non-loopback helper URL is ignored", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const statePath = join(dir, "helper.json");
  await writeFile(statePath, JSON.stringify({ url: "http://192.0.2.1:9", capability: "cap" }));
  const plugin = await loadPlugin({ failClosed: true, timeoutMs: 200, helperStatePath: statePath });
  const { ctx, handlers, guards } = fakeContext();
  plugin.apply(ctx);

  const exec = fakeExec("call-remote", "rm -rf /");
  await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
  assertEqualsDecision(guards[0](exec));
});

function assertEqualsDecision(reason) {
  assert.ok(
    typeof reason === "string" && reason.length > 0,
    "fail_closed must produce a denial reason",
  );
}

test("the guard finds a denial through callId when the execution token differs", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const helper = await startHelper(() => ({ action: "deny", reason: "blocked by policy" }));
  try {
    const plugin = await loadPlugin({
      failClosed: false,
      timeoutMs: 500,
      helperStatePath: await helperState(dir, helper.url),
    });
    const { ctx, handlers, guards } = fakeContext();
    plugin.apply(ctx);

    const exec = fakeExec("call-k", "rm -rf /");
    await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
    // The guard may receive a read-only execution with the same call id but no
    // token; both identities are stored, so the denial still applies.
    assert.equal(guards[0]({ callId: "call-k" }), "blocked by policy");
  } finally {
    await helper.close();
  }
});

test("a denial with no call identity is returned directly, not dropped", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const helper = await startHelper(() => ({ action: "deny", reason: "blocked by policy" }));
  try {
    const plugin = await loadPlugin({
      failClosed: false,
      timeoutMs: 500,
      helperStatePath: await helperState(dir, helper.url),
    });
    const { ctx, handlers, guards } = fakeContext();
    plugin.apply(ctx);

    const exec = {
      token: undefined,
      callId: "",
      name: "bash",
      arguments: {},
      agent: { id: "agent-1", session: { id: "session-1", header: {} } },
    };
    const decision = await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
    assert.equal(decision.kind, "deny");
    assert.equal(guards[0](exec), undefined);
  } finally {
    await helper.close();
  }
});

test("a retried envelope keeps the same event id and schema", async () => {
  const plugin = await loadPlugin({});
  const ctx = { session_id: "session-1", agent_id: "agent-1", cwd: "/w" };
  // 信封带 received_at_ms=Date.now()；两次调用之间跨毫秒会让整串比较随机失败。
  // 冻结时钟，验证的是「重投递复用同一信封」，不是「两次调用时间戳相同」。
  const realNow = Date.now;
  Date.now = () => 1794931120379;
  const first = plugin.buildBridgeEnvelope("tool/call", { callId: "call-1" }, ctx, "evt-1");
  const retry = plugin.buildBridgeEnvelope("tool/call", { callId: "call-1" }, ctx, "evt-1");
  Date.now = realNow;
  assert.equal(first.text, retry.text, "a retry must reuse the original envelope");
  const parsed = JSON.parse(first.text);
  assert.equal(parsed.schema, "axivow.deepseek-harness.bridge/v2");
  assert.equal(parsed.event_id, "evt-1");
});

test("session/created and agent/created share one run", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const helper = await startHelper(() => ({ action: "allow" }));
  try {
    const plugin = await loadPlugin({
      timeoutMs: 500,
      helperStatePath: await helperState(dir, helper.url),
    });
    const { ctx, handlers } = fakeContext();
    plugin.apply(ctx);

    const session = { id: "session-1", header: { cwd: "/workspace" } };
    handlers.get("session/created")(session);
    handlers.get("agent/created")({
      agent: { id: "agent-1", session },
      source: "startup",
    });
    handlers.get("agent/status")({ agent: { id: "agent-1", session }, status: "idle" });
    await new Promise((resolve) => setTimeout(resolve, 300));

    const events = helper.requests
      .filter((r) => r.path === "/v1/events/deepseek-harness")
      .flatMap((r) => r.payload.events ?? []);
    const created = events.find((e) => e.event_name === "session/created");
    const published = events.find((e) => e.event_name === "agent/created");
    const status = events.find((e) => e.event_name === "agent/status");
    assert.ok(created && published && status, "lifecycle events must reach the helper");
    assert.equal(created.schema, "axivow.deepseek-harness.bridge/v2");
    assert.ok(created.event_id && published.event_id && status.event_id);
    assert.equal(published.ctx.run_id, created.ctx.run_id, "publication must adopt the pending run");
    assert.equal(published.ctx.start_observed, true);
    assert.equal(created.ctx.start_observed, false);
    assert.equal(status.ctx.run_id, created.ctx.run_id, "idle must not replace the run");
    assert.equal(status.event.status, "idle");
    assert.ok(status.ctx.source_seq > published.ctx.source_seq);
  } finally {
    await helper.close();
  }
});

test("source time and sequence come from the native event", async () => {
  const plugin = await loadPlugin({});
  const { text } = plugin.buildBridgeEnvelope(
    "user/message",
    {
      id: "m1",
      seq: 12,
      time: 1761912345000,
      content: [{ type: "text", text: "hi" }],
    },
    { session_id: "s1", run_id: "r1", source_seq: 3 },
    "evt-time",
  );
  const parsed = JSON.parse(text);
  assert.equal(parsed.ctx.native_time, 1761912345000);
  assert.equal(parsed.ctx.native_seq, 12);
  assert.equal(parsed.ctx.source_seq, 3);
});

test("a truncated tool result keeps its native id and error flag", async () => {
  const plugin = await loadPlugin({});
  const { text, truncated } = plugin.buildBridgeEnvelope(
    "tool/result",
    {
      seq: 9,
      time: 1761912345000,
      message: {
        toolCallId: "call-big",
        isError: true,
        content: [{ type: "text", text: "x".repeat(600 * 1024) }],
      },
    },
    { session_id: "s1", run_id: "r1", source_seq: 4 },
    "evt-big",
  );
  assert.equal(truncated, true);
  const parsed = JSON.parse(text);
  assert.equal(parsed.event.payload_truncated, true);
  assert.equal(parsed.event.message.toolCallId, "call-big");
  assert.equal(parsed.event.message.isError, true);
  assert.equal(parsed.ctx.native_time, 1761912345000);
});

test("installed package contains every imported module", async () => {
  const pkg = JSON.parse(await readFile(join(HERE, "..", "package.json"), "utf8"));
  const source = await readFile(PLUGIN_ENTRY, "utf8");
  const imports = [...source.matchAll(/from\s+"(\.\/[^"]+)"/g)].map((m) => m[1].slice(2));
  assert.ok(imports.length > 0, "the entry must import the session module");
  for (const name of imports) {
    assert.ok(pkg.files.includes(name), `${name} missing from package.files`);
    await readFile(join(HERE, "..", name));
  }
  const embed = await readFile(join(HERE, "..", "embed.go"), "utf8");
  for (const name of imports) {
    assert.ok(embed.includes(name), `${name} missing from the Go embed list`);
  }
});

test("a policy-hit call emits exactly one AxivowToolOutcome", async () => {
  const dir = await mkdtemp(join(tmpdir(), "axivow-dsh-state-"));
  const helper = await startHelper((payload) => {
    if (payload.event_name === "tools/pre-execute") {
      return { action: "allow", rule_id: "rule-2", would_action: "deny" };
    }
    return { action: "allow" };
  });
  try {
    const plugin = await loadPlugin({
      failClosed: false,
      timeoutMs: 1000,
      helperStatePath: await helperState(dir, helper.url),
    });
    const { ctx, handlers } = fakeContext();
    plugin.apply(ctx);

    const exec = fakeExec("call-4", "echo");
    await handlers.get("tools/pre-execute")(exec, async () => ({ kind: "allow" }));
    handlers.get("tools/result")(exec, { isError: false, content: [] });
    await new Promise((resolve) => setTimeout(resolve, 100));

    const batches = helper.requests.filter((r) => r.path === "/v1/events/deepseek-harness");
    const events = batches.flatMap((b) => b.payload.events ?? []);
    const outcomes = events.filter((e) => e.event_name === "AxivowToolOutcome");
    assert.equal(outcomes.length, 1);
    assert.equal(outcomes[0].event.rule_id, "rule-2");
    assert.equal(outcomes[0].event.call_id, "call-4");
    const calls = events.filter((e) => e.event_name === "tool/call");
    assert.equal(calls.length, 0, "durable tool/call events come from session/event only");
  } finally {
    await helper.close();
  }
});
