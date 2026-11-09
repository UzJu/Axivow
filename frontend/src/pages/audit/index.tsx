import { AuditOutlined, ReloadOutlined } from '@ant-design/icons';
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
  actionCategories,
  actionMeta,
  actorLabel,
  describeAction,
  describeResult,
  describeTarget,
  outcomeMeta,
  outcomeOf,
  shortId,
} from './catalog';
import AuditDetail from './detail';
import AuditHealthSummary from './health';
import AuditLedgerView from './ledger';
import './style.less';

const PAGE_SIZE = 30;

const messageOf = (error: unknown) =>
  error instanceof Error ? error.message : '审计记录加载失败，请稍后重试';

const outcomeOptions = [
  { label: '全部结果', value: 'all' },
  { label: '成功', value: 'success' },
  { label: '已发起', value: 'requested' },
  { label: '无样本', value: 'unavailable' },
  { label: '失败', value: 'failed' },
];

const rangePresets = [
  {
    label: '近 24 小时',
    value: () => [dayjs().subtract(24, 'hour'), dayjs()] as [Dayjs, Dayjs],
  },
  {
    label: '近 7 天',
    value: () => [dayjs().subtract(7, 'day'), dayjs()] as [Dayjs, Dayjs],
  },
  {
    label: '近 30 天',
    value: () => [dayjs().subtract(30, 'day'), dayjs()] as [Dayjs, Dayjs],
  },
];

const actionOptions = actionCategories.map((category) => ({
  label: category,
  options: Object.entries(actionMeta)
    .filter(([, meta]) => meta.category === category)
    .map(([value, meta]) => ({ value, label: meta.label })),
}));

export default function AuditPage() {
  const { message } = AntApp.useApp();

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
    ? `${range[0].format('MM-DD HH:mm')} 至 ${range[1].format('MM-DD HH:mm')}`
    : '全部时间';
  const attentionCount = summary
    ? (summary.outcomes?.requested ?? 0) +
      (summary.outcomes?.unavailable ?? 0) +
      (summary.outcomes?.failed ?? 0)
    : undefined;

  const columns: ColumnsType<AuditRecord> = [
    {
      title: '时间',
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
      title: '操作人',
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
      title: '操作',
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
      title: '结果',
      key: 'outcome',
      width: 150,
      render: (_, record) => {
        const key = outcomeOf(record.result);
        const meta = outcomeMeta[key];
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
          aria-label={`查看 ${describeAction(record.action).label} 详情`}
        >
          详情
        </Button>
      ),
    },
  ];

  const emptyText = (
    <div className="access-empty">
      <strong>{hasFilters ? '没有匹配的操作记录' : '还没有操作记录'}</strong>
      <span>
        {hasFilters
          ? '调整操作人、操作类型、结果或时间范围后重试。'
          : '平台用户的账号、模型、评估与处置操作会在这里按时间倒序出现。'}
      </span>
      {hasFilters ? (
        <Button size="small" onClick={resetFilters}>
          清除筛选
        </Button>
      ) : null}
    </div>
  );

  return (
    <SecurityPage
      icon={<AuditOutlined />}
      title="审计日志"
      subtitle="平台用户在控制台内的账号、模型、评估、处置与响应操作台账，按时间倒序记录。"
      actions={
        <>
          <Segmented
            value={view}
            onChange={(value) => setView(value as 'records' | 'ledger')}
            options={[
              { label: '操作台账', value: 'records' },
              { label: '账本事件', value: 'ledger' },
            ]}
          />
          {view === 'records' ? (
            <Button
              icon={<ReloadOutlined />}
              loading={loading}
              onClick={() => void load()}
            >
              刷新
            </Button>
          ) : null}
        </>
      }
    >
      <div className="access-view audit-view">
        <AuditHealthSummary />

        {view === 'records' ? (
          <>
            <section className="audit-overview" aria-label="审计概要">
              <StatStrip
                items={[
                  {
                    key: 'total',
                    label: '操作总数',
                    value: summary?.total ?? '—',
                    note: rangeLabel,
                  },
                  {
                    key: 'actors',
                    label: '操作人',
                    value: summary?.actors.length ?? '—',
                  },
                  {
                    key: 'success',
                    label: '成功',
                    value: summary?.outcomes?.success ?? '—',
                  },
                  {
                    key: 'attention',
                    label: '需关注',
                    value: attentionCount ?? '—',
                    note: '已发起 / 无样本 / 失败',
                  },
                ]}
              />
              <div className="audit-actors">
                <span className="audit-actors__label">操作人</span>
                <button
                  type="button"
                  className={`audit-actor-chip ${actorId ? '' : 'is-selected'}`}
                  aria-pressed={!actorId}
                  onClick={() => setActorId(undefined)}
                >
                  全部操作人
                  <em>{summary?.total ?? 0}</em>
                </button>
                {summary?.actors.map((actor) => (
                  <button
                    key={actor.actor_id}
                    type="button"
                    className={`audit-actor-chip ${actorId === actor.actor_id ? 'is-selected' : ''}`}
                    aria-pressed={actorId === actor.actor_id}
                    title={`${actorLabel(actor)} · ${actor.count} 次操作`}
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
                  <span className="audit-actors__hint">正在汇总操作人…</span>
                ) : null}
              </div>
            </section>

            {error ? (
              <Alert
                type="error"
                showIcon
                title="审计记录加载失败"
                description={error}
                style={{ marginBottom: 16 }}
                action={
                  <Button size="small" onClick={() => void load()}>
                    重试
                  </Button>
                }
              />
            ) : null}

            <SectionCard title="操作台账" extra={<Tag>{rows.length} 条</Tag>}>
              <div className="access-toolbar">
                <Select
                  allowClear
                  showSearch={{ optionFilterProp: 'label' }}
                  placeholder="全部操作类型"
                  aria-label="按操作类型筛选"
                  style={{ width: 220 }}
                  value={action}
                  onChange={(value) => setAction(value)}
                  options={actionOptions}
                />
                <Segmented
                  value={outcome ?? 'all'}
                  onChange={(value) =>
                    setOutcome(
                      value === 'all' ? undefined : (value as AuditOutcome),
                    )
                  }
                  options={outcomeOptions}
                />
                <DatePicker.RangePicker
                  showTime={{ format: 'HH:mm' }}
                  format="YYYY-MM-DD HH:mm"
                  presets={rangePresets}
                  allowClear
                  placeholder={['开始时间', '结束时间']}
                  aria-label="按时间范围筛选"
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
                    清除筛选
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
                  已加载 {rows.length} 条
                  {nextCursor ? '，还有更早的记录' : '，已到最早记录'}
                </span>
                {nextCursor ? (
                  <Button loading={loadingMore} onClick={() => void loadMore()}>
                    加载更早记录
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
