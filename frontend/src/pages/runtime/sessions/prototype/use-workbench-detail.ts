import { getIntl } from '@umijs/max';
import { useMemo } from 'react';
import {
  listSessionJudgments,
  type RuntimeJudgment,
} from '@/services/axivow/judgments';
import {
  type Capability,
  type ConversationItem,
  type ConversationPage,
  getSessionConversation,
  getSessionTrace,
  listRuntimeEndpoints,
  type RuntimeEndpoint,
  type SessionTrace,
} from '@/services/axivow/runtime';
import { useSessionRefresh } from '../use-session-refresh';

/** 回放最多加载的对话页数；超过时显式标记不完整。 */
const CONVERSATION_MAX_PAGES = 5;

async function loadConversationAll(
  sessionId: string,
): Promise<ConversationPage> {
  const items: ConversationItem[] = [];
  let cursor: string | undefined;
  let truncated = false;
  for (let page = 0; page < CONVERSATION_MAX_PAGES; page += 1) {
    const result = await getSessionConversation(sessionId, cursor);
    items.push(...(result.items ?? []));
    truncated = Boolean(result.truncated);
    const next = result.next_cursor || undefined;
    if (!next) {
      cursor = undefined;
      break;
    }
    cursor = next;
  }
  return {
    session_id: sessionId,
    items,
    next_cursor: cursor ?? null,
    truncated: truncated || Boolean(cursor),
  };
}

type DetailPayload = {
  trace: SessionTrace;
  conversation: ConversationPage;
  conversationError: string | null;
  judgmentsError: string | null;
  judgments: RuntimeJudgment[];
};

/**
 * 会话工作台详情数据：trace、对话回放与 AI 研判并行读取。
 * 对话或研判失败不阻断 trace；缺少的数据在界面上显式标注。
 */
export function useWorkbenchDetail(sessionId: string) {
  const detailState = useSessionRefresh<DetailPayload>(
    sessionId,
    async (id) => {
      const [trace, conversation, judgments] = await Promise.all([
        getSessionTrace(id),
        loadConversationAll(id)
          .then((page) => ({ page, error: null as string | null }))
          .catch((error: unknown) => ({
            page: null,
            error:
              error instanceof Error
                ? error.message
                : getIntl().formatMessage({
                    id: 'pages.runtime.sessions.workbenchDetail.loadConversationFailed',
                    defaultMessage: '加载对话失败',
                  }),
          })),
        listSessionJudgments(id)
          .then((response) => ({ items: response.items, error: null }))
          .catch((error: unknown) => ({
            items: [],
            error:
              error instanceof Error
                ? error.message
                : getIntl().formatMessage({
                    id: 'pages.runtime.sessions.workbenchDetail.loadJudgmentFailed',
                    defaultMessage: '加载研判失败',
                  }),
          })),
      ]);
      return {
        trace,
        conversation: conversation.page ?? {
          session_id: id,
          items: [],
          next_cursor: null,
        },
        conversationError: conversation.error,
        judgmentsError: judgments.error,
        judgments: judgments.items,
      };
    },
  );

  const endpointState = useSessionRefresh('runtime-endpoints', () =>
    listRuntimeEndpoints(),
  );

  const endpoints: RuntimeEndpoint[] = useMemo(
    () => endpointState.data?.items ?? [],
    [endpointState.data],
  );

  const trace = detailState.data?.trace;
  const endpoint = useMemo(
    () =>
      trace
        ? endpoints.find((item) => item.id === trace.session.endpoint_id)
        : undefined,
    [endpoints, trace],
  );
  const capabilities = useMemo<Capability[] | undefined>(
    () =>
      endpoint?.capabilities?.filter(
        (capability) =>
          capability.agent_product === trace?.session.agent_product,
      ),
    [endpoint, trace],
  );

  return {
    trace,
    conversation: detailState.data?.conversation,
    conversationError: detailState.data?.conversationError ?? null,
    judgments: detailState.data?.judgments ?? [],
    judgmentsError: detailState.data?.judgmentsError ?? null,
    endpoint,
    capabilities,
    loading: detailState.loading,
    error: detailState.error,
    refresh: detailState.refresh,
  };
}
