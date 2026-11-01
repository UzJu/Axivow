// Node 测试：验证插件发送前对 envelope 的 240 KiB 上限裁剪。
//
// 测试会按安装器规则渲染 plugin.js 模板后动态导入，只使用命名测试钩子
// __axivowTestHooks；Kilo 仍只消费 default export，插件契约不变。
// 运行：node --test plugin.test.mjs
import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import test from "node:test";

const PLUGIN_DIR = fileURLToPath(new URL(".", import.meta.url));
const SCHEMA = "axivow.kilocode.plugin/v1";

function renderTemplate() {
  const template = readFileSync(join(PLUGIN_DIR, "plugin.js"), "utf8");
  const replacements = [
    ['"__AXIVOW_STATE_PATH__"', JSON.stringify("/tmp/axivow-test/helper.json")],
    ['"__AXIVOW_EXE_PATH__"', JSON.stringify("/tmp/axivow-test/axivow-agent")],
    ['"__AXIVOW_CONFIG_PATH__"', JSON.stringify("/tmp/axivow-test/agent.yaml")],
    ['"__AXIVOW_PRODUCT_VERSION__"', JSON.stringify("7.8.18")],
    ["__AXIVOW_HOOK_TIMEOUT_MS__", "1500"],
    ["__AXIVOW_FALLBACK_TIMEOUT_MS__", "3000"],
    ["__AXIVOW_OBSERVE_THROTTLE_MS__", "1000"],
  ];
  let rendered = template;
  for (const [token, value] of replacements) {
    rendered = rendered.split(token).join(value);
  }
  assert.equal(rendered.includes("__AXIVOW_"), false, "模板占位符必须全部替换");
  return rendered;
}

let hooksPromise = null;

function loadHooks() {
  if (hooksPromise !== null) return hooksPromise;
  hooksPromise = (async () => {
    const dir = mkdtempSync(join(tmpdir(), "axivow-kilocode-plugin-"));
    const path = join(dir, "plugin.mjs");
    writeFileSync(path, renderTemplate(), { mode: 0o600 });
    try {
      const module = await import(pathToFileURL(path).href);
      return module.__axivowTestHooks;
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  })();
  return hooksPromise;
}

test("小信封原样序列化", async () => {
  const hooks = await loadHooks();
  const envelope = {
    schema: SCHEMA,
    event: "tool.execute.before",
    session_id: "ses_test",
    call_id: "call_test",
    tool: "bash",
    args: { command: "ls" },
    cwd: "/workspace",
    surface: "cli",
    plugin_version: "7.8.18",
    observed_at: "2026-11-01T00:00:00Z",
    diagnostics: { observe_dropped: 0, fallback_failures: 0 },
  };
  const body = hooks.serializeEnvelope(envelope);
  assert.ok(body.length <= hooks.MAX_BODY_CHARS);
  const parsed = JSON.parse(body);
  assert.equal(parsed.truncated, undefined);
  assert.deepEqual(parsed.args, { command: "ls" });
  assert.equal(parsed.diagnostics.truncated_oversize, undefined);
});

test("超大信封被裁剪且仍可序列化", async () => {
  const hooks = await loadHooks();
  const envelope = {
    schema: SCHEMA,
    event: "tool.execute.before",
    session_id: "ses_test",
    call_id: "call_test",
    tool: "bash",
    args: { command: "x".repeat(hooks.MAX_BODY_CHARS + 4096) },
    output: { output: "y".repeat(4096) },
    cwd: "/workspace",
    surface: "cli",
    plugin_version: "7.8.18",
    observed_at: "2026-11-01T00:00:00Z",
    diagnostics: { observe_dropped: 0, fallback_failures: 0 },
  };
  const original = JSON.stringify(envelope);
  assert.ok(original.length > hooks.MAX_BODY_CHARS, "测试输入必须超过上限");
  const body = hooks.serializeEnvelope(envelope);
  assert.ok(body.length <= hooks.MAX_BODY_CHARS, "裁剪后必须在 240 KiB 内");
  const parsed = JSON.parse(body);
  assert.equal(parsed.truncated, true);
  assert.equal(typeof parsed.payloadChars, "number");
  assert.equal(parsed.payloadChars, original.length);
  for (const key of ["args", "output", "parts", "message", "permission", "error"]) {
    assert.equal(Object.prototype.hasOwnProperty.call(parsed, key), false, `不得保留 ${key}`);
  }
  for (const key of [
    "schema",
    "event",
    "session_id",
    "call_id",
    "tool",
    "cwd",
    "surface",
    "plugin_version",
    "observed_at",
    "diagnostics",
  ]) {
    assert.ok(Object.prototype.hasOwnProperty.call(parsed, key), `必须保留 ${key}`);
  }
  assert.ok(parsed.diagnostics.truncated_oversize >= 1);
  assert.doesNotThrow(() => JSON.parse(JSON.stringify(parsed)));
});

test("连续的观察事件共享 truncated_oversize 计数", async () => {
  const hooks = await loadHooks();
  const oversized = (event) => ({
    schema: SCHEMA,
    event,
    session_id: "ses_test",
    cwd: "/workspace",
    surface: "cli",
    plugin_version: "7.8.18",
    observed_at: "2026-11-01T00:00:00Z",
    diagnostics: { observe_dropped: 0, fallback_failures: 0 },
    parts: [{ type: "text", text: "z".repeat(hooks.MAX_BODY_CHARS + 1024) }],
  });
  const first = JSON.parse(hooks.serializeEnvelope(oversized("chat.message")));
  const second = JSON.parse(hooks.serializeEnvelope(oversized("tool.execute.after")));
  assert.ok(first.diagnostics.truncated_oversize >= 1);
  assert.ok(second.diagnostics.truncated_oversize >= first.diagnostics.truncated_oversize);
});
