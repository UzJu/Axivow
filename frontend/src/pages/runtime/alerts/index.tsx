import {
  CloseCircleFilled,
  ExclamationCircleFilled,
  InfoCircleFilled,
  QuestionCircleOutlined,
  ReloadOutlined,
  WarningFilled,
} from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import { useModel, useSearchParams, Link } from '@umijs/max';
import { Alert, Button, Select, Tag, Tooltip, Typography } from 'antd';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { listEndpoints } from '@/services/ant-design-pro/api';
import type {
  RuntimeAlert,
  RuntimeAlertRuleInfo,
} from '@/services/axivow/alerts';
import {
  listAlertRuleCatalog,
  listRuntimeAlerts,
} from '@/services/axivow/alerts';
import AlertDetailDrawer from './detail-drawer';
import { DetectionSourceTag, JudgmentTag } from './judgment-ui';
import {
  agentProductLabel,
  alertSession,
  effectMeta,
  formatAlertTime,
  resultMeta,
  categoryLabel,
  ruleTitle,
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
 * 运行时告警：列表回答“哪条规则、影响谁、结果如何”，详情抽屉再展开
 * 命中依据、检测逻辑、上下文与分诊。规则标题来自 builtin_rules 目录，
 * 目录或端点映射不可用时回退到原始 ID。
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
  const [protectionId, setProtectionId] = useState<string | undefined>(
    () => searchParams.get('protection_id') ?? undefined,
  );
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState<RuntimeAlert | null>(null);
  const [ruleCatalog, setRuleCatalog] = useState<
    ReadonlyMap<string, RuntimeAlertRuleInfo>
  >(new Map());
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
        protection_id: protectionId,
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
  }, [status, severity, endpointId, sessionId, protectionId, page, pageSize]);

  // 规则目录与端点主机名只用于可读映射；加载失败保持空映射，列回退原始 ID。
  const loadLookups = useCallback(async () => {
    const [rules, endpoints] = await Promise.allSettled([
      listAlertRuleCatalog(),
      listEndpoints(),
    ]);
    if (rules.status === 'fulfilled') {
      setRuleCatalog(new Map(rules.value.map((rule) => [rule.id, rule])));
    }
    if (endpoints.status === 'fulfilled') {
      setEndpointNames(
        new Map(
          (endpoints.value.items ?? []).map((endpoint) => [
            endpoint.id,
            endpoint.hostname,
          ]),
        ),
      );
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    void loadLookups();
  }, [loadLookups]);

  const refresh = () => {
    void load();
    void loadLookups();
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
    width: 190,
    render: (_, record) => <JudgmentTag judgment={record.judgment} />,
  };

  const columns: ProColumns<RuntimeAlert>[] = [
    {
      title: '严重度',
      dataIndex: 'severity',
      width: 100,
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
      width: 320,
      render: (_, record) => {
        const hasRule = Boolean(record.rule_id);
        const title = hasRule ? ruleTitle(record.rule_id, ruleCatalog) : '';
        const reason = record.reason?.trim() ?? '';
        const basis = hasRule ? title : reason || categoryLabel(record.category);
        return (
          <div className="alert-rule-cell">
            <div className="alert-basis-cell__head">
              <DetectionSourceTag
                source={record.detection_source}
                hasRule={hasRule}
              />
              {!hasRule && record.category ? (
                <span className="alert-basis-cell__category">
                  {categoryLabel(record.category)}
                </span>
              ) : null}
            </div>
            <span className="alert-rule-cell__title" title={basis}>
              {basis}
            </span>
            {hasRule && record.rule_id !== title ? (
              <Typography.Text
                code
                type="secondary"
                className="alert-rule-cell__id"
                ellipsis={{ tooltip: record.rule_id }}
              >
                {record.rule_id}
              </Typography.Text>
            ) : null}
          </div>
        );
      },
    },
    {
      title: '命中对象',
      key: 'evidence',
      width: 220,
      render: (_, record) => {
        const evidence = record.evidence?.filter(Boolean) ?? [];
        const hasEvidence = evidence.length > 0;
        const text = hasEvidence
          ? evidence[0]
          : record.rule_id
            ? record.reason || '—'
            : '会话上下文';
        const tooltip = hasEvidence
          ? evidence.join('\n')
          : record.rule_id
            ? record.reason
            : '该告警依据会话上下文判定，没有单条工具证据。';
        return (
          <Typography.Text ellipsis={{ tooltip }} style={{ maxWidth: 210 }}>
            {text}
          </Typography.Text>
        );
      },
    },
    {
      title: 'AI Agent',
      dataIndex: 'agent_product',
      width: 130,
      render: (_, record) =>
        agentProductLabel(scopeValue(record.scope, 'agent_product')) ||
        '未提供',
    },
    {
      title: '端点',
      dataIndex: 'endpoint_id',
      width: 160,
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
      width: 150,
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
      width: 180,
      render: (_, record) => {
        const meta = resultMeta(record);
        const effect = effectMeta(record.effect_status);
        const tag = <Tag color={meta.color}>{meta.label}</Tag>;
        return effect.note ? <Tooltip title={effect.note}>{tag}</Tooltip> : tag;
      },
    },
    ...(canReadJudgment ? [judgmentColumn] : []),
    {
      title: '命中次数',
      dataIndex: 'count',
      width: 90,
      render: (_, record) => record.count ?? '—',
    },
    {
      title: '最近出现',
      dataIndex: 'last_seen',
      width: 170,
      render: (_, record) => formatAlertTime(record.last_seen),
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 110,
      render: (_, record) => {
        const meta = statusMeta(record.status);
        return <Tag color={meta.color}>{meta.label}</Tag>;
      },
    },
    {
      title: '详情',
      key: 'actions',
      width: 80,
      render: (_, record) => (
        <Button
          type="link"
          size="small"
          onClick={(event) => {
            event.stopPropagation();
            setSelected(record);
          }}
        >
          详情
        </Button>
      ),
    },
  ];

  const emptyText = error
    ? '告警加载失败。'
    : loading
      ? '正在加载告警…'
      : '没有符合条件的告警。';

  return (
    <div className="alerts-page">
      <header className="alerts-page__heading">
        <div>
          <h1>运行时告警</h1>
          <p>聚焦风险、核查执行证据，并沿会话上下文完成调查与处置。</p>
        </div>
        <Button icon={<ReloadOutlined />} loading={loading} onClick={refresh}>
          刷新告警
        </Button>
      </header>
      <div className="alerts-page__metrics">
        <div>
          <span>筛选结果 · 告警总数</span>
          <strong>{loading ? '—' : total}</strong>
        </div>
        <div>
          <span>本页 · 待处理</span>
          <strong>
            {loading
              ? '—'
              : items.filter((item) => item.status === 'open').length}
          </strong>
        </div>
        <div>
          <span>本页 · 高危 / 严重</span>
          <strong>
            {loading
              ? '—'
              : items.filter((item) =>
                  ['high', 'critical'].includes(item.severity),
                ).length}
          </strong>
        </div>
        <div>
          <span>本页 · 关联端点</span>
          <strong>
            {loading
              ? '—'
              : new Set(
                  items
                    .map((item) => scopeValue(item.scope, 'endpoint_id'))
                    .filter(Boolean),
                ).size}
          </strong>
        </div>
      </div>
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

      <ProTable<RuntimeAlert>
        headerTitle="告警队列"
        size="middle"
        rowClassName={(record) =>
          record.alert_id === selected?.alert_id ? 'alerts-page__selected' : ''
        }
        rowKey="alert_id"
        search={false}
        options={{ reload: false, density: false, setting: false }}
        loading={loading}
        dataSource={items}
        columns={columns}
        scroll={{ x: canReadJudgment ? 1390 : 1200 }}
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
          protectionId ? (
            <Tag
              key="rule"
              closable
              onClose={() => {
                setProtectionId(undefined);
                setPage(1);
              }}
            >
              规则：{ruleTitle(protectionId, ruleCatalog)}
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

      <AlertDetailDrawer
        alert={selected}
        canTriage={canTriage}
        canRunJudgment={canRunJudgment}
        canReadJudgment={canReadJudgment}
        ruleCatalog={ruleCatalog}
        endpointNames={endpointNames}
        onClose={() => setSelected(null)}
        onUpdated={handleUpdated}
      />
    </div>
  );
}
