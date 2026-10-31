// Axivow Claude Code Mods adapter（源码；安装时由 axivow-agent 生成等价 ES module）。
//
// 状态：unverified —— 尚未在真实 Claude Code Mods runtime 实机验证。
// 该插件只做观察：把 Mods 事件转发到本机 Agent 的 loopback bridge；
// 不保存策略/设备令牌，不直连 Backend，bridge 不可用时静默放行。
//
// 桥接协议（与 agent/internal/modsbridge 一致）：
//   POST <bridge.url>/<event>
//   请求头 x-axivow-capability: <capability>（服务端也接受 Authorization: Bearer）
//   body 为 JSON 对象，上限 1 MiB；服务端接受后返回 202。
// 安装后由插件同目录的 bridge.js 提供 { url, capability }（安装器生成）。

// @ts-expect-error bridge.js 由 axivow-agent 安装器在目标目录生成。
import { bridge } from './bridge.js';

export const name = 'axivow-claude-code-mods';
export const mode = 'observe' as const;

const TIMEOUT_MS = 500;

const EVENTS = [
  'turn.start', 'turn.step', 'turn.complete',
  'tool.call', 'tool.check', 'tool.describe',
  'session.start', 'session.end', 'session.compact',
  'session.append', 'session.attach', 'session.detach', 'session.measure',
  'prompt.submit', 'prompt.fill', 'prompt.suggest', 'prompt.edit',
  'prompt.context', 'prompt.section', 'prompt.attachment',
] as const;

export interface ModsApi {
  on?: (event: string, handler: (payload: unknown) => void) => void;
}

export function register(mods: ModsApi) {
  const send = async (event: string, payload: unknown) => {
    const request: RequestInit = {
      method: 'POST',
      headers: { 'content-type': 'application/json', 'x-axivow-capability': bridge.capability },
      body: JSON.stringify(payload ?? {}),
    };
    // 运行环境提供 AbortSignal.timeout 时，把单次 IPC 限制在 500 ms 内。
    if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.timeout === 'function') {
      request.signal = AbortSignal.timeout(TIMEOUT_MS);
    }
    try {
      await fetch(`${bridge.url}/${encodeURIComponent(event)}`, request);
    } catch {
      // observe-only：bridge 不可用时不阻断 Claude Code
    }
  };
  for (const event of EVENTS) {
    mods?.on?.(event, (payload) => void send(event, payload));
  }
  return { name, mode, events: EVENTS };
}

export default { name, register };
