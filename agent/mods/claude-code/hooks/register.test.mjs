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

import { register } from './register.js';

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
