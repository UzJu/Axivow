// Session/run identity tests for the Axivow DeepSeek Harness bundle.
// Run with: node --test agent/plugins/deepseek-harness/test

import assert from "node:assert/strict";
import { test } from "node:test";
import { createSessionTracker } from "../session.js";

function sequentialIds() {
  let next = 0;
  return () => `id-${++next}`;
}

function session(id = "session-1", cwd = "/workspace") {
  return { id, header: { cwd } };
}

function agent(sessionObject, id = "agent-1") {
  return { id, session: sessionObject };
}

test("session creation and agent publication share a run", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const nativeSession = session();
  const created = tracker.sessionCreated(nativeSession);
  const published = tracker.agentCreated(agent(nativeSession));
  assert.ok(created.run_id);
  assert.equal(published.run_id, created.run_id);
  assert.equal(published.start_observed, true);
  assert.equal(published.lifecycle_incomplete, false);
});

test("session creation and agent publication share a run across wrapper objects", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const created = tracker.sessionCreated({ id: "session-1", header: { cwd: "/w" } });
  // The Agent wrapper carries its own Session object with the same native id.
  const published = tracker.agentCreated(agent(session("session-1")));
  assert.equal(published.run_id, created.run_id);
});

test("idle preserves run and resume creates a new run", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const nativeSession = session();
  const nativeAgent = agent(nativeSession);
  const first = tracker.agentCreated(nativeAgent);
  const idle = tracker.agentContext(nativeAgent);
  assert.equal(idle.run_id, first.run_id, "idle must not replace the run");
  assert.equal(tracker.agentDisposed(nativeAgent).run_id, first.run_id);
  const resumed = tracker.agentCreated(agent(session("session-1"), "agent-2"));
  assert.notEqual(resumed.run_id, first.run_id, "resume must open a new run");
});

test("same call id in different runs stays isolated", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const firstAgent = agent(session("session-1"), "agent-1");
  const first = tracker.agentCreated(firstAgent);
  tracker.agentDisposed(firstAgent);
  const second = tracker.agentCreated(agent(session("session-1"), "agent-2"));
  assert.notEqual(first.run_id, second.run_id);
  // The bridge scopes decisions by run + call id; identical call ids are kept
  // apart by the run prefix.
  assert.notEqual(`${first.run_id}\u0000call-1`, `${second.run_id}\u0000call-1`);
});

test("partial attach does not fabricate native start", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const context = tracker.sessionContext(session());
  assert.equal(context.start_observed, false);
  assert.equal(context.lifecycle_incomplete, true);
  assert.ok(context.run_id);
});

test("dispose closes only its context", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const sessionA = session("session-a");
  const sessionB = session("session-b");
  const runA = tracker.agentCreated(agent(sessionA, "agent-a"));
  const runB = tracker.agentCreated(agent(sessionB, "agent-b"));
  tracker.sessionDisposed(sessionA);
  const afterA = tracker.sessionContext(sessionA);
  const afterB = tracker.sessionContext(sessionB);
  assert.notEqual(afterA.run_id, runA.run_id, "a disposed session starts a new context");
  assert.equal(afterB.run_id, runB.run_id, "the other session keeps its run");
  assert.equal(afterB.start_observed, true);
});

test("session dispose before agent dispose keeps the original run", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const nativeSession = session();
  const nativeAgent = agent(nativeSession);
  const run = tracker.agentCreated(nativeAgent);
  tracker.sessionDisposed(nativeSession);
  const disposed = tracker.agentDisposed(nativeAgent);
  assert.equal(disposed.run_id, run.run_id, "the late agent/disposed must not open a new run");
  // live 计数已在 session/disposed 归还，恢复后不应带模糊归属。
  const resumed = tracker.agentCreated(agent(session("session-1"), "agent-2"));
  assert.equal(resumed.ambiguous_live_agents, false);
  assert.notEqual(resumed.run_id, run.run_id);
});

test("multiple live agents for one session are reported as ambiguous", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const nativeSession = session();
  tracker.agentCreated(agent(nativeSession, "agent-1"));
  tracker.agentCreated({ id: "agent-2", session: { id: "session-1", header: {} } });
  const context = tracker.sessionContext(nativeSession);
  assert.equal(context.ambiguous_live_agents, true);
});

test("disposing an unknown agent does not disturb another live agent", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const nativeSession = session();
  tracker.agentCreated(agent(nativeSession, "agent-1"));
  tracker.agentDisposed({ id: "agent-ghost", session: { id: "session-1", header: {} } });
  const context = tracker.sessionContext(nativeSession);
  assert.equal(context.ambiguous_live_agents, false);
  assert.ok(context.run_id);
});

test("source sequence and runtime id are monotonic and stable", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const first = tracker.annotate({});
  const second = tracker.annotate({});
  assert.equal(first.runtime_id, second.runtime_id);
  assert.ok(second.source_seq > first.source_seq);
});

test("a missing native session is never guessed", () => {
  const tracker = createSessionTracker({ newId: sequentialIds() });
  const context = tracker.sessionContext({ header: {} });
  assert.equal(context.session_id, "");
  assert.equal(context.run_id, undefined);
});
