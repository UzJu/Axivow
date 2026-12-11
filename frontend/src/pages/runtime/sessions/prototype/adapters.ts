import { getIntl } from '@umijs/max';
import { productNames } from '@/components/AIInventory/model';
import {
  policyActionLabel,
  systemEventLabel,
  visibleConversationText,
} from '@/components/SessionTrace/Conversation/model';
import { selectProfiles } from '@/components/SessionTrace/profiles';
import type { RuntimeJudgment } from '@/services/axivow/judgments';
import type {
  ConversationItem,
  ConversationPage,
  RuntimeEndpoint,
  SessionTrace,
  TraceEvent,
} from '@/services/axivow/runtime';
import type { SessionPageItem } from '../types';
import type {
  AgentProduct,
  CollectionState,
  CoverageRow,
  EventSource,
  Judgment,
  ReplayItem,
  ReplayTurn,
  SecurityLevel,
  SessionListItem,
  Terminal,
  TerminalStatus,
} from './types';
import { SEVERITY_META } from './utils';

/**
 * 真实 Backend 数据到会话工作台视图模型的适配。
 * 只做形状转换与显式缺失表达，不推测未上报的字段。
 */

export function productDisplayName(product?: string): string {
  if (!product) {
    return getIntl().formatMessage({
      id: 'pages.runtime.sessions.adapters.unknown',
      defaultMessage: '未知',
    });
  }
  return productNames[product] ?? product;
}

export function shortId(value: string): string {
  return value.length > 8 ? value.slice(0, 8) : value;
}

export function toTerminalStatus(status?: string): TerminalStatus {
  if (status === 'online') return 'online';
  if (status === 'offline') return 'offline';
  return status ? 'degraded' : 'offline';
}

export function toRunStatus(status?: string): SessionListItem['status'] {
  return status === 'ended' || status === 'stale' ? 'ended' : 'active';
}

export function toSessionListItem(
  item: SessionPageItem,
  endpoint?: RuntimeEndpoint,
): SessionListItem {
  const title = item.title?.trim();
  const startedAt = item.started_at;
  return {
    id: item.id,
    shortId: shortId(item.id),
    title: title || item.native_session_id || shortId(item.id),
    product: item.agent_product,
    productVersion: item.product_version?.trim() || '',
    terminalId: item.endpoint_id,
    terminalName: endpoint?.hostname || item.hostname || item.endpoint_id,
    terminalStatus: toTerminalStatus(endpoint?.status),
    terminalLastReportAt:
      endpoint?.last_seen_at || endpoint?.last_heartbeat_at || '',
    terminalOwner: item.endpoint_owner ?? endpoint?.owner ?? null,
    osUser: item.os_user_id,
    status: toRunStatus(item.status),
    startedAt,
    lastEventAt: item.last_event_at || startedAt,
    endedAt: item.ended_at,
    riskCount: item.risk_count ?? 0,
    blockedCount: item.blocked_count ?? 0,
    anomalyCount: item.coverage_gap_count ?? 0,
    rawEventCount: 0,
    unrecognizedCount: 0,
    summary: title || '',
  };
}

export function toTerminal(
  endpoint: RuntimeEndpoint,
  sessions: readonly SessionListItem[],
): Terminal {
  const products = [
    ...new Set(
      sessions
        .filter((session) => session.terminalId === endpoint.id)
        .map((session) => session.product),
    ),
  ];
  return {
    id: endpoint.id,
    hostname: endpoint.hostname || endpoint.id,
    os: endpoint.os || '—',
    arch: endpoint.architecture || '',
    ip: '—',
    status: toTerminalStatus(endpoint.status),
    lastReportAt: endpoint.last_seen_at || endpoint.last_heartbeat_at || '',
    products,
    owner: endpoint.owner ?? null,
  };
}

export function knownEventNames(trace: SessionTrace): Set<string> {
  const profiles = trace.trace_profiles ?? [];
  const names = new Set<string>();
  for (const profile of profiles) {
    for (const event of profile.events ?? []) names.add(event.name);
  }
  // 与后端 LookupEvent 的 PointFallback 口径一致：声明 point_fallback 的
  // 事件族（Claude Mods 等）允许目录之外的带点事件名，新事件仍作为观察
  // 锚点展示，不落入“尚未识别”。
  if (profiles.some((profile) => profile.point_fallback)) {
    for (const event of trace.events ?? []) {
      if (event.native_event_name.includes('.')) {
        names.add(event.native_event_name);
      }
    }
  }
  return names;
}

export function toEventSource(
  event: TraceEvent,
  names: Set<string>,
): EventSource {
  return {
    eventId: event.event_id,
    sequence: event.sequence,
    nativeEventName: event.native_event_name,
    product: event.agent_product as AgentProduct,
    surface: event.surface,
    observedAt: event.observed_at,
    recognized: names.has(event.native_event_name),
    payload: event.normalized_fields ?? {},
  };
}

export function eventSourceFor(
  trace: SessionTrace,
  eventIds?: string[],
  names = knownEventNames(trace),
): EventSource | undefined {
  if (!eventIds?.length) return undefined;
  const id = eventIds[0];
  const record = trace.events.find((event) => event.event_id === id);
  return record ? toEventSource(record, names) : undefined;
}

function replayKindOf(item: ConversationItem): ReplayItem['kind'] {
  switch (item.kind) {
    case 'user_message':
      return 'user';
    case 'assistant_message':
      return 'assistant';
    case 'tool_call':
      return 'tool';
    case 'policy':
      return 'policy';
    default:
      return 'telemetry';
  }
}

// 只有明确的成功/失败才展示状态；结果缺失（unpaired/inferred）不生成状态标签，
// 避免在会话流里显示“结果未观测”这类采集质量提示。
function toolStatusOf(item: ConversationItem): ReplayItem['status'] {
  switch (item.tool?.status) {
    case 'ok':
      return 'ok';
    case 'error':
      return 'error';
    default:
      return undefined;
  }
}

function replayTitleOf(item: ConversationItem): string {
  const intl = getIntl();
  switch (item.kind) {
    case 'user_message':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.title.userInput',
        defaultMessage: '用户输入',
      });
    case 'assistant_message':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.title.agentReply',
        defaultMessage: 'Agent 回复',
      });
    case 'tool_call':
      return (
        item.tool?.name ||
        intl.formatMessage({
          id: 'pages.runtime.sessions.adapters.title.toolCall',
          defaultMessage: '工具调用',
        })
      );
    case 'policy':
      return policyActionLabel(item);
    default:
      return systemEventLabel(item);
  }
}

// 摘要只显示工具入参；结果缺失时不加任何状态前缀。
function replaySummaryOf(item: ConversationItem): string | undefined {
  if (item.kind === 'tool_call') {
    return item.tool?.input_summary;
  }
  return visibleConversationText(item);
}

function toReplayItem(
  item: ConversationItem,
  trace: SessionTrace,
  names: Set<string>,
): ReplayItem {
  return {
    id: item.id,
    kind: replayKindOf(item),
    at: item.observed_at,
    title: replayTitleOf(item),
    summary: replaySummaryOf(item),
    status: toolStatusOf(item),
    result: item.tool?.output_summary,
    event: eventSourceFor(trace, item.event_ids, names),
  };
}

/**
 * 按 turn_id 分组对话投影。没有 turn 标识的事件归入同一个无标识轮次，
 * 不按时间猜测轮次边界。
 */
export function buildTurns(
  trace: SessionTrace,
  conversation?: ConversationPage | null,
): ReplayTurn[] {
  const items = conversation?.items ?? [];
  if (!items.length) return [];
  const names = knownEventNames(trace);
  const ordered = [...items].sort(
    (left, right) =>
      left.observed_at.localeCompare(right.observed_at) ||
      left.id.localeCompare(right.id),
  );
  const groups: Array<{ id: string; items: ConversationItem[] }> = [];
  const byKey = new Map<string, number>();
  for (const item of ordered) {
    const key = item.turn_id || 'turn-unspecified';
    let index = byKey.get(key);
    if (index === undefined) {
      index = groups.length;
      byKey.set(key, index);
      groups.push({ id: key, items: [] });
    }
    groups[index].items.push(item);
  }
  // session_start 等开场事件没有 turn 标识，不能单独构成一个“未观测到用户
  // 输入”的轮次。把它们并入第一个有可见用户输入的轮次。
  const firstUserGroup = groups.findIndex((group) =>
    group.items.some(
      (item) =>
        item.kind === 'user_message' && visibleConversationText(item) != null,
    ),
  );
  if (
    firstUserGroup > 0 &&
    groups
      .slice(0, firstUserGroup)
      .every((group) => group.id === 'turn-unspecified')
  ) {
    const leading = groups
      .slice(0, firstUserGroup)
      .flatMap((group) => group.items);
    groups[firstUserGroup].items = [
      ...leading,
      ...groups[firstUserGroup].items,
    ];
    groups.splice(0, firstUserGroup);
  }
  return groups.map((group, index) => {
    const promptItem = group.items.find(
      (item) =>
        item.kind === 'user_message' && visibleConversationText(item) != null,
    );
    const first = group.items[0];
    const last = group.items[group.items.length - 1];
    return {
      id: group.id,
      index: index + 1,
      prompt: promptItem
        ? (visibleConversationText(promptItem) ?? '—')
        : '—',
      startedAt: first?.observed_at ?? '',
      endedAt: last?.observed_at,
      items: group.items.map((item) => toReplayItem(item, trace, names)),
    };
  });
}

function verdictLabel(verdict?: string): string {
  const intl = getIntl();
  switch (verdict) {
    case 'benign':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.verdict.benign',
        defaultMessage: '良性',
      });
    case 'suspicious':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.verdict.suspicious',
        defaultMessage: '可疑',
      });
    case 'malicious':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.verdict.malicious',
        defaultMessage: '恶意',
      });
    case 'undetermined':
      return intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.verdict.undetermined',
        defaultMessage: '未定',
      });
    default:
      return intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.verdict.undetermined',
        defaultMessage: '未定',
      });
  }
}

export function severityOfJudgment(judgment: RuntimeJudgment): SecurityLevel {
  // 未定、失败、跳过都不是“低危”：它们没有风险结论，必须保持未定，
  // 否则会话头的“最高风险”会把不可判定显示成无风险。
  if (
    judgment.status === 'undetermined' ||
    judgment.status === 'failed' ||
    judgment.status === 'skipped_budget' ||
    judgment.verdict === 'undetermined'
  ) {
    return 'unknown';
  }
  const score = Number.isFinite(judgment.risk_score) ? judgment.risk_score : 0;
  if (judgment.verdict === 'malicious' || score >= 70) return 'high';
  if (judgment.verdict === 'suspicious' || score >= 40) return 'medium';
  return 'low';
}

function judgmentTitle(judgment: RuntimeJudgment): string {
  const category = judgment.categories?.[0];
  if (category) return category;
  const intl = getIntl();
  // 跳过/失败不是判定结论：标题不能复用 verdict 的“未定”。
  if (judgment.status === 'skipped_budget') {
    return intl.formatMessage(
      judgment.error_code === 'risk_gate_skipped'
        ? {
            id: 'pages.runtime.sessions.adapters.judgmentTitleRiskGate',
            defaultMessage: 'AI 研判 · 低风险跳过',
          }
        : {
            id: 'pages.runtime.sessions.adapters.judgmentTitleBudget',
            defaultMessage: 'AI 研判 · 预算跳过',
          },
    );
  }
  if (judgment.status === 'failed') {
    return intl.formatMessage({
      id: 'pages.runtime.sessions.adapters.judgmentTitleFailed',
      defaultMessage: 'AI 研判 · 失败',
    });
  }
  return getIntl().formatMessage(
    {
      id: 'pages.runtime.sessions.adapters.judgmentTitle',
      defaultMessage: 'AI 研判 · {verdict}',
    },
    { verdict: verdictLabel(judgment.verdict) },
  );
}

/** AI 建议动作；不代表端点已经执行。影子模式只记录建议。 */
function judgmentDecision(judgment: RuntimeJudgment) {
  const intl = getIntl();
  const action =
    judgment.recommended_action ||
    (judgment.shadow ? '' : judgment.effective_action);
  if (!action) return undefined;
  return {
    id: judgment.judgment_id,
    ruleId:
      judgment.rule_id ||
      judgment.control_point ||
      intl.formatMessage({
        id: 'pages.runtime.sessions.adapters.judgmentRule',
        defaultMessage: 'AI 研判',
      }),
    action:
      action === 'block'
        ? ('block' as const)
        : action === 'review'
          ? ('alert' as const)
          : ('allow' as const),
    at: judgment.created_at,
    detail: judgment.shadow
      ? intl.formatMessage({
          id: 'pages.runtime.sessions.adapters.shadowAdvice',
          defaultMessage: '影子模式：仅记录建议，不执行。',
        })
      : judgment.rationale ||
        intl.formatMessage({
          id: 'pages.runtime.sessions.adapters.judgmentAdvice',
          defaultMessage: 'AI 研判建议，不代表已执行。',
        }),
  };
}

function truncate(value: string, max: number): string {
  const text = value.trim();
  return text.length > max ? `${text.slice(0, max)}…` : text;
}

export function turnIndexFor(
  conversation: ConversationPage | null | undefined,
  item?: ConversationItem,
): number {
  if (!item) return 0;
  const order: string[] = [];
  for (const entry of conversation?.items ?? []) {
    const key = entry.turn_id || 'turn-unspecified';
    if (!order.includes(key)) order.push(key);
  }
  const index = order.indexOf(item.turn_id || 'turn-unspecified');
  return index >= 0 ? index + 1 : 0;
}

export function buildJudgments(
  conversation: ConversationPage | null | undefined,
  judgments: RuntimeJudgment[],
): Judgment[] {
  const items = conversation?.items ?? [];
  return [...judgments]
    .sort((left, right) =>
      (right.created_at ?? '').localeCompare(left.created_at ?? ''),
    )
    .map((judgment) => {
      const matched = items.filter((item) =>
        (item.event_ids ?? []).includes(judgment.event_id),
      );
      return {
        id: judgment.judgment_id,
        title: judgmentTitle(judgment),
        severity: severityOfJudgment(judgment),
        status: judgment.status,
        verdict: judgment.verdict,
        shadow: judgment.shadow,
        summary:
          judgment.rationale?.trim() ||
          getIntl().formatMessage(
            {
              id: 'pages.runtime.sessions.adapters.judgmentConclusion',
              defaultMessage: 'AI 研判结论：{verdict}（风险分 {score}）',
            },
            {
              verdict: verdictLabel(judgment.verdict),
              score: judgment.risk_score,
            },
          ),
        observedAt: judgment.created_at,
        turnIndex: turnIndexFor(conversation, matched[0]),
        relatedItemIds: matched.map((item) => item.id),
        evidence: (judgment.evidence ?? []).map((evidence, index) => {
          const hit = items.find((item) =>
            (item.event_ids ?? []).includes(evidence.event_id),
          );
          return {
            id: `${judgment.judgment_id}-evidence-${index}`,
            label: truncate(evidence.quote || evidence.event_id, 36),
            itemId: hit?.id,
          };
        }),
        decision: judgmentDecision(judgment),
      };
    });
}

const severityOrder: Record<SecurityLevel, number> = {
  high: SEVERITY_META.high.order,
  medium: SEVERITY_META.medium.order,
  low: SEVERITY_META.low.order,
  unknown: SEVERITY_META.unknown.order,
};

export function highestSeverity(
  judgments: readonly Judgment[],
): SecurityLevel | undefined {
  return judgments.reduce<SecurityLevel | undefined>((highest, judgment) => {
    if (!highest) return judgment.severity;
    return severityOrder[judgment.severity] < severityOrder[highest]
      ? judgment.severity
      : highest;
  }, undefined);
}

/**
 * 只覆盖本次会话实际使用的接入面：有观测事件的 Profile、实际开启区间的
 * Profile，或与会话 surface 一致的 Profile。其他接入面的事件（例如 Hook
 * 会话里的 Mods 事件）不属于该会话的采集范围，不能计为未上报。
 * 无法判断接入面时保留全部 Profile，避免隐藏潜在缺口。
 */
export function activeProfiles(
  trace: SessionTrace,
  profiles: ReturnType<typeof selectProfiles>,
): ReturnType<typeof selectProfiles> {
  if (profiles.length <= 1) return profiles;
  const observed = new Set(
    trace.events.map((event) => event.native_event_name),
  );
  const surface = trace.session?.surface;
  const active = profiles.filter(
    (profile) =>
      profile.events.some((event) => observed.has(event.name)) ||
      (trace.interval_profile_id &&
        profile.profile_id === trace.interval_profile_id) ||
      (surface && profile.hook_surface === surface),
  );
  return active.length ? active : profiles;
}

/**
 * 覆盖来自 Profile 声明 × 实际观测：收到事件即已上报，未收到即未触发
 * （事件已注册但本会话没有发生，不算采集缺口）。没有 Profile 时显式给出
 * 未上报记录，不能把“无法生成覆盖矩阵”展示成全部通过。
 */
export function buildCoverage(trace: SessionTrace): CoverageRow[] {
  const profiles = activeProfiles(trace, selectProfiles(trace));
  if (!profiles.length) {
    return [
      {
        key: 'profile',
        source: 'Trace Profile',
        state: 'not-reported',
        note: getIntl().formatMessage({
          id: 'pages.runtime.sessions.adapters.profileMissing',
          defaultMessage: '该产品尚未声明 Trace Profile，无法生成覆盖矩阵。',
        }),
      },
    ];
  }
  const observed = new Map<string, { count: number; last?: string }>();
  for (const event of trace.events) {
    const current = observed.get(event.native_event_name) ?? { count: 0 };
    observed.set(event.native_event_name, {
      count: current.count + 1,
      last:
        !current.last || event.observed_at > current.last
          ? event.observed_at
          : current.last,
    });
  }
  return profiles.flatMap((profile) =>
    profile.events.map((event) => {
      const hit = observed.get(event.name);
      const state: CollectionState = hit?.count ? 'reported' : 'not-triggered';
      return {
        key: `${profile.profile_id}:${event.name}`,
        source: event.name,
        state,
        lastReportAt: hit?.last,
        rawCount: hit?.count ?? 0,
        note: hit?.count
          ? undefined
          : getIntl().formatMessage({
              id: 'pages.runtime.sessions.adapters.notTriggered',
              defaultMessage: '该事件已注册，本会话没有发生，不计入采集缺口。',
            }),
      };
    }),
  );
}

/** 用 trace 与对话补齐列表行无法提供的详情字段。 */
export function enrichSession(
  item: SessionListItem,
  trace: SessionTrace,
  judgments: readonly Judgment[],
  endpoint?: RuntimeEndpoint,
  conversation?: ConversationPage | null,
): SessionListItem {
  const names = knownEventNames(trace);
  const unrecognizedCount = trace.events.filter(
    (event) => !names.has(event.native_event_name),
  ).length;
  const firstPrompt = conversation?.items.find(
    (entry) =>
      entry.kind === 'user_message' && visibleConversationText(entry) != null,
  );
  const promptText = firstPrompt ? visibleConversationText(firstPrompt) : null;
  return {
    ...item,
    product: trace.session.agent_product || item.product,
    productVersion:
      trace.session.product_version?.trim() || item.productVersion,
    terminalName: endpoint?.hostname || item.terminalName,
    terminalStatus: toTerminalStatus(endpoint?.status),
    terminalLastReportAt:
      endpoint?.last_seen_at ||
      endpoint?.last_heartbeat_at ||
      item.terminalLastReportAt,
    osUser: trace.session.os_user_id || item.osUser,
    status: toRunStatus(trace.session.status),
    startedAt: trace.session.started_at || item.startedAt,
    lastEventAt: trace.session.last_event_at || item.lastEventAt,
    endedAt: trace.session.ended_at,
    rawEventCount: trace.event_total ?? trace.events.length,
    unrecognizedCount,
    summary: promptText ? truncate(promptText, 160) : item.summary,
    highestRisk: highestSeverity(judgments),
  };
}

/** 深链打开不在当前页的会话时，用 trace 构造最小列表模型。 */
export function sessionFromTrace(
  trace: SessionTrace,
  endpoint?: RuntimeEndpoint,
): SessionListItem {
  const title = trace.session.title?.trim();
  return {
    id: trace.session.id,
    shortId: shortId(trace.session.id),
    title:
      title || trace.session.native_session_id || shortId(trace.session.id),
    product: trace.session.agent_product,
    productVersion: trace.session.product_version?.trim() || '',
    terminalId: trace.session.endpoint_id,
    terminalName: endpoint?.hostname || trace.session.endpoint_id,
    terminalStatus: toTerminalStatus(endpoint?.status),
    terminalLastReportAt:
      endpoint?.last_seen_at || endpoint?.last_heartbeat_at || '',
    terminalOwner: endpoint?.owner ?? null,
    osUser: trace.session.os_user_id,
    status: toRunStatus(trace.session.status),
    startedAt: trace.session.started_at,
    lastEventAt: trace.session.last_event_at || trace.session.started_at,
    endedAt: trace.session.ended_at,
    riskCount: 0,
    blockedCount: 0,
    anomalyCount: 0,
    rawEventCount: trace.event_total ?? trace.events.length,
    unrecognizedCount: 0,
    summary: title || '',
  };
}
