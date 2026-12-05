import { useIntl } from '@umijs/max';
import { Alert, Button, Empty, Flex, Space, Spin, Tag, Typography } from 'antd';
import {
  type UIEvent,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  type ConversationCoverage,
  type ConversationItem,
  type ConversationPage,
  getSessionConversation,
} from '@/services/axivow/runtime';
import ConversationItemView from './ConversationItemView';
import {
  appendConversationPage,
  CONVERSATION_AUTO_LOAD_DISTANCE,
  conversationDistanceToBottom,
  conversationStateFromPage,
  conversationUnavailable,
  coverageEntries,
  coverageHasPermissionDenied,
  coverageStateColor,
  isCoverageIncomplete,
  itemsHaveTextState,
  shouldAutoLoadConversation,
} from './model';
import './style.less';

type Props = {
  sessionId: string;
  /** 上层已并行加载首页；缺省时组件自行加载。 */
  page?: ConversationPage | null;
  loading?: boolean;
  error?: string | null;
  /** 覆盖默认会话对话请求；告警等其它入口可注入自己的数据源。 */
  fetchPage?: (cursor?: string) => Promise<ConversationPage>;
  /** 当前执行图窗口内可定位的 event_id 集合。 */
  graphEventIds?: Set<string>;
  onJumpToGraph?: (item: ConversationItem) => void;
  onOpenPolicies?: () => void;
};

export default function ConversationView({
  sessionId,
  page,
  loading = false,
  error,
  fetchPage,
  graphEventIds,
  onJumpToGraph,
  onOpenPolicies,
}: Props) {
  const intl = useIntl();
  const selfLoad = page === undefined;
  const [selfPage, setSelfPage] = useState<ConversationPage | null>(null);
  const [selfLoading, setSelfLoading] = useState(selfLoad);
  const [selfError, setSelfError] = useState<string | null>(null);
  const effectivePage = selfLoad ? selfPage : page;
  const loadPage = useCallback(
    (cursor?: string) =>
      fetchPage ? fetchPage(cursor) : getSessionConversation(sessionId, cursor),
    [fetchPage, sessionId],
  );

  const [state, setState] = useState(() =>
    conversationStateFromPage(effectivePage),
  );
  const [coverage, setCoverage] = useState<ConversationCoverage | undefined>(
    effectivePage?.coverage,
  );
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState<string | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const loadingRef = useRef(false);
  // 用户停在底部时继续贴底；向上翻阅历史后不再强制跳到底部。
  const stickToBottomRef = useRef(true);
  // 已自动请求过的游标，避免游标不前进时重复请求。
  const requestedCursorsRef = useRef<Set<string>>(new Set());
  // 程序化贴底产生的 scroll 事件不应再触发下一页，否则会自动连载全部历史。
  const suppressAutoLoadUntilRef = useRef(0);

  useEffect(() => {
    if (!selfLoad) return;
    let cancelled = false;
    setSelfLoading(true);
    loadPage()
      .then((result) => {
        if (!cancelled) {
          setSelfPage(result);
          setSelfError(null);
        }
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setSelfError(
            err instanceof Error
              ? err.message
              : intl.formatMessage({
                  id: 'component.sessionTrace.conversationView.loadFailed',
                  defaultMessage: '加载对话失败',
                }),
          );
        }
      })
      .finally(() => {
        if (!cancelled) setSelfLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selfLoad, loadPage, intl]);

  useEffect(() => {
    setState(conversationStateFromPage(effectivePage));
    setCoverage(effectivePage?.coverage);
    setMoreError(null);
    requestedCursorsRef.current.clear();
  }, [effectivePage]);

  // 自动滚动到最新；仅在条目数量增加时触发，避免重渲染打断阅读。
  const itemCount = state.items.length;
  useEffect(() => {
    const element = scrollRef.current;
    if (element && stickToBottomRef.current) {
      element.scrollTop = element.scrollHeight;
      suppressAutoLoadUntilRef.current = Date.now() + 150;
    }
  }, [itemCount]);

  const loadMore = useCallback(
    async (auto = false) => {
      const cursor = state.nextCursor;
      if (!cursor || loadingRef.current) return;
      // 自动加载不重复请求同一游标；手动按钮仍可重试。
      if (auto && requestedCursorsRef.current.has(cursor)) return;
      requestedCursorsRef.current.add(cursor);
      loadingRef.current = true;
      setLoadingMore(true);
      try {
        const next = await loadPage(cursor);
        setState((current) => appendConversationPage(current, next));
        if (next.coverage) {
          setCoverage((current) => ({ ...current, ...next.coverage }));
        }
        setMoreError(null);
      } catch (err: unknown) {
        setMoreError(
          err instanceof Error
            ? err.message
            : intl.formatMessage({
                id: 'component.sessionTrace.conversationView.loadMoreFailed',
                defaultMessage: '加载更多对话失败',
              }),
        );
      } finally {
        loadingRef.current = false;
        setLoadingMore(false);
      }
    },
    [loadPage, state.nextCursor, intl],
  );

  // 内容不足一屏时没有滚动事件，主动续载直到可滚动或没有更多。
  useEffect(() => {
    const element = scrollRef.current;
    if (!element) return;
    const notScrollable = element.scrollHeight <= element.clientHeight + 1;
    if (!notScrollable) return;
    if (
      shouldAutoLoadConversation({
        hasNext: Boolean(state.nextCursor),
        loading: loadingMore,
        failed: Boolean(moreError),
        nearBottom: true,
        cursorRequested: state.nextCursor
          ? requestedCursorsRef.current.has(state.nextCursor)
          : true,
      })
    ) {
      void loadMore(true);
    }
  }, [itemCount, loadingMore, moreError, state.nextCursor, loadMore]);

  const handleScroll = (event: UIEvent<HTMLDivElement>) => {
    const element = event.currentTarget;
    const nearBottom =
      conversationDistanceToBottom(
        element.scrollHeight,
        element.scrollTop,
        element.clientHeight,
      ) <= CONVERSATION_AUTO_LOAD_DISTANCE;
    stickToBottomRef.current = nearBottom;
    if (Date.now() < suppressAutoLoadUntilRef.current) return;
    if (
      !shouldAutoLoadConversation({
        hasNext: Boolean(state.nextCursor),
        loading: loadingMore,
        failed: Boolean(moreError),
        nearBottom,
        cursorRequested: state.nextCursor
          ? requestedCursorsRef.current.has(state.nextCursor)
          : true,
      })
    ) {
      return;
    }
    void loadMore(true);
  };

  const entries = useMemo(() => coverageEntries(coverage), [coverage]);
  const incomplete =
    Boolean(effectivePage?.truncated) || isCoverageIncomplete(coverage);
  const permissionDenied =
    coverageHasPermissionDenied(coverage) ||
    itemsHaveTextState(state.items, 'permission_denied');
  const unavailable = conversationUnavailable(coverage);
  const displayError = error ?? selfError;
  const showLoading = (loading || selfLoading) && !state.items.length;

  const canJump = (item: ConversationItem) => {
    if (!onJumpToGraph) return false;
    if (!item.event_ids?.length) return false;
    if (!graphEventIds) return true;
    return item.event_ids.some((eventId) => graphEventIds.has(eventId));
  };

  return (
    <Flex vertical gap="middle" className="conversation">
      <div className="conversation__coverage">
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.sessionTrace.conversationView.coverageLabel',
            defaultMessage: '覆盖：',
          })}
        </Typography.Text>
        {entries.length ? (
          <Space size={[8, 6]} wrap>
            {entries.map((entry) => (
              <span key={entry.key} className="conversation__coverage-item">
                <Typography.Text type="secondary">
                  {entry.label}
                </Typography.Text>
                <Tag color={coverageStateColor(entry.state)}>
                  {entry.stateLabel}
                </Tag>
              </span>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'component.sessionTrace.conversationView.coverageUnknown',
              defaultMessage: '覆盖状态未上报',
            })}
          </Typography.Text>
        )}
      </div>

      {incomplete ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'component.sessionTrace.conversationView.incompleteTitle',
            defaultMessage: '结果可能不完整',
          })}
          description={intl.formatMessage({
            id: 'component.sessionTrace.conversationView.incompleteDescription',
            defaultMessage:
              '对话覆盖包含部分采集或截断；缺失部分不是“没有发生”，可结合时间线、事件和覆盖页签排查。',
          })}
        />
      ) : null}

      {permissionDenied ? (
        <Alert
          type="info"
          showIcon
          title={intl.formatMessage({
            id: 'component.sessionTrace.conversationView.permissionTitle',
            defaultMessage: '部分正文已按权限隐藏',
          })}
          description={
            <span>
              {intl.formatMessage({
                id: 'component.sessionTrace.conversationView.permissionMissingPrefix',
                defaultMessage: '当前角色缺少 ',
              })}
              <Typography.Text code>runtime:read_sensitive</Typography.Text>
              {intl.formatMessage({
                id: 'component.sessionTrace.conversationView.permissionMissingSuffix',
                defaultMessage:
                  '，无法查看用户/助手正文。可在角色管理中申请权限后重新打开会话。',
              })}
            </span>
          }
        />
      ) : null}

      {displayError ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage(
            {
              id: 'component.sessionTrace.conversationView.errorTitle',
              defaultMessage: '对话加载失败：{detail}',
            },
            { detail: displayError },
          )}
          description={intl.formatMessage({
            id: 'component.sessionTrace.conversationView.errorDescription',
            defaultMessage: '执行图、时间线和事件页签仍可继续排查。',
          })}
        />
      ) : null}

      {moreError ? (
        <Alert type="error" showIcon title={moreError} variant="filled" />
      ) : null}

      {showLoading ? (
        <Spin size="large" style={{ display: 'block', margin: '48px auto' }} />
      ) : state.items.length ? (
        <div
          className="conversation__scroll"
          ref={scrollRef}
          onScroll={handleScroll}
        >
          <ol className="conversation__list">
            {state.items.map((item) => (
              <ConversationItemView
                key={item.id}
                item={item}
                sessionId={sessionId}
                jumpable={canJump(item)}
                onJumpToGraph={() => onJumpToGraph?.(item)}
                onOpenPolicies={onOpenPolicies}
              />
            ))}
          </ol>
        </div>
      ) : displayError ? null : (
        <Empty
          description={
            <>
              <Typography.Text strong>
                {unavailable
                  ? intl.formatMessage({
                      id: 'component.sessionTrace.conversationView.emptyUnavailableTitle',
                      defaultMessage: '该产品未采集对话内容',
                    })
                  : permissionDenied
                    ? intl.formatMessage({
                        id: 'component.sessionTrace.conversationView.emptyPermissionTitle',
                        defaultMessage: '对话内容已按权限隐藏',
                      })
                    : intl.formatMessage({
                        id: 'component.sessionTrace.conversationView.emptyTitle',
                        defaultMessage: '尚未采集到可展示的对话',
                      })}
              </Typography.Text>
              <p style={{ margin: '6px 0 0' }}>
                {unavailable
                  ? intl.formatMessage({
                      id: 'component.sessionTrace.conversationView.emptyUnavailableDescription',
                      defaultMessage:
                        '该产品可能未声明消息角色，或尚未采集到用户输入；可查看覆盖、时间线和事件页签。',
                    })
                  : permissionDenied
                    ? intl.formatMessage({
                        id: 'component.sessionTrace.conversationView.emptyPermissionDescription',
                        defaultMessage:
                          '当前角色缺少 runtime:read_sensitive 权限；可在角色管理中申请后重新打开会话。',
                      })
                    : intl.formatMessage({
                        id: 'component.sessionTrace.conversationView.emptyDescription',
                        defaultMessage:
                          '事件可能尚未到达，或当前窗口没有可投影的消息；未采集不代表没有发生。',
                      })}
              </p>
            </>
          }
        />
      )}

      {state.items.length ? (
        <Space size={8} wrap>
          {state.nextCursor ? (
            <Button
              size="small"
              loading={loadingMore}
              onClick={() => void loadMore()}
            >
              {intl.formatMessage({
                id: 'component.sessionTrace.conversationView.loadMore',
                defaultMessage: '加载更多',
              })}
            </Button>
          ) : null}
          {loadingMore ? (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'component.sessionTrace.conversationView.loadingMore',
                defaultMessage: '正在加载更多对话…',
              })}
            </Typography.Text>
          ) : null}
          {!state.nextCursor && !moreError ? (
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'component.sessionTrace.conversationView.noMore',
                defaultMessage: '没有更多对话',
              })}
            </Typography.Text>
          ) : null}
        </Space>
      ) : null}
    </Flex>
  );
}
