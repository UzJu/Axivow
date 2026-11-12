import {
  AlertOutlined,
  CloseCircleFilled,
  ExclamationCircleFilled,
  EyeInvisibleOutlined,
  InfoCircleFilled,
  MoreOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  RightOutlined,
  WarningFilled,
} from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { Link, useModel, useSearchParams } from '@umijs/max';
import {
  Alert,
  App as AntApp,
  Button,
  Dropdown,
  Input,
  Segmented,
  Select,
  Space,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { SecurityPage, StatStrip } from '@/components/SecurityPage';
import { listEndpoints } from '@/services/ant-design-pro/api';
import type {
  RuntimeAlert,
  RuntimeAlertStatus,
} from '@/services/axivow/alerts';
import {
  listRuntimeAlerts,
  triageRuntimeAlert,
} from '@/services/axivow/alerts';
import AlertDetailDrawer from './detail-drawer';
import RuntimeDetectionFindingsView from './findings-view';
import { JudgmentTag } from './judgment-ui';
import {
  agentProductLabel,
  alertSession,
  effectMeta,
  formatAlertTimeShort,
  resultMeta,
  scopeValue,
  severityMeta,
  statusMeta,
  triageStatusOptions,
} from './model';
import './style.less';

const PAGE_SIZE = 20;

const severityOptions = [
  { value: 'critical', label: '严重' },
  { value: 'high', label: '高危' },
  { value: 'medium', label: '中危' },
  { value: 'low', label: '低危' },
];

/** 严重度同时用图标与文字表达，不能只靠颜色区分。 */
const severityIcons: Record<string, ReactNode> = {
  critical: <CloseCircleFilled />,
  high: <ExclamationCircleFilled />,
  medium: <WarningFilled />,
  low: <InfoCircleFilled />,
};

function severityIcon(severity?: string): ReactNode {
  return severity ? (
    (severityIcons[severity] ?? <InfoCircleFilled />)
  ) : (
    <QuestionCircleOutlined />
  );
}

/**
 * 运行时告警：列表回答“检测依据、影响谁、结果如何”，详情抽屉再展开
 * 命中依据、检测历史、上下文与分诊。检测来源与依据来自后端 detection 字段，
 * 后端未提供时显示“—”，前端不推断规则语义。
 */
export default function RuntimeAlertsPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canTriage = permissions.includes('runtime:triage');
  const canRunJudgment = permissions.includes('runtime:judgment_run');
  const canReadJudgment = permissions.includes('runtime:judgment_read');
  const { message, modal } = AntApp.useApp();
  const [searchParams, setSearchParams] = useSearchParams();
  const view = searchParams.get('view') === 'findings' ? 'findings' : 'alerts';
  const [findingsRefreshKey, setFindingsRefreshKey] = useState(0);

  const [items, setItems] = useState<RuntimeAlert[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(() => {
    const value = Number(searchParams.get('page'));
    return Number.isInteger(value) && value > 0 ? value : 1;
  });
  const [pageSize, setPageSize] = useState(() => {
    const value = Number(searchParams.get('page_size'));
    return Number.isInteger(value) && value > 0 ? value : PAGE_SIZE;
  });
  const [status, setStatus] = useState<string | undefined>(
    () => searchParams.get('status') ?? undefined,
  );
  const [severity, setSeverity] = useState<string | undefined>(
    () => searchParams.get('severity') ?? undefined,
  );
  const [endpointId, setEndpointId] = useState<string | undefined>(
    () => searchParams.get('endpoint_id') ?? undefined,
  );
  const [sessionId, setSessionId] = useState<string | undefined>(
    () => searchParams.get('session_id') ?? undefined,
  );
  const [q, setQ] = useState<string | undefined>(
    () => searchParams.get('q') ?? undefined,
  );
  const [qDraft, setQDraft] = useState(() => searchParams.get('q') ?? '');
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState<RuntimeAlert | null>(null);
  const [endpointNames, setEndpointNames] = useState<
    ReadonlyMap<string, string>
  >(new Map());
  const requestId = useRef(0);

  const syncQuery = useCallback(
    (patch: Record<string, string | number | undefined>) => {
      const next = new URLSearchParams(searchParams);
      for (const [key, value] of Object.entries(patch)) {
        if (value === undefined || value === '') next.delete(key);
        else next.set(key, String(value));
      }
      setSearchParams(next, { replace: true });
    },
    [searchParams, setSearchParams],
  );

  const load = useCallback(async () => {
    const id = ++requestId.current;
    setLoading(true);
    try {
      const data = await listRuntimeAlerts({
        status,
        severity,
        endpoint_id: endpointId,
        session_id: sessionId,
        q,
        limit: pageSize,
        offset: (page - 1) * pageSize,
      });
      if (id !== requestId.current) return;
      setItems(data.items ?? []);
      setTotal(data.total ?? 0);
      setError('');
    } catch (err) {
      if (id !== requestId.current) return;
      setError(err instanceof Error ? err.message : '告警列表加载失败');
    } finally {
      if (id === requestId.current) setLoading(false);
    }
  }, [status, severity, endpointId, sessionId, q, page, pageSize]);

  /** 搜索只在回车或点击按钮时生效，避免每次输入都打后端。 */
  const applySearch = (value: string) => {
    const next = value.trim();
    setQDraft(next);
    setQ(next || undefined);
    setPage(1);
    syncQuery({ q: next || undefined, page: undefined });
  };

  // 端点主机名只用于可读映射；加载失败保持空映射，列回退原始 ID。
  const loadEndpoints = useCallback(async () => {
    try {
      const endpoints = await listEndpoints();
      setEndpointNames(
        new Map(
          (endpoints.items ?? []).map((endpoint) => [
            endpoint.id,
            endpoint.hostname,
          ]),
        ),
      );
    } catch {
      // 端点映射失败不影响告警本身；列回退展示 endpoint_id。
    }
  }, []);

  useEffect(() => {
    if (view === 'alerts') void load();
  }, [load, view]);

  useEffect(() => {
    setSelectedIds([]);
  }, [status, severity, endpointId, sessionId, q, page, pageSize]);

  useEffect(() => {
    void loadEndpoints();
  }, [loadEndpoints]);

  const refresh = () => {
    void load();
    void loadEndpoints();
  };

  /** 告警与检测结论共用页面头部，切换时清空不再适用的抽屉与筛选语义。 */
  const changeView = (next: string | number) => {
    const nextView = next === 'findings' ? 'findings' : 'alerts';
    if (nextView === 'findings') setSelected(null);
    syncQuery({ view: nextView === 'findings' ? 'findings' : undefined });
  };

  const refreshActiveView = () => {
    if (view === 'findings') {
      setFindingsRefreshKey((value) => value + 1);
      return;
    }
    refresh();
  };

  const handleUpdated = (updated: RuntimeAlert) => {
    setSelected(updated);
    setItems((prev) =>
      prev.map((item) => (item.alert_id === updated.alert_id ? updated : item)),
    );
  };

  const triageLabel = (value: string) =>
    triageStatusOptions().find((option) => option.value === value)?.label ??
    value;

  const applyTriage = useCallback(
    async (ids: string[], nextStatus: RuntimeAlertStatus) => {
      const results = await Promise.allSettled(
        ids.map((id) => triageRuntimeAlert(id, { status: nextStatus })),
      );
      const updated = results.flatMap((result) =>
        result.status === 'fulfilled' ? [result.value] : [],
      );
      if (updated.length > 0) {
        setItems((prev) =>
          prev.map(
            (item) =>
              updated.find((next) => next.alert_id === item.alert_id) ?? item,
          ),
        );
        setSelected((prev) =>
          prev
            ? (updated.find((next) => next.alert_id === prev.alert_id) ?? prev)
            : prev,
        );
      }
      setSelectedIds([]);
      const failed = results.length - updated.length;
      if (updated.length > 0) {
        message.success(
          `已将 ${updated.length} 条告警标记为${triageLabel(nextStatus)}`,
        );
      }
      if (failed > 0) {
        message.error(`${failed} 条告警处置失败，请重试`);
      }
      void load();
    },
    [load, message],
  );

  const confirmTriage = (ids: string[], nextStatus: RuntimeAlertStatus) => {
    modal.confirm({
      title: `将 ${ids.length} 条告警标记为${triageLabel(nextStatus)}？`,
      content: '处置结果会写入审计记录。',
      okText: '确认',
      cancelText: '取消',
      onOk: () => applyTriage(ids, nextStatus),
    });
  };

  const quickTriageMenu = (record: RuntimeAlert) => ({
    items: [
      { key: 'triaged', label: '标记为已处理' },
      { key: 'false_positive', label: '标记为误报' },
      { key: 'resolved', label: '标记为已解决' },
    ],
    onClick: ({ key }: { key: string }) =>
      confirmTriage([record.alert_id], key as RuntimeAlertStatus),
  });

  const bulkTriageMenu = {
    items: [
      { key: 'triaged', label: '标记为已处理' },
      { key: 'false_positive', label: '标记为误报' },
      { key: 'resolved', label: '标记为已解决' },
    ],
    onClick: ({ key }: { key: string }) =>
      confirmTriage(selectedIds, key as RuntimeAlertStatus),
  };

  const judgmentColumn: ProColumns<RuntimeAlert> = {
    title: 'AI 研判',
    key: 'judgment',
    width: 110,
    render: (_, record) => (
      <JudgmentTag judgment={record.judgment} compact showShadow={false} />
    ),
  };

  const columns: ProColumns<RuntimeAlert>[] = [
    {
      title: '严重度',
      dataIndex: 'severity',
      width: 80,
      render: (_, record) => {
        const meta = severityMeta(record.severity);
        return (
          <Tag color={meta.color} icon={severityIcon(record.severity)}>
            {meta.label}
          </Tag>
        );
      },
    },
    {
      title: '检测依据',
      key: 'detection_basis',
      width: 200,
      render: (_, record) => {
        const detection = record.detection;
        const basis = detection?.basis_title ?? '—';
        const agent =
          agentProductLabel(scopeValue(record.scope, 'agent_product')) ||
          'Agent 未提供';
        const meta = [
          detection?.source_label,
          detection?.category_label,
          agent,
          record.count > 1 ? `命中 ${record.count} 次` : null,
        ]
          .filter(Boolean)
          .join(' · ');
        const shadow =
          record.detection?.shadow === true || record.judgment?.shadow === true;
        return (
          <div className="alert-basis-cell">
            <span className="alert-basis-cell__head">
              <span className="alert-basis-cell__title" title={basis}>
                {basis}
              </span>
              {shadow ? (
                <Tooltip title="影子告警：只记录判定，不改变告警、阻断或执行结果。">
                  <Tag
                    color="purple"
                    variant="outlined"
                    icon={<EyeInvisibleOutlined />}
                    style={{ marginInlineEnd: 0 }}
                  >
                    影子
                  </Tag>
                </Tooltip>
              ) : null}
            </span>
            <span className="alert-basis-cell__meta" title={meta}>
              {detection?.source_label ? (
                <span>{detection.source_label}</span>
              ) : null}
              {detection?.source_label && detection?.category_label
                ? ' · '
                : null}
              {detection?.category_label ? (
                <span>{detection.category_label}</span>
              ) : null}
              {detection?.source_label || detection?.category_label
                ? ' · '
                : null}
              <span>{agent}</span>
              {record.count > 1 ? (
                <>
                  {' · '}
                  <span>命中 {record.count} 次</span>
                </>
              ) : null}
            </span>
          </div>
        );
      },
    },
    {
      title: '端点',
      dataIndex: 'endpoint_id',
      width: 130,
      render: (_, record) => {
        const endpointId = scopeValue(record.scope, 'endpoint_id');
        if (!endpointId) return '未提供';
        const hostname = endpointNames.get(endpointId);
        return hostname ? (
          <Tooltip title={endpointId}>
            <span>{hostname}</span>
          </Tooltip>
        ) : (
          <Typography.Text code>{endpointId}</Typography.Text>
        );
      },
    },
    {
      title: '会话',
      key: 'session',
      width: 100,
      render: (_, record) => {
        const session = alertSession(record.scope);
        if (!session.id) {
          return <Typography.Text type="secondary">未关联</Typography.Text>;
        }
        if (!session.link) {
          return <Typography.Text code>{session.label}</Typography.Text>;
        }
        return (
          <Tooltip title={session.id}>
            <Link to={session.link.to}>{session.label}</Link>
          </Tooltip>
        );
      },
    },
    {
      title: '执行结论',
      dataIndex: 'effect_status',
      width: 110,
      render: (_, record) => {
        const meta = resultMeta(record);
        const effect = effectMeta(record.effect_status);
        const tag = <Tag color={meta.color}>{meta.label}</Tag>;
        return effect.note ? <Tooltip title={effect.note}>{tag}</Tooltip> : tag;
      },
    },
    ...(canReadJudgment ? [judgmentColumn] : []),
    {
      title: '最近出现',
      dataIndex: 'last_seen',
      width: 100,
      render: (_, record) => formatAlertTimeShort(record.last_seen),
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 80,
      render: (_, record) => {
        const meta = statusMeta(record.status);
        return (
          <Tag color={meta.color} variant="outlined">
            {meta.label}
          </Tag>
        );
      },
    },
    {
      title: '',
      key: 'actions',
      width: canTriage ? 64 : 40,
      render: (_, record) => (
        <div
          style={{ display: 'inline-flex' }}
          onClick={(event) => event.stopPropagation()}
        >
          <Button
            type="text"
            size="small"
            icon={<RightOutlined />}
            aria-label="详情"
            onClick={() => setSelected(record)}
          />
          {canTriage ? (
            <Dropdown menu={quickTriageMenu(record)} trigger={['click']}>
              <Button
                type="text"
                size="small"
                icon={<MoreOutlined />}
                aria-label="快捷处置"
              />
            </Dropdown>
          ) : null}
        </div>
      ),
    },
  ];

  const emptyText = error
    ? '告警加载失败。'
    : loading
      ? '正在加载告警…'
      : '没有符合条件的告警。';

  return (
    <SecurityPage
      icon={<AlertOutlined />}
      title="运行时告警"
      subtitle="聚焦风险、核查执行证据，并沿会话上下文完成调查与处置。"
      actions={
        <Space size={8}>
          <Segmented
            value={view}
            onChange={changeView}
            options={[
              { label: '告警', value: 'alerts' },
              { label: '检测结论', value: 'findings' },
            ]}
          />
          <Button
            icon={<ReloadOutlined />}
            loading={view === 'alerts' && loading}
            onClick={refreshActiveView}
          >
            刷新
          </Button>
        </Space>
      }
    >
      {view === 'alerts' ? (
        <>
          <StatStrip
            loading={loading}
            items={[
              { key: 'total', label: '筛选结果 · 告警总数', value: total },
              {
                key: 'open',
                label: '本页 · 待处理',
                value: items.filter((item) => item.status === 'open').length,
              },
              {
                key: 'severe',
                label: '本页 · 高危 / 严重',
                value: items.filter((item) =>
                  ['high', 'critical'].includes(item.severity),
                ).length,
              },
              {
                key: 'endpoints',
                label: '本页 · 关联端点',
                value: new Set(
                  items
                    .map((item) => scopeValue(item.scope, 'endpoint_id'))
                    .filter(Boolean),
                ).size,
              },
            ]}
          />
          {error ? (
            <Alert
              type="error"
              showIcon
              title="无法加载运行时告警"
              description={error}
              action={
                <Button size="small" onClick={refresh}>
                  重试
                </Button>
              }
            />
          ) : null}

          <div className="alerts-table">
            <ProTable<RuntimeAlert>
              headerTitle="告警队列"
              size="small"
              rowClassName={(record) =>
                record.alert_id === selected?.alert_id
                  ? 'alerts-page__selected'
                  : ''
              }
              rowKey="alert_id"
              rowSelection={
                canTriage
                  ? {
                      selectedRowKeys: selectedIds,
                      onChange: (keys) => setSelectedIds(keys.map(String)),
                    }
                  : undefined
              }
              search={false}
              options={{ reload: false, density: false, setting: false }}
              loading={loading}
              dataSource={items}
              columns={columns}
              scroll={{ x: canReadJudgment ? 1014 : 904 }}
              tableLayout="fixed"
              toolBarRender={() => [
                canTriage && selectedIds.length > 0 ? (
                  <Dropdown
                    key="bulk"
                    menu={bulkTriageMenu}
                    trigger={['click']}
                  >
                    <Button type="primary" ghost>
                      批量处置（{selectedIds.length}）
                    </Button>
                  </Dropdown>
                ) : null,
                <Input.Search
                  key="q"
                  aria-label="搜索告警"
                  allowClear
                  placeholder="搜索告警名称、原因或证据"
                  enterButton="搜索"
                  value={qDraft}
                  onChange={(event) => setQDraft(event.target.value)}
                  onSearch={applySearch}
                  style={{ width: 240 }}
                />,
                q ? (
                  <Tag
                    key="q-filter"
                    closable
                    onClose={() => {
                      setQDraft('');
                      setQ(undefined);
                      setPage(1);
                      syncQuery({ q: undefined, page: undefined });
                    }}
                  >
                    搜索：{q}
                  </Tag>
                ) : null,
                endpointId ? (
                  <Tag
                    key="endpoint"
                    closable
                    onClose={() => {
                      setEndpointId(undefined);
                      setPage(1);
                      syncQuery({ endpoint_id: undefined, page: undefined });
                    }}
                  >
                    终端：{endpointNames.get(endpointId) || endpointId}
                  </Tag>
                ) : null,
                sessionId ? (
                  <Tag
                    key="session"
                    closable
                    onClose={() => {
                      setSessionId(undefined);
                      setPage(1);
                      syncQuery({ session_id: undefined, page: undefined });
                    }}
                  >
                    会话：{sessionId}
                  </Tag>
                ) : null,
                <Select
                  key="status"
                  aria-label="告警状态"
                  allowClear
                  placeholder="全部状态"
                  value={status}
                  onChange={(value) => {
                    setStatus(value);
                    setPage(1);
                    syncQuery({ status: value, page: undefined });
                  }}
                  options={triageStatusOptions()}
                  style={{ width: 150 }}
                />,
                <Select
                  key="severity"
                  aria-label="严重度"
                  allowClear
                  placeholder="全部严重度"
                  value={severity}
                  onChange={(value) => {
                    setSeverity(value);
                    setPage(1);
                    syncQuery({ severity: value, page: undefined });
                  }}
                  options={severityOptions}
                  style={{ width: 150 }}
                />,
                <Button
                  key="refresh"
                  icon={<ReloadOutlined />}
                  onClick={refresh}
                >
                  刷新
                </Button>,
              ]}
              locale={{ emptyText }}
              pagination={{
                current: page,
                pageSize,
                total,
                showSizeChanger: true,
                pageSizeOptions: [10, 20, 50],
                showTotal: (value) => `共 ${value} 条`,
                onChange: (nextPage, nextSize) => {
                  if (nextSize !== pageSize) {
                    setPageSize(nextSize);
                    setPage(1);
                    syncQuery({ page_size: nextSize, page: undefined });
                    return;
                  }
                  setPage(nextPage);
                  syncQuery({ page: nextPage, page_size: pageSize });
                },
              }}
              onRow={(record) => ({
                tabIndex: 0,
                onClick: (event) => {
                  if (
                    (event.target as HTMLElement).closest(
                      '.ant-table-selection-column',
                    )
                  ) {
                    return;
                  }
                  setSelected(record);
                },
                onKeyDown: (event) => {
                  if (
                    event.target === event.currentTarget &&
                    (event.key === 'Enter' || event.key === ' ')
                  ) {
                    event.preventDefault();
                    setSelected(record);
                  }
                },
                style: { cursor: 'pointer' },
              })}
            />
          </div>

          <AlertDetailDrawer
            alert={selected}
            canTriage={canTriage}
            canRunJudgment={canRunJudgment}
            canReadJudgment={canReadJudgment}
            endpointNames={endpointNames}
            onClose={() => setSelected(null)}
            onUpdated={handleUpdated}
          />
        </>
      ) : (
        <RuntimeDetectionFindingsView
          refreshKey={findingsRefreshKey}
          onRefresh={() => setFindingsRefreshKey((value) => value + 1)}
          paramPrefix="finding_"
        />
      )}
    </SecurityPage>
  );
}
