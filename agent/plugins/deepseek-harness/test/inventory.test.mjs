import assert from "node:assert/strict";
import { test } from "node:test";

import { createInventoryObserver } from "../inventory.js";

// collect 通过 send 回调拿到分片。debounceMs=0 让测试同步推进一次定时器。
function collector() {
  const parts = [];
  return {
    parts,
    send: async (text) => {
      parts.push(JSON.parse(text));
    },
  };
}

function ctxWith({ tools, skills } = {}) {
  return {
    tools: tools
      ? {
          view: () => ({
            visible: new Map(Object.entries(tools)),
          }),
        }
      : undefined,
    get: (name) => (name === "skills" ? skills : undefined),
  };
}

async function publish(ctx, options = {}) {
  const sink = collector();
  const observer = createInventoryObserver({
    send: sink.send,
    bridge: { profile: "desktop", harnessHome: "/home/u/.dsh" },
    debounceMs: 0,
    ...options,
  });
  observer.setCwd("/work/project");
  observer.schedule(ctx);
  await new Promise((resolve) => setTimeout(resolve, 10));
  observer.dispose();
  return sink.parts;
}

test("tools are published with identity and definition hash, never content", async () => {
  const secret = "sk-live-INVENTORY-SECRET";
  const [part] = await publish(
    ctxWith({
      tools: {
        bash: {
          name: "bash",
          description: `runs commands; key=${secret}`,
          parameters: { type: "object", properties: { command: { type: "string" } } },
        },
      },
    }),
  );
  assert.equal(part.schema, "axivow.deepseek-harness.inventory/v1");
  assert.equal(part.scope, "global");
  assert.equal(part.part_count, 1);
  assert.equal(part.visibility === undefined, true);
  const tool = part.items.find((item) => item.name === "bash");
  assert.ok(tool, "tool item missing");
  assert.equal(tool.kind, "tool");
  assert.equal(tool.visibility, "visible_in_scope");
  assert.match(tool.definition_hash, /^[0-9a-f]{64}$/);
  assert.ok(tool.bytes > 0);
  const serialized = JSON.stringify(part);
  assert.equal(serialized.includes(secret), false, "tool description leaked");
  assert.equal(serialized.includes("properties"), false, "parameter schema leaked");
});

test("skills come from the optional service; a missing service is a coverage gap", async () => {
  const parts = await publish(
    ctxWith({
      tools: {},
      skills: {
        list: async () => [
          {
            name: "review",
            provider: "filesystem",
            source: "project-dsh",
            path: "/work/project/.dsh/skills/review/SKILL.md",
            invocation: { modelInvocable: true, userInvocable: true },
          },
        ],
      },
    }),
  );
  const skill = parts[0].items.find((item) => item.kind === "skill");
  assert.equal(skill.name, "review");
  assert.equal(skill.model_invocable, true);

  const missing = await publish(ctxWith({ tools: {} }));
  assert.ok(
    missing[0].coverage.some((gap) => gap.field_path === "skills"),
    "missing skills service must be reported",
  );
});

test("large registries are split into complete parts", async () => {
  const tools = {};
  for (let index = 0; index < 400; index += 1) {
    tools[`tool-${index}`] = { name: `tool-${index}`, parameters: { type: "object" } };
  }
  const parts = await publish(ctxWith({ tools }));
  assert.ok(parts.length > 1, "expected multiple parts");
  for (const part of parts) {
    assert.equal(part.part_count, parts.length);
    assert.equal(part.complete, true);
  }
  const indexes = parts.map((part) => part.part_index).sort((a, b) => a - b);
  assert.deepEqual(indexes, parts.map((_, index) => index));
  const names = new Set(parts.flatMap((part) => part.items.map((item) => item.name)));
  assert.equal(names.size, 400);
});

test("a failing send stops the snapshot instead of pretending it was delivered", async () => {
  let attempts = 0;
  const observer = createInventoryObserver({
    send: async () => {
      attempts += 1;
      throw new Error("helper offline");
    },
    bridge: { profile: "web", harnessHome: "/home/u/.dsh" },
    debounceMs: 0,
  });
  observer.schedule(ctxWith({ tools: { bash: { name: "bash" } } }));
  await new Promise((resolve) => setTimeout(resolve, 10));
  observer.dispose();
  assert.equal(attempts, 1);
});

test("disposing before the debounce fires sends nothing", async () => {
  const sink = collector();
  const observer = createInventoryObserver({
    send: sink.send,
    bridge: {},
    debounceMs: 50,
  });
  observer.schedule(ctxWith({ tools: {} }));
  observer.dispose();
  await new Promise((resolve) => setTimeout(resolve, 80));
  assert.equal(sink.parts.length, 0);
});
