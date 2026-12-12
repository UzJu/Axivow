import { getIntl } from '@umijs/max';
import type {
  SessionTrace,
  TraceEvent,
  TraceProfile,
} from '@/services/axivow/runtime';

function msg(
  key: string,
  defaultMessage: string,
  values?: Record<string, string | number>,
) {
  return getIntl().formatMessage(
    { id: `pages.runtime.alerts.evidence.${key}`, defaultMessage },
    values,
  );
}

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
  | 'reported_interrupted'
  | 'reported_empty'
  | 'reported_restricted'
  | 'ambiguous_result';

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

/**
 * 会话级研判告警没有单一控制点或工具调用：后端 protection_id 为
 * runtime.ai-context，或检测命中对象明确为会话上下文。
 */
export function isSessionLevelAlert(alert: {
  protection_id?: string;
  detection?: { hit_object?: string } | null;
}): boolean {
  return (
    alert.protection_id === 'runtime.ai-context' ||
    alert.detection?.hit_object === '会话上下文'
  );
}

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
  // 不同产品对工具结果使用不同别名：Claude 用 tool_response，DSH 用
  // tool_result。两者同等处理，不能因为命名不同把结果误报成“未采集”。
  const response =
    fields.tool_response !== undefined
      ? fields.tool_response
      : fields.tool_result;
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
    // DSH 的工具结果是消息内容块数组；只拼接 text 块。
    if (Array.isArray(object.content)) {
      const text = object.content
        .map((block) =>
          block && typeof block === 'object'
            ? textValue((block as Fields).text)
            : '',
        )
        .filter(Boolean)
        .join('\n');
      if (text) return text;
    }
    return Object.keys(object).length ? JSON.stringify(response, null, 2) : '';
  }
  return textValue(fields.error);
}

type ToolStatus = 'ok' | 'error' | 'interrupted' | 'unknown';

/**
 * 工具结果的失败状态只依据结构化证据解释：tool_status、显式中断标记或
 * 产品声明的 tool_end 事件名。不能用内容里是否出现 failure 字样推断。
 */
function toolStatusOf(
  event: TraceEvent,
  endStatuses: Map<string, string>,
): ToolStatus {
  const fields = fieldsOf(event);
  const status = textValue(fields.tool_status).toLowerCase();
  if (status === 'ok') return 'ok';
  if (status === 'error' || status === 'failed') return 'error';
  if (
    status === 'interrupted' ||
    status === 'cancelled' ||
    status === 'canceled'
  ) {
    return 'interrupted';
  }
  if (fields.interrupted === true || fields.is_interrupt === true) {
    return 'interrupted';
  }
  if (event.native_event_name.toLowerCase().includes('failure')) return 'error';
  if (textValue(fields.error)) return 'error';
  // 事件本身不带状态时，使用 Trace Profile 为该结束事件声明的 end_status，
  // 与后端会话投影使用同一语义；声明的状态不是推断。
  const declared = endStatuses.get(event.native_event_name);
  if (declared === 'ok' || declared === 'error' || declared === 'interrupted') {
    return declared;
  }
  return 'unknown';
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
  const hasResult =
    'tool_response' in fields || 'tool_result' in fields || 'output' in fields;
  return (
    !hasResult &&
    !('tool_input' in fields) &&
    typeof fields.tool_name === 'string'
  );
}

type ToolEvent = {
  event: TraceEvent;
  via: 'native_tool_id' | 'tool_use_id' | 'call_id';
};

function eventToolId(event: TraceEvent): ToolEvent['via'] | undefined {
  const fields = fieldsOf(event);
  if (textValue(fields.tool_use_id)) return 'tool_use_id';
  if (textValue(event.native_tool_id)) return 'native_tool_id';
  if (textValue(fields.call_id)) return 'call_id';
  return undefined;
}

function toolIdOf(event: TraceEvent): string {
  const via = eventToolId(event);
  const fields = fieldsOf(event);
  if (via === 'tool_use_id') return textValue(fields.tool_use_id);
  if (via === 'native_tool_id') return textValue(event.native_tool_id);
  if (via === 'call_id') return textValue(fields.call_id);
  return '';
}

type ToolMatch =
  | { kind: 'found'; match: ToolEvent }
  | { kind: 'ambiguous' }
  | { kind: 'none' };

/**
 * 按工具 ID 与 run 身份匹配。同一 call id 在不同 run 里是不同调用；只有
 * run 缺失且候选来自多个 run 时才返回 ambiguous，绝不任取第一个。
 */
function findToolEvent(
  events: TraceEvent[],
  names: Set<string>,
  toolUseId: string,
  runID: string,
): ToolMatch {
  const candidates: ToolEvent[] = [];
  for (const event of events) {
    if (!names.has(event.native_event_name)) continue;
    const via = eventToolId(event);
    if (via && toolIdOf(event) === toolUseId) candidates.push({ event, via });
  }
  if (candidates.length === 0) return { kind: 'none' };
  if (runID) {
    const exact = candidates.filter(
      (candidate) => textValue(candidate.event.session_run_id) === runID,
    );
    if (exact.length === 1) return { kind: 'found', match: exact[0] };
    if (exact.length > 1) return { kind: 'ambiguous' };
    return { kind: 'none' };
  }
  const runs = new Set(
    candidates.map((candidate) => textValue(candidate.event.session_run_id)),
  );
  if (candidates.length > 1 && runs.size > 1) return { kind: 'ambiguous' };
  return { kind: 'found', match: candidates[0] };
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

/** Trace Profile 为工具结束事件声明的终态；与后端会话投影同源。 */
export function profileToolEndStatuses(
  profiles: TraceProfile[] | undefined,
  agentProduct?: string,
): Map<string, string> {
  const statuses = new Map<string, string>();
  for (const profile of profiles ?? []) {
    if (
      agentProduct &&
      profile.agent_product &&
      profile.agent_product !== agentProduct
    ) {
      continue;
    }
    for (const event of profile.events ?? []) {
      if (event.role === 'tool_end' && event.end_status) {
        statuses.set(event.name, event.end_status);
      }
    }
  }
  return statuses;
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
  /** 会话级 AI 研判告警：没有单一控制点和工具调用。 */
  sessionLevel?: boolean;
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
 * 不根据策略动作、检测命中或缺失事件推断执行结果。
 */
export function resolveExecutionEvidence({
  observation,
  trace,
  traceRequested,
  traceLoading,
  traceFailed,
  canReadSensitive,
  controlPoint,
  sessionLevel,
}: ExecutionEvidenceInput): ExecutionEvidence {
  const fields = fieldsOf(observation);
  const toolUseId =
    textValue(fields.tool_use_id) || textValue(observation?.native_tool_id);
  const base = {
    toolUseId,
    resultText: '',
    truncated: trace?.events_truncated === true,
  };

  if (sessionLevel && !toolUseId && !controlPoint) {
    return {
      ...base,
      kind: 'not_applicable',
      label: msg('sessionLevel.label', '不适用（会话级研判）'),
      tone: 'default',
      description: msg(
        'sessionLevel.note',
        '该告警来自会话级 AI 研判，没有单一控制点、工具调用或工具返回。',
      ),
    };
  }
  // 证据事件本身携带 tool_use_id 时，即使控制点不是工具事件（例如会话级
  // 告警回填的 SessionEnd），也应按证据事件解析工具返回，不能声称不存在
  // tool_use_id。
  if (controlPoint && !TOOL_CONTROL_POINTS.has(controlPoint) && !toolUseId) {
    return {
      ...base,
      kind: 'not_applicable',
      label: msg('notApplicable.label', '该控制点没有工具调用'),
      tone: 'default',
      description:
        controlPoint === 'UserPromptSubmit'
          ? msg(
              'notApplicable.promptNote',
              '告警来自 UserPromptSubmit：Axivow 在用户输入提交阶段返回策略决定，不存在工具调用、tool_use_id 或工具返回。这里不需要关联工具结果，也不能据此判断某个工具已执行或未执行。',
            )
          : msg(
              'notApplicable.note',
              '告警来自 {controlPoint}，该控制点不是工具调用，证据事件也没有携带工具标识；工具证据以下方证据事件为准，不据此判断某个工具是否执行。',
              { controlPoint },
            ),
    };
  }
  if (!toolUseId) {
    return {
      ...base,
      kind: 'no_tool_id',
      label: msg('noToolId.label', '—'),
      tone: 'default',
      description: msg(
        'noToolId.note',
        '证据事件未携带 tool_use_id 或 native_tool_id。',
      ),
    };
  }
  if (traceFailed) {
    return {
      ...base,
      kind: 'trace_failed',
      label: msg('traceFailed.label', '会话结果读取失败'),
      tone: 'warning',
      description: msg(
        'traceFailed.note',
        '读取会话事件失败，无法确认工具是否回执；这不代表工具未执行，也不代表执行成功。',
      ),
    };
  }
  if (!traceRequested) {
    return {
      ...base,
      kind: 'not_requested',
      label: msg('notRequested.label', '执行结果未读取'),
      tone: 'default',
      description: msg(
        'notRequested.note',
        '告警已关联到具体 tool_use_id。读取会话事件后才能确认是否回执；未读取不代表未执行。',
      ),
    };
  }
  if (traceLoading || !trace) {
    return {
      ...base,
      kind: 'loading',
      label: msg('loading.label', '正在读取会话结果'),
      tone: 'default',
      description: msg(
        'loading.note',
        '正在读取会话事件，尚未确认工具是否回执。',
      ),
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
  const endStatuses = profileToolEndStatuses(
    trace.trace_profiles,
    trace.session.agent_product,
  );
  const events = trace.events ?? [];
  const runID =
    textValue(fields.session_run_id) || textValue(observation?.session_run_id);

  const resultMatch = findToolEvent(events, endNames, toolUseId, runID);
  if (resultMatch.kind === 'ambiguous') {
    return {
      ...base,
      kind: 'ambiguous_result',
      label: msg('ambiguousResult.label', '—'),
      tone: 'warning',
      description: msg(
        'ambiguousResult.note',
        '同一 native tool ID 出现在多个 run 中，而当前观测缺少可判定的 run 身份；不能任选其中一个结果，也不代表工具未执行。',
      ),
    };
  }
  if (resultMatch.kind === 'found') {
    const result = resultMatch.match;
    const resultText = toolResultText(result.event);
    const status = toolStatusOf(result.event, endStatuses);
    if (resultText) {
      if (status === 'error') {
        return {
          ...base,
          kind: 'reported_failure',
          label: msg('reportedFailure.label', '已采集工具失败返回'),
          tone: 'error',
          description: msg(
            'reportedFailure.note',
            '该内容来自会话中的工具结束事件且状态为失败；错误文本格式由客户端决定，不代表风险已被消除。',
          ),
          resultEvent: result.event,
          resultText,
          matchedVia: result.via,
        };
      }
      if (status === 'interrupted') {
        return {
          ...base,
          kind: 'reported_interrupted',
          label: msg('reportedInterrupted.label', '已采集工具中断返回'),
          tone: 'warning',
          description: msg(
            'reportedInterrupted.note',
            '该内容来自会话中的工具结束事件且状态为中断；内容可能不完整，不代表执行成功。',
          ),
          resultEvent: result.event,
          resultText,
          matchedVia: result.via,
        };
      }
      return {
        ...base,
        kind: 'reported',
        label:
          status === 'ok'
            ? msg('reported.label', '已采集工具返回')
            : msg('reported.unknownStatusLabel', '已采集工具返回（状态未知）'),
        tone: status === 'ok' ? 'success' : 'default',
        description:
          status === 'ok'
            ? msg(
                'reported.note',
                '该内容来自会话中的工具结束事件，证明客户端上报了工具返回；不代表风险已被消除。',
              )
            : msg(
                'reported.unknownStatusNote',
                '该内容来自会话中的工具结束事件，但事件没有给出可解释的成功/失败状态；不代表执行成功。',
              ),
        resultEvent: result.event,
        resultText,
        matchedVia: result.via,
      };
    }
    const restricted = contentRestricted(result.event, canReadSensitive);
    return {
      ...base,
      kind: restricted
        ? 'reported_restricted'
        : status === 'interrupted'
          ? 'reported_interrupted'
          : status === 'error'
            ? 'reported_failure'
            : 'reported_empty',
      label: restricted
        ? msg('reportedRestricted.label', '已采集 Post 事件，内容不可见')
        : status === 'interrupted'
          ? msg(
              'reportedInterruptedEmpty.label',
              '已采集 Post 事件，工具被中断',
            )
          : status === 'error'
            ? msg(
                'reportedFailureEmpty.label',
                '已采集 Post 事件，工具失败且无返回文本',
              )
            : msg('reportedEmpty.label', '已采集 Post 事件，缺少返回内容'),
      tone: status === 'error' ? 'error' : 'warning',
      description: restricted
        ? msg(
            'reportedRestricted.note',
            '已采集到工具结束事件，但当前账号没有 runtime:read_sensitive 权限，返回内容被过滤；这不代表执行成功或失败。',
          )
        : status === 'interrupted'
          ? msg(
              'reportedInterruptedEmpty.note',
              '已采集到工具结束事件且状态为中断：中断的工具没有完整返回；这不代表执行成功或失败。',
            )
          : status === 'error'
            ? msg(
                'reportedFailureEmpty.note',
                '已采集到工具结束事件且状态为失败，但事件没有携带可展示的返回文本；工具确实失败了，不代表风险已被消除。',
              )
            : msg(
                'reportedEmpty.note',
                '已采集到工具结束事件，但事件没有携带 tool_response / tool_result / error 内容；这不代表执行成功或失败。',
              ),
      resultEvent: result.event,
      resultText: '',
      matchedVia: result.via,
    };
  }

  const preMatch = findToolEvent(events, startNames, toolUseId, runID);
  const pre = preMatch.kind === 'found' ? preMatch.match : undefined;
  if (preMatch.kind === 'ambiguous') {
    return {
      ...base,
      kind: 'ambiguous_result',
      label: msg('ambiguousResult.label', '—'),
      tone: 'warning',
      description: msg(
        'ambiguousResult.preNote',
        '同一 native tool ID 出现在多个 run 中，而当前观测缺少可判定的 run 身份；不能任选其中一个结果。',
      ),
    };
  }
  if (base.truncated) {
    return {
      ...base,
      kind: 'truncated',
      label: msg('truncated.label', '—'),
      tone: 'warning',
      description: msg(
        'truncated.note',
        '会话事件已按最近窗口截断，无法确认该 tool_use_id 是否另有 Post 事件；未回执 ≠ 未执行，也不代表执行成功。',
      ),
    };
  }
  // 产品能力声明优先于“PreToolUse 已见”：即使看到 PreToolUse，产品没有
  // 工具结束事件时也不可能获得回执，必须明确说明是产品能力缺口。
  if (profiles.declared && profiles.toolEnd.size === 0) {
    return {
      ...base,
      kind: 'product_unsupported',
      label: msg('productUnsupported.label', '—'),
      tone: 'default',
      description: msg(
        'productUnsupported.note',
        '该 Agent 产品的 Trace Profile 未声明工具结束事件，无法获得工具执行结果；这不代表工具未执行，也不代表执行成功。',
      ),
    };
  }
  if (!profiles.declared) {
    return {
      ...base,
      kind: 'profile_unknown',
      label: msg('profileUnknown.label', '—'),
      tone: 'default',
      description: msg(
        'profileUnknown.note',
        '该产品未声明 Trace Profile，无法确认是否会回执工具结果；未回执 ≠ 未执行，也不代表执行成功。',
      ),
    };
  }
  if (pre || observation?.native_event_name === 'PreToolUse') {
    return {
      ...base,
      kind: 'pre_without_post',
      label: msg('preWithoutPost.label', '—'),
      tone: 'warning',
      description: msg(
        'preWithoutPost.note',
        '已看到 PreToolUse，但没有对应的 PostToolUse / PostToolUseFailure 事件。调用可能仍在执行、在权限阶段被拒绝（此类拒绝不触发失败事件）、客户端未上报或已超出事件窗口；未回执 ≠ 未执行，也不代表执行成功。',
      ),
      matchedVia: pre?.via,
    };
  }
  return {
    ...base,
    kind: 'not_reported',
    label: msg('notReported.label', '—'),
    tone: 'default',
    description: msg(
      'notReported.note',
      '没有找到该 tool_use_id 的工具结束事件。调用可能仍在执行、被权限拒绝、客户端未上报或已超出事件窗口；未回执 ≠ 未执行，也不代表执行成功。',
    ),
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
