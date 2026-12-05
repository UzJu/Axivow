import type { RuntimeAlert } from '@/services/axivow/alerts';
import type {
  AlertConversationPage,
  TraceEvent,
} from '@/services/axivow/runtime';
import type { ExecutionEvidence } from './execution-evidence';
import { judgmentDisplay } from './judgment-ui';
import { effectMeta, formatAlertTime, policyModeMeta } from './model';

export type AlertTimelineState =
  | 'observed'
  | 'pending'
  | 'missing'
  | 'warning'
  | 'error';

export type AlertTimelineNode = {
  key: string;
  label: string;
  title: string;
  detail?: string;
  time?: string;
  source?: string;
  state: AlertTimelineState;
  eventId?: string;
  toolUseId?: string;
};

export function timelineColor(state: AlertTimelineState): string {
  switch (state) {
    case 'observed':
      return 'green';
    case 'pending':
      return 'blue';
    case 'warning':
      return 'orange';
    case 'error':
      return 'red';
    default:
      return 'gray';
  }
}

function textValue(value: unknown): string {
  return typeof value === 'string' ? value : '';
}

function clip(value: string, limit = 180): string {
  const text = value.trim();
  return text.length > limit ? `${text.slice(0, limit)}…` : text;
}

function toolCallTitle(observation: TraceEvent | undefined): {
  title: string;
  detail: string;
  toolUseId: string;
} {
  const fields = observation?.normalized_fields ?? {};
  const tool = textValue(fields.tool_name) || '工具调用';
  const input =
    fields.tool_input && typeof fields.tool_input === 'object'
      ? (fields.tool_input as Record<string, unknown>)
      : {};
  const command = textValue(input.command) || textValue(fields.command);
  const path =
    textValue(input.file_path) ||
    textValue(input.path) ||
    textValue(fields.file_path);
  const prompt = textValue(fields.prompt);
  const payload =
    command ||
    path ||
    prompt ||
    (Object.keys(input).length ? JSON.stringify(input) : '');
  const cwd = textValue(fields.cwd);
  const toolUseId =
    textValue(fields.tool_use_id) || observation?.native_tool_id || '';
  return {
    title: `${tool}${payload ? ` · ${clip(payload, 120)}` : ''}`,
    detail: [
      cwd ? `工作目录：${cwd}` : '',
      toolUseId ? `tool_use_id：${toolUseId}` : '',
    ]
      .filter(Boolean)
      .join(' · '),
    toolUseId,
  };
}

export type AlertTimelineInput = {
  alert: RuntimeAlert;
  observation?: TraceEvent;
  evidence: ExecutionEvidence | null;
  conversation: AlertConversationPage | null;
  conversationLoading: boolean;
  conversationFailed: boolean;
  eventsLoading: boolean;
  eventsFailed: number;
  canReadJudgment: boolean;
};

/**
 * 按语义顺序构建告警事件链：用户任务 → 工具调用 → 工具返回或命中内容 →
 * AI 研判 → 后续动作与回执。缺失节点保留位置并写明“尚未读取/未采集/未上报”。
 */
export function buildAlertTimeline({
  alert,
  observation,
  evidence,
  conversation,
  conversationLoading,
  conversationFailed,
  eventsLoading,
  eventsFailed,
  canReadJudgment,
}: AlertTimelineInput): AlertTimelineNode[] {
  const nodes: AlertTimelineNode[] = [];

  const userTask = conversation?.items.find(
    (item) => item.kind === 'user_message' && item.text?.trim(),
  );
  if (userTask?.text) {
    nodes.push({
      key: 'user-task',
      label: '用户任务',
      title: clip(userTask.text),
      time: userTask.observed_at,
      source: userTask.event_ids?.[0] ?? userTask.id,
      state: 'observed',
    });
  } else if (conversation?.body_access === 'permission_denied') {
    nodes.push({
      key: 'user-task',
      label: '用户任务',
      title: '会话正文受权限限制，未展示',
      detail:
        '当前账号缺少 runtime:read_sensitive，用户任务正文不会返回；这不代表没有用户任务。',
      state: 'missing',
    });
  } else if (conversationLoading) {
    nodes.push({
      key: 'user-task',
      label: '用户任务',
      title: '正在读取用户任务…',
      state: 'pending',
    });
  } else {
    nodes.push({
      key: 'user-task',
      label: '用户任务',
      title: '未采集到用户任务正文',
      detail: conversationFailed
        ? '会话对话读取失败；不能据此判断用户没有提交任务。'
        : '会话窗口没有可展示的用户消息；不等同于用户没有发起任务。',
      state: 'missing',
    });
  }

  const call = toolCallTitle(observation);
  if (observation) {
    nodes.push({
      key: 'tool-call',
      label: 'Agent 工具调用',
      title: call.title,
      detail: call.detail,
      time: observation.observed_at,
      source: observation.event_id,
      state: 'observed',
      eventId: observation.event_id,
      toolUseId: call.toolUseId,
    });
  } else if (alert.control_point === 'UserPromptSubmit') {
    nodes.push({
      key: 'tool-call',
      label: 'Agent 工具调用',
      title: '用户输入提交阶段，不存在工具调用',
      detail: '该控制点在工具执行前发生；不能据此判断某个工具已执行。',
      state: 'observed',
    });
  } else if (eventsLoading) {
    nodes.push({
      key: 'tool-call',
      label: 'Agent 工具调用',
      title: '正在读取证据事件…',
      state: 'pending',
    });
  } else {
    nodes.push({
      key: 'tool-call',
      label: 'Agent 工具调用',
      title: '未采集到工具调用事件',
      detail:
        eventsFailed > 0
          ? `${eventsFailed} 条证据事件读取失败，无法还原工具调用。`
          : '告警没有关联可读取的工具事件；未采集不代表没有执行。',
      state: eventsFailed > 0 ? 'warning' : 'missing',
    });
  }

  if (evidence?.resultEvent) {
    nodes.push({
      key: 'tool-result',
      label: '工具返回或命中内容',
      title: evidence.label,
      detail: evidence.resultText
        ? clip(evidence.resultText, 220)
        : evidence.description,
      time: evidence.resultEvent.observed_at,
      source: evidence.resultEvent.event_id,
      state:
        evidence.tone === 'error'
          ? 'error'
          : evidence.tone === 'warning'
            ? 'warning'
            : 'observed',
      eventId: evidence.resultEvent.event_id,
      toolUseId: evidence.toolUseId,
    });
  } else if (evidence) {
    const pending =
      evidence.kind === 'not_requested' || evidence.kind === 'loading';
    const hasHitContent = (alert.evidence?.length ?? 0) > 0;
    nodes.push({
      key: 'tool-result',
      label: '工具返回或命中内容',
      title:
        evidence.kind === 'not_requested'
          ? hasHitContent
            ? '命中内容已记录，工具返回尚未读取'
            : '工具返回尚未读取'
          : evidence.label,
      detail: hasHitContent
        ? `命中内容：${clip(alert.evidence?.[0] ?? '', 120)}；${evidence.description}`
        : evidence.description,
      time: hasHitContent ? alert.last_seen : undefined,
      state: pending
        ? 'pending'
        : evidence.tone === 'error'
          ? 'error'
          : evidence.tone === 'warning'
            ? 'warning'
            : 'missing',
      toolUseId: evidence.toolUseId,
    });
  } else {
    nodes.push({
      key: 'tool-result',
      label: '工具返回或命中内容',
      title: '尚未读取',
      state: 'pending',
    });
  }

  const judgment = alert.judgment;
  if (canReadJudgment && judgment) {
    const display = judgmentDisplay(judgment);
    const risk = display.hasVerdict ? ` · 风险 ${judgment.risk_score}` : '';
    const details = [
      display.hasVerdict ? `置信度 ${judgment.confidence.toFixed(2)}` : '',
      judgment.recommended_action ? `建议 ${judgment.recommended_action}` : '',
      judgment.stale
        ? `最新研判早于最近命中（命中 ${formatAlertTime(alert.last_seen)}）`
        : '',
    ].filter(Boolean);
    nodes.push({
      key: 'judgment',
      label: 'AI 研判',
      title: `${display.label}${risk}`,
      detail: details.join(' · ') || display.note,
      time: judgment.created_at,
      source: judgment.judgment_id,
      state: display.failed ? 'error' : judgment.stale ? 'warning' : 'observed',
    });
  } else {
    nodes.push({
      key: 'judgment',
      label: 'AI 研判',
      title: canReadJudgment ? '尚未生成 AI 研判' : '无权限查看 AI 研判',
      detail: canReadJudgment
        ? '未研判不代表没有风险；可结合证据与会话上下文复核。'
        : '当前账号缺少 runtime:judgment_read，不能把缺失当作未研判。',
      state: 'missing',
    });
  }

  const policy = policyModeMeta(alert);
  const effect = effectMeta(alert.effect_status);
  const receiptKnown =
    Boolean(alert.effect_status) &&
    alert.effect_status !== 'unknown' &&
    alert.effect_status !== 'not_applied';
  nodes.push({
    key: 'response',
    label: '后续动作与回执',
    title: receiptKnown
      ? `${policy.modeLabel} · ${policy.actionLabel}`
      : '后续动作与回执未上报',
    detail: [
      `策略落地：${effect.label}`,
      alert.policy_version
        ? `策略版本 ${alert.policy_version}`
        : '策略版本未上报',
      policy.note,
    ].join(' · '),
    time: alert.updated_at || alert.last_seen,
    state: !receiptKnown
      ? 'missing'
      : alert.effect_status === 'failed'
        ? 'error'
        : policy.tone === 'warning'
          ? 'warning'
          : 'observed',
  });

  return nodes;
}
