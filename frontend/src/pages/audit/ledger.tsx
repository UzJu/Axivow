import {
  CloudDownloadOutlined,
  DownloadOutlined,
  FileProtectOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useIntl, useModel } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  DatePicker,
  Descriptions,
  Input,
  Select,
  Table,
  Tabs,
  Tag,
  Tooltip,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { Dayjs } from 'dayjs';
import dayjs from 'dayjs';
import { useCallback, useEffect, useRef, useState } from 'react';
import type {
  AuditChainHead,
  AuditExportRequest,
  AuditLedgerEntry,
  AuditVerifyResult,
} from '@/services/axivow/audit';
import {
  exportAudit,
  listAuditEvents,
  verifyAuditChain,
} from '@/services/axivow/audit';
import { shortId } from './catalog';
import AuditCheckpointsPanel from './checkpoints';
import AuditExportJobsPanel from './export-jobs';
import ChainVerificationResult from './integrity';
import AuditLegalHoldsPanel from './legal-holds';
import { downloadBlob, downloadFilename, messageOf } from './shared';
import './style.less';

const PAGE_SIZE = 30;

const ledgerOutcomeMeta: Record<
  string,
  { id: string; defaultMessage: string; color: string }
> = {
  requested: {
    id: 'pages.audit.ledgerRequested',
    defaultMessage: '已请求',
    color: 'gold',
  },
  approved: {
    id: 'pages.audit.ledgerApproved',
    defaultMessage: '已批准',
    color: 'blue',
  },
  denied: {
    id: 'pages.audit.ledgerDenied',
    defaultMessage: '已拒绝',
    color: 'red',
  },
  dispatched: {
    id: 'pages.audit.ledgerDispatched',
    defaultMessage: '已下发',
    color: 'gold',
  },
  acknowledged: {
    id: 'pages.audit.ledgerAcknowledged',
    defaultMessage: '已确认收到',
    color: 'blue',
  },
  executing: {
    id: 'pages.audit.ledgerExecuting',
    defaultMessage: '执行中',
    color: 'processing',
  },
  succeeded: {
    id: 'pages.audit.ledgerSucceeded',
    defaultMessage: '已成功',
    color: 'green',
  },
  partial: {
    id: 'pages.audit.ledgerPartial',
    defaultMessage: '部分成功',
    color: 'orange',
  },
  failed: {
    id: 'pages.audit.ledgerFailed',
    defaultMessage: '失败',
    color: 'red',
  },
  unsupported: {
    id: 'pages.audit.ledgerUnsupported',
    defaultMessage: '不支持',
    color: 'red',
  },
  expired: {
    id: 'pages.audit.ledgerExpired',
    defaultMessage: '已过期',
    color: 'orange',
  },
  recovered: {
    id: 'pages.audit.ledgerRecovered',
    defaultMessage: '已恢复',
    color: 'cyan',
  },
  verified: {
    id: 'pages.audit.ledgerVerified',
    defaultMessage: '已验证',
    color: 'green',
  },
};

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

const outcomeOf = (intl: ReturnType<typeof useIntl>, outcome: string) => {
  const def = ledgerOutcomeMeta[outcome];
  if (!def) return { label: outcome, color: 'default' };
  return {
    label: intl.formatMessage({
      id: def.id,
      defaultMessage: def.defaultMessage,
    }),
    color: def.color,
  };
};

/**
 * 账本事件视图：按 seq 升序读取 append-only 审计链，支持区间链校验和
 * 有界 JSONL 导出。校验只证明链内一致性，外部篡改发现依赖 WORM/签名锚定。
 */
export default function AuditLedgerView() {
  const intl = useIntl();
  const { message } = AntApp.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canVerify = permissions.includes('audit:verify');
  const canExport = permissions.includes('audit:export');

  const [rows, setRows] = useState<AuditLedgerEntry[]>([]);
  const [head, setHead] = useState<AuditChainHead>();
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState('');

  const [actionDraft, setActionDraft] = useState('');
  const [action, setAction] = useState('');
  const [targetTypeDraft, setTargetTypeDraft] = useState('');
  const [targetType, setTargetType] = useState('');
  const [outcome, setOutcome] = useState<string>();
  const [range, setRange] = useState<[Dayjs, Dayjs] | null>(null);

  const [verifying, setVerifying] = useState(false);
  const [verification, setVerification] = useState<AuditVerifyResult>();
  const [exporting, setExporting] = useState(false);
  const requestSeq = useRef(0);

  const since = range?.[0]?.toISOString();
  const until = range?.[1]?.toISOString();

  const load = useCallback(async () => {
    const seq = ++requestSeq.current;
    setLoading(true);
    setError('');
    try {
      const data = await listAuditEvents({
        action: action || undefined,
        target_type: targetType || undefined,
        outcome,
        since,
        until,
        limit: PAGE_SIZE,
      });
      if (seq !== requestSeq.current) return;
      setRows(data.items);
      setHead(data.chain_head);
      setNextCursor(data.next_cursor ?? null);
    } catch (err) {
      if (seq !== requestSeq.current) return;
      setRows([]);
      setHead(undefined);
      setNextCursor(null);
      setError(
        messageOf(
          err,
          intl.formatMessage({
            id: 'pages.audit.ledgerLoadFailedRetry',
            defaultMessage: '审计账本加载失败，请稍后重试',
          }),
        ),
      );
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [action, targetType, outcome, since, until, intl]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadMore = async () => {
    if (!nextCursor || loadingMore) return;
    setLoadingMore(true);
    const seq = requestSeq.current;
    try {
      const data = await listAuditEvents({
        action: action || undefined,
        target_type: targetType || undefined,
        outcome,
        since,
        until,
        cursor: nextCursor,
        limit: PAGE_SIZE,
      });
      if (seq !== requestSeq.current) return;
      setRows((prev) => [...prev, ...data.items]);
      setHead(data.chain_head);
      setNextCursor(data.next_cursor ?? null);
    } catch (err) {
      message.error(
        messageOf(
          err,
          intl.formatMessage({
            id: 'pages.audit.ledgerLoadFailedRetry',
            defaultMessage: '审计账本加载失败，请稍后重试',
          }),
        ),
      );
    } finally {
      setLoadingMore(false);
    }
  };

  const runVerify = async () => {
    setVerifying(true);
    try {
      const result = await verifyAuditChain();
      setVerification(result);
    } catch (err) {
      message.error(
        messageOf(
          err,
          intl.formatMessage({
            id: 'pages.audit.verifyFailedRetry',
            defaultMessage: '审计链校验失败，请稍后重试',
          }),
        ),
      );
    } finally {
      setVerifying(false);
    }
  };

  const runExport = async () => {
    setExporting(true);
    try {
      const blob = await exportAudit({
        action: action || undefined,
        target_type: targetType || undefined,
        outcome,
        since,
        until,
      });
      if (!blob) return;
      downloadBlob(blob, downloadFilename('axivow-audit', 'jsonl'));
      message.success(
        intl.formatMessage({
          id: 'pages.audit.exportStarted',
          defaultMessage: '审计账本 JSONL 已开始下载',
        }),
      );
    } catch (err) {
      message.error(
        messageOf(
          err,
          intl.formatMessage({
            id: 'pages.audit.exportFailed',
            defaultMessage: '审计账本导出失败，请缩小范围后重试',
          }),
        ),
      );
    } finally {
      setExporting(false);
    }
  };

  const resetFilters = () => {
    setActionDraft('');
    setAction('');
    setTargetTypeDraft('');
    setTargetType('');
    setOutcome(undefined);
    setRange(null);
  };

  const hasFilters = Boolean(action || targetType || outcome || range);

  const exportFilter: AuditExportRequest = {
    action: action || undefined,
    target_type: targetType || undefined,
    outcome,
    since,
    until,
  };

  const outcomeOptions = [
    {
      label: intl.formatMessage({
        id: 'pages.audit.outcomeAll',
        defaultMessage: '全部结果',
      }),
      value: 'all',
    },
    ...Object.entries(ledgerOutcomeMeta).map(([value, def]) => ({
      value,
      label: intl.formatMessage({
        id: def.id,
        defaultMessage: def.defaultMessage,
      }),
    })),
  ];
  const rangePresetList = rangePresets.map(({ id, defaultMessage, value }) => ({
    label: intl.formatMessage({ id, defaultMessage }),
    value,
  }));

  const columns: ColumnsType<AuditLedgerEntry> = [
    {
      title: 'seq',
      dataIndex: 'seq',
      key: 'seq',
      width: 84,
      render: (value: number) => <span className="audit-time">#{value}</span>,
    },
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
          title={dayjs(record.occurred_at).format('YYYY-MM-DD HH:mm:ss')}
        >
          {dayjs(record.occurred_at).format('YYYY-MM-DD HH:mm:ss')}
        </span>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.ledgerActionTarget',
        defaultMessage: '动作 / 目标',
      }),
      key: 'action',
      render: (_, record) => (
        <div className="audit-action__text">
          <strong>{record.action || '—'}</strong>
          <small>
            {record.target_type ||
              intl.formatMessage({
                id: 'pages.audit.targetPlatform',
                defaultMessage: '平台',
              })}
            {record.target_id ? <code>{shortId(record.target_id)}</code> : null}
          </small>
        </div>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.colOutcome',
        defaultMessage: '结果',
      }),
      key: 'outcome',
      width: 130,
      render: (_, record) => {
        const meta = outcomeOf(intl, record.outcome);
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.audit.ledgerSource',
        defaultMessage: '来源',
      }),
      dataIndex: 'source',
      key: 'source',
      width: 110,
    },
    {
      title: 'hash / prev_hash',
      key: 'hash',
      width: 190,
      render: (_, record) => (
        <div className="audit-ledger-hash">
          <Tooltip
            title={
              record.hash ||
              intl.formatMessage({
                id: 'pages.audit.none',
                defaultMessage: '无',
              })
            }
          >
            <code>{record.hash ? shortId(record.hash) : '—'}</code>
          </Tooltip>
          <Tooltip
            title={
              record.prev_hash ||
              intl.formatMessage({
                id: 'pages.audit.chainStart',
                defaultMessage: '链首',
              })
            }
          >
            <small>
              {record.prev_hash
                ? shortId(record.prev_hash)
                : intl.formatMessage({
                    id: 'pages.audit.chainStart',
                    defaultMessage: '链首',
                  })}
            </small>
          </Tooltip>
        </div>
      ),
    },
  ];

  const emptyText = (
    <div className="access-empty">
      <strong>
        {hasFilters
          ? intl.formatMessage({
              id: 'pages.audit.ledgerEmptyNoMatchTitle',
              defaultMessage: '没有匹配的账本事件',
            })
          : intl.formatMessage({
              id: 'pages.audit.ledgerEmptyTitle',
              defaultMessage: '账本还没有事件',
            })}
      </strong>
      <span>
        {hasFilters
          ? intl.formatMessage({
              id: 'pages.audit.ledgerEmptyNoMatchDesc',
              defaultMessage: '调整动作、目标类型、结果或时间范围后重试。',
            })
          : intl.formatMessage({
              id: 'pages.audit.ledgerEmptyDesc',
              defaultMessage:
                '安全关键操作会按 seq 追加到组织审计链，这里只读展示。',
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
    <div className="audit-ledger">
      <div className="audit-ledger-meta">
        <span>
          {intl.formatMessage({
            id: 'pages.audit.chainHeadSeq',
            defaultMessage: '链头 seq',
          })}{' '}
          <strong>{head ? head.next_seq - 1 : '—'}</strong>
        </span>
        <span>
          {intl.formatMessage({
            id: 'pages.audit.latestHash',
            defaultMessage: '最新 hash',
          })}{' '}
          <code>{head?.last_hash ? shortId(head.last_hash) : '—'}</code>
        </span>
        <span>
          {intl.formatMessage({
            id: 'pages.audit.recentAppend',
            defaultMessage: '最近追加',
          })}{' '}
          {head?.updated_at && dayjs(head.updated_at).year() > 1970
            ? dayjs(head.updated_at).format('YYYY-MM-DD HH:mm:ss')
            : '—'}
        </span>
        <Button
          size="small"
          type="text"
          icon={<ReloadOutlined />}
          loading={loading}
          onClick={() => void load()}
        >
          {intl.formatMessage({
            id: 'pages.audit.refresh',
            defaultMessage: '刷新',
          })}
        </Button>
      </div>

      <div className="access-toolbar">
        <Input.Search
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.audit.actionPlaceholder',
            defaultMessage: '动作，如 endpoint 或 endpoint.disable',
          })}
          aria-label={intl.formatMessage({
            id: 'pages.audit.filterLedgerByActionAria',
            defaultMessage: '按动作筛选账本事件',
          })}
          style={{ width: 260 }}
          value={actionDraft}
          onChange={(event) => {
            setActionDraft(event.target.value);
            if (event.target.value === '') setAction('');
          }}
          onSearch={(value) => setAction(value.trim())}
        />
        <Input.Search
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.audit.targetTypePlaceholder',
            defaultMessage: '目标类型，如 endpoint',
          })}
          aria-label={intl.formatMessage({
            id: 'pages.audit.filterLedgerByTargetAria',
            defaultMessage: '按目标类型筛选账本事件',
          })}
          style={{ width: 200 }}
          value={targetTypeDraft}
          onChange={(event) => {
            setTargetTypeDraft(event.target.value);
            if (event.target.value === '') setTargetType('');
          }}
          onSearch={(value) => setTargetType(value.trim())}
        />
        <Select
          allowClear
          placeholder={intl.formatMessage({
            id: 'pages.audit.outcomeAll',
            defaultMessage: '全部结果',
          })}
          aria-label={intl.formatMessage({
            id: 'pages.audit.filterLedgerByOutcomeAria',
            defaultMessage: '按结果筛选账本事件',
          })}
          style={{ width: 160 }}
          value={outcome}
          onChange={(value) => setOutcome(value)}
          options={outcomeOptions.filter((option) => option.value !== 'all')}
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
            id: 'pages.audit.filterLedgerByRangeAria',
            defaultMessage: '按时间范围筛选账本事件',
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
        <div className="audit-ledger-actions">
          {canVerify ? (
            <Button
              icon={<SafetyCertificateOutlined />}
              loading={verifying}
              onClick={() => void runVerify()}
            >
              {intl.formatMessage({
                id: 'pages.audit.verifyChain',
                defaultMessage: '链校验',
              })}
            </Button>
          ) : null}
          {canExport ? (
            <Button
              icon={<DownloadOutlined />}
              loading={exporting}
              onClick={() => void runExport()}
            >
              {intl.formatMessage({
                id: 'pages.audit.exportJsonl',
                defaultMessage: '导出 JSONL',
              })}
            </Button>
          ) : null}
        </div>
      </div>

      {verification ? <ChainVerificationResult result={verification} /> : null}

      {error ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.audit.ledgerLoadFailed',
            defaultMessage: '审计账本加载失败',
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

      <div className="access-card">
        <Table<AuditLedgerEntry>
          className="access-table audit-table"
          rowKey="id"
          size="medium"
          columns={columns}
          dataSource={rows}
          loading={loading}
          pagination={false}
          locale={{ emptyText }}
          scroll={{ x: 980 }}
          expandable={{
            expandedRowRender: (record) => (
              <div className="audit-ledger-detail">
                <Descriptions
                  column={2}
                  size="small"
                  bordered
                  items={[
                    {
                      key: 'reason',
                      label: intl.formatMessage({
                        id: 'pages.audit.ledgerReason',
                        defaultMessage: '原因',
                      }),
                      children: record.reason_code
                        ? `${record.reason_code}${record.reason ? ` · ${record.reason}` : ''}`
                        : record.reason || '—',
                    },
                    {
                      key: 'request',
                      label: intl.formatMessage({
                        id: 'pages.audit.fieldRequestId',
                        defaultMessage: '请求 ID',
                      }),
                      children: record.request_id || '—',
                    },
                    {
                      key: 'command',
                      label: intl.formatMessage({
                        id: 'pages.audit.ledgerCommandId',
                        defaultMessage: '命令 ID',
                      }),
                      children: record.command_id || '—',
                    },
                    {
                      key: 'chain',
                      label: intl.formatMessage({
                        id: 'pages.audit.ledgerChainId',
                        defaultMessage: '链 ID',
                      }),
                      children: record.chain_id || '—',
                    },
                    {
                      key: 'recorded',
                      label: intl.formatMessage({
                        id: 'pages.audit.ledgerRecordedAt',
                        defaultMessage: '写入时间',
                      }),
                      children: dayjs(record.recorded_at).format(
                        'YYYY-MM-DD HH:mm:ss',
                      ),
                    },
                  ]}
                />
                <pre>
                  {JSON.stringify(
                    {
                      payload: record.payload ?? {},
                      actor_snapshot: record.actor_snapshot ?? {},
                      target_snapshot: record.target_snapshot ?? {},
                    },
                    null,
                    2,
                  )}
                </pre>
              </div>
            ),
          }}
        />
      </div>

      <div className="audit-foot">
        <span>
          {nextCursor
            ? intl.formatMessage(
                {
                  id: 'pages.audit.ledgerFootMore',
                  defaultMessage: '已加载 {count} 条，还有更新的记录',
                },
                { count: rows.length },
              )
            : intl.formatMessage(
                {
                  id: 'pages.audit.ledgerFootEnd',
                  defaultMessage: '已加载 {count} 条，已到最新记录',
                },
                { count: rows.length },
              )}
        </span>
        {nextCursor ? (
          <Button loading={loadingMore} onClick={() => void loadMore()}>
            {intl.formatMessage({
              id: 'pages.audit.loadNewer',
              defaultMessage: '加载更新记录',
            })}
          </Button>
        ) : null}
      </div>

      <Tabs
        className="audit-tabs"
        defaultActiveKey="checkpoints"
        items={[
          {
            key: 'checkpoints',
            label: 'Checkpoint',
            icon: <SafetyCertificateOutlined />,
            children: <AuditCheckpointsPanel canVerify={canVerify} />,
          },
          {
            key: 'export-jobs',
            label: intl.formatMessage({
              id: 'pages.audit.tabExportJobs',
              defaultMessage: '异步导出',
            }),
            icon: <CloudDownloadOutlined />,
            children: (
              <AuditExportJobsPanel
                canExport={canExport}
                filter={exportFilter}
              />
            ),
          },
          ...(canVerify
            ? [
                {
                  key: 'legal-holds',
                  label: intl.formatMessage({
                    id: 'pages.audit.tabLegalHolds',
                    defaultMessage: '法律保留',
                  }),
                  icon: <FileProtectOutlined />,
                  children: <AuditLegalHoldsPanel canManage />,
                },
              ]
            : []),
        ]}
      />
    </div>
  );
}
