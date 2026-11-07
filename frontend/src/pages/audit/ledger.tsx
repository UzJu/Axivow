import {
  CloudDownloadOutlined,
  DownloadOutlined,
  FileProtectOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { useModel } from '@umijs/max';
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

const ledgerOutcomeMeta: Record<string, { label: string; color: string }> = {
  requested: { label: '已请求', color: 'gold' },
  approved: { label: '已批准', color: 'blue' },
  denied: { label: '已拒绝', color: 'red' },
  dispatched: { label: '已下发', color: 'gold' },
  acknowledged: { label: '已确认收到', color: 'blue' },
  executing: { label: '执行中', color: 'processing' },
  succeeded: { label: '已成功', color: 'green' },
  partial: { label: '部分成功', color: 'orange' },
  failed: { label: '失败', color: 'red' },
  unsupported: { label: '不支持', color: 'red' },
  expired: { label: '已过期', color: 'orange' },
  recovered: { label: '已恢复', color: 'cyan' },
  verified: { label: '已验证', color: 'green' },
};

const outcomeOptions = [
  { label: '全部结果', value: 'all' },
  ...Object.entries(ledgerOutcomeMeta).map(([value, meta]) => ({
    value,
    label: meta.label,
  })),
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

const outcomeOf = (outcome: string) =>
  ledgerOutcomeMeta[outcome] ?? { label: outcome, color: 'default' };

/**
 * 账本事件视图：按 seq 升序读取 append-only 审计链，支持区间链校验和
 * 有界 JSONL 导出。校验只证明链内一致性，外部篡改发现依赖 WORM/签名锚定。
 */
export default function AuditLedgerView() {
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
      setError(messageOf(err, '审计账本加载失败，请稍后重试'));
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [action, targetType, outcome, since, until]);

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
      message.error(messageOf(err, '审计账本加载失败，请稍后重试'));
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
      message.error(messageOf(err, '审计链校验失败，请稍后重试'));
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
      message.success('审计账本 JSONL 已开始下载');
    } catch (err) {
      message.error(messageOf(err, '审计账本导出失败，请缩小范围后重试'));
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

  const columns: ColumnsType<AuditLedgerEntry> = [
    {
      title: 'seq',
      dataIndex: 'seq',
      key: 'seq',
      width: 84,
      render: (value: number) => <span className="audit-time">#{value}</span>,
    },
    {
      title: '时间',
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
      title: '动作 / 目标',
      key: 'action',
      render: (_, record) => (
        <div className="audit-action__text">
          <strong>{record.action || '—'}</strong>
          <small>
            {record.target_type || '平台'}
            {record.target_id ? <code>{shortId(record.target_id)}</code> : null}
          </small>
        </div>
      ),
    },
    {
      title: '结果',
      key: 'outcome',
      width: 130,
      render: (_, record) => {
        const meta = outcomeOf(record.outcome);
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: '来源',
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
          <Tooltip title={record.hash || '无'}>
            <code>{record.hash ? shortId(record.hash) : '—'}</code>
          </Tooltip>
          <Tooltip title={record.prev_hash || '链首'}>
            <small>
              {record.prev_hash ? shortId(record.prev_hash) : '链首'}
            </small>
          </Tooltip>
        </div>
      ),
    },
  ];

  const emptyText = (
    <div className="access-empty">
      <strong>{hasFilters ? '没有匹配的账本事件' : '账本还没有事件'}</strong>
      <span>
        {hasFilters
          ? '调整动作、目标类型、结果或时间范围后重试。'
          : '安全关键操作会按 seq 追加到组织审计链，这里只读展示。'}
      </span>
      {hasFilters ? (
        <Button size="small" onClick={resetFilters}>
          清除筛选
        </Button>
      ) : null}
    </div>
  );

  return (
    <div className="audit-ledger">
      <div className="audit-ledger-meta">
        <span>
          链头 seq <strong>{head ? head.next_seq - 1 : '—'}</strong>
        </span>
        <span>
          最新 hash{' '}
          <code>{head?.last_hash ? shortId(head.last_hash) : '—'}</code>
        </span>
        <span>
          最近追加{' '}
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
          刷新
        </Button>
      </div>

      <div className="access-toolbar">
        <Input.Search
          allowClear
          placeholder="动作，如 endpoint 或 endpoint.disable"
          aria-label="按动作筛选账本事件"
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
          placeholder="目标类型，如 endpoint"
          aria-label="按目标类型筛选账本事件"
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
          placeholder="全部结果"
          aria-label="按结果筛选账本事件"
          style={{ width: 160 }}
          value={outcome}
          onChange={(value) => setOutcome(value)}
          options={outcomeOptions.filter((option) => option.value !== 'all')}
        />
        <DatePicker.RangePicker
          showTime={{ format: 'HH:mm' }}
          format="YYYY-MM-DD HH:mm"
          presets={rangePresets}
          allowClear
          placeholder={['开始时间', '结束时间']}
          aria-label="按时间范围筛选账本事件"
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
        <div className="audit-ledger-actions">
          {canVerify ? (
            <Button
              icon={<SafetyCertificateOutlined />}
              loading={verifying}
              onClick={() => void runVerify()}
            >
              链校验
            </Button>
          ) : null}
          {canExport ? (
            <Button
              icon={<DownloadOutlined />}
              loading={exporting}
              onClick={() => void runExport()}
            >
              导出 JSONL
            </Button>
          ) : null}
        </div>
      </div>

      {verification ? <ChainVerificationResult result={verification} /> : null}

      {error ? (
        <Alert
          type="error"
          showIcon
          title="审计账本加载失败"
          description={error}
          style={{ marginBottom: 16 }}
          action={
            <Button size="small" onClick={() => void load()}>
              重试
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
                      label: '原因',
                      children: record.reason_code
                        ? `${record.reason_code}${record.reason ? ` · ${record.reason}` : ''}`
                        : record.reason || '—',
                    },
                    {
                      key: 'request',
                      label: '请求 ID',
                      children: record.request_id || '—',
                    },
                    {
                      key: 'command',
                      label: '命令 ID',
                      children: record.command_id || '—',
                    },
                    {
                      key: 'approval',
                      label: '审批 ID',
                      children: record.approval_id || '—',
                    },
                    {
                      key: 'chain',
                      label: '链 ID',
                      children: record.chain_id || '—',
                    },
                    {
                      key: 'recorded',
                      label: '写入时间',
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
          已加载 {rows.length} 条
          {nextCursor ? '，还有更新的记录' : '，已到最新记录'}
        </span>
        {nextCursor ? (
          <Button loading={loadingMore} onClick={() => void loadMore()}>
            加载更新记录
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
            label: '异步导出',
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
                  label: '法律保留',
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
