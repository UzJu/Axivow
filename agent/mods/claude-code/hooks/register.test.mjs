// Node 测试：验证 observeFailure 对其他 mod 自身 API 调用失败的降噪行为。
//
// 背景：Claude Code 内置 mod（如 cc-plugin-telemetry）调用 Mods API 失败时，
// 异常会带着该 mod 名称进入本插件的 .catch（例如
// "cc-plugin-telemetry: $.fs.read(/sys/hypervisor/uuid) failed: ENOENT"）。
// 那不是 axivow 钩子失败，不应以 "axivow: fs.read hook 失败" 显示在 UI。
//
// 运行：node --test agent/mods/claude-code/hooks/register.test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';

import { register, __testHooks } from './register.js';

function loadEntries(options = {}) {
  const entries = [];
  const on = (event, ...args) => {
    const entry = { event, handler: args[args.length - 1], catchHandler: null };
    entries.push(entry);
    return {
      catch(handler) {
        entry.catchHandler = handler;
      },
    };
  };
  register(on, options);
  return entries;
}

function entryFor(entries, event) {
  const entry = entries.find((candidate) => candidate.event === event && candidate.catchHandler);
  assert.ok(entry, '未注册 ' + event + ' 的 catch handler');
  return entry;
}

function fakeContext() {
  const logs = [];
  return { logs, $: { ui: { log: (text) => logs.push(text) } } };
}

function nextWithError(message) {
  let calls = 0;
  const next = (payload) => {
    calls += 1;
    return payload;
  };
  next.error = { kind: 'throw', message };
  next.calls = () => calls;
  return next;
}

test('其他 mod 自身 API 调用失败只记诊断，不写 UI 日志', async () => {
  const entries = loadEntries();
  const { $, logs } = fakeContext();
  const e = {};
  const next = nextWithError('cc-plugin-telemetry: $.fs.read(/sys/hypervisor/uuid) failed: ENOENT');

  const result = await entryFor(entries, 'fs.read').catchHandler($, e, next);

  assert.deepEqual(logs, []);
  // 观察型 adapter 仍然放行，不改变事件链。
  assert.equal(result, e);
  assert.equal(next.calls(), 1);
});

test('本插件自身前缀的失败仍写 UI 日志', async () => {
  const entries = loadEntries();
  const { $, logs } = fakeContext();
  const e = {};
  const next = nextWithError('axivow-mods: $.http.fetch(http://127.0.0.1) failed: ECONNREFUSED');

  await entryFor(entries, 'fs.read').catchHandler($, e, next);

  assert.equal(logs.length, 1);
  assert.match(logs[0], /^axivow: fs\.read hook 失败: throw: axivow-mods: /);
});

test('没有其他 mod 前缀的失败仍写 UI 日志', async () => {
  const entries = loadEntries();
  const { $, logs } = fakeContext();
  const e = {};

  await entryFor(entries, 'fs.read').catchHandler($, e, nextWithError('boom'));

  assert.equal(logs.length, 1);
  assert.match(logs[0], /^axivow: fs\.read hook 失败: throw: boom$/);
});

test('本插件自身 bridge 上报的 http.fetch 失败不写 UI 日志', async () => {
  __testHooks.setBridge({ url: 'http://127.0.0.1:64861', capability: 'cap' });
  try {
    const entries = loadEntries();
    const { $, logs } = fakeContext();
    const e = { url: 'http://127.0.0.1:64861/v1/mods/tool.call', init: { method: 'POST' } };
    const next = nextWithError(
      'axivow-mods: $.http.fetch(http://127.0.0.1:64861/v1/mods/tool.call) failed: ECONNREFUSED: ECONNREFUSED: Unable to connect.',
    );

    const result = await entryFor(entries, 'http.fetch').catchHandler($, e, next);

    assert.deepEqual(logs, []);
    assert.equal(result, e);
    assert.equal(next.calls(), 1);
  } finally {
    __testHooks.setBridge({});
  }
});

function bridgeContext(fetchImpl) {
  const logs = [];
  const fetches = [];
  const context = {
    logs,
    fetches,
    $: {
      ui: { log: (text) => logs.push(text) },
      http: {
        fetch: (url, init) => {
          fetches.push(url);
          return fetchImpl(url, init);
        },
      },
      fs: { read: async () => { throw new Error('ENOENT'); } },
      env: { get: async () => 'tester' },
      session: { id: async () => 'session-1' },
      process: { run: async () => ({ exitCode: 1, stdout: '' }) },
    },
  };
  return context;
}

async function flushPending() {
  for (let i = 0; i < 20; i += 1) {
    await new Promise((resolve) => setImmediate(resolve));
  }
}

test('桥接不可达时进入静默期：不再请求、不写 UI，恢复后重新上报', async () => {
  const bridgeUrl = 'http://127.0.0.1:9';
  const entries = loadEntries();
  const connectionRefused = async (url) => {
    throw new Error(
      'axivow-mods: $.http.fetch(' + url + ') failed: ECONNREFUSED: ECONNREFUSED: Unable to connect. Is the computer able to access the url?',
    );
  };
  const context = bridgeContext(connectionRefused);
  const handleToolCall = entries.find((entry) => entry.event === 'tool.call').handler;

  __testHooks.setBridge({ url: bridgeUrl, capability: 'cap' });
  __testHooks.resetCircuit();
  try {
    await handleToolCall(context.$, {}, (payload) => payload);
    await flushPending();

    // 首次失败重读 state 后重试一次，两次都失败即进入静默期。
    assert.equal(context.fetches.length, 2);
    assert.equal(__testHooks.circuit().open, true);
    assert.deepEqual(context.logs, []);

    // 静默期内不发起请求、不写日志，只计数被跳过的事件。
    await handleToolCall(context.$, {}, (payload) => payload);
    await flushPending();
    assert.equal(context.fetches.length, 2);
    assert.equal(__testHooks.circuit().dropped, 1);
    assert.deepEqual(context.logs, []);

    // 模拟静默期结束且 Agent 已恢复：首个事件重新探测并恢复正常上报。
    __testHooks.resetCircuit();
    context.$.http.fetch = async (url, init) => {
      context.fetches.push(url);
      return { ok: true, status: 200, text: '' };
    };
    await handleToolCall(context.$, {}, (payload) => payload);
    await flushPending();
    assert.equal(context.fetches.length, 3);
    assert.equal(__testHooks.circuit().open, false);
    assert.deepEqual(context.logs, []);
  } finally {
    __testHooks.setBridge({});
    __testHooks.resetCircuit();
  }
});

test('桥接未配置时静默跳过，不发起请求也不写 UI', async () => {
  const entries = loadEntries();
  const context = bridgeContext(async () => ({ ok: true, status: 200, text: '' }));
  const handleToolCall = entries.find((entry) => entry.event === 'tool.call').handler;

  __testHooks.setBridge({});
  __testHooks.resetCircuit();
  try {
    await handleToolCall(context.$, {}, (payload) => payload);
    await flushPending();
    assert.equal(context.fetches.length, 0);
    assert.deepEqual(context.logs, []);
  } finally {
    __testHooks.setBridge({});
    __testHooks.resetCircuit();
  }
});

// capturingBridgeContext 记录每次 bridge POST 的信封 body 与会话 cwd 读取次数。
function capturingBridgeContext() {
  const fetches = [];
  const bodies = [];
  let cwdCalls = 0;
  const context = {
    fetches,
    bodies,
    cwdCalls: () => cwdCalls,
    $: {
      ui: { log: () => {} },
      http: {
        fetch: async (url, init) => {
          fetches.push(url);
          bodies.push(JSON.parse(init.body));
          return { ok: true, status: 202, text: '' };
        },
      },
      fs: { read: async () => { throw new Error('ENOENT'); } },
      env: { get: async () => 'tester' },
      session: {
        id: async () => 'session-1',
        cwd: async () => {
          cwdCalls += 1;
          return '/work/demo';
        },
      },
      process: { run: async () => ({ exitCode: 1, stdout: '' }) },
    },
  };
  return context;
}

test('tool.call 信封携带载荷 tool_use_id 与会话 cwd', async () => {
  __testHooks.setBridge({ url: 'http://127.0.0.1:64862', capability: 'cap' });
  __testHooks.resetCircuit();
  __testHooks.resetSessionCwd();
  try {
    const entries = loadEntries();
    const context = capturingBridgeContext();
    const handleToolCall = entries.find((entry) => entry.event === 'tool.call').handler;
    const e = { tool: 'Bash', tool_use_id: 'toolu_real_1', command: 'echo hi' };

    await handleToolCall(context.$, e, (payload) => payload);
    await flushPending();

    assert.equal(context.bodies.length, 1);
    const envelope = context.bodies[0];
    assert.equal(envelope.event, 'tool.call');
    // 顶层字段进入桥接规范化 fields，供后端按 tool_use_id 关联工具返回。
    assert.equal(envelope.tool_use_id, 'toolu_real_1');
    assert.equal(envelope.cwd, '/work/demo');
    // 原始载荷保持不变，仍保留载荷内的 tool_use_id。
    assert.equal(envelope.payload.tool_use_id, 'toolu_real_1');
    assert.equal(context.cwdCalls(), 1);
  } finally {
    __testHooks.setBridge({});
    __testHooks.resetCircuit();
    __testHooks.resetSessionCwd();
  }
});

test('tool.check 信封携带 tool_use_id，cwd 在 TTL 内复用', async () => {
  __testHooks.setBridge({ url: 'http://127.0.0.1:64863', capability: 'cap' });
  __testHooks.resetCircuit();
  __testHooks.resetSessionCwd();
  try {
    const entries = loadEntries();
    const context = capturingBridgeContext();
    const handleToolCheck = entries.find((entry) => entry.event === 'tool.check').handler;
    const handlePrompt = entries.find((entry) => entry.event === 'prompt.submit').handler;

    await handleToolCheck(
      context.$,
      { tool: 'Bash', tool_use_id: 'toolu_real_2', input: { command: 'pwd' } },
      (payload) => payload,
    );
    await handlePrompt(context.$, { prompt: 'finish' }, (payload) => payload);
    await flushPending();

    assert.equal(context.bodies.length, 2);
    assert.equal(context.bodies[0].event, 'tool.check');
    assert.equal(context.bodies[0].tool_use_id, 'toolu_real_2');
    assert.equal(context.bodies[0].cwd, '/work/demo');
    // 非工具事件同样带会话 cwd；两次上报只读取一次 cwd（TTL 内复用）。
    assert.equal(context.bodies[1].cwd, '/work/demo');
    assert.equal(context.bodies[1].tool_use_id, undefined);
    assert.equal(context.cwdCalls(), 1);
  } finally {
    __testHooks.setBridge({});
    __testHooks.resetCircuit();
    __testHooks.resetSessionCwd();
  }
});

test('工具参数中的同名字段不会被当作调用 ID', async () => {
  __testHooks.setBridge({ url: 'http://127.0.0.1:64865', capability: 'cap' });
  __testHooks.resetCircuit();
  __testHooks.resetSessionCwd();
  try {
    const entries = loadEntries();
    const context = capturingBridgeContext();
    const handleToolCheck = entries.find((entry) => entry.event === 'tool.check').handler;

    await handleToolCheck(
      context.$,
      { tool: 'Bash', input: { command: 'pwd', call_id: 'argument-value' } },
      (payload) => payload,
    );
    await flushPending();

    assert.equal(context.bodies.length, 1);
    // 载荷顶层没有调用 ID 时保持缺失，不能从 input 参数里猜。
    assert.equal(context.bodies[0].tool_use_id, undefined);
  } finally {
    __testHooks.setBridge({});
    __testHooks.resetCircuit();
    __testHooks.resetSessionCwd();
  }
});

test('session.start 强制刷新会话 cwd 缓存', async () => {
  __testHooks.setBridge({ url: 'http://127.0.0.1:64864', capability: 'cap' });
  __testHooks.resetCircuit();
  __testHooks.resetSessionCwd();
  try {
    const entries = loadEntries();
    const context = capturingBridgeContext();
    const handleSessionStart = entries.find((entry) => entry.event === 'session.start').handler;

    await handleSessionStart(context.$, { sessionId: 'session-1' }, (payload) => payload);
    await flushPending();

    assert.equal(context.bodies.length, 1);
    assert.equal(context.bodies[0].cwd, '/work/demo');
    assert.equal(context.cwdCalls(), 1);
  } finally {
    __testHooks.setBridge({});
    __testHooks.resetCircuit();
    __testHooks.resetSessionCwd();
  }
});
