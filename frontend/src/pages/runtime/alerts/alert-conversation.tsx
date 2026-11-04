import { Alert } from 'antd';
import { useCallback } from 'react';
import ConversationView from '@/components/SessionTrace/Conversation';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import {
  type ConversationPage,
  getSessionConversation,
} from '@/services/axivow/runtime';
import { scopeValue } from './model';

/**
 * 告警作用域里的后端内部 Session UUID。原生 session_id 只用于展示，
 * 不能用于 /sessions/{id}/conversation（会按内部会话查找失败）。
 */
export function alertConversationSessionId(
  alert: Pick<RuntimeAlert, 'scope'>,
): string {
  return scopeValue(alert.scope, 'runtime_session_id');
}

/**
 * 告警对话数据源。当前复用会话对话端点（cursor 分页，默认 20 条）；
 * 后端提供 GET /runtime/alerts/{alertID}/conversation 后只需替换这里。
 */
export function getAlertConversation(
  alert: Pick<RuntimeAlert, 'scope'>,
  cursor?: string,
): Promise<ConversationPage> {
  const sessionId = alertConversationSessionId(alert);
  if (!sessionId) {
    return Promise.reject(new Error('告警未关联内部会话 ID'));
  }
  return getSessionConversation(sessionId, cursor);
}

export default function AlertConversation({ alert }: { alert: RuntimeAlert }) {
  const sessionId = alertConversationSessionId(alert);
  const fetchPage = useCallback(
    (cursor?: string) => getAlertConversation(alert, cursor),
    [alert],
  );

  if (!sessionId) {
    return (
      <Alert
        type="warning"
        showIcon
        title="未关联内部会话 ID，无法加载对话"
        description="告警作用域只有产品原生会话 ID 时，后端无法定位会话事件。未采集到对话正文不代表没有风险，可结合证据事件与会话 trace 继续调查。"
      />
    );
  }

  return <ConversationView sessionId={sessionId} fetchPage={fetchPage} />;
}
