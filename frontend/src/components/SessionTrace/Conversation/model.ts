import { getIntl, getLocale } from '@umijs/max';
import type {
  ConversationCoverage,
  ConversationItem,
  ConversationPage,
  ConversationTextState,
  ConversationToolStatus,
} from '@/services/axivow/runtime';

/** 正文状态到界面文案的映射；`observed` 不额外提示。 */
const TEXT_STATE_MESSAGES: Partial<
  Record<ConversationTextState, { id: string; defaultMessage: string }>
> = {
  redacted: {
    id: 'component.sessionTrace.conversation.textState.redacted',
    defaultMessage: '已脱敏',
  },
  permission_denied: {
    id: 'component.sessionTrace.conversation.textState.permissionDenied',
    defaultMessage: '已按权限隐藏',
  },
  not_observed: {
    id: 'component.sessionTrace.conversation.textState.notObserved',
    defaultMessage: '未采集',
  },
  truncated: {
    id: 'component.sessionTrace.conversation.textState.truncated',
    defaultMessage: '已截断',
  },
};

const TEXT_STATE_COLORS: Record<ConversationTextState, string> = {
  observed: 'default',
  redacted: 'gold',
  permission_denied: 'red',
  not_observed: 'default',
  truncated: 'orange',
};

export function textStateLabel(state?: string | null): string | undefined {
  if (!state) return undefined;
  const message = TEXT_STATE_MESSAGES[state as ConversationTextState];
  return message ? getIntl().formatMessage(message) : undefined;
}

export function textStateColor(state?: string | null): string {
  if (!state) return 'default';
  return TEXT_STATE_COLORS[state as ConversationTextState] ?? 'default';
}

/** permission_denied / not_observed 不渲染正文，避免把缺失当成空消息。 */
export function visibleConversationText(
  item: ConversationItem,
): string | undefined {
  if (
    item.text_state === 'permission_denied' ||
    item.text_state === 'not_observed'
  ) {
    return undefined;
  }
  const text = item.text?.trim();
  return text ? item.text : undefined;
}

const COVERAGE_FIELD_MESSAGES: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  prompt: {
    id: 'component.sessionTrace.conversation.coverage.prompt',
    defaultMessage: '用户输入',
  },
  assistant_text: {
    id: 'component.sessionTrace.conversation.coverage.assistantText',
    defaultMessage: '助手正文',
  },
  tool_io: {
    id: 'component.sessionTrace.conversation.coverage.toolIo',
    defaultMessage: '工具调用',
  },
};

const COVERAGE_STATE_MESSAGES: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  observed: {
    id: 'component.sessionTrace.conversation.coverageState.observed',
    defaultMessage: '已采集',
  },
  partial: {
    id: 'component.sessionTrace.conversation.coverageState.partial',
    defaultMessage: '部分采集',
  },
  redacted: {
    id: 'component.sessionTrace.conversation.coverageState.redacted',
    defaultMessage: '已脱敏',
  },
  permission_denied: {
    id: 'component.sessionTrace.conversation.coverageState.permissionDenied',
    defaultMessage: '无权限',
  },
  not_observed: {
    id: 'component.sessionTrace.conversation.coverageState.notObserved',
    defaultMessage: '未采集',
  },
  truncated: {
    id: 'component.sessionTrace.conversation.coverageState.truncated',
    defaultMessage: '已截断',
  },
  unavailable: {
    id: 'component.sessionTrace.conversation.coverageState.unavailable',
    defaultMessage: '不可用',
  },
};

export type ConversationCoverageEntry = {
  key: string;
  label: string;
  state: string;
  stateLabel: string;
};

export function coverageEntries(
  coverage?: ConversationCoverage,
): ConversationCoverageEntry[] {
  if (!coverage) return [];
  const known = ['prompt', 'assistant_text', 'tool_io'];
  const keys = [
    ...known.filter((key) => coverage[key] !== undefined),
    ...Object.keys(coverage).filter(
      (key) => !known.includes(key) && coverage[key] !== undefined,
    ),
  ];
  return keys.map((key) => {
    const state = coverage[key] as string;
    const intl = getIntl();
    const fieldMessage = COVERAGE_FIELD_MESSAGES[key];
    const stateMessage = COVERAGE_STATE_MESSAGES[state];
    return {
      key,
      label: fieldMessage ? intl.formatMessage(fieldMessage) : key,
      state,
      stateLabel: stateMessage ? intl.formatMessage(stateMessage) : state,
    };
  });
}

export function coverageStateColor(state?: string): string {
  switch (state) {
    case 'observed':
      return 'green';
    case 'partial':
    case 'truncated':
      return 'orange';
    case 'permission_denied':
      return 'red';
    case 'redacted':
      return 'gold';
    default:
      return 'default';
  }
}

/** 部分采集或截断时结果可能不完整，必须在顶部提示。 */
export function isCoverageIncomplete(coverage?: ConversationCoverage): boolean {
  if (!coverage) return false;
  return Object.values(coverage).some(
    (state) => state === 'partial' || state === 'truncated',
  );
}

export function coverageHasPermissionDenied(
  coverage?: ConversationCoverage,
): boolean {
  if (!coverage) return false;
  return Object.values(coverage).some((state) => state === 'permission_denied');
}

export function itemsHaveTextState(
  items: ConversationItem[],
  state: ConversationTextState,
): boolean {
  return items.some((item) => item.text_state === state);
}

/**
 * 产品没有可展示的对话内容：缺少覆盖信息、prompt 明确未采集，或覆盖状态未知。
 * 这里只表达“未采集/未声明”，不推断为安全。
 */
export function conversationUnavailable(
  coverage?: ConversationCoverage,
): boolean {
  if (!coverage) return true;
  return coverage.prompt === 'not_observed' || coverage.prompt === 'unknown';
}

export function formatConversationTime(value?: string): string {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '—';
  return date.toLocaleString(getLocale(), { hour12: false });
}

export function formatDuration(ms?: number): string | undefined {
  if (typeof ms !== 'number' || !Number.isFinite(ms) || ms < 0) {
    return undefined;
  }
  return ms < 1000 ? `${Math.round(ms)}ms` : `${(ms / 1000).toFixed(1)}s`;
}

/** 后端契约只在 tool 上给耗时；兼容 attrs.duration_ms。 */
export function conversationToolDuration(
  item: ConversationItem,
): number | undefined {
  if (typeof item.tool?.duration_ms === 'number') {
    return item.tool.duration_ms;
  }
  const fromAttrs = item.attrs?.duration_ms;
  return typeof fromAttrs === 'number' ? fromAttrs : undefined;
}

const TOOL_STATUS_MESSAGES: Record<
  ConversationToolStatus,
  { id: string; defaultMessage: string }
> = {
  ok: {
    id: 'component.sessionTrace.conversation.toolStatus.ok',
    defaultMessage: '成功',
  },
  error: {
    id: 'component.sessionTrace.conversation.toolStatus.error',
    defaultMessage: '失败',
  },
  unpaired: {
    id: 'component.sessionTrace.conversation.toolStatus.unpaired',
    defaultMessage: '结果未观测',
  },
  inferred: {
    id: 'component.sessionTrace.conversation.toolStatus.inferred',
    defaultMessage: '推断配对',
  },
};

export function toolStatusLabel(status?: string): string {
  if (!status) {
    return getIntl().formatMessage({
      id: 'component.sessionTrace.conversation.toolStatus.unpaired',
      defaultMessage: '结果未观测',
    });
  }
  const message = TOOL_STATUS_MESSAGES[status as ConversationToolStatus];
  return message ? getIntl().formatMessage(message) : status;
}

export function toolStatusColor(status?: string): string {
  switch (status) {
    case 'ok':
      return 'green';
    case 'error':
      return 'red';
    case 'inferred':
      return 'gold';
    default:
      return 'default';
  }
}

export function policyActionLabel(item: ConversationItem): string {
  const action = item.attrs?.action;
  if (typeof action === 'string' && action.trim()) return action.trim();
  const text = item.text?.trim();
  return (
    text ||
    getIntl().formatMessage({
      id: 'component.sessionTrace.conversation.policy',
      defaultMessage: '策略',
    })
  );
}

export function policyColor(action: string): string {
  const normalized = action.toLowerCase();
  if (
    normalized.includes('denied') ||
    normalized.includes('deny') ||
    normalized.includes('block')
  ) {
    if (normalized.includes('would_block')) return 'gold';
    return 'red';
  }
  if (normalized.includes('redact') || normalized.includes('warn')) {
    return 'gold';
  }
  if (normalized.includes('allow') || normalized.includes('observ')) {
    return 'green';
  }
  return 'default';
}

export function systemEventLabel(item: ConversationItem): string {
  const nativeName = item.attrs?.native_event_name;
  if (typeof nativeName === 'string' && nativeName.trim()) {
    return nativeName.trim();
  }
  return getIntl().formatMessage({
    id: 'component.sessionTrace.conversation.systemEvent',
    defaultMessage: '系统事件',
  });
}

export type ConversationListState = {
  items: ConversationItem[];
  nextCursor?: string | null;
};

export function conversationStateFromPage(
  page?: ConversationPage | null,
): ConversationListState {
  return {
    items: page?.items ?? [],
    nextCursor: page?.next_cursor ?? null,
  };
}

/** 追加下一页时按稳定 ID 去重，避免流式刷新与分页重叠造成重复条目。 */
export function appendConversationPage(
  state: ConversationListState,
  page: ConversationPage,
): ConversationListState {
  const seen = new Set(state.items.map((item) => item.id));
  const appended = page.items.filter((item) => !seen.has(item.id));
  return {
    items: appended.length ? [...state.items, ...appended] : state.items,
    nextCursor: page.next_cursor ?? null,
  };
}

/** 距滚动容器底部小于该像素数时视为“接近底部”。 */
export const CONVERSATION_AUTO_LOAD_DISTANCE = 120;

export function conversationDistanceToBottom(
  scrollHeight: number,
  scrollTop: number,
  clientHeight: number,
): number {
  return scrollHeight - scrollTop - clientHeight;
}

/**
 * 自动加载判定：有下一页、没有在途请求、没有失败、接近底部，且该游标尚未
 * 自动请求过。后两条分别避免错误重试风暴和游标不前进时的重复请求。
 */
export function shouldAutoLoadConversation(options: {
  hasNext: boolean;
  loading: boolean;
  failed: boolean;
  nearBottom: boolean;
  cursorRequested: boolean;
}): boolean {
  return (
    options.hasNext &&
    !options.loading &&
    !options.failed &&
    options.nearBottom &&
    !options.cursorRequested
  );
}
