import { getIntl } from '@umijs/max';
import { productNames } from '@/components/AIInventory/model';

/**
 * SessionTrace 内部枚举值到用户文案的映射。
 * 后端枚举值只用于判断，不直接渲染；未知值用中性占位，不猜测含义。
 */

type Message = { id: string; defaultMessage: string };

function message(id: string, defaultMessage: string): Message {
  return { id: `component.sessionTrace.labels.${id}`, defaultMessage };
}

function format(entry: Message): string {
  return getIntl().formatMessage(entry);
}

function lookup(map: Record<string, Message>, value?: string): string {
  if (!value) return '—';
  return map[value.trim().toLowerCase()]
    ? format(map[value.trim().toLowerCase()])
    : '—';
}

const TRACE_STATUS: Record<string, Message> = {
  ok: message('status.ok', '完成'),
  success: message('status.ok', '完成'),
  error: message('status.error', '失败'),
  failed: message('status.error', '失败'),
  interrupted: message('status.interrupted', '已中断'),
  incomplete: message('status.incomplete', '不完整'),
  running: message('status.running', '进行中'),
  observed: message('status.observed', '已观测'),
  pending: message('status.pending', '待回执'),
  blocked: message('status.blocked', '已阻断'),
  active: message('status.running', '进行中'),
  resumed: message('status.running', '进行中'),
  ended: message('status.ended', '已结束'),
};

export function traceStatusLabel(status?: string): string {
  return lookup(TRACE_STATUS, status);
}

const TRACE_KIND: Record<string, Message> = {
  session: message('kind.session', '会话'),
  turn: message('kind.turn', '轮次'),
  tool: message('kind.tool', '工具'),
  subagent: message('kind.subagent', '子 Agent'),
  policy: message('kind.policy', '策略'),
  event: message('kind.event', '事件'),
  unknown: message('kind.unknown', '未知'),
};

export function traceKindLabel(kind?: string): string {
  return lookup(TRACE_KIND, kind);
}

const PROFILE_ROLE: Record<string, Message> = {
  session_start: message('role.sessionStart', '会话开始'),
  session_end: message('role.sessionEnd', '会话结束'),
  turn_start: message('role.turnStart', '轮次开始'),
  turn_end: message('role.turnEnd', '轮次结束'),
  tool_start: message('role.toolStart', '工具开始'),
  tool_end: message('role.toolEnd', '工具结束'),
  subagent_start: message('role.subagentStart', '子 Agent 开始'),
  subagent_end: message('role.subagentEnd', '子 Agent 结束'),
  point: message('role.point', '观测点'),
  decision: message('role.decision', '策略决定'),
};

export function profileEventRoleLabel(role?: string): string {
  return lookup(PROFILE_ROLE, role);
}

const PAIRING_CONFIDENCE: Record<string, Message> = {
  exact: message('pairing.exact', '精确配对'),
  inferred: message('pairing.inferred', '推断配对'),
  none: message('pairing.none', '未配对'),
};

export function pairingConfidenceLabel(confidence?: string): string {
  return lookup(PAIRING_CONFIDENCE, confidence);
}

const CAPABILITY_STATE: Record<string, Message> = {
  supported: message('capability.supported', '已支持'),
  unsupported: message('capability.unsupported', '不支持'),
  unknown: message('capability.unknown', '未知'),
  pending_review: message('capability.pendingReview', '待审核'),
  static_only: message('capability.staticOnly', '仅静态检查'),
  permission_denied: message('capability.permissionDenied', '无权限'),
  failed: message('capability.failed', '失败'),
  enabled: message('capability.enabled', '已启用'),
  disabled: message('capability.disabled', '未启用'),
};

export function capabilityStateLabel(state?: string): string {
  return lookup(CAPABILITY_STATE, state);
}

const POLICY_ACTION: Record<string, Message> = {
  block: message('action.block', '阻断'),
  deny: message('action.block', '阻断'),
  denied: message('action.block', '阻断'),
  would_block: message('action.wouldBlock', '建议阻断'),
  redact: message('action.redact', '改写'),
  redacted: message('action.redact', '改写'),
  would_redact: message('action.wouldRedact', '建议改写'),
  rewrite: message('action.redact', '改写'),
  allow: message('action.allow', '放行'),
  observe: message('action.observe', '观察'),
  observed: message('action.observe', '观察'),
  alert: message('action.alert', '告警'),
  detected: message('action.detected', '仅检测'),
  not_applied: message('action.notApplied', '未应用'),
};

export function tracePolicyActionLabel(action?: string): string {
  return lookup(POLICY_ACTION, action);
}

const SURFACE: Record<string, Message> = {
  cli: message('surface.cli', '命令行'),
  plugin: message('surface.plugin', '插件'),
  hook: message('surface.hook', 'Hook'),
  desktop: message('surface.desktop', '桌面端'),
  ide: message('surface.ide', 'IDE'),
};

export function surfaceLabel(surface?: string): string {
  return lookup(SURFACE, surface);
}

/** Agent 产品显示名；未知或缺失时保留产品标识或中性占位，不猜测。 */
export function agentProductLabel(product?: string): string {
  if (!product) return '—';
  return productNames[product] ?? product;
}
