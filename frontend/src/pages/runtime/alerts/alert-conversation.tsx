import { Alert, Flex, Typography } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import ConversationView from '@/components/SessionTrace/Conversation';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import {
  type AlertConversationPage,
  getAlertConversation,
} from '@/services/axivow/runtime';
import { scopeValue } from './model';

/**
 * 告警作用域里的后端内部 Session UUID。原生 session_id 只用于展示；
 * 告警对话接口按 alert_id 解析内部会话，而不是按原生 ID 拼 /sessions。
 */
export function alertConversationSessionId(
  alert: Pick<RuntimeAlert, 'scope'>,
): string {
  return scopeValue(alert.scope, 'runtime_session_id');
}

/**
 * 合并的内部会话片段数。后端可能返回计数，也可能返回片段 ID 列表；
 * 缺失时回退到 session_ids 长度。≤1 时不提示合并。
 */
export function alertConversationFragmentCount(
  page: Pick<AlertConversationPage, 'merged_fragments' | 'session_ids'>,
): number {
  const merged = page.merged_fragments;
  if (typeof merged === 'number' && Number.isFinite(merged) && merged > 0) {
    return merged;
  }
  if (Array.isArray(merged)) {
    return merged.length;
  }
  return page.session_ids?.length ?? 0;
}

export default function AlertConversation({ alert }: { alert: RuntimeAlert }) {
  const internalSessionId = alertConversationSessionId(alert);
  const [page, setPage] = useState<AlertConversationPage | null>(null);
  const [loading, setLoading] = useState(Boolean(internalSessionId));
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!internalSessionId) {
      setPage(null);
      setLoading(false);
      setError(null);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    getAlertConversation(alert.alert_id, undefined)
      .then((result) => {
        if (cancelled) return;
        setPage(result);
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        setError(err instanceof Error ? err.message : '加载对话失败');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [alert.alert_id, internalSessionId]);

  /** 后续游标页直接交给 ConversationView 追加；标识信息以首页为准。 */
  const fetchPage = useCallback(
    (cursor?: string) => getAlertConversation(alert.alert_id, cursor),
    [alert.alert_id],
  );

  if (!internalSessionId) {
    return (
      <Alert
        type="warning"
        showIcon
        title="未关联内部会话 ID，无法加载对话"
        description="告警作用域只有产品原生会话 ID 时，后端无法定位会话事件。未采集到对话正文不代表没有风险，可结合证据事件与会话 trace 继续调查。"
      />
    );
  }

  const fragmentCount = page ? alertConversationFragmentCount(page) : 0;
  const bodyRestricted = page?.body_access === 'permission_denied';
  const emptyState = page?.empty_state;
  // 后端 has_more 与 next_cursor 独立：窗口截断但没有续页游标时不能静默结束。
  const hasUnpagedMore = Boolean(page?.has_more) && !page?.next_cursor;

  return (
    <Flex vertical gap="middle">
      {fragmentCount > 1 ? (
        <Alert
          type="info"
          showIcon
          title={`已合并 ${fragmentCount} 个内部会话片段`}
          description="同一产品原生会话在内部被拆分为多个采集片段，下方对话按观测时间合并展示。"
        />
      ) : null}

      {bodyRestricted ? (
        <Typography.Text type="warning">
          会话正文受权限限制：当前角色缺少
          runtime:read_sensitive，用户/助手正文与工具输入输出不会返回；这不代表该会话没有风险。
        </Typography.Text>
      ) : null}

      {emptyState?.message ? (
        <Alert
          type="warning"
          showIcon
          title={emptyState.message}
          description="未展示对话内容不等于没有风险，可结合证据事件与会话 trace 继续调查。"
        />
      ) : null}

      {hasUnpagedMore ? (
        <Alert
          type="warning"
          showIcon
          title="当前事件窗口已截断，无法继续分页"
          description="后端报告仍有更多事件，但没有返回可续页游标；结果不完整，可缩小范围后重新打开。"
        />
      ) : null}

      <ConversationView
        sessionId={page?.session_id || internalSessionId}
        page={page}
        loading={loading}
        error={error}
        fetchPage={fetchPage}
      />
    </Flex>
  );
}
