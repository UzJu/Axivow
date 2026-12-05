import { AuditOutlined, ReloadOutlined } from '@ant-design/icons';
import { getIntl, useIntl } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  DatePicker,
  Segmented,
  Select,
  Table,
  Tag,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import { useCallback, useEffect, useRef, useState } from 'react';
import { UserGlyph } from '@/components/AccessControl';
import '@/components/AccessControl/style.less';
import {
  SectionCard,
  SecurityPage,
  StatStrip,
} from '@/components/SecurityPage';
import type {
  AuditOutcome,
  AuditRecord,
  AuditSummary,
} from '@/services/axivow/audit';
import { listAudit } from '@/services/axivow/audit';
import {
  actionOptions,
  actorLabel,
  describeAction,
  describeResult,
  describeTarget,
  outcomeMetaOf,
  outcomeOf,
  shortId,
} from './catalog';
import AuditDetail from './detail';
import AuditHealthSummary from './health';
import AuditLedgerView from './ledger';
import './style.less';

const PAGE_SIZE = 30;

const messageOf = (error: unknown) =>
  error instanceof Error
    ? error.message
    : getIntl().formatMessage({
        id: 'pages.audit.recordsLoadFailedRetry',
        defaultMessage: '审计记录加载失败，请稍后重试',
      });

const outcomeOptions = [
  {
    id: 'pages.audit.outcomeAll',
    defaultMessage: '全部结果',
    value: 'all',
  },
  {
    id: 'pages.audit.outcomeSuccess',
    defaultMessage: '成功',
    value: 'success',
  },
  {
    id: 'pages.audit.outcomeRequested',
    defaultMessage: '已发起',
    value: 'requested',
  },
  {
    id: 'pages.audit.outcomeUnavailable',
    defaultMessage: '无样本',
    value: 'unavailable',
  },
  {
    id: 'pages.audit.outcomeFailed',
    defaultMessage: '失败',
    value: 'failed',
  },
];

const rangePresets = [
  {
    id: 'pages.audit.range24h',
    defaultMessage: '近 24 小时',
    value: () => [dayjs().subtract(24, 'hour'), dayjs()] as [Dayjs, Dayjs],
  },
  {
    id: 'pages.audit.range7d',
    defaultMessage: '近 7 天',
    value: () => [dayjs().subtract(7, 'day'), dayjs()] as [Dayjs, Dayjs],
  },
  {
    id: 'pages.audit.range30d',
    defaultMessage: '近 30 天',
    value: () => [dayjs().subtract(30, 'day'), dayjs()] as [Dayjs, Dayjs],
  },
];

export default function AuditPage() {
  const intl = useIntl();
  const { message } = AntApp.useApp();
  const outcomeOptionList = outcomeOptions.map(
    ({ id, defaultMessage, value }) => ({
      label: intl.formatMessage({ id, defaultMessage }),
      value,
    }),
  );
  const rangePresetList = rangePresets.map(({ id, defaultMessage, value }) => ({
    label: intl.formatMessage({ id, defaultMessage }),
    value,
  }));
  const actionOptionList = actionOptions(intl);

  const [rows, setRows] = useState<AuditRecord[]>([]);
  const [view, setView] = useState<'records' | 'ledger'>('records');
  const [summary, setSummary] = useState<AuditSummary>();
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState('');

  const [actorId, setActorId] = useState<string>();
  const [action, setAction] = useState<string>();
  const [outcome, setOutcome] = useState<AuditOutcome>();
  const [range, setRange] = useState<[Dayjs, Dayjs] | null>(null);
  const [active, setActive] = useState<AuditRecord>();

  const since = range?.[0]?.toISOString();
  const until = range?.[1]?.toISOString();
  const requestSeq = useRef(0);

  const load = useCallback(async () => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setError('');
    try {
      const data = await listAudit({
        actor_id: actorId,
        action,
        outcome,
        since,
        until,
        limit: PAGE_SIZE,
      });
      if (seq !== requestSeq.current) return;
      setRows(data.items);
      setSummary(data.summary ?? undefined);
      setNextCursor(data.next_cursor ?? null);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      setRows([]);
      setSummary(undefined);
      setNextCursor(null);
      setError(messageOf(err));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [actorId, action, outcome, since, until]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadMore = async () => {
    if (!nextCursor || loadingMore) return;
    setLoadingMore(true);
    const seq = requestSeq.current;
    try {
      const data = await listAudit({
        actor_id: actorId,
        action,
        outcome,
        since,
        until,
        cursor: nextCursor,
        limit: PAGE_SIZE,
      });
      if (seq !== requestSeq.current) return;
      setRows((prev) => [...prev, ...data.items]);
      setNextCursor(data.next_cursor ?? null);
    } catch (err) {
      message.error(messageOf(err));
    } finally {
      setLoadingMore(false);
    }
  };

  const hasFilters = Boolean(actorId || action || outcome || range);
  const resetFilters = () => {
    setActorId(undefined);
    setAction(undefined);
    setOutcome(undefined);
    setRange(null);
  };

  const rangeLabel = range
    ? intl.formatMessage(
        {
          id: 'pages.audit.rangeLabel',
          defaultMessage: '{start} 至 {end}',
        },
        {
          start: range[0].format('MM-DD HH:mm'),
          end: range[1].format('MM-DD HH:mm'),
        },
      )
    : intl.formatMessage({
        id: 'pages.audit.allTime',
        defaultMessage: '全部时间',
      });
  const attentionCount = summary
    ? (summary.outcomes?.requested ?? 0) +
      (summary.outcomes?.unavailable ?? 0) +
      (summary.outcomes?.failed ?? 0)
    : undefined;

  const columns: ColumnsType<AuditRecord> = [
    {
      title: intl.formatMessage({
        id: 'pages.audit.colTime',
        defaultMessage: '时间',
      }),
      key: 'time',
      width: 175,
      render: (_, record) => (
        <span
          className="audit-time"
          title={dayjs(record.created_at).format('YYYY-MM-DD HH:mm:ss')}
        >
          {dayjs(record.created_at).format('YYYY-MM-DD HH:mm:ss')}
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.colActor',
        defaultMessage: '操作人',
      }),
      key: 'actor',
      width: 220,
      render: (_, record) => (
        <div className="access-identity">
          <UserGlyph seed={record.actor_id} size={32} />
          <span className="access-identity-text">
            <strong>{actorLabel(record)}</strong>
            <small>
              {record.actor_username
                ? `@${record.actor_username}`
                : record.actor_type === 'agent'
                  ? 'Agent'
                  : shortId(record.actor_id)}
            </small>
          </span>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.colAction',
        defaultMessage: '操作',
      }),
      key: 'action',
      render: (_, record) => {
        const meta = describeAction(record.action);
        return (
          <div className="audit-action">
            <span className="audit-action__icon" aria-hidden="true">
              {meta.icon}
            </span>
            <span className="audit-action__text">
              <strong>{meta.label}</strong>
              <small>
                {describeTarget(record.target_type)}
                {record.target_id ? (
                  <code>{shortId(record.target_id)}</code>
                ) : null}
              </small>
            </span>
          </div>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.colOutcome',
        defaultMessage: '结果',
      }),
      key: 'outcome',
      width: 150,
      render: (_, record) => {
        const key = outcomeOf(record.result);
        const meta = outcomeMetaOf(key);
        return (
          <span className={`audit-outcome is-${meta.tone}`} title={meta.blurb}>
            <i aria-hidden="true" />
            {meta.label}
            {key === 'failed' ? (
              <small>{describeResult(record.result)}</small>
            ) : null}
          </span>
        );
      },
    },
    {
      title: '',
      key: 'open',
      width: 76,
      align: 'right',
      render: (_, record) => (
        <Button
          type="link"
          size="small"
          onClick={(event) => {
            event.stopPropagation();
            setActive(record);
          }}
          aria-label={intl.formatMessage(
            {
              id: 'pages.audit.viewDetailAria',
              defaultMessage: '查看 {action} 详情',
            },
            { action: describeAction(record.action).label },
          )}
        >
          {intl.formatMessage({
            id: 'pages.audit.viewDetail',
            defaultMessage: '详情',
          })}
        </Button>
      ),
    },
  ];

  const emptyText = (
    <div className="access-empty">
      <strong>
        {hasFilters
          ? intl.formatMessage({
              id: 'pages.audit.emptyNoMatchTitle',
              defaultMessage: '没有匹配的操作记录',
            })
          : intl.formatMessage({
              id: 'pages.audit.emptyTitle',
              defaultMessage: '还没有操作记录',
            })}
      </strong>
      <span>
        {hasFilters
          ? intl.formatMessage({
              id: 'pages.audit.emptyNoMatchDesc',
              defaultMessage: '调整操作人、操作类型、结果或时间范围后重试。',
            })
          : intl.formatMessage({
              id: 'pages.audit.emptyDesc',
              defaultMessage:
                '平台用户的账号、模型、评估与处置操作会在这里按时间倒序出现。',
            })}
      </span>
      {hasFilters ? (
        <Button size="small" onClick={resetFilters}>
          {intl.formatMessage({
            id: 'pages.audit.clearFilters',
            defaultMessage: '清除筛选',
          })}
        </Button>
      ) : null}
    </div>
  );

  return (
    <SecurityPage
      icon={<AuditOutlined />}
      title={intl.formatMessage({
        id: 'pages.audit.title',
        defaultMessage: '审计日志',
      })}
      subtitle={intl.formatMessage({
        id: 'pages.audit.subtitle',
        defaultMessage:
          '平台用户在控制台内的账号、模型、评估、处置与响应操作台账，按时间倒序记录。',
      })}
      actions={
        <>
          <Segmented
            value={view}
            onChange={(value) => setView(value as 'records' | 'ledger')}
            options={[
              {
                label: intl.formatMessage({
                  id: 'pages.audit.viewRecords',
                  defaultMessage: '操作台账',
                }),
                value: 'records',
              },
              {
                label: intl.formatMessage({
                  id: 'pages.audit.viewLedger',
                  defaultMessage: '账本事件',
                }),
                value: 'ledger',
              },
            ]}
          />
          {view === 'records' ? (
            <Button
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={() => void load()}
            >
              {intl.formatMessage({
                id: 'pages.audit.refresh',
                defaultMessage: '刷新',
              })}
            </Button>
          ) : null}
        </>
      }
    >
      <div className="access-view audit-view">
        <AuditHealthSummary />

        {view === 'records' ? (
          <>
            <section
              className="audit-overview"
              aria-label={intl.formatMessage({
                id: 'pages.audit.overviewAria',
                defaultMessage: '审计概要',
              })}
            >
              <StatStrip
                items={[
                  {
                    key: 'total',
                    label: intl.formatMessage({
                      id: 'pages.audit.statTotal',
                      defaultMessage: '操作总数',
                    }),
                    value: summary?.total ?? '—',
                    note: rangeLabel,
                  },
                  {
                    key: 'actors',
                    label: intl.formatMessage({
                      id: 'pages.audit.colActor',
                      defaultMessage: '操作人',
                    }),
                    value: summary?.actors.length ?? '—',
                  },
                  {
                    key: 'success',
                    label: intl.formatMessage({
                      id: 'pages.audit.outcomeSuccess',
                      defaultMessage: '成功',
                    }),
                    value: summary?.outcomes?.success ?? '—',
                  },
                  {
                    key: 'attention',
                    label: intl.formatMessage({
                      id: 'pages.audit.statAttention',
                      defaultMessage: '需关注',
                    }),
                    value: attentionCount ?? '—',
                    note: intl.formatMessage({
                      id: 'pages.audit.statAttentionNote',
                      defaultMessage: '已发起 / 无样本 / 失败',
                    }),
                  },
                ]}
              />
              <div className="audit-actors">
                <span className="audit-actors__label">
                  {intl.formatMessage({
                    id: 'pages.audit.colActor',
                    defaultMessage: '操作人',
                  })}
                </span>
                <button
                  type="button"
                  className={`audit-actor-chip ${actorId ? '' : 'is-selected'}`}
                  aria-pressed={!actorId}
                  onClick={() => setActorId(undefined)}
                >
                  {intl.formatMessage({
                    id: 'pages.audit.allActors',
                    defaultMessage: '全部操作人',
                  })}
                  <em>{summary?.total ?? 0}</em>
                </button>
                {summary?.actors.map((actor) => (
                  <button
                    key={actor.actor_id}
                    type="button"
                    className={`audit-actor-chip ${actorId === actor.actor_id ? 'is-selected' : ''}`}
                    aria-pressed={actorId === actor.actor_id}
                    title={intl.formatMessage(
                      {
                        id: 'pages.audit.actorCountTitle',
                        defaultMessage: '{actor} · {count} 次操作',
                      },
                      { actor: actorLabel(actor), count: actor.count },
                    )}
                    onClick={() =>
                      setActorId(
                        actorId === actor.actor_id ? undefined : actor.actor_id,
                      )
                    }
                  >
                    <UserGlyph seed={actor.actor_id} size={20} />
                    <span>{actorLabel(actor)}</span>
                    <em>{actor.count}</em>
                  </button>
                ))}
                {!summary && loading ? (
                  <span className="audit-actors__hint">
                    {intl.formatMessage({
                      id: 'pages.audit.actorsSummarizing',
                      defaultMessage: '正在汇总操作人…',
                    })}
                  </span>
                ) : null}
              </div>
            </section>

            {error ? (
              <Alert
                type="error"
                showIcon
                title={intl.formatMessage({
                  id: 'pages.audit.recordsLoadFailed',
                  defaultMessage: '审计记录加载失败',
                })}
                description={error}
                style={{ marginBottom: 16 }}
                action={
                  <Button size="small" onClick={() => void load()}>
                    {intl.formatMessage({
                      id: 'pages.audit.retry',
                      defaultMessage: '重试',
                    })}
                  </Button>
                }
              />
            ) : null}

            <SectionCard
              title={intl.formatMessage({
                id: 'pages.audit.viewRecords',
                defaultMessage: '操作台账',
              })}
              extra={
                <Tag>
                  {intl.formatMessage(
                    {
                      id: 'pages.audit.recordsCount',
                      defaultMessage: '{count} 条',
                    },
                    { count: rows.length },
                  )}
                </Tag>
              }
            >
              <div className="access-toolbar">
                <Select
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  placeholder={intl.formatMessage({
                    id: 'pages.audit.allActions',
                    defaultMessage: '全部操作类型',
                  })}
                  aria-label={intl.formatMessage({
                    id: 'pages.audit.filterByActionAria',
                    defaultMessage: '按操作类型筛选',
                  })}
                  style={{ width: 220 }}
                  value={action}
                  onChange={(value) => setAction(value)}
                  options={actionOptionList}
                />
                <Segmented
                  value={outcome ?? 'all'}
                  onChange={(value) =>
                    setOutcome(
                      value === 'all' ? undefined : (value as AuditOutcome),
                    )
                  }
                  options={outcomeOptionList}
                />
                <DatePicker.RangePicker
                  showTime={{ format: 'HH:mm' }}
                  format="YYYY-MM-DD HH:mm"
                  presets={rangePresetList}
                  allowClear
                  placeholder={[
                    intl.formatMessage({
                      id: 'pages.audit.rangeStart',
                      defaultMessage: '开始时间',
                    }),
                    intl.formatMessage({
                      id: 'pages.audit.rangeEnd',
                      defaultMessage: '结束时间',
                    }),
                  ]}
                  aria-label={intl.formatMessage({
                    id: 'pages.audit.filterByRangeAria',
                    defaultMessage: '按时间范围筛选',
                  })}
                  style={{ width: 340 }}
                  value={range}
                  onChange={(dates) => {
                    if (!dates?.[0] || !dates?.[1]) {
                      setRange(null);
                      return;
                    }
                    setRange([dates[0], dates[1]]);
                  }}
                />
                {hasFilters ? (
                  <Button type="link" onClick={resetFilters}>
                    {intl.formatMessage({
                      id: 'pages.audit.clearFilters',
                      defaultMessage: '清除筛选',
                    })}
                  </Button>
                ) : null}
              </div>

              <Table<AuditRecord>
                className="access-table audit-table"
                rowKey="id"
                size="small"
                columns={columns}
                dataSource={rows}
                loading={loading}
                pagination={false}
                locale={{ emptyText }}
                scroll={{ x: 980 }}
                onRow={(record) => ({
                  onClick: () => setActive(record),
                  style: { cursor: 'pointer' },
                })}
              />

              <div className="audit-foot">
                <span>
                  {nextCursor
                    ? intl.formatMessage(
                        {
                          id: 'pages.audit.footMore',
                          defaultMessage: '已加载 {count} 条，还有更早的记录',
                        },
                        { count: rows.length },
                      )
                    : intl.formatMessage(
                        {
                          id: 'pages.audit.footEnd',
                          defaultMessage: '已加载 {count} 条，已到最早记录',
                        },
                        { count: rows.length },
                      )}
                </span>
                {nextCursor ? (
                  <Button loading={loadingMore} onClick={() => void loadMore()}>
                    {intl.formatMessage({
                      id: 'pages.audit.loadEarlier',
                      defaultMessage: '加载更早记录',
                    })}
                  </Button>
                ) : null}
              </div>
            </SectionCard>

            <AuditDetail record={active} onClose={() => setActive(undefined)} />
          </>
        ) : (
          <AuditLedgerView />
        )}
      </div>
    </SecurityPage>
  );
}
