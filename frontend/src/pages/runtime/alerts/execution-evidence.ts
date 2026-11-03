import type {
  SessionTrace,
  TraceEvent,
  TraceProfile,
} from '@/services/axivow/runtime';

/**
 * 工具执行证据状态。严格区分“产品不回执”“未回执”“已回执但无返回内容”
 * 与“已采集返回”，任何未知状态都不推断执行成功或未执行。
 */
export type ExecutionEvidenceKind =
  | 'loading'
  | 'not_requested'
  | 'trace_failed'
  | 'not_applicable'
  | 'no_tool_id'
  | 'truncated'
  | 'product_unsupported'
  | 'profile_unknown'
  | 'pre_without_post'
  | 'not_reported'
  | 'reported'
  | 'reported_failure'
  | 'reported_empty'
  | 'reported_restricted';

export type ExecutionEvidenceTone = 'success' | 'error' | 'warning' | 'default';

export type ExecutionEvidence = {
  kind: ExecutionEvidenceKind;
  label: string;
  tone: ExecutionEvidenceTone;
  description: string;
  resultEvent?: TraceEvent;
  resultText: string;
  toolUseId: string;
  /** 会话事件窗口被截断时，未找到结果不能断言“未回执”。 */
  truncated: boolean;
  matchedVia?: 'native_tool_id' | 'tool_use_id' | 'call_id';
};

type Fields = Record<string, unknown>;

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function fieldsOf(event?: TraceEvent): Fields {
  return (event?.normalized_fields as Fields | undefined) ?? {};
}

/** 工具返回的可展示文本；空对象/空数组视为没有内容，而不是 “{}”。 */
export function toolResultText(event?: TraceEvent): string {
  if (!event) return '';
  const fields = fieldsOf(event);
  const response = fields.tool_response;
  if (typeof response === 'string') return response;
  if (typeof response === 'number' || typeof response === 'boolean') {
    return String(response);
  }
  if (Array.isArray(response)) {
    return response.length ? JSON.stringify(response, null, 2) : '';
  }
  if (response && typeof response === 'object') {
    const object = response as Fields;
    const stdout = textValue(object.stdout);
    const stderr = textValue(object.stderr);
    if (stdout || stderr) return [stdout, stderr].filter(Boolean).join('\n');
    return Object.keys(object).length ? JSON.stringify(response, null, 2) : '';
  }
  return textValue(fields.error);
}

/**
 * 判断事件是否被后端敏感投影过滤。缺少 runtime:read_sensitive 权限时，
 * 后端会从 normalized_fields 移除 prompt / tool_input / tool_response，
 * 但 tool_use_id、tool_name、duration_ms 仍保留。不能把它误报成“没有返回内容”。
 */
function contentRestricted(
  event: TraceEvent,
  canReadSensitive: boolean,
): boolean {
  if (canReadSensitive) return false;
  const fields = fieldsOf(event);
  return (
    !('tool_response' in fields) &&
    !('tool_input' in fields) &&
    typeof fields.tool_name === 'string'
  );
}

type ToolEvent = {
  event: TraceEvent;
  via: 'native_tool_id' | 'tool_use_id' | 'call_id';
};

function eventToolId(event: TraceEvent): ToolEvent['via'] | undefined {
  const native = textValue(event.native_tool_id);
  if (native) return 'native_tool_id';
  const fields = fieldsOf(event);
  if (textValue(fields.tool_use_id)) return 'tool_use_id';
  if (textValue(fields.call_id)) return 'call_id';
  return undefined;
}

function toolIdOf(event: TraceEvent): string {
  const via = eventToolId(event);
  if (via === 'native_tool_id') return textValue(event.native_tool_id);
  const fields = fieldsOf(event);
  if (via === 'tool_use_id') return textValue(fields.tool_use_id);
  if (via === 'call_id') return textValue(fields.call_id);
  return '';
}

function findToolEvent(
  events: TraceEvent[],
  names: Set<string>,
  toolUseId: string,
): ToolEvent | undefined {
  for (const event of events) {
    if (!names.has(event.native_event_name)) continue;
    const via = eventToolId(event);
    if (via && toolIdOf(event) === toolUseId) return { event, via };
  }
  return undefined;
}

type ProfileRoles = {
  toolStart: Set<string>;
  toolEnd: Set<string>;
};

/**
 * 从 Trace Profile 读取产品的工具开始/结束事件名。Profile 是产品能力声明，
 * 与“端点已安装 Hook”是不同事实；这里只用它判断产品是否声明了工具结果事件。
 */
export function profileToolRoles(
  profiles: TraceProfile[] | undefined,
  agentProduct?: string,
): ProfileRoles & { declared: boolean } {
  const start = new Set<string>();
  const end = new Set<string>();
  let declared = false;
  for (const profile of profiles ?? []) {
    if (
      agentProduct &&
      profile.agent_product &&
      profile.agent_product !== agentProduct
    ) {
      continue;
    }
    declared = true;
    for (const event of profile.events ?? []) {
      if (event.role === 'tool_start') start.add(event.name);
      if (event.role === 'tool_end') end.add(event.name);
    }
  }
  return { toolStart: start, toolEnd: end, declared };
}

export type ExecutionEvidenceInput = {
  observation?: TraceEvent;
  trace?: SessionTrace;
  traceRequested: boolean;
  traceLoading: boolean;
  traceFailed: boolean;
  canReadSensitive: boolean;
  /** Alert's native control point; UserPromptSubmit/ConfigChange are not tool calls. */
  controlPoint?: string;
};

const TOOL_CONTROL_POINTS = new Set([
  'PreToolUse',
  'PermissionRequest',
  'PostToolUse',
  'PostToolUseFailure',
]);

const DEFAULT_TOOL_END = ['PostToolUse', 'PostToolUseFailure'];
const DEFAULT_TOOL_START = ['PreToolUse'];

/**
 * 解析告警关联工具执行的证据。只使用已观测事件与 Trace Profile 声明；
 * 不根据策略动作、规则命中或缺失事件推断执行结果。
 */
export function resolveExecutionEvidence({
  observation,
  trace,
  traceRequested,
  traceLoading,
  traceFailed,
  canReadSensitive,
  controlPoint,
}: ExecutionEvidenceInput): ExecutionEvidence {
  const fields = fieldsOf(observation);
  const toolUseId =
    textValue(fields.tool_use_id) || textValue(observation?.native_tool_id);
  const base = {
    toolUseId,
    resultText: '',
    truncated: trace?.events_truncated === true,
  };

  if (controlPoint && !TOOL_CONTROL_POINTS.has(controlPoint)) {
    return {
      ...base,
      kind: 'not_applicable',
      label: '该控制点没有工具调用',
      tone: 'default',
      description:
        controlPoint === 'UserPromptSubmit'
          ? '告警来自 UserPromptSubmit：Axivow 在用户输入提交阶段返回策略决定，不存在工具调用、tool_use_id 或工具返回。这里不需要关联工具结果，也不能据此判断某个工具已执行或未执行。'
          : `告警来自 ${controlPoint}，该控制点不是工具调用，不存在 tool_use_id 或工具返回；请在该控制点语义下理解执行结果。`,
    };
  }
  if (!toolUseId) {
    return {
      ...base,
      kind: 'no_tool_id',
      label: '缺少 tool_use_id，无法关联',
      tone: 'default',
      description:
        '该告警没有可用的 tool_use_id，无法按工具调用关联返回事件；这不代表工具未执行，也不代表执行成功。',
    };
  }
  if (traceFailed) {
    return {
      ...base,
      kind: 'trace_failed',
      label: '会话结果读取失败',
      tone: 'warning',
      description:
        '读取会话事件失败，无法确认工具是否回执；这不代表工具未执行，也不代表执行成功。',
    };
  }
  if (!traceRequested) {
    return {
      ...base,
      kind: 'not_requested',
      label: '执行结果未读取',
      tone: 'default',
      description:
        '告警已关联到具体 tool_use_id。读取会话事件后才能确认是否回执；未读取不代表未执行。',
    };
  }
  if (traceLoading || !trace) {
    return {
      ...base,
      kind: 'loading',
      label: '正在读取会话结果',
      tone: 'default',
      description: '正在读取会话事件，尚未确认工具是否回执。',
    };
  }

  const profiles = profileToolRoles(
    trace.trace_profiles,
    trace.session.agent_product,
  );
  const endNames = profiles.toolEnd.size
    ? profiles.toolEnd
    : new Set(DEFAULT_TOOL_END);
  const startNames = profiles.toolStart.size
    ? profiles.toolStart
    : new Set(DEFAULT_TOOL_START);
  const events = trace.events ?? [];

  const result = findToolEvent(events, endNames, toolUseId);
  if (result) {
    const resultText = toolResultText(result.event);
    const failure = result.event.native_event_name
      .toLowerCase()
      .includes('failure');
    if (resultText) {
      return {
        ...base,
        kind: failure ? 'reported_failure' : 'reported',
        label: failure ? '已采集工具失败返回' : '已采集工具返回',
        tone: failure ? 'error' : 'success',
        description: failure
          ? '该内容来自会话中的 PostToolUseFailure 事件，说明工具已开始执行并失败；错误文本格式由客户端决定，不代表风险已被消除。'
          : '该内容来自会话中的工具结束事件，证明客户端上报了工具返回；不代表风险已被消除。',
        resultEvent: result.event,
        resultText,
        matchedVia: result.via,
      };
    }
    const restricted = contentRestricted(result.event, canReadSensitive);
    const interrupted = fieldsOf(result.event).is_interrupt === true;
    return {
      ...base,
      kind: restricted ? 'reported_restricted' : 'reported_empty',
      label: restricted
        ? '已采集 Post 事件，内容不可见'
        : '已采集 Post 事件，缺少返回内容',
      tone: 'warning',
      description: restricted
        ? '已采集到工具结束事件，但当前账号没有 runtime:read_sensitive 权限，返回内容被过滤；这不代表执行成功或失败。'
        : interrupted
          ? '已采集到工具结束事件且 is_interrupt=true：工具被中断，事件没有携带 tool_response / error 内容；这不代表执行成功或失败。'
          : '已采集到工具结束事件，但事件没有携带 tool_response / error 内容；这不代表执行成功或失败。',
      resultEvent: result.event,
      resultText: '',
      matchedVia: result.via,
    };
  }

  const pre = findToolEvent(events, startNames, toolUseId);
  if (base.truncated) {
    return {
      ...base,
      kind: 'truncated',
      label: '事件窗口已截断，无法确认',
      tone: 'warning',
      description:
        '会话事件已按最近窗口截断，无法确认该 tool_use_id 是否另有 Post 事件；未回执 ≠ 未执行，也不代表执行成功。',
    };
  }
  // 产品能力声明优先于“PreToolUse 已见”：即使看到 PreToolUse，产品没有
  // 工具结束事件时也不可能获得回执，必须明确说明是产品能力缺口。
  if (profiles.declared && profiles.toolEnd.size === 0) {
    return {
      ...base,
      kind: 'product_unsupported',
      label: '产品不回执工具结果',
      tone: 'default',
      description:
        '该 Agent 产品的 Trace Profile 未声明工具结束事件，无法获得工具执行结果；这不代表工具未执行，也不代表执行成功。',
    };
  }
  if (!profiles.declared) {
    return {
      ...base,
      kind: 'profile_unknown',
      label: '产品能力未声明',
      tone: 'default',
      description:
        '该产品未声明 Trace Profile，无法确认是否会回执工具结果；未回执 ≠ 未执行，也不代表执行成功。',
    };
  }
  if (pre || observation?.native_event_name === 'PreToolUse') {
    return {
      ...base,
      kind: 'pre_without_post',
      label: 'PreToolUse 已见，未回执',
      tone: 'warning',
      description:
        '已看到 PreToolUse，但没有对应的 PostToolUse / PostToolUseFailure 事件。调用可能仍在执行、在权限阶段被拒绝（此类拒绝不触发失败事件）、客户端未上报或已超出事件窗口；未回执 ≠ 未执行，也不代表执行成功。',
      matchedVia: pre?.via,
    };
  }
  return {
    ...base,
    kind: 'not_reported',
    label: '未收到 Post 事件（未回执）',
    tone: 'default',
    description:
      '没有找到该 tool_use_id 的工具结束事件。调用可能仍在执行、被权限拒绝、客户端未上报或已超出事件窗口；未回执 ≠ 未执行，也不代表执行成功。',
  };
}

/** 标签色映射为 Ant Design Tag 的语义色。 */
export function evidenceTagColor(tone: ExecutionEvidenceTone): string {
  switch (tone) {
    case 'success':
      return 'success';
    case 'error':
      return 'error';
    case 'warning':
      return 'warning';
    default:
      return 'default';
  }
}

/** 用于短文案的关联方式说明。 */
export function matchedViaLabel(via?: ExecutionEvidence['matchedVia']): string {
  switch (via) {
    case 'native_tool_id':
      return 'native_tool_id';
    case 'tool_use_id':
      return 'tool_use_id';
    case 'call_id':
      return 'call_id';
    default:
      return '';
  }
}
