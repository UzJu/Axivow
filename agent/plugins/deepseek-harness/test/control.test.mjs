import assert from "node:assert/strict";
import { test } from "node:test";

import { agentKey, createControlController } from "../control.js";

function command(overrides = {}) {
  return {
    command_id: "cmd-1",
    action: "kill_session",
    session_id: "session-1",
    run_id: "run-1",
    reason: "operator request",
    ...overrides,
  };
}

function fakeAgent({ cancel, idle } = {}) {
  const calls = [];
  return {
    calls,
    cancel: async (reason) => {
      calls.push(reason);
      if (cancel) return cancel(reason);
    },
    whenIdle: idle,
  };
}

function harness({ poll, liveAgents = new Map(), idleTimeoutMs = 50 } = {}) {
  const reports = [];
  const controller = createControlController({
    poll,
    report: (event, ctx) => reports.push({ event, ctx }),
    liveAgents,
    idleTimeoutMs,
  });
  return { controller, reports, liveAgents };
}

test("cancels only the live agent whose session and run match", async () => {
  const liveAgents = new Map();
  const agent = fakeAgent({ idle: async () => {} });
  liveAgents.set(agentKey("session-1", "run-1"), { agent });
  const { controller, reports } = harness({ liveAgents });

  const status = await controller.apply(command());
  assert.equal(status, "idle");
  assert.deepEqual(agent.calls, ["operator request"]);
  assert.equal(reports.length, 1);
  assert.equal(reports[0].event.command_id, "cmd-1");
  assert.equal(reports[0].event.status, "idle");
  assert.equal(reports[0].ctx.run_id, "run-1");
});

test("an old run command never cancels the resumed new run", async () => {
  const liveAgents = new Map();
  const oldAgent = fakeAgent({ idle: async () => {} });
  const newAgent = fakeAgent({ idle: async () => {} });
  liveAgents.set(agentKey("session-1", "run-new"), { agent: newAgent });

  const { controller, reports } = harness({ liveAgents });
  const status = await controller.apply(command({ run_id: "run-old" }));
  assert.equal(status, "not_found");
  assert.deepEqual(newAgent.calls, []);
  assert.deepEqual(oldAgent.calls, []);
  assert.equal(reports[0].event.status, "not_found");
});

test("reports timeout when the agent does not become idle", async () => {
  const liveAgents = new Map();
  liveAgents.set(agentKey("session-1", "run-1"), {
    agent: fakeAgent({ idle: () => new Promise(() => {}) }),
  });
  const { controller, reports } = harness({ liveAgents, idleTimeoutMs: 10 });
  const status = await controller.apply(command());
  assert.equal(status, "timeout");
  assert.equal(reports[0].event.status, "timeout");
});

test("an agent without cancel is reported unsupported, not cancelled", async () => {
  const liveAgents = new Map();
  const agent = { whenIdle: async () => {} };
  liveAgents.set(agentKey("session-1", "run-1"), { agent });
  const { controller, reports } = harness({ liveAgents });
  const status = await controller.apply(command());
  assert.equal(status, "unsupported");
  assert.equal(reports[0].event.status, "unsupported");
});

test("polling advances the cursor before applying so a command is not repeated", async () => {
  const liveAgents = new Map();
  const agent = fakeAgent({ idle: async () => {} });
  liveAgents.set(agentKey("session-1", "run-1"), { agent });
  const seen = [];
  const page = { commands: [command()], next: 7 };
  const { controller } = harness({
    liveAgents,
    poll: async (since) => {
      seen.push(since);
      return since >= 7 ? { commands: [], next: 7 } : page;
    },
  });

  await controller.pollOnce();
  await controller.pollOnce();
  assert.deepEqual(seen, [0, 7]);
  assert.equal(agent.calls.length, 1);
});

test("a failing poll leaves the cursor unchanged and does not throw", async () => {
  let calls = 0;
  const { controller } = harness({
    poll: async () => {
      calls += 1;
      throw new Error("helper offline");
    },
  });
  await controller.pollOnce();
  assert.equal(calls, 1);
  assert.equal(controller.since, 0);
});
