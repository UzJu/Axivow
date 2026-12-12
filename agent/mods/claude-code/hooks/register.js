// Axivow Claude Code Mods adapter (observe-only).
//
// 官方要求（https://code.claude.com/docs/en/plugins/mods/reference#files）：
//   - 插件根目录含 .claude-plugin/plugin.json
//   - hooks/hooks.json 用 "modules": ["./register.js"] 指向本文件
//   - 本文件导出 register(on, options)，每个事件用字符串字面量注册
//
// 插件只把观察到的 Mods 事件转发到本机 axivow-agent 的 loopback bridge：
//   POST <url>/<event>
//   x-axivow-capability: <capability>
//   body: JSON 信封（含 event、sessionId、原始 payload、diagnostics）
// 不保存策略、不持有设备令牌、不直连 Backend；上报失败只记录诊断，不阻断
// Claude Code。UI 事件始终委托 next(e)，不伪造元素树。

import { bridge } from './bridge.js';

const PLUGIN_NAME = 'axivow-mods';
const ADAPTER = 'claude-code';
const MODULE = 'axivow-mods';
// v2 信封新增 identity 块（Claude Code 进程的 home 与尽力获取的 uid）。桥接
// 仍接受没有 identity 的 v1 信封并按 legacy 处理，因此先发布 v2 不破坏旧
// Agent 与旧安装。
const SCHEMA = 'axivow.claudecode.mods/v2';
const STATE_TTL_MS = 5 * 60 * 1000;
const STATE_RETRY_MS = 30 * 1000;
const THROTTLE_MS = 1000;
// 会话工作目录缓存：Agent 后端把 cwd 作为告警证据的「工作目录」。Mods 事件
// 载荷不含 cwd，必须通过官方 $.session.cwd() 读取；一次读取在 TTL 内复用于
// 所有事件，避免每个高频事件都多一次 API 调用。
const SESSION_CWD_TTL_MS = 30 * 1000;
// 单次上报 body 的字符上限；桥接硬上限 1 MiB，按 UTF-8 多字节字符留出余量。
const MAX_BODY_CHARS = 240 * 1024;
const MAX_DIAGNOSTICS = 8;

let bridgeState = {
  url: bridge.url,
  capability: bridge.capability,
  statePath: bridge.statePath,
};
let stateLoadedAt = 0;
let lastRefreshAttempt = 0;
let selfCallDepth = 0;
const pendingDiagnostics = [];
const throttleState = Object.create(null);
const failureNoticeState = Object.create(null);
const FAILURE_NOTICE_MS = 15000;

// 桥接不可达断路器。Agent 未运行、服务重启中或本机桥接异常时，对
// 127.0.0.1 的 POST 会以 ECONNREFUSED/EHOSTUNREACH 等网络错误失败。若每个
// 事件仍重试并打印错误，只会刷屏并消耗 Mods 运行时的事件预算，对用户没有
// 任何价值。识别到网络类失败后进入静默期：期间上报直接丢弃（Go Hook 侧仍
// 在独立采集），不写 UI 日志；静默期结束后的首个事件重新探测，收到任何
// 响应（含非 2xx）即视为桥接可达并恢复。
const BRIDGE_DOWN_BASE_MS = 30 * 1000;
const BRIDGE_DOWN_MAX_MS = 5 * 60 * 1000;

let bridgeDownUntil = 0;
let bridgeDownBackoff = 0;
let droppedWhileBridgeDown = 0;

function errorText(error) {
  if (error && typeof error.message === 'string') return error.message;
  return String(error);
}

// 其他 mod 自己调用 Mods API 失败时，错误消息以该 mod 名称开头（例如
// "cc-plugin-telemetry: $.fs.read(/sys/hypervisor/uuid) failed: ENOENT"）。
// 这是对方的调用失败，不是本插件钩子失败：只记入诊断，不写 UI 日志，避免
// 把他人的问题显示成 axivow 的错误。本插件自身前缀仍照常显示。
const FOREIGN_MOD_ERROR = /^([A-Za-z0-9][A-Za-z0-9._-]*):\s+\$\./;

function isForeignModError(message) {
  if (typeof message !== 'string') return false;
  const match = FOREIGN_MOD_ERROR.exec(message);
  if (!match) return false;
  return match[1] !== PLUGIN_NAME && match[1] !== MODULE;
}

function logLine($, text) {
  try {
    selfCallDepth += 1;
    try {
      $.ui.log('axivow: ' + text);
    } finally {
      selfCallDepth -= 1;
    }
  } catch {
    // $.ui.log 不可用或失败时不得影响事件处理。
  }
}

function noteError(event, error) {
  pendingDiagnostics.push(event + ': ' + errorText(error));
  while (pendingDiagnostics.length > MAX_DIAGNOSTICS) pendingDiagnostics.shift();
}

function takeDiagnostics() {
  return pendingDiagnostics.splice(0, pendingDiagnostics.length);
}

function isLoopbackUrl(value) {
  return (
    typeof value === 'string' &&
    (value.startsWith('http://127.0.0.1:') || value.startsWith('http://localhost:'))
  );
}

function isBridgeUrl(value) {
  if (typeof value !== 'string') return false;
  if (bridgeState.url && value.startsWith(bridgeState.url + '/')) return true;
  return isLoopbackUrl(value) && value.includes('/v1/mods/');
}

function apiField(event, name) {
  if (event && typeof event === 'object') {
    if (event[name] !== undefined) return event[name];
    if (event.input && typeof event.input === 'object' && event.input[name] !== undefined) {
      return event.input[name];
    }
  }
  return undefined;
}

// 读取 Agent 写入的 state：{ url, capability }。Agent 每次启动轮换 capability，
// 并写入实际监听的 loopback 端口（端口由系统分配）。
async function refreshBridgeState($) {
  if (!bridgeState.statePath) return false;
  lastRefreshAttempt = Date.now();
  try {
    const raw = await readBridgeFile($, bridgeState.statePath);
    const parsed = JSON.parse(String(raw));
    if (isLoopbackUrl(parsed.url) && typeof parsed.capability === 'string' && parsed.capability !== '') {
      bridgeState = {
        url: parsed.url,
        capability: parsed.capability,
        statePath: bridgeState.statePath,
      };
      stateLoadedAt = Date.now();
      return true;
    }
    logLine($, 'bridge state 缺少有效的 loopback url/capability');
  } catch (error) {
    // Agent 未运行或尚未写入 state 时文件不存在：属于正常的未就绪状态，
    // 静默退避等待即可，不能把 ENOENT 当成错误刷到 UI。其余失败
    // （权限、内容非法）仍提示一次，便于发现异常安装。
    if (!/ENOENT/i.test(errorText(error))) {
      logLine($, '读取 bridge state 失败: ' + errorText(error));
    }
  }
  return false;
}

async function ensureFreshState($, force) {
  const now = Date.now();
  if (!force && now - stateLoadedAt <= STATE_TTL_MS) return;
  // state 不可读时退避，避免每个事件都重复一次被拒绝的 fs.read。
  if (!force && now - lastRefreshAttempt <= STATE_RETRY_MS) return;
  await refreshBridgeState($);
}

function sessionIdFromEvent(event) {
  if (event && typeof event === 'object') {
    if (typeof event.sessionId === 'string') return event.sessionId;
    if (typeof event.session_id === 'string') return event.session_id;
  }
  return null;
}

async function resolveSessionId($, event) {
  const direct = sessionIdFromEvent(event);
  if (direct !== null) return direct;
  try {
    return await readSessionId($);
  } catch (error) {
    logLine($, '读取 session id 失败: ' + errorText(error));
  }
  return null;
}

// tool.call / tool.check / classic.* 载荷携带原生 tool_use_id。把它放进信封
// 顶层，桥接才能像 Go Settings Hook 一样写入规范化字段 fields.tool_use_id：
// 后端检测事实与告警证据按该字段关联同一次调用的开始与返回，只依赖事件级
// native_tool_id 会让只看规范化字段的链路丢失关联。只读取载荷顶层字段：
// tool.check 的 input 是工具参数，不能把参数里的同名键误当成调用 ID。载荷
// 没有该字段时保持缺失，不猜测工具身份。
const TOOL_ID_KEYS = ['tool_use_id', 'tool_call_id', 'call_id'];

function payloadToolId(payload) {
  if (!payload || typeof payload !== 'object') return '';
  for (const key of TOOL_ID_KEYS) {
    const value = payload[key];
    if (typeof value === 'string' && value.trim() !== '') return value.trim();
  }
  return '';
}

function buildEnvelope(event, sessionId, payload, extra, diagnostics, identity, cwd) {
  const envelope = {
    schema: SCHEMA,
    adapter: ADAPTER,
    module: MODULE,
    event: event,
    sessionId: sessionId,
    // identity 始终带上：全是 null 表示新插件尝试过但未观察到，桥接据此
    // 记录覆盖缺口；没有该块的才是旧版信封，按 legacy 处理。
    identity: identity,
    observedAt: new Date().toISOString(),
    payload: payload,
    diagnostics: diagnostics,
  };
  const toolUseId = payloadToolId(payload);
  if (toolUseId) envelope.tool_use_id = toolUseId;
  if (typeof cwd === 'string' && cwd !== '') envelope.cwd = cwd;
  if (extra && typeof extra === 'object') {
    for (const key of Object.keys(extra)) envelope[key] = extra[key];
  }
  return envelope;
}

function serializeEvent(event, sessionId, payload, extra, identity, cwd) {
  const diagnostics = takeDiagnostics();
  let body = JSON.stringify(buildEnvelope(event, sessionId, payload, extra, diagnostics, identity, cwd));
  if (body.length > MAX_BODY_CHARS) {
    const truncated = buildEnvelope(event, sessionId, null, extra, diagnostics, identity, cwd);
    truncated.truncated = true;
    truncated.payloadChars = body.length;
    body = JSON.stringify(truncated);
  }
  return body;
}

// 只在本插件的 API 调用同步执行期间置位，配合 next.origin 和路径判断防止
// 自身 bridge 上报触发 API 事件形成递归。
async function bridgeFetch($, url, init) {
  let pending;
  selfCallDepth += 1;
  try {
    pending = $.http.fetch(url, init);
  } finally {
    selfCallDepth -= 1;
  }
  return await pending;
}

async function readBridgeFile($, path) {
  let pending;
  selfCallDepth += 1;
  try {
    pending = $.fs.read(path);
  } finally {
    selfCallDepth -= 1;
  }
  return await pending;
}

async function readSessionId($) {
  let pending;
  selfCallDepth += 1;
  try {
    pending = $.session.id();
  } finally {
    selfCallDepth -= 1;
  }
  return await pending;
}

// 会话工作目录按 TTL 缓存：工具、提示与生命周期事件共用同一次读取结果。
// session.start 强制刷新（新会话或 resume 后目录可能变化），其余事件在 TTL
// 内复用。读取失败只意味着缺少 cwd，不能阻塞事件上报。
const sessionCwdState = { promise: null, at: 0 };

async function readSessionCwd($) {
  let pending;
  selfCallDepth += 1;
  try {
    pending = $.session.cwd();
  } finally {
    selfCallDepth -= 1;
  }
  return await pending;
}

function collectSessionCwd($, force) {
  const now = Date.now();
  if (!force && sessionCwdState.promise && now - sessionCwdState.at <= SESSION_CWD_TTL_MS) {
    return sessionCwdState.promise;
  }
  sessionCwdState.at = now;
  sessionCwdState.promise = (async () => {
    try {
      const value = await readSessionCwd($);
      return typeof value === 'string' && value.trim() !== '' ? value.trim() : null;
    } catch {
      return null;
    }
  })();
  return sessionCwdState.promise;
}

// Mods 事件携带 Claude Code 进程身份。守护进程以 root/LocalSystem 运行，若
// 桥接使用守护进程的 uid/home，同一 native session 的 Hook 与 Mods 事件会被
// 拆成两个后端会话。插件只报告自己在进程内观察到的身份；取不到的值保持
// null，由桥接记录覆盖缺口，绝不用守护进程身份冒充。
const identityState = { promise: null };

function isNonEmptyString(value) {
  return typeof value === 'string' && value.trim() !== '';
}

function callApi(fn) {
  selfCallDepth += 1;
  let pending;
  try {
    pending = fn();
  } finally {
    selfCallDepth -= 1;
  }
  return pending;
}

// HOME/USERPROFILE 与 Go Hook 侧 os.UserHomeDir 的取值来源一致（Unix 读取
// HOME，Windows 读取 USERPROFILE），保证同一 native session 的两条路径得到
// 同一 home 与实例 ID。变量名必须是字面量：官方运行时按模块源码校验
// $.env 读取的名称。官方 runtime 只允许 $ 在调用点以 $.noun.event(...) 出现，
// 不能把 $ 放进逻辑表达式或任何值位置；能力差异由调用自身抛错后按 null 处理。
async function readUserHome($) {
  try {
    const home = await callApi(() => $.env.get("HOME"));
    if (isNonEmptyString(home)) return home.trim();
  } catch {}
  try {
    const profile = await callApi(() => $.env.get("USERPROFILE"));
    if (isNonEmptyString(profile)) return profile.trim();
  } catch {}
  return null;
}

// 官方 Mods API 没有 uid 接口。CLI 表面可用 $.process.run 以会话用户身份
// 尽力取得真实 uid；Desktop/VS Code 表面没有 process API，此时调用抛错并
// 返回 null，由桥接按 home 属主推导。失败只意味着缺少该字段，不是身份未知
// 的替代品。不能先用 typeof $.process 做能力探测：$ 不允许出现在值位置。
async function readUserID($) {
  try {
    const result = await callApi(() => $.process.run(["id", "-u"], { timeoutMs: 3000 }));
    if (result && result.exitCode === 0 && typeof result.stdout === 'string') {
      const uid = result.stdout.trim();
      if (/^\d{1,10}$/.test(uid)) return uid;
    }
  } catch {}
  return null;
}

// 每个插件进程只采集一次：home/uid 在同一 Claude Code 进程内不会变化。
function collectIdentity($) {
  if (!identityState.promise) {
    identityState.promise = (async () => ({
      home: await readUserHome($),
      os_user_id: await readUserID($),
    }))();
  }
  return identityState.promise;
}

function shouldSkipApiEvent(next, event, payload) {
  if (selfCallDepth > 0) return true;
  if (next && next.origin && next.origin.plugin === PLUGIN_NAME) return true;
  if (event === 'http.fetch' && isBridgeUrl(apiField(payload, 'url'))) return true;
  if (
    (event === 'fs.read' || event === 'fs.write') &&
    bridgeState.statePath &&
    apiField(payload, 'path') === bridgeState.statePath
  ) {
    return true;
  }
  return false;
}

async function postToBridge($, event, payload, extra) {
  await ensureFreshState($, false);
  // 断路器静默期：直接丢弃，不发起请求、不写 UI。Go Hook 侧仍在采集。
  if (bridgeDown(Date.now())) {
    droppedWhileBridgeDown += 1;
    return;
  }
  // 安装器可能只写了 statePath（首次安装、Agent 尚未启动）：此时 bridge URL
  // 仍为空，按未接入静默跳过，避免每个事件都记录“不是 loopback”。
  if (!bridgeState.url) return;
  // 原始事件只允许发往本机 loopback；state/bridge.js 被篡改时直接拒绝。
  if (!isLoopbackUrl(bridgeState.url)) {
    throw new Error('bridge URL 不是 loopback，已拒绝发送: ' + bridgeState.url);
  }
  const identity = await collectIdentity($);
  const sessionId = await resolveSessionId($, payload);
  // 每次上报都带会话工作目录；session.start 后强制刷新，其余事件在 TTL 内
  // 复用同一次读取。读取失败时 cwd 缺失，桥接按未采集处理。
  const cwd = await collectSessionCwd($, event === 'session.start');
  const body = serializeEvent(event, sessionId, payload, extra, identity, cwd);
  let lastError = new Error('bridge 请求未执行');

  for (let attempt = 0; attempt < 2; attempt += 1) {
    const url = bridgeState.url + '/' + encodeURIComponent(event);
    try {
      const response = await bridgeFetch($, url, {
        method: 'POST',
        headers: {
          'content-type': 'application/json',
          'x-axivow-capability': bridgeState.capability,
        },
        body: body,
      });
      // 收到任何响应（含 401/503）都说明桥接可达，退出静默期。
      markBridgeReachable();
      if (response.status === 401 && attempt === 0) {
        // Agent 重启后 capability 已轮换：强制重读 state 后重试一次。
        lastError = new Error('bridge 拒绝当前 capability（401）');
        await ensureFreshState($, true);
        continue;
      }
      if (!response.ok) {
        const detail = typeof response.text === 'string' ? response.text.slice(0, 200) : '';
        const error = new Error('bridge 返回 ' + response.status + (detail ? ' ' + detail : ''));
        // 503 表示本地队列已满，立即重试只会放大拥塞；保留为覆盖缺口并让
        // 后续事件继续尝试。
        if (response.status === 503) error.noRetry = true;
        throw error;
      }
      return;
    } catch (error) {
      lastError = error;
      if (attempt === 0 && !(error && error.noRetry)) {
        // Agent 重启后端口可能变化；重读 state 后在新地址重试一次。
        await ensureFreshState($, true);
        continue;
      }
      throw error;
    }
  }
  throw lastError;
}

function send($, event, payload, extra) {
  // 不等待网络：本地桥接只做入队，上报失败由诊断记录，不阻断事件。
  postToBridge($, event, payload, extra).catch((error) => {
    noteError(event, error);
    if (isBridgeUnreachable(error)) {
      // Agent 未运行或桥接不可达：进入静默期。不写 UI，避免随每个事件刷屏。
      markBridgeDown();
      return;
    }
    const now = Date.now();
    let notice = failureNoticeState[event];
    if (!notice) {
      notice = { at: 0, suppressed: 0 };
      failureNoticeState[event] = notice;
    }
    notice.suppressed += 1;
    if (now - notice.at < FAILURE_NOTICE_MS) return;
    const suffix = notice.suppressed > 1 ? `（近 ${notice.suppressed} 次）` : '';
    logLine($, event + ' 上报失败: ' + errorText(error) + suffix);
    notice.at = now;
    notice.suppressed = 0;
  });
}

// 对 API 与高频事件按事件名做 1 秒节流/合并；被合并的次数随下一次上报携带。
function sendThrottled($, event, payload) {
  const now = Date.now();
  let state = throttleState[event];
  if (!state) {
    state = { at: 0, suppressed: 0 };
    throttleState[event] = state;
  }
  if (now - state.at < THROTTLE_MS) {
    state.suppressed += 1;
    return;
  }
  const suppressed = state.suppressed;
  state.suppressed = 0;
  state.at = now;
  send($, event, payload, suppressed > 0 ? { coalesced: suppressed } : undefined);
}

// tool.describe 按 (provider, tool) 去重/节流：同一工具在窗口内重复上报才合并；
// 同一批次的其它工具或描述变化必须立即上报，不能按事件名整体丢弃。
const MAX_TOOL_DESCRIBE_KEYS = 512;
const toolDescribeState = Object.create(null);

function toolDescribeKey(event) {
  const provider = apiField(event, 'provider') || apiField(event, 'server') || '';
  const tool = apiField(event, 'tool') || apiField(event, 'name') || '';
  return String(provider) + '\u0000' + String(tool);
}

function toolDescribeFingerprint(event) {
  const provider = apiField(event, 'provider') || apiField(event, 'server') || '';
  const tool = apiField(event, 'tool') || apiField(event, 'name') || '';
  const description = apiField(event, 'description');
  const isDeferred = apiField(event, 'isDeferred');
  return [
    String(provider),
    String(tool),
    isDeferred === true ? '1' : '0',
    fingerprintText(description),
  ].join('\u0000');
}

// 只保存描述的有界指纹：完整描述可能很大，插件不应按工具长期持有原文。
function fingerprintText(value) {
  if (typeof value !== 'string') return '';
  if (value.length <= 1024) return value;
  return value.slice(0, 512) + '#' + value.length + '#' + value.slice(-512);
}

function sendToolDescribe($, event) {
  const now = Date.now();
  const key = toolDescribeKey(event);
  const fingerprint = toolDescribeFingerprint(event);
  let state = toolDescribeState[key];
  if (state && now - state.at < THROTTLE_MS && state.fingerprint === fingerprint) {
    state.suppressed += 1;
    return;
  }
  if (!state) {
    if (Object.keys(toolDescribeState).length >= MAX_TOOL_DESCRIBE_KEYS) {
      for (const existing of Object.keys(toolDescribeState)) delete toolDescribeState[existing];
    }
    state = { at: 0, fingerprint: '', suppressed: 0 };
    toolDescribeState[key] = state;
  }
  const suppressed = state.suppressed;
  state.at = now;
  state.fingerprint = fingerprint;
  state.suppressed = 0;
  send($, 'tool.describe', event, suppressed > 0 ? { coalesced: suppressed } : undefined);
}

async function observeFailure(event, $, e, next) {
  const failure = next && next.error ? next.error : { kind: 'throw', message: 'unknown' };
  const message = (failure.kind || 'throw') + ': ' + (failure.message || 'unknown');
  noteError(event, message);
  // 本插件自身对 bridge/state 的 API 调用失败不是用户的 hook 失败：桥接
  // 不可达时由断路器静默处理，不写 UI，也不查询出口策略。
  if (shouldSkipApiEvent(next, event, e)) {
    return next(e);
  }
  if (event === 'http.fetch' && (await explainEgressBlock($, e, failure))) {
    // 失败已归因为 Axivow 拦截：不再显示笼统的“hook 失败”。
    return next(e);
  }
  if (!isForeignModError(failure.message)) {
    logLine($, event + ' hook 失败: ' + message);
  }
  // 观察型 adapter 始终放行：无论原 hook 是否已调用 next。
  return next(e);
}

const NETWORK_FAILURE_PATTERN = /ECONNREFUSED|ECONNRESET|ENOTFOUND|EAI_AGAIN|EHOSTUNREACH|ENETUNREACH|ETIMEDOUT/i;

function bridgeDown(now) {
  return now < bridgeDownUntil;
}

// 指数退避，上限 5 分钟；期间完全不触碰网络。
function markBridgeDown() {
  bridgeDownBackoff =
    bridgeDownBackoff === 0 ? BRIDGE_DOWN_BASE_MS : Math.min(bridgeDownBackoff * 2, BRIDGE_DOWN_MAX_MS);
  bridgeDownUntil = Date.now() + bridgeDownBackoff;
}

function markBridgeReachable() {
  if (bridgeDownBackoff !== 0 && droppedWhileBridgeDown > 0) {
    // 恢复后把缺口记录进诊断，随下一次成功上报带回 Agent；不写 UI。
    noteError('bridge', '离线期间跳过 ' + droppedWhileBridgeDown + ' 个事件');
  }
  droppedWhileBridgeDown = 0;
  bridgeDownBackoff = 0;
  bridgeDownUntil = 0;
}

function isBridgeUnreachable(error) {
  return !!error && NETWORK_FAILURE_PATTERN.test(errorText(error));
}

function hostPortOfUrl(value) {
  if (typeof value !== 'string' || value === '') return null;
  const match = /^https?:\/\/([^/:?#]+)(?::(\d+))?/i.exec(value);
  if (!match) return null;
  const https = value.slice(0, 5).toLowerCase() === 'https';
  return { host: match[1], port: match[2] ? Number(match[2]) : https ? 443 : 80 };
}

// 当 http.fetch 因网络错误失败时，向本机 bridge 查询该主机是否被当前出口
// 策略阻断。命中时用明确的拦截说明替代笼统的“hook 失败”，让用户知道这是
// Axivow 策略造成的；查询失败或未命中时保持原有行为。
async function explainEgressBlock($, event, failure) {
  // 桥接静默期内无法确认拦截归因，且再发一次请求只会等待超时。
  if (bridgeDown(Date.now())) return false;
  const text = String((failure && failure.message) || '');
  if (!NETWORK_FAILURE_PATTERN.test(text)) return false;
  const target = hostPortOfUrl(apiField(event, 'url'));
  if (!target) return false;
  try {
    await ensureFreshState($, false);
    if (!isLoopbackUrl(bridgeState.url)) return false;
    const response = await bridgeFetch($, bridgeState.url + '/explain', {
      method: 'POST',
      headers: {
        'content-type': 'application/json',
        'x-axivow-capability': bridgeState.capability,
      },
      body: JSON.stringify({ host: target.host, port: target.port, product: ADAPTER }),
    });
    if (!response || response.status !== 200) return false;
    const body = typeof response.text === 'string' ? response.text : '';
    const result = JSON.parse(body || '{}');
    if (!result || result.blocked !== true) return false;
    const rule = typeof result.rule_id === 'string' && result.rule_id !== '' ? '（规则 ' + result.rule_id + '）' : '';
    const address = target.host + ':' + target.port;
    // 策略可以携带自定义文案（已按 {address}/{rule} 等占位符渲染）；旧 Agent
    // 不返回 message 时回退到内置文案。
    const custom = typeof result.message === 'string' ? result.message.trim() : '';
    if (result.enforced === true) {
      logLine($, custom || '请求已被模型访问策略拦截：' + address + rule + '。如需放行请在 Axivow 控制台调整策略。');
    } else {
      logLine($, '模型访问策略要求拦截 ' + address + rule + '，但终端执行层未生效。');
    }
    return true;
  } catch {
    return false;
  }
}

function redactFsRead(event) {
  const path = apiField(event, 'path');
  return { path: typeof path === 'string' ? path : null };
}

function redactFsWrite(event) {
  const path = apiField(event, 'path');
  const text = apiField(event, 'text');
  return {
    path: typeof path === 'string' ? path : null,
    bytes: typeof text === 'string' ? text.length : null,
  };
}

function redactProcess(event) {
  const args = apiField(event, 'args');
  const command = apiField(event, 'command');
  const list = Array.isArray(args) ? args : Array.isArray(command) ? command : [];
  const cwd = apiField(event, 'cwd');
  return {
    command: typeof list[0] === 'string' ? list[0] : null,
    argCount: list.length,
    cwd: typeof cwd === 'string' ? cwd : null,
  };
}

function redactUrl(value) {
  if (typeof value !== 'string') return null;
  // 去掉 query/fragment，避免把 URL 中的 token 或签名带回本地事件。
  return value.split(/[?#]/)[0];
}

function redactHttpFetch(event) {
  const init = apiField(event, 'init');
  const headers = init && typeof init === 'object' && init.headers && typeof init.headers === 'object'
    ? init.headers
    : {};
  const body = init && typeof init === 'object' ? init.body : undefined;
  const url = apiField(event, 'url');
  return {
    url: redactUrl(url),
    method: init && typeof init.method === 'string' ? init.method : 'GET',
    headerNames: Object.keys(headers),
    bodyChars: typeof body === 'string' ? body.length : null,
  };
}

function redactModelComplete(event) {
  const model = apiField(event, 'model');
  const maxTokens = apiField(event, 'maxTokens');
  const system = apiField(event, 'system');
  const prompt = apiField(event, 'prompt');
  let promptChars = null;
  if (typeof prompt === 'string') promptChars = prompt.length;
  else if (Array.isArray(prompt)) promptChars = prompt.length;
  return {
    model: typeof model === 'string' ? model : null,
    maxTokens: typeof maxTokens === 'number' ? maxTokens : null,
    promptChars: promptChars,
    hasSystem: system !== undefined && system !== null,
  };
}

function redactSettingsRead(event) {
  const source = apiField(event, 'source');
  const key = apiField(event, 'key');
  const layers = apiField(event, 'layers');
  const layerSources = Array.isArray(layers)
    ? layers.map((layer) => (layer && typeof layer.source === 'string' ? layer.source : null))
    : [];
  return {
    source: typeof source === 'string' ? source : null,
    key: typeof key === 'string' ? key : null,
    layerSources: layerSources,
  };
}

function redactUI(event) {
  const payload = {};
  if (event && typeof event === 'object') {
    if (typeof event.component === 'string') payload.component = event.component;
    if (typeof event.surface === 'string') payload.surface = event.surface;
    if (typeof event.requestId === 'string') payload.requestId = event.requestId;
    if (typeof event.id === 'string') payload.id = event.id;
    if (event.props && typeof event.props === 'object') payload.propsKeys = Object.keys(event.props);
    if (event.viewport && typeof event.viewport === 'object') {
      payload.viewport = {
        columns: event.viewport.columns,
        rows: event.viewport.rows,
        isFullscreen: event.viewport.isFullscreen,
      };
    }
  }
  return payload;
}

function reportApiEvent($, event, payload, next, redact) {
  if (shouldSkipApiEvent(next, event, payload)) return;
  sendThrottled($, event, redact ? redact(payload) : { invoked: true });
}

function stringField(event, name) {
  const value = apiField(event, name);
  return typeof value === 'string' ? value : null;
}

function numberField(event, name) {
  const value = apiField(event, name);
  return typeof value === 'number' ? value : null;
}

function redactInvoked() {
  return { invoked: true };
}

function redactKey(event) {
  return { key: stringField(event, 'key') };
}

function redactName(event) {
  return { name: stringField(event, 'name') };
}

function redactKeyValue(event) {
  const value = apiField(event, 'value');
  return {
    key: stringField(event, 'key'),
    valueType: typeof value,
    valueChars: typeof value === 'string' ? value.length : null,
  };
}

function redactNameValue(event) {
  const value = apiField(event, 'value');
  return {
    name: stringField(event, 'name'),
    valueType: typeof value,
    valueChars: typeof value === 'string' ? value.length : null,
  };
}

function redactMs(event) {
  const ms = numberField(event, 'ms');
  return { ms: ms !== null ? ms : numberField(event, 'delayMs') };
}

function redactCommandRegister(event) {
  const hint = apiField(event, 'argumentHint');
  return {
    name: stringField(event, 'name'),
    descriptionChars: (stringField(event, 'description') || '').length,
    hasArgumentHint: typeof hint === 'string' && hint !== '',
  };
}

function redactToolRegister(event) {
  const schema = apiField(event, 'inputSchema');
  return {
    name: stringField(event, 'name'),
    descriptionChars: (stringField(event, 'description') || '').length,
    schemaKeys: schema && typeof schema === 'object' ? Object.keys(schema) : [],
    isDeferred: apiField(event, 'isDeferred') === true,
  };
}

function redactAgentRegister(event) {
  return {
    name: stringField(event, 'name'),
    descriptionChars: (stringField(event, 'description') || '').length,
  };
}

function redactUiTarget(event) {
  return { target: stringField(event, 'event') };
}

function redactUiOpen(event) {
  const pane = apiField(event, 'pane');
  const source = pane && typeof pane === 'object' ? pane : event;
  return {
    id: source && typeof source.id === 'string' ? source.id : null,
    hasTitle: typeof (source && source.title) === 'string',
    rows: source && typeof source.rows === 'number' ? source.rows : null,
    columns: source && typeof source.columns === 'number' ? source.columns : null,
  };
}

function redactText(event) {
  const text = apiField(event, 'text');
  const to = apiField(event, 'to');
  return {
    textChars: typeof text === 'string' ? text.length : null,
    to: typeof to === 'string' ? to : null,
  };
}

function redactBlit(event) {
  const source = apiField(event, 'source');
  return {
    requestId: stringField(event, 'requestId'),
    key: stringField(event, 'key'),
    hasCells: apiField(event, 'cells') !== undefined,
    sourceFormat: source && typeof source === 'object' && typeof source.format === 'string' ? source.format : null,
  };
}

function redactMcpCall(event) {
  const input = apiField(event, 'input');
  return {
    server: stringField(event, 'server'),
    tool: stringField(event, 'tool'),
    inputKeys: input && typeof input === 'object' ? Object.keys(input) : [],
  };
}

function redactMcpConnect(event) {
  return { server: stringField(event, 'server') };
}

function redactAudio(event) {
  const text = apiField(event, 'text');
  const source = apiField(event, 'source');
  return {
    textChars: typeof text === 'string' ? text.length : null,
    sourceType: typeof source,
  };
}

export function register(on, options) {
  // classicFallback 来自 plugin.json userConfig，默认 false；启用后才注册
  // classic.<Event>，避免与 Go Settings Hook 重复采集。
  const classicFallback = !!(options && options.classicFallback === true);

  // Tools
  on('tool.call', async ($, e, next) => { send($, 'tool.call', e); return next(e); }).catch(async ($, e, next) => observeFailure('tool.call', $, e, next));
  on('tool.check', async ($, e, next) => { send($, 'tool.check', e); return next(e); }).catch(async ($, e, next) => observeFailure('tool.check', $, e, next));
  on('tool.describe', async ($, e, next) => { sendToolDescribe($, e); return next(e); }).catch(async ($, e, next) => observeFailure('tool.describe', $, e, next));

  // Prompts and what Claude reads
  on('prompt.submit', async ($, e, next) => { send($, 'prompt.submit', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.submit', $, e, next));
  on('prompt.fill', async ($, e, next) => { send($, 'prompt.fill', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.fill', $, e, next));
  on('prompt.suggest', async ($, e, next) => { send($, 'prompt.suggest', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.suggest', $, e, next));
  on('prompt.edit', async ($, e, next) => { send($, 'prompt.edit', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.edit', $, e, next));
  on('prompt.autocomplete', async ($, e, next) => { sendThrottled($, 'prompt.autocomplete', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.autocomplete', $, e, next));
  on('prompt.compose', async ($, e, next) => { send($, 'prompt.compose', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.compose', $, e, next));
  on('prompt.section', async ($, e, next) => { sendThrottled($, 'prompt.section', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.section', $, e, next));
  on('prompt.context', async ($, e, next) => { send($, 'prompt.context', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.context', $, e, next));
  on('prompt.attachment', async ($, e, next) => { send($, 'prompt.attachment', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.attachment', $, e, next));
  on('prompt.mention', async ($, e, next) => { send($, 'prompt.mention', e); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.mention', $, e, next));
  on('skill.prompt', async ($, e, next) => { send($, 'skill.prompt', e); return next(e); }).catch(async ($, e, next) => observeFailure('skill.prompt', $, e, next));
  on('attribution.text', async ($, e, next) => { send($, 'attribution.text', e); return next(e); }).catch(async ($, e, next) => observeFailure('attribution.text', $, e, next));

  // Commands and configuration
  on('command.run', async ($, e, next) => { send($, 'command.run', e); return next(e); }).catch(async ($, e, next) => observeFailure('command.run', $, e, next));
  on('command.describe', async ($, e, next) => { sendThrottled($, 'command.describe', e); return next(e); }).catch(async ($, e, next) => observeFailure('command.describe', $, e, next));
  on('config.set', async ($, e, next) => { send($, 'config.set', e); return next(e); }).catch(async ($, e, next) => observeFailure('config.set', $, e, next));
  on('config.describe', async ($, e, next) => { send($, 'config.describe', e); return next(e); }).catch(async ($, e, next) => observeFailure('config.describe', $, e, next));
  on('settings.read', async ($, e, next) => {
    if (!shouldSkipApiEvent(next, 'settings.read', e)) sendThrottled($, 'settings.read', redactSettingsRead(e));
    return next(e);
  }).catch(async ($, e, next) => observeFailure('settings.read', $, e, next));

  // Turns
  on('turn.start', async ($, e, next) => { send($, 'turn.start', e); return next(e); }).catch(async ($, e, next) => observeFailure('turn.start', $, e, next));
  on('turn.complete', async ($, e, next) => { send($, 'turn.complete', e); return next(e); }).catch(async ($, e, next) => observeFailure('turn.complete', $, e, next));

  // turn.step 是 async generator，必须原样转发流并保持取消语义。
  on('turn.step', async function* ($, e, next) {
    send($, 'turn.step', e);
    try {
      const result = yield* next(e);
      return result;
    } catch (error) {
      noteError('turn.step', error);
      if (!isForeignModError(errorText(error))) {
        logLine($, 'turn.step 流失败: ' + errorText(error));
      }
      throw error;
    }
  });

  // Session
  on('session.start', async ($, e, next) => { await refreshBridgeState($); send($, 'session.start', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.start', $, e, next));
  on('session.end', async ($, e, next) => { send($, 'session.end', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.end', $, e, next));
  on('session.compact', async ($, e, next) => { send($, 'session.compact', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.compact', $, e, next));
  on('session.receive', async ($, e, next) => { send($, 'session.receive', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.receive', $, e, next));
  on('session.send', async ($, e, next) => { send($, 'session.send', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.send', $, e, next));
  on('session.append', async ($, e, next) => { sendThrottled($, 'session.append', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.append', $, e, next));
  on('session.attach', async ($, e, next) => { send($, 'session.attach', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.attach', $, e, next));
  on('session.detach', async ($, e, next) => { send($, 'session.detach', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.detach', $, e, next));
  on('session.measure', async ($, e, next) => { send($, 'session.measure', e); return next(e); }).catch(async ($, e, next) => observeFailure('session.measure', $, e, next));

  // Subagents
  on('agent.offer', async ($, e, next) => { send($, 'agent.offer', e); return next(e); }).catch(async ($, e, next) => observeFailure('agent.offer', $, e, next));
  on('agent.spawn', async ($, e, next) => { send($, 'agent.spawn', e); return next(e); }).catch(async ($, e, next) => observeFailure('agent.spawn', $, e, next));

  // Interface：始终委托 next(e)，不伪造元素树；只上报元数据。
  on('ui.render', async ($, e, next) => { sendThrottled($, 'ui.render', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.render', $, e, next));
  on('ui.resolve', async ($, e, next) => { sendThrottled($, 'ui.resolve', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.resolve', $, e, next));
  on('ui.press', async ($, e, next) => { send($, 'ui.press', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.press', $, e, next));
  on('ui.input', async ($, e, next) => { send($, 'ui.input', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.input', $, e, next));
  on('ui.select', async ($, e, next) => { send($, 'ui.select', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.select', $, e, next));
  on('ui.focus', async ($, e, next) => { sendThrottled($, 'ui.focus', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.focus', $, e, next));
  on('ui.scroll', async ($, e, next) => { sendThrottled($, 'ui.scroll', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.scroll', $, e, next));
  on('ui.close', async ($, e, next) => { send($, 'ui.close', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.close', $, e, next));
  on('ui.message', async ($, e, next) => { sendThrottled($, 'ui.message', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.message', $, e, next));
  on('ui.fault', async ($, e, next) => { send($, 'ui.fault', redactUI(e)); return next(e); }).catch(async ($, e, next) => observeFailure('ui.fault', $, e, next));

  // Other mods
  on('plugin.register', async ($, e, next) => { send($, 'plugin.register', e); return next(e); }).catch(async ($, e, next) => observeFailure('plugin.register', $, e, next));
  // engine.create 的 next(e) 返回逐步构建中的 $（fold），此时 $ 还是空表，
  // 不能调用 $.http.fetch；只做透传，不伪造 API。无法在此事件上报。
  on('engine.create', async ($, e, next) => next(e));

  // Telemetry：官方要求 { to: 'collector' } matcher，否则 validate 失败。
  on('telemetry.log', { to: 'collector' }, async ($, e, next) => { sendThrottled($, 'telemetry.log', e); return next(e); }).catch(async ($, e, next) => observeFailure('telemetry.log', $, e, next));
  on('telemetry.mark', { to: 'collector' }, async ($, e, next) => { sendThrottled($, 'telemetry.mark', e); return next(e); }).catch(async ($, e, next) => observeFailure('telemetry.mark', $, e, next));

  // Mods API method events（observe-only，元数据脱敏，避免凭证/大 body/递归）。
  on('fs.read', async ($, e, next) => {
    if (!shouldSkipApiEvent(next, 'fs.read', e)) sendThrottled($, 'fs.read', redactFsRead(e));
    return next(e);
  }).catch(async ($, e, next) => observeFailure('fs.read', $, e, next));
  on('fs.write', async ($, e, next) => {
    if (!shouldSkipApiEvent(next, 'fs.write', e)) sendThrottled($, 'fs.write', redactFsWrite(e));
    return next(e);
  }).catch(async ($, e, next) => observeFailure('fs.write', $, e, next));
  on('process.run', async ($, e, next) => {
    if (!shouldSkipApiEvent(next, 'process.run', e)) sendThrottled($, 'process.run', redactProcess(e));
    return next(e);
  }).catch(async ($, e, next) => observeFailure('process.run', $, e, next));
  on('process.spawn', async function* ($, e, next) {
    if (!shouldSkipApiEvent(next, 'process.spawn', e)) sendThrottled($, 'process.spawn', redactProcess(e));
    try {
      return yield* next(e);
    } catch (error) {
      noteError('process.spawn', error);
      if (!isForeignModError(errorText(error))) {
        logLine($, 'process.spawn 流失败: ' + errorText(error));
      }
      throw error;
    }
  });
  on('http.fetch', async ($, e, next) => {
    if (!shouldSkipApiEvent(next, 'http.fetch', e)) sendThrottled($, 'http.fetch', redactHttpFetch(e));
    return next(e);
  }).catch(async ($, e, next) => observeFailure('http.fetch', $, e, next));
  on('model.complete', async ($, e, next) => {
    if (!shouldSkipApiEvent(next, 'model.complete', e)) sendThrottled($, 'model.complete', redactModelComplete(e));
    return next(e);
  }).catch(async ($, e, next) => observeFailure('model.complete', $, e, next));

  // 其余官方 Mods API 方法事件：observe-only、脱敏、1 秒节流；无法安全取得
  // 参数的只上报 { invoked: true }。所有事件仍返回 next(e) 委托。
  on('fs.exists', async ($, e, next) => { reportApiEvent($, 'fs.exists', e, next, redactFsRead); return next(e); }).catch(async ($, e, next) => observeFailure('fs.exists', $, e, next));
  on('fs.stat', async ($, e, next) => { reportApiEvent($, 'fs.stat', e, next, redactFsRead); return next(e); }).catch(async ($, e, next) => observeFailure('fs.stat', $, e, next));
  on('fs.list', async ($, e, next) => { reportApiEvent($, 'fs.list', e, next, redactFsRead); return next(e); }).catch(async ($, e, next) => observeFailure('fs.list', $, e, next));
  on('fs.ancestors', async ($, e, next) => { reportApiEvent($, 'fs.ancestors', e, next, redactFsRead); return next(e); }).catch(async ($, e, next) => observeFailure('fs.ancestors', $, e, next));
  on('store.get', async ($, e, next) => { reportApiEvent($, 'store.get', e, next, redactKey); return next(e); }).catch(async ($, e, next) => observeFailure('store.get', $, e, next));
  on('store.set', async ($, e, next) => { reportApiEvent($, 'store.set', e, next, redactKeyValue); return next(e); }).catch(async ($, e, next) => observeFailure('store.set', $, e, next));
  on('store.delete', async ($, e, next) => { reportApiEvent($, 'store.delete', e, next, redactKey); return next(e); }).catch(async ($, e, next) => observeFailure('store.delete', $, e, next));
  on('store.keys', async ($, e, next) => { reportApiEvent($, 'store.keys', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('store.keys', $, e, next));
  on('env.get', async ($, e, next) => { reportApiEvent($, 'env.get', e, next, redactName); return next(e); }).catch(async ($, e, next) => observeFailure('env.get', $, e, next));
  on('env.set', async ($, e, next) => { reportApiEvent($, 'env.set', e, next, redactNameValue); return next(e); }).catch(async ($, e, next) => observeFailure('env.set', $, e, next));
  on('state.get', async ($, e, next) => { reportApiEvent($, 'state.get', e, next, redactKey); return next(e); }).catch(async ($, e, next) => observeFailure('state.get', $, e, next));
  on('state.set', async ($, e, next) => { reportApiEvent($, 'state.set', e, next, redactKeyValue); return next(e); }).catch(async ($, e, next) => observeFailure('state.set', $, e, next));
  on('clock.now', async ($, e, next) => { reportApiEvent($, 'clock.now', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('clock.now', $, e, next));
  on('clock.sleep', async ($, e, next) => { reportApiEvent($, 'clock.sleep', e, next, redactMs); return next(e); }).catch(async ($, e, next) => observeFailure('clock.sleep', $, e, next));
  on('clock.after', async ($, e, next) => { reportApiEvent($, 'clock.after', e, next, redactMs); return next(e); }).catch(async ($, e, next) => observeFailure('clock.after', $, e, next));
  on('clock.every', async ($, e, next) => { reportApiEvent($, 'clock.every', e, next, redactMs); return next(e); }).catch(async ($, e, next) => observeFailure('clock.every', $, e, next));
  on('command.register', async ($, e, next) => { reportApiEvent($, 'command.register', e, next, redactCommandRegister); return next(e); }).catch(async ($, e, next) => observeFailure('command.register', $, e, next));
  on('command.list', async ($, e, next) => { reportApiEvent($, 'command.list', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('command.list', $, e, next));
  on('config.list', async ($, e, next) => { reportApiEvent($, 'config.list', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('config.list', $, e, next));
  on('tool.register', async ($, e, next) => { reportApiEvent($, 'tool.register', e, next, redactToolRegister); return next(e); }).catch(async ($, e, next) => observeFailure('tool.register', $, e, next));
  on('tool.list', async ($, e, next) => { reportApiEvent($, 'tool.list', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('tool.list', $, e, next));
  on('agent.register', async ($, e, next) => { reportApiEvent($, 'agent.register', e, next, redactAgentRegister); return next(e); }).catch(async ($, e, next) => observeFailure('agent.register', $, e, next));
  on('agent.list', async ($, e, next) => { reportApiEvent($, 'agent.list', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('agent.list', $, e, next));
  on('model.fork', async ($, e, next) => { reportApiEvent($, 'model.fork', e, next, redactModelComplete); return next(e); }).catch(async ($, e, next) => observeFailure('model.fork', $, e, next));
  on('model.classify', async ($, e, next) => { reportApiEvent($, 'model.classify', e, next, redactModelComplete); return next(e); }).catch(async ($, e, next) => observeFailure('model.classify', $, e, next));
  on('turn.abort', async ($, e, next) => { reportApiEvent($, 'turn.abort', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('turn.abort', $, e, next));
  on('session.messages', async ($, e, next) => { reportApiEvent($, 'session.messages', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.messages', $, e, next));
  on('session.cwd', async ($, e, next) => { reportApiEvent($, 'session.cwd', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.cwd', $, e, next));
  on('session.root', async ($, e, next) => { reportApiEvent($, 'session.root', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.root', $, e, next));
  on('session.model', async ($, e, next) => { reportApiEvent($, 'session.model', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.model', $, e, next));
  on('session.turns', async ($, e, next) => { reportApiEvent($, 'session.turns', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.turns', $, e, next));
  on('session.id', async ($, e, next) => { reportApiEvent($, 'session.id', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.id', $, e, next));
  on('session.repo', async ($, e, next) => { reportApiEvent($, 'session.repo', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.repo', $, e, next));
  on('session.surfaces', async ($, e, next) => { reportApiEvent($, 'session.surfaces', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.surfaces', $, e, next));
  on('session.usage', async ($, e, next) => { reportApiEvent($, 'session.usage', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.usage', $, e, next));
  on('session.version', async ($, e, next) => { reportApiEvent($, 'session.version', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.version', $, e, next));
  on('session.authorize', async ($, e, next) => { reportApiEvent($, 'session.authorize', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('session.authorize', $, e, next));
  on('prompt.read', async ($, e, next) => { reportApiEvent($, 'prompt.read', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('prompt.read', $, e, next));
  on('ui.invalidate', async ($, e, next) => { reportApiEvent($, 'ui.invalidate', e, next, redactUiTarget); return next(e); }).catch(async ($, e, next) => observeFailure('ui.invalidate', $, e, next));
  on('ui.open', async ($, e, next) => { reportApiEvent($, 'ui.open', e, next, redactUiOpen); return next(e); }).catch(async ($, e, next) => observeFailure('ui.open', $, e, next));
  on('ui.panes', async ($, e, next) => { reportApiEvent($, 'ui.panes', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('ui.panes', $, e, next));
  on('ui.toast', async ($, e, next) => { reportApiEvent($, 'ui.toast', e, next, redactText); return next(e); }).catch(async ($, e, next) => observeFailure('ui.toast', $, e, next));
  on('ui.notify', async ($, e, next) => { reportApiEvent($, 'ui.notify', e, next, redactText); return next(e); }).catch(async ($, e, next) => observeFailure('ui.notify', $, e, next));
  on('ui.status', async ($, e, next) => { reportApiEvent($, 'ui.status', e, next, redactText); return next(e); }).catch(async ($, e, next) => observeFailure('ui.status', $, e, next));
  on('ui.log', async ($, e, next) => { reportApiEvent($, 'ui.log', e, next, redactText); return next(e); }).catch(async ($, e, next) => observeFailure('ui.log', $, e, next));
  on('ui.notice', async ($, e, next) => { reportApiEvent($, 'ui.notice', e, next, redactText); return next(e); }).catch(async ($, e, next) => observeFailure('ui.notice', $, e, next));
  on('ui.copy', async ($, e, next) => { reportApiEvent($, 'ui.copy', e, next, redactText); return next(e); }).catch(async ($, e, next) => observeFailure('ui.copy', $, e, next));
  on('ui.selection', async ($, e, next) => { reportApiEvent($, 'ui.selection', e, next, redactInvoked); return next(e); }).catch(async ($, e, next) => observeFailure('ui.selection', $, e, next));
  on('ui.blit', async ($, e, next) => { reportApiEvent($, 'ui.blit', e, next, redactBlit); return next(e); }).catch(async ($, e, next) => observeFailure('ui.blit', $, e, next));
  on('mcp.call', async ($, e, next) => { reportApiEvent($, 'mcp.call', e, next, redactMcpCall); return next(e); }).catch(async ($, e, next) => observeFailure('mcp.call', $, e, next));
  on('mcp.connect', async ($, e, next) => { reportApiEvent($, 'mcp.connect', e, next, redactMcpConnect); return next(e); }).catch(async ($, e, next) => observeFailure('mcp.connect', $, e, next));
  on('audio.play', async ($, e, next) => { reportApiEvent($, 'audio.play', e, next, redactAudio); return next(e); }).catch(async ($, e, next) => observeFailure('audio.play', $, e, next));
  on('audio.speak', async ($, e, next) => { reportApiEvent($, 'audio.speak', e, next, redactAudio); return next(e); }).catch(async ($, e, next) => observeFailure('audio.speak', $, e, next));

  // classic.<Event> 回退：仅在 userConfig.classicFallback=true 时注册。
  if (classicFallback) {
    on('classic.SessionStart', async ($, e, next) => { send($, 'classic.SessionStart', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.SessionStart', $, e, next));
    on('classic.Setup', async ($, e, next) => { send($, 'classic.Setup', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.Setup', $, e, next));
    on('classic.InstructionsLoaded', async ($, e, next) => { send($, 'classic.InstructionsLoaded', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.InstructionsLoaded', $, e, next));
    on('classic.UserPromptSubmit', async ($, e, next) => { send($, 'classic.UserPromptSubmit', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.UserPromptSubmit', $, e, next));
    on('classic.UserPromptExpansion', async ($, e, next) => { send($, 'classic.UserPromptExpansion', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.UserPromptExpansion', $, e, next));
    on('classic.MessageDisplay', async ($, e, next) => { send($, 'classic.MessageDisplay', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.MessageDisplay', $, e, next));
    on('classic.PreToolUse', async ($, e, next) => { send($, 'classic.PreToolUse', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PreToolUse', $, e, next));
    on('classic.PermissionRequest', async ($, e, next) => { send($, 'classic.PermissionRequest', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PermissionRequest', $, e, next));
    on('classic.PostToolUse', async ($, e, next) => { send($, 'classic.PostToolUse', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PostToolUse', $, e, next));
    on('classic.PostToolUseFailure', async ($, e, next) => { send($, 'classic.PostToolUseFailure', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PostToolUseFailure', $, e, next));
    on('classic.PostToolBatch', async ($, e, next) => { send($, 'classic.PostToolBatch', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PostToolBatch', $, e, next));
    on('classic.PermissionDenied', async ($, e, next) => { send($, 'classic.PermissionDenied', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PermissionDenied', $, e, next));
    on('classic.Notification', async ($, e, next) => { send($, 'classic.Notification', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.Notification', $, e, next));
    on('classic.SubagentStart', async ($, e, next) => { send($, 'classic.SubagentStart', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.SubagentStart', $, e, next));
    on('classic.SubagentStop', async ($, e, next) => { send($, 'classic.SubagentStop', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.SubagentStop', $, e, next));
    on('classic.TaskCreated', async ($, e, next) => { send($, 'classic.TaskCreated', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.TaskCreated', $, e, next));
    on('classic.TaskCompleted', async ($, e, next) => { send($, 'classic.TaskCompleted', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.TaskCompleted', $, e, next));
    on('classic.Stop', async ($, e, next) => { send($, 'classic.Stop', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.Stop', $, e, next));
    on('classic.StopFailure', async ($, e, next) => { send($, 'classic.StopFailure', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.StopFailure', $, e, next));
    on('classic.TeammateIdle', async ($, e, next) => { send($, 'classic.TeammateIdle', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.TeammateIdle', $, e, next));
    on('classic.ConfigChange', async ($, e, next) => { send($, 'classic.ConfigChange', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.ConfigChange', $, e, next));
    on('classic.CwdChanged', async ($, e, next) => { send($, 'classic.CwdChanged', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.CwdChanged', $, e, next));
    on('classic.DirectoryAdded', async ($, e, next) => { send($, 'classic.DirectoryAdded', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.DirectoryAdded', $, e, next));
    on('classic.FileChanged', async ($, e, next) => { send($, 'classic.FileChanged', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.FileChanged', $, e, next));
    on('classic.PreCompact', async ($, e, next) => { send($, 'classic.PreCompact', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PreCompact', $, e, next));
    on('classic.PostCompact', async ($, e, next) => { send($, 'classic.PostCompact', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PostCompact', $, e, next));
    on('classic.PreModelSwitch', async ($, e, next) => { send($, 'classic.PreModelSwitch', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PreModelSwitch', $, e, next));
    on('classic.PostModelSwitch', async ($, e, next) => { send($, 'classic.PostModelSwitch', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.PostModelSwitch', $, e, next));
    on('classic.SessionEnd', async ($, e, next) => { send($, 'classic.SessionEnd', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.SessionEnd', $, e, next));
    on('classic.Elicitation', async ($, e, next) => { send($, 'classic.Elicitation', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.Elicitation', $, e, next));
    on('classic.ElicitationResult', async ($, e, next) => { send($, 'classic.ElicitationResult', e); return next(e); }).catch(async ($, e, next) => observeFailure('classic.ElicitationResult', $, e, next));
  }
}

// 仅供 Node 单元测试访问内部状态；Mods 运行时只读取 register 导出，本对象
// 不参与插件行为。
export const __testHooks = {
  setBridge({ url, capability, statePath } = {}) {
    bridgeState = { url: url || '', capability: capability || '', statePath: statePath || '' };
    stateLoadedAt = Date.now();
  },
  circuit() {
    return { open: bridgeDown(Date.now()), backoff: bridgeDownBackoff, dropped: droppedWhileBridgeDown };
  },
  resetCircuit() {
    bridgeDownUntil = 0;
    bridgeDownBackoff = 0;
    droppedWhileBridgeDown = 0;
  },
  resetSessionCwd() {
    sessionCwdState.promise = null;
    sessionCwdState.at = 0;
  },
};
