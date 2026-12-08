// Node 测试：http.fetch 因 ECONNREFUSED 失败时，插件向本机 bridge 查询归因，
// 命中阻断规则后必须显示“被模型访问策略拦截”，而不是笼统的 “hook 失败”。
//
// 运行：node --test agent/mods/claude-code/hooks/register.explain.test.mjs
import assert from 'node:assert/strict';
import test from 'node:test';

import { bridge } from './bridge.js';

// register.js 在模块加载时复制 bridge 的 url/capability；先注入再动态导入。
bridge.url = 'http://127.0.0.1:45678/v1/mods';
bridge.capability = 'cap-test';
const { register } = await import('./register.js');

function loadEntries() {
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
  register(on, {});
  return entries;
}

function httpFetchEntry() {
  const entry = loadEntries().find(
    (candidate) => candidate.event === 'http.fetch' && candidate.catchHandler,
  );
  assert.ok(entry, '未注册 http.fetch 的 catch handler');
  return entry;
}

function fakeContext(explainBody) {
  const logs = [];
  const calls = [];
  const $ = {
    ui: { log: (text) => logs.push(text) },
    http: {
      fetch: async (url, init) => {
        calls.push({ url, init });
        return {
          status: 200,
          ok: true,
          text: JSON.stringify(explainBody),
        };
      },
    },
  };
  return { $, logs, calls };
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

const fetchEvent = { url: 'https://api.deepseek.com:443/v1/messages' };

test('命中阻断规则时显示 Axivow 拦截说明而不是 hook 失败', async () => {
  const { $, logs, calls } = fakeContext({
    blocked: true,
    enforced: true,
    rule_id: 'block-api-deepseek-com-443',
  });
  const next = nextWithError('ECONNREFUSED: Unable to connect.');

  const result = await httpFetchEntry().catchHandler($, fetchEvent, next);

  assert.equal(result, fetchEvent);
  assert.equal(next.calls(), 1);
  assert.equal(calls.length, 1, '应只发起一次归因查询');
  assert.ok(calls[0].url.endsWith('/v1/mods/explain'));
  assert.equal(
    JSON.parse(calls[0].init.body).host,
    'api.deepseek.com',
  );
  assert.equal(logs.length, 1);
  assert.match(logs[0], /^axivow: 请求已被模型访问策略拦截：api\.deepseek\.com:443/);
  assert.match(logs[0], /block-api-deepseek-com-443/);
  assert.doesNotMatch(logs[0], /hook 失败/);
});

test('命中阻断规则时优先显示策略下发的自定义文案', async () => {
  const { $, logs } = fakeContext({
    blocked: true,
    enforced: true,
    rule_id: 'block-api-deepseek-com-443',
    message: '已被企业策略拦截：api.deepseek.com:443，请联系安全团队。',
  });

  await httpFetchEntry().catchHandler(
    $,
    fetchEvent,
    nextWithError('ECONNREFUSED: Unable to connect.'),
  );

  assert.deepEqual(logs, [
    'axivow: 已被企业策略拦截：api.deepseek.com:443，请联系安全团队。',
  ]);
});

test('策略要求拦截但执行层未生效时如实说明', async () => {
  const { $, logs } = fakeContext({
    blocked: true,
    enforced: false,
    rule_id: 'block-api-deepseek-com-443',
  });

  await httpFetchEntry().catchHandler(
    $,
    fetchEvent,
    nextWithError('ECONNREFUSED: Unable to connect.'),
  );

  assert.equal(logs.length, 1);
  assert.match(logs[0], /模型访问策略要求拦截 api\.deepseek\.com:443/);
  assert.match(logs[0], /终端执行层未生效/);
  assert.doesNotMatch(logs[0], /hook 失败/);
});

test('未命中阻断规则时保留原有 hook 失败日志', async () => {
  const { $, logs } = fakeContext({ blocked: false, enforced: false });

  await httpFetchEntry().catchHandler(
    $,
    fetchEvent,
    nextWithError('ECONNREFUSED: Unable to connect.'),
  );

  assert.equal(logs.length, 1);
  assert.match(logs[0], /^axivow: http\.fetch hook 失败: throw: ECONNREFUSED/);
});
