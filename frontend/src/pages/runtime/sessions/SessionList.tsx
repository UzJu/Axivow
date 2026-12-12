import { useIntl } from '@umijs/max';
import { Empty, Skeleton, Tag } from 'antd';
import type { ReactNode } from 'react';
import { ProductTag } from '@/components/AIInventory';
import EndpointIdentity from '@/components/EndpointIdentity';
import {
  formatDuration,
  formatRelativeTime,
  groupSessions,
  type SessionGroup,
  sessionStatusLabel,
  sessionTitle,
} from './browser-model';
import type { SessionPageItem } from './types';

const SKELETON_ROWS = ['s1', 's2', 's3', 's4', 's5', 's6', 's7', 's8'];

type Props = {
  items: SessionPageItem[];
  loading?: boolean;
  selectedId?: string;
  serverTime?: string;
  now?: Date;
  onSelect: (sessionId: string) => void;
  empty?: ReactNode;
};

function statusDotClass(status?: string) {
  if (status === 'active') return 'is-active';
  if (status === 'resumed') return 'is-resumed';
  if (status === 'ended') return 'is-ended';
  return '';
}

function SessionRow({
  item,
  selected,
  now,
  onSelect,
}: {
  item: SessionPageItem;
  selected: boolean;
  now: Date;
  onSelect: (sessionId: string) => void;
}) {
  const intl = useIntl();
  const risk = item.risk_count ?? 0;
  const blocked = item.blocked_count ?? 0;
  const gap = item.coverage_gap_count ?? 0;

  return (
    <button
      type="button"
      aria-pressed={selected}
      className={`session-browser-row${selected ? ' is-selected' : ''}`}
      onClick={() => onSelect(item.id)}
    >
      <span className="session-browser-row-head">
        <span
          className={`session-browser-dot ${statusDotClass(item.status)}`}
        />
        <span className="session-browser-row-title">{sessionTitle(item)}</span>
        <span className="session-browser-row-time">
          {formatRelativeTime(item.last_event_at ?? item.started_at, now)}
        </span>
      </span>

      <span className="session-browser-row-meta">
        <ProductTag product={item.agent_product} />
        {item.fidelity ? (
          <span className="session-browser-row-fidelity">{item.fidelity}</span>
        ) : null}
        <EndpointIdentity
          layout="inline"
          hostname={item.hostname}
          endpointId={item.endpoint_id}
          owner={item.endpoint_owner}
        />
        <span>
          {item.os_user_id ||
            intl.formatMessage({
              id: 'pages.runtime.sessions.list.unknownUser',
              defaultMessage: '未知用户',
            })}
        </span>
      </span>

      <span className="session-browser-row-foot">
        <span>{sessionStatusLabel(item.status)}</span>
        <span>
          {intl.formatMessage({
            id: 'pages.runtime.sessions.list.duration',
            defaultMessage: '时长',
          })}{' '}
          {formatDuration(
            item.started_at,
            item.ended_at ?? item.last_event_at,
            now,
          )}
        </span>
        <span className="session-browser-row-risk">
          {risk > 0 ? (
            <Tag color="orange">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.list.riskCount',
                  defaultMessage: '风险 {count}',
                },
                { count: risk },
              )}
            </Tag>
          ) : null}
          {blocked > 0 ? (
            <Tag color="red">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.list.blockedCount',
                  defaultMessage: '阻断 {count}',
                },
                { count: blocked },
              )}
            </Tag>
          ) : null}
          {gap > 0 ? (
            <Tag color="gold">
              {intl.formatMessage(
                {
                  id: 'pages.runtime.sessions.list.gapCount',
                  defaultMessage: '缺口 {count}',
                },
                { count: gap },
              )}
            </Tag>
          ) : null}
        </span>
      </span>
    </button>
  );
}

function Group({
  group,
  ...rest
}: { group: SessionGroup } & Omit<Props, 'items' | 'loading' | 'empty'>) {
  return (
    <section
      aria-label={group.label}
      className="session-browser-group"
      key={group.key}
    >
      <div className="session-browser-group-head">
        <span>{group.label}</span>
        <span className="session-browser-group-count">
          {group.items.length}
        </span>
      </div>
      {group.items.map((item) => (
        <SessionRow
          key={item.id}
          item={item}
          selected={rest.selectedId === item.id}
          now={rest.now ?? new Date()}
          onSelect={rest.onSelect}
        />
      ))}
    </section>
  );
}

/** 当前页会话列表；只对当前页分组，不在客户端做全局排序。 */
export default function SessionList({
  items,
  loading,
  selectedId,
  serverTime,
  now,
  onSelect,
  empty,
}: Props) {
  const intl = useIntl();
  if (loading) {
    return (
      <div className="session-browser-list" aria-busy="true">
        {SKELETON_ROWS.map((key) => (
          <div className="session-browser-row-skeleton" key={key}>
            <Skeleton active title paragraph={{ rows: 2 }} />
          </div>
        ))}
      </div>
    );
  }

  if (!items.length) {
    return (
      <div className="session-browser-list">
        {empty ?? (
          <Empty
            description={intl.formatMessage({
              id: 'pages.runtime.sessions.list.empty',
              defaultMessage: '当前筛选下没有会话',
            })}
          />
        )}
      </div>
    );
  }

  const groups = groupSessions(items, serverTime);
  const reference = now ?? new Date();

  return (
    <div className="session-browser-list">
      {groups.map((group) => (
        <Group
          key={group.key}
          group={group}
          selectedId={selectedId}
          now={reference}
          onSelect={onSelect}
        />
      ))}
    </div>
  );
}
