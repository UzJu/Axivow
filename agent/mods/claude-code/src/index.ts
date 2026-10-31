// Axivow Claude Code Mods adapter（源码；安装时由 axivow-agent 生成等价 ES module）。
//
// 状态：unverified —— 尚未在真实 Claude Code Mods runtime 实机验证。
// 该插件只做观察：把 Mods 事件转发到本机 Agent 的 loopback bridge；
// 不保存策略/设备令牌，不直连 Backend，bridge 不可用时静默放行。
//
// 安装后由插件同目录的 bridge.js 提供 { url, capability }（安装器生成）。

export const name = 'axivow-claude-code-mods';
export const mode = 'observe' as const;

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

export function register(mods: ModsApi, bridge: { url: string; capability: string }) {
  const send = async (event: string, payload: unknown) => {
    try {
      await fetch(`${bridge.url}/${encodeURIComponent(event)}`, {
        method: 'POST',
        headers: { 'content-type': 'application/json', 'x-axivow-capability': bridge.capability },
        body: JSON.stringify(payload ?? {}),
      });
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
