import dayjs from 'dayjs';
import type { RuntimeAlert, RuntimeAlertScope } from '@/services/axivow/alerts';

export type AlertMeta = {
  label: string;
  color: string;
  /** 只在无法确认效果/状态时给出，提醒不要把未知当成安全。 */
  note?: string;
};

export const alertStatusMeta: Record<string, AlertMeta> = {
  open: { label: '待处理', color: 'red' },
  triaged: { label: '已分诊', color: 'blue' },
  remediation_requested: { label: '已请求修复', color: 'gold' },
  accepted_risk: { label: '接受风险', color: 'purple' },
  false_positive: { label: '误报', color: 'default' },
  resolved: { label: '已解决', color: 'green' },
};

export const alertSeverityMeta: Record<string, AlertMeta> = {
  critical: { label: '严重', color: 'red' },
  high: { label: '高危', color: 'volcano' },
  medium: { label: '中危', color: 'orange' },
  low: { label: '低危', color: 'cyan' },
  info: { label: '提示', color: 'default' },
};

/**
 * effect_status 描述策略决定的落地程度。enforced 才能表达“已生效”；
 * emitted_* 只代表决定已写出、端点未回执；not_applied/unknown 一律不声称安全。
 */
export const alertEffectMeta: Record<string, AlertMeta> = {
  enforced: { label: '已生效', color: 'green' },
  emitted_deny: {
    label: '已写出阻断（未回执）',
    color: 'gold',
    note: '端点只确认已写出阻断决定，没有生效回执，不能视为已拦截。',
  },
  emitted_block: {
    label: '已写出阻断（未回执）',
    color: 'gold',
    note: '端点只确认已写出阻断决定，没有生效回执，不能视为已拦截。',
  },
  emitted_redact: {
    label: '已写出改写（未回执）',
    color: 'gold',
    note: '端点只确认已写出改写决定，没有生效回执。',
  },
  emitted_rewrite: {
    label: '已写出改写（未回执）',
    color: 'gold',
    note: '端点只确认已写出改写决定，没有生效回执。',
  },
  observed: { label: '仅观察', color: 'blue' },
  not_applied: {
    label: '策略未应用',
    color: 'orange',
    note: '检测已命中，但策略决定未应用到运行时；工具是否执行必须依据工具返回，不能据此判定未执行。',
  },
  failed: { label: '执行失败', color: 'red' },
};

export const unknownEffectMeta: AlertMeta = {
  label: '效果未确认',
  color: 'orange',
  note: '端点未回报可识别的执行效果，不代表已拦截或安全。',
};

export function effectMeta(status?: string): AlertMeta {
  if (!status || status === 'unknown') return unknownEffectMeta;
  return (
    alertEffectMeta[status] ?? {
      ...unknownEffectMeta,
      label: `${status}（未识别）`,
    }
  );
}

/** 策略动作的中文表达；原始值保留在 title 中供技术核查。 */
export const decisionActionLabels: Record<string, string> = {
  block: '阻断',
  deny: '阻断',
  would_block: '建议阻断（未应用）',
  redact: '改写',
  would_redact: '建议改写（未应用）',
  allow: '允许',
  detected: '仅检测',
  observe: '观察',
};

export function decisionActionLabel(action?: string) {
  if (!action) return '未上报';
  return decisionActionLabels[action] ?? action;
}

/** 端点回执的落地状态；未知值不声称已生效。 */
export function executionStatusLabel(status?: string) {
  if (!status) return '未上报';
  return effectMeta(status).label;
}

export function statusMeta(status?: string): AlertMeta {
  if (!status) return { label: '状态未知', color: 'default' };
  return (
    alertStatusMeta[status] ?? {
      label: `${status}（未识别）`,
      color: 'default',
    }
  );
}

export function severityMeta(severity?: string): AlertMeta {
  if (!severity) return { label: '严重度未知', color: 'default' };
  return alertSeverityMeta[severity] ?? { label: severity, color: 'default' };
}

/** AI Agent 产品名可读映射；未知产品保留原值，缺失返回空串由调用方补“未提供”。 */
export const alertProductLabels: Record<string, string> = {
  'claude-code': 'Claude Code',
  codex: 'Codex',
  cursor: 'Cursor',
  kilocode: 'Kilo Code',
  cline: 'Cline',
  hermes: 'Hermes',
  openclaw: 'OpenClaw',
  qoder: 'Qoder',
  'qoder-cn': 'Qoder CN',
  workbuddy: 'WorkBuddy',
};

export function agentProductLabel(product?: string): string {
  const value = product?.trim();
  if (!value) return '';
  return alertProductLabels[value] ?? value;
}

export type AlertConclusionTone = 'success' | 'warning' | 'info' | 'error';

export type AlertConclusion = {
  title: string;
  description: string;
  tone: AlertConclusionTone;
};

/**
 * 顶部结论条：只按 decision_action 说清实际结果；缺失时按 effect_status
 * 说明“执行结果未确认”，不编造阻断或改写。
 */
export function conclusionMeta(
  alert: Pick<
    RuntimeAlert,
    'decision_action' | 'control_point' | 'effect_status'
  >,
): AlertConclusion {
  const point = alert.control_point?.trim();
  switch (alert.decision_action) {
    case 'denied':
      return {
        title: '已阻断',
        description: point
          ? `Axivow 在 ${point} 阻止了该操作。`
          : 'Axivow 已阻止该操作，控制点未上报。',
        tone: 'success',
      };
    case 'would_block':
      return {
        title: '未实际阻断',
        description: '策略当前为观察模式，已记录命中但未阻止。',
        tone: 'warning',
      };
    case 'redacted':
      return {
        title: '已改写',
        description: point
          ? `Axivow 在 ${point} 改写了命中内容。`
          : 'Axivow 已改写命中内容，控制点未上报。',
        tone: 'success',
      };
    case 'would_redact':
      return {
        title: '未实际改写（观察模式）',
        description: '策略当前为观察模式，已记录命中但未改写。',
        tone: 'warning',
      };
    default: {
      const effect = alert.effect_status
        ? effectMeta(alert.effect_status).label
        : '';
      return {
        title: '执行结果未确认',
        description: effect
          ? `未上报可识别的策略动作；端点回报执行状态为“${effect}”。`
          : '未上报可识别的策略动作与执行结果。',
        tone: 'info',
      };
    }
  }
}

/** 列表“执行结果”短文案：与详情结论条同源，但去掉解释性后缀。 */
export const alertResultShortLabels: Record<string, string> = {
  denied: '已阻断',
  would_block: '未实际阻断',
  redacted: '已改写',
  would_redact: '未实际改写',
};

const conclusionToneColors: Record<AlertConclusionTone, string> = {
  success: 'green',
  warning: 'gold',
  info: 'blue',
  error: 'red',
};

/**
 * 列表执行结果：有可识别的 decision_action 时用短文案（与结论条同源）；
 * 缺失或未识别时回退 effect_status，未知状态显示“效果未确认”。
 */
export function resultMeta(
  alert: Pick<
    RuntimeAlert,
    'decision_action' | 'control_point' | 'effect_status'
  >,
): AlertMeta {
  const short = alert.decision_action
    ? alertResultShortLabels[alert.decision_action]
    : undefined;
  if (!short) {
    // 旧告警没有 decision_action 时，not_applied 也不能表述成“未执行”：
    // 它只说明决定未应用，不能证明工具调用没有发生。
    if (alert.effect_status === 'not_applied') {
      return { label: '执行结果未知', color: 'orange' };
    }
    return effectMeta(alert.effect_status);
  }
  return {
    label: short,
    color: conclusionToneColors[conclusionMeta(alert).tone],
  };
}

export function scopeValue(
  scope: RuntimeAlertScope | undefined,
  key:
    | 'endpoint_id'
    | 'session_id'
    | 'runtime_session_id'
    | 'agent_product'
    | 'os_user_id',
) {
  const value = scope?.[key];
  return typeof value === 'string' && value ? value : '';
}

export function formatAlertTime(value?: string) {
  if (!value) return '—';
  const time = dayjs(value);
  return time.isValid() ? time.format('YYYY-MM-DD HH:mm:ss') : value;
}

/** 列表用短时间，减少行高；完整时间仍在详情中。 */
export function formatAlertTimeShort(value?: string) {
  if (!value) return '—';
  const time = dayjs(value);
  return time.isValid() ? time.format('MM-DD HH:mm') : value;
}

/**
 * 优先用后端内部 Session UUID 下钻到会话 trace；原生 session_id 只用于展示，
 * 不能拼进 /runtime/sessions/:id（否则 404）。没有内部 ID 时退回终端会话。
 */
export function traceLink(scope?: RuntimeAlertScope) {
  const runtimeSessionId = scopeValue(scope, 'runtime_session_id');
  if (runtimeSessionId) {
    return {
      to: `/runtime/sessions/${encodeURIComponent(runtimeSessionId)}`,
      label: '查看会话 trace',
    };
  }
  const endpointId = scopeValue(scope, 'endpoint_id');
  if (endpointId) {
    return {
      to: `/runtime/sessions/terminals/${encodeURIComponent(endpointId)}`,
      label: '查看终端会话',
    };
  }
  return null;
}

/**
 * 告警列表里的会话标识：优先内部 Session UUID（与 trace 路由一致），没有时
 * 退回原生 session_id。两者都缺失表示事件未能关联到会话，不能当作已关联。
 */
export function alertSession(scope?: RuntimeAlertScope) {
  const runtimeSessionId = scopeValue(scope, 'runtime_session_id');
  const nativeSessionId = scopeValue(scope, 'session_id');
  const id = runtimeSessionId || nativeSessionId;
  if (!id) {
    return { id: '', label: '未关联', link: null };
  }
  return {
    id,
    label: `${id.slice(0, 8)}…`,
    link: traceLink(scope),
  };
}

export function triageStatusOptions() {
  return [
    { value: 'open', label: '待处理' },
    { value: 'triaged', label: '已分诊' },
    { value: 'remediation_requested', label: '请求修复' },
    { value: 'accepted_risk', label: '接受风险' },
    { value: 'false_positive', label: '标记误报' },
    { value: 'resolved', label: '标记已解决' },
  ];
}

export type PolicyModeTone = 'success' | 'warning' | 'info';

export type PolicyModeMeta = {
  /** 策略运行模式，例如「观察模式」「拦截模式」。 */
  modeLabel: string;
  /** 实际执行影响，例如「未阻断」「已阻断」。 */
  actionLabel: string;
  tone: PolicyModeTone;
  note: string;
};

/**
 * 列表和详情共用的策略模式表达。观察模式下的命中只记录、不阻断；
 * 缺少 decision_action 时保持“未确认”，不能把缺失当成放行或阻断。
 */
export function policyModeMeta(
  alert: Pick<RuntimeAlert, 'decision_action' | 'effect_status'>,
): PolicyModeMeta {
  switch (alert.decision_action) {
    case 'denied':
      return {
        modeLabel: '拦截模式',
        actionLabel: '已阻断',
        tone: 'success',
        note: '策略在控制点返回阻断决定；端点回执与工具返回仍需分别核查。',
      };
    case 'would_block':
      return {
        modeLabel: '观察模式',
        actionLabel: '未阻断',
        tone: 'warning',
        note: '策略记录了命中，但没有发出阻断；操作是否已经执行必须依据工具返回。',
      };
    case 'redacted':
      return {
        modeLabel: '改写模式',
        actionLabel: '已改写',
        tone: 'success',
        note: '策略改写了命中内容；不代表后续动作已停止。',
      };
    case 'would_redact':
      return {
        modeLabel: '观察模式',
        actionLabel: '未改写',
        tone: 'warning',
        note: '策略记录了命中，但没有改写内容；需结合工具返回核查后续影响。',
      };
    default: {
      const effect = effectMeta(alert.effect_status);
      return {
        modeLabel: '策略模式未上报',
        actionLabel: '执行影响未确认',
        tone: 'info',
        note:
          effect.note ??
          '端点未上报可识别的策略动作，不能据此判断已阻断或已放行。',
      };
    }
  }
}

export type ExecutionReviewTone = 'success' | 'warning' | 'default' | 'error';

export type ExecutionReviewMeta = {
  label: string;
  tone: ExecutionReviewTone;
  note: string;
  /** 是否值得触发会话结果读取（存在工具调用且尚未阻断）。 */
  reviewable: boolean;
};

const TOOL_CONTROL_POINTS = new Set([
  'PreToolUse',
  'PermissionRequest',
  'PostToolUse',
  'PostToolUseFailure',
]);

/**
 * 列表阶段的执行结果只能表达“待核查”。列表不读取会话 trace，
 * 因此除“执行前已阻断”或“该控制点不存在工具调用”外，一律不能声称已执行或未执行。
 */
export function executionReviewMeta(
  alert: Pick<
    RuntimeAlert,
    'control_point' | 'decision_action' | 'effect_status'
  >,
): ExecutionReviewMeta {
  const controlPoint = alert.control_point?.trim();
  if (!controlPoint) {
    return {
      label: '执行结果待核查',
      tone: 'warning',
      note: '告警未上报控制点，无法判断是否存在工具调用；未读取工具返回不代表未执行。',
      reviewable: false,
    };
  }
  if (!TOOL_CONTROL_POINTS.has(controlPoint)) {
    return {
      label:
        controlPoint === 'UserPromptSubmit'
          ? '输入阶段无工具调用'
          : '该控制点无工具调用',
      tone: 'default',
      note:
        controlPoint === 'UserPromptSubmit'
          ? '告警来自用户输入提交阶段，不存在工具调用或工具返回；不能据此判断某个工具已执行。'
          : `告警来自 ${controlPoint}，该控制点不存在工具调用与工具返回。`,
      reviewable: false,
    };
  }
  if (
    alert.decision_action === 'denied' &&
    (controlPoint === 'PreToolUse' || controlPoint === 'PermissionRequest')
  ) {
    return {
      label: '已阻断，无工具回执',
      tone: 'success',
      note: '策略在工具执行前阻断该调用；后续动作是否发生仍以会话事件为准。',
      reviewable: false,
    };
  }
  const effectNote = effectMeta(alert.effect_status).note;
  return {
    label: '工具执行结果待核查',
    tone: 'warning',
    note:
      effectNote ??
      '尚未读取工具返回；无法确认后续风险动作是否执行，也不能把未回执当作未执行。',
    reviewable: true,
  };
}

/** AI 判定为恶意且研判成功；失败、不可判定和未研判都不计入。 */
export function isMaliciousJudgment(
  judgment: RuntimeAlert['judgment'],
): boolean {
  return judgment?.status === 'succeeded' && judgment.verdict === 'malicious';
}
