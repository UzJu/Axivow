import { getIntl, useIntl } from '@umijs/max';
import { Alert } from 'antd';
import { useEffect, useMemo } from 'react';
import {
  buildCoverage,
  buildJudgments,
  buildTurns,
  enrichSession,
  sessionFromTrace,
  shortId,
} from './adapters';
import SessionDetailPanel from './SessionDetailPanel';
import type {
  EvidenceSelection,
  SessionDetail,
  SessionListItem,
  SessionView,
} from './types';
import { useWorkbenchDetail } from './use-workbench-detail';

type Props = {
  sessionId: string;
  item?: SessionListItem;
  activeTab: SessionView;
  focusItemId?: string;
  refreshToken: number;
  onTabChange: (tab: SessionView) => void;
  onSelectEvidence: (selection: EvidenceSelection) => void;
  onCopyLink: () => void;
  onViewTerminal: () => void;
  onJumpToItem: (itemId: string) => void;
  onOpenCoverage: () => void;
};

function placeholderSession(sessionId: string): SessionListItem {
  return {
    id: sessionId,
    shortId: shortId(sessionId),
    title: shortId(sessionId),
    product: '',
    productVersion: '',
    terminalId: '',
    terminalName: getIntl().formatMessage({
      id: 'pages.runtime.sessions.bridge.notReported',
      defaultMessage: '未上报',
    }),
    terminalStatus: 'offline',
    terminalLastReportAt: '',
    osUser: '',
    status: 'active',
    startedAt: '',
    lastEventAt: '',
    riskCount: 0,
    blockedCount: 0,
    anomalyCount: 0,
    rawEventCount: 0,
    unrecognizedCount: 0,
    summary: '',
  };
}

/**
 * 把真实 trace、对话投影与 AI 研判适配成原型的会话详情模型，
 * 再交给既有的详情面板渲染。
 */
export default function SessionDetailBridge({
  sessionId,
  item,
  activeTab,
  focusItemId,
  refreshToken,
  onTabChange,
  onSelectEvidence,
  onCopyLink,
  onViewTerminal,
  onJumpToItem,
  onOpenCoverage,
}: Props) {
  const intl = useIntl();
  const state = useWorkbenchDetail(sessionId);
  const { refresh } = state;

  useEffect(() => {
    if (refreshToken <= 0) return;
    refresh();
  }, [refreshToken, refresh]);

  const detail = useMemo<SessionDetail | undefined>(() => {
    if (!state.trace) return undefined;
    const base = item ?? sessionFromTrace(state.trace, state.endpoint);
    const judgments = buildJudgments(state.conversation, state.judgments);
    return {
      session: enrichSession(
        base,
        state.trace,
        judgments,
        state.endpoint,
        state.conversation,
      ),
      turns: buildTurns(state.trace, state.conversation),
      judgments,
      coverage: buildCoverage(state.trace, state.capabilities),
      trace: state.trace,
      collectionNote: state.conversationError
        ? intl.formatMessage(
            {
              id: 'pages.runtime.sessions.bridge.conversationLoadFailed',
              defaultMessage: '对话加载失败：{error}。回放只包含已读取的事件。',
            },
            { error: state.conversationError },
          )
        : state.conversation?.truncated
          ? intl.formatMessage({
              id: 'pages.runtime.sessions.bridge.conversationTruncated',
              defaultMessage:
                '对话事件超过可加载上限，回放不完整；更多事件请查看「执行链路」。',
            })
          : undefined,
      judgmentNote: state.judgmentsError
        ? intl.formatMessage(
            {
              id: 'pages.runtime.sessions.bridge.judgmentLoadFailed',
              defaultMessage:
                'AI 研判读取失败：{error}。“没有研判”不代表没有风险。',
            },
            { error: state.judgmentsError },
          )
        : undefined,
      lastRefreshedAt: new Date().toISOString(),
    };
  }, [
    intl,
    item,
    state.trace,
    state.conversation,
    state.conversationError,
    state.judgments,
    state.judgmentsError,
    state.endpoint,
    state.capabilities,
  ]);

  if (!detail && state.error) {
    return (
      <Alert
        type="error"
        showIcon
        title={intl.formatMessage(
          {
            id: 'pages.runtime.sessions.bridge.detailLoadFailed',
            defaultMessage: '会话详情读取失败：{error}',
          },
          { error: state.error },
        )}
      />
    );
  }

  return (
    <SessionDetailPanel
      session={detail?.session ?? item ?? placeholderSession(sessionId)}
      detail={detail}
      loading={state.loading && !detail}
      activeTab={activeTab}
      focusItemId={focusItemId}
      onTabChange={onTabChange}
      onSelectEvidence={onSelectEvidence}
      onCopyLink={onCopyLink}
      onViewTerminal={onViewTerminal}
      onJumpToItem={onJumpToItem}
      onOpenCoverage={onOpenCoverage}
    />
  );
}
