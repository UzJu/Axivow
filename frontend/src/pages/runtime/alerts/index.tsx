import {
  AlertOutlined,
  CloseCircleFilled,
  ExclamationCircleFilled,
  InfoCircleFilled,
  QuestionCircleOutlined,
  ReloadOutlined,
  RightOutlined,
  WarningFilled,
} from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { Link, useModel, useSearchParams } from '@umijs/max';
import { Alert, Button, Select, Tag, Tooltip, Typography } from 'antd';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { SecurityPage, StatStrip } from '@/components/SecurityPage';
import { listEndpoints } from '@/services/ant-design-pro/api';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import AlertDetailDrawer from './detail-drawer';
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
  const [searchParams] = useSearchParams();

  const [items, setItems] = useState<RuntimeAlert[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(PAGE_SIZE);
  const [status, setStatus] = useState<string>();
  const [severity, setSeverity] = useState<string>();
  const [endpointId, setEndpointId] = useState<string | undefined>(
    () => searchParams.get('endpoint_id') ?? undefined,
  );
  const [sessionId, setSessionId] = useState<string | undefined>(
    () => searchParams.get('session_id') ?? undefined,
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState<RuntimeAlert | null>(null);
  const [endpointNames, setEndpointNames] = useState<
    ReadonlyMap<string, string>
  >(new Map());
  const requestId = useRef(0);

  const load = useCallback(async () => {
    const id = ++requestId.current;
    setLoading(true);
    try {
      const data = await listRuntimeAlerts({
        status,
        severity,
        endpoint_id: endpointId,
        session_id: sessionId,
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
  }, [status, severity, endpointId, sessionId, page, pageSize]);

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
    void load();
  }, [load]);

  useEffect(() => {
    void loadEndpoints();
  }, [loadEndpoints]);

  const refresh = () => {
    void load();
    void loadEndpoints();
  };

  const handleUpdated = (updated: RuntimeAlert) => {
    setSelected(updated);
    setItems((prev) =>
      prev.map((item) => (item.alert_id === updated.alert_id ? updated : item)),
    );
  };

  const judgmentColumn: ProColumns<RuntimeAlert> = {
    title: 'AI 研判',
    key: 'judgment',
    width: 120,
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
      width: 260,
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
        return (
          <div className="alert-basis-cell">
            <span className="alert-basis-cell__title" title={basis}>
              {basis}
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
      width: 140,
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
      width: 110,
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
      width: 120,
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
      width: 40,
      render: (_, record) => (
        <Button
          type="text"
          size="small"
          icon={<RightOutlined />}
          aria-label="详情"
          onClick={(event) => {
            event.stopPropagation();
            setSelected(record);
          }}
        />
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
        <Button icon={<ReloadOutlined />} loading={loading} onClick={refresh}>
          刷新
        </Button>
      }
    >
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
          search={false}
          options={{ reload: false, density: false, setting: false }}
          loading={loading}
          dataSource={items}
          columns={columns}
          scroll={{ x: canReadJudgment ? 1050 : 930 }}
          tableLayout="fixed"
          toolBarRender={() => [
            endpointId ? (
              <Tag
                key="endpoint"
                closable
                onClose={() => {
                  setEndpointId(undefined);
                  setPage(1);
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
              }}
              options={severityOptions}
              style={{ width: 150 }}
            />,
            <Button key="refresh" icon={<ReloadOutlined />} onClick={refresh}>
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
                return;
              }
              setPage(nextPage);
            },
          }}
          onRow={(record) => ({
            tabIndex: 0,
            onClick: () => setSelected(record),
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
    </SecurityPage>
  );
}
