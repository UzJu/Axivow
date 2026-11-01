import {
  ApiOutlined,
  AppstoreOutlined,
  ArrowRightOutlined,
  BellOutlined,
  CheckCircleFilled,
  ClockCircleOutlined,
  CloseCircleFilled,
  CloudOutlined,
  CloudServerOutlined,
  DisconnectOutlined,
  ExclamationCircleFilled,
  ExperimentOutlined,
  FileSearchOutlined,
  FileTextOutlined,
  FireOutlined,
  FolderOutlined,
  InfoCircleFilled,
  LinkOutlined,
  MessageOutlined,
  MinusCircleFilled,
  ReloadOutlined,
  RobotOutlined,
  RollbackOutlined,
  SafetyCertificateOutlined,
  SendOutlined,
  StopOutlined,
  SyncOutlined,
  ThunderboltOutlined,
  WarningFilled,
  WifiOutlined,
} from '@ant-design/icons';
import { Link, useAccess } from '@umijs/max';
import {
  Alert,
  Badge,
  Button,
  Card,
  Col,
  Empty,
  Flex,
  Listy,
  Progress,
  Row,
  Skeleton,
  Space,
  Statistic,
  Tag,
  Timeline,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import { createStyles } from 'antd-style';
import dayjs from 'dayjs';
import relativeTime from 'dayjs/plugin/relativeTime';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { addressClassRows } from '@/components/AIInventory/address-class';
import type {
  List as ApiList,
  AssessmentRun,
  Asset,
  ControlAction,
  Endpoint,
  Finding,
  Session,
} from '@/services/ant-design-pro/api';
import {
  listActions,
  listAssessments,
  listAssets,
  listEndpoints,
  listFindings,
  listSessions,
} from '@/services/ant-design-pro/api';
import type { ModelAddressSummary } from './service';
import { getModelAddressSummary } from './service';

dayjs.extend(relativeTime);

/** 总览自动刷新周期；页面不可见时跳过，避免后台请求。 */
const REFRESH_MS = 60_000;

const severityOrder = ['critical', 'high', 'medium', 'low', 'info'] as const;

const severityIcon: Record<string, ReactNode> = {
  critical: <CloseCircleFilled />,
  high: <WarningFilled />,
  medium: <ExclamationCircleFilled />,
  low: <InfoCircleFilled />,
  info: <MinusCircleFilled />,
};

const severityLabel: Record<string, string> = {
  critical: '严重',
  high: '高危',
  medium: '中危',
  low: '低危',
  info: '提示',
};

const severityTagColor: Record<string, string> = {
  critical: 'red',
  high: 'volcano',
  medium: 'orange',
  low: 'cyan',
  info: 'default',
};

/** AI BOM 资产类型；顺序即展示顺序。 */
const assetTypeOrder = [
  'agent',
  'skill',
  'mcp_server',
  'plugin',
  'prompt',
  'model_endpoint',
  'hook',
  'workspace',
] as const;

const assetTypeMeta: Record<
  string,
  { label: string; icon: ReactNode; color: string }
> = {
  agent: { label: 'AI Agent', icon: <RobotOutlined />, color: '#0e7c7b' },
  skill: { label: 'Skill', icon: <FileTextOutlined />, color: '#1677ff' },
  mcp_server: { label: 'MCP Server', icon: <ApiOutlined />, color: '#722ed1' },
  plugin: { label: '插件', icon: <AppstoreOutlined />, color: '#13c2c2' },
  prompt: { label: 'Prompt', icon: <MessageOutlined />, color: '#eb2f96' },
  model_endpoint: {
    label: '模型端点',
    icon: <CloudOutlined />,
    color: '#fa8c16',
  },
  hook: { label: 'Hook', icon: <LinkOutlined />, color: '#2f54eb' },
  workspace: { label: '工作区', icon: <FolderOutlined />, color: '#8c8c8c' },
};

const endpointStatusMeta: Record<
  string,
  {
    label: string;
    badge: 'success' | 'processing' | 'default' | 'error' | 'warning';
  }
> = {
  online: { label: '在线', badge: 'success' },
  degraded: { label: '异常', badge: 'warning' },
  upgrading: { label: '升级中', badge: 'processing' },
  upgrade_pending: { label: '待升级', badge: 'warning' },
  offline: { label: '离线', badge: 'error' },
  registered: { label: '已注册', badge: 'default' },
  rollback: { label: '回滚中', badge: 'processing' },
  revoked: { label: '已吊销', badge: 'default' },
  uninstalling: { label: '卸载中', badge: 'processing' },
  uninstalled: { label: '已卸载', badge: 'default' },
  uninstall_failed: { label: '卸载失败', badge: 'error' },
  uninstall_partial: { label: '部分卸载', badge: 'warning' },
};

const actionTypeLabel: Record<string, string> = {
  kill_switch: '终止开关',
  upgrade: '升级 Agent',
  scan: '立即扫描',
  uninstall: '卸载 Agent',
};

const targetTypeLabel: Record<string, string> = {
  endpoint: '终端',
  session: '会话',
  asset: '资产',
  skill: 'Skill',
};

const runningStates = new Set([
  'queued',
  'static_running',
  'ai_running',
  'sandbox_pending',
  'sandbox_running',
]);

const pendingActionStates = new Set([
  'requested',
  'authorized',
  'sent',
  'acknowledged',
  'executing',
]);

const problemEndpointStates = new Set([
  'offline',
  'degraded',
  'uninstall_failed',
  'uninstall_partial',
]);

function messageOf(error: unknown) {
  return error instanceof Error ? error.message : '加载失败';
}

function timeAgo(value: string) {
  const at = dayjs(value);
  if (!at.isValid()) return '—';
  return (
    <Tooltip title={at.format('YYYY-MM-DD HH:mm:ss')}>
      <span>{at.fromNow()}</span>
    </Tooltip>
  );
}

type Resource<T> = {
  items: T[];
  loading: boolean;
  refreshing: boolean;
  error: string;
  updatedAt: dayjs.Dayjs | null;
  refresh: () => Promise<void>;
};

// useResource 统一加载单个数据源：首次展示骨架，后续静默刷新保留旧数据。
function useResource<T>(load: () => Promise<ApiList<T>>): Resource<T> {
  const [items, setItems] = useState<T[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState('');
  const [updatedAt, setUpdatedAt] = useState<dayjs.Dayjs | null>(null);
  // loadRef 让 refresh 保持稳定；调用方即使传入内联函数也不会重置轮询。
  const loadRef = useRef(load);
  loadRef.current = load;

  const refresh = useCallback(async () => {
    setRefreshing(true);
    try {
      const resp = await loadRef.current();
      setItems(resp.items ?? []);
      setError('');
      setUpdatedAt(dayjs());
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setRefreshing(false);
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refresh();
    }, REFRESH_MS);
    return () => window.clearInterval(timer);
  }, [refresh]);

  return { items, loading, refreshing, error, updatedAt, refresh };
}

function useOverview() {
  const endpoints = useResource<Endpoint>(listEndpoints);
  const assets = useResource<Asset>(() => listAssets());
  const findings = useResource<Finding>(() => listFindings());
  const assessments = useResource<AssessmentRun>(listAssessments);
  const sessions = useResource<Session>(listSessions);
  const actions = useResource<ControlAction>(listActions);
  return { endpoints, assets, findings, assessments, sessions, actions };
}

type ModelAddressResource = {
  summary: ModelAddressSummary | null;
  loading: boolean;
  refreshing: boolean;
  error: string;
  updatedAt: dayjs.Dayjs | null;
  refresh: () => Promise<void>;
};

// 模型地址汇总是单个对象而非分页列表，单独维护加载/刷新状态。
function useModelAddressSummary(): ModelAddressResource {
  const [summary, setSummary] = useState<ModelAddressSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState('');
  const [updatedAt, setUpdatedAt] = useState<dayjs.Dayjs | null>(null);
  const refresh = useCallback(async () => {
    setRefreshing(true);
    try {
      setSummary(await getModelAddressSummary());
      setError('');
      setUpdatedAt(dayjs());
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setRefreshing(false);
      setLoading(false);
    }
  }, []);
  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refresh();
    }, REFRESH_MS);
    return () => window.clearInterval(timer);
  }, [refresh]);
  return { summary, loading, refreshing, error, updatedAt, refresh };
}

const useStyles = createStyles(({ token, css }) => {
  const hairline = token.colorBorderSecondary;
  return {
    page: css`
      display: flex;
      flex-direction: column;
      gap: 16px;
      padding-bottom: 24px;
    `,
    header: css`
      display: flex;
      align-items: flex-end;
      justify-content: space-between;
      gap: 16px;
      flex-wrap: wrap;
      padding: 4px 2px 0;
    `,
    headerTitle: css`
      display: flex;
      align-items: center;
      gap: 14px;
      min-width: 0;
    `,
    titleIcon: css`
      display: grid;
      place-items: center;
      width: 46px;
      height: 46px;
      border-radius: 12px;
      color: ${token.colorPrimary};
      background: ${token.colorPrimaryBg};
      border: 1px solid ${token.colorPrimaryBorder};
      font-size: 24px;
      flex: none;
    `,
    title: css`
      margin: 0;
      font-size: 22px;
      font-weight: 600;
      line-height: 1.25;
      color: ${token.colorTextHeading};
    `,
    subtitle: css`
      margin-top: 2px;
      font-size: 13px;
      color: ${token.colorTextSecondary};
    `,
    meta: css`
      display: flex;
      align-items: center;
      gap: 14px;
      flex-wrap: wrap;
    `,
    metaItem: css`
      display: inline-flex;
      align-items: center;
      gap: 6px;
      font-size: 12px;
      color: ${token.colorTextTertiary};
      font-variant-numeric: tabular-nums;
      white-space: nowrap;
    `,
    metricLink: css`
      display: block;
      height: 100%;
      color: inherit;
      border-radius: ${token.borderRadiusLG}px;
      &:hover {
        color: inherit;
      }
      &:focus-visible {
        outline: 2px solid ${token.colorPrimary};
        outline-offset: 2px;
      }
    `,
    metricCard: css`
      height: 100%;
      border-color: ${hairline};
      transition:
        border-color 160ms ease,
        box-shadow 160ms ease;
      &:hover {
        border-color: ${token.colorPrimaryBorderHover};
        box-shadow: ${token.boxShadowTertiary};
      }
      @media (prefers-reduced-motion: reduce) {
        transition: none;
      }
    `,
    metricHead: css`
      display: flex;
      align-items: flex-start;
      justify-content: space-between;
      gap: 8px;
    `,
    metricIdentity: css`
      display: flex;
      align-items: center;
      gap: 10px;
      min-width: 0;
    `,
    metricIcon: css`
      display: grid;
      place-items: center;
      width: 36px;
      height: 36px;
      border-radius: 10px;
      font-size: 18px;
      flex: none;
    `,
    metricTitle: css`
      overflow: hidden;
      font-size: 13px;
      color: ${token.colorTextSecondary};
      line-height: 1.4;
      white-space: nowrap;
      text-overflow: ellipsis;
    `,
    metricArrow: css`
      margin-top: 10px;
      font-size: 12px;
      color: ${token.colorTextQuaternary};
      transition: color 160ms ease;
    `,
    metricCardHoverArrow: css`
      &:hover .anticon-arrow-right {
        color: ${token.colorPrimary};
      }
      @media (prefers-reduced-motion: reduce) {
        &:hover .anticon-arrow-right {
          color: ${token.colorTextQuaternary};
        }
      }
    `,
    metricValueRow: css`
      display: flex;
      align-items: baseline;
      gap: 6px;
      margin-top: 8px;
    `,
    metricUnit: css`
      font-size: 12px;
      color: ${token.colorTextTertiary};
    `,
    metricFoot: css`
      display: flex;
      align-items: center;
      gap: 12px;
      flex-wrap: wrap;
      min-height: 30px;
      margin-top: 10px;
      padding-top: 10px;
      border-top: 1px dashed ${hairline};
      font-size: 12px;
      color: ${token.colorTextSecondary};
    `,
    footItem: css`
      display: inline-flex;
      align-items: center;
      gap: 5px;
      white-space: nowrap;
    `,
    footValue: css`
      font-weight: 600;
      color: ${token.colorTextHeading};
      font-variant-numeric: tabular-nums;
    `,
    muted: css`
      display: inline-flex;
      align-items: center;
      gap: 6px;
      color: ${token.colorTextTertiary};
    `,
    errorText: css`
      display: inline-flex;
      align-items: center;
      gap: 6px;
      color: ${token.colorWarning};
    `,
    cardTitle: css`
      display: inline-flex;
      align-items: center;
      gap: 8px;
      font-size: 14px;
      font-weight: 600;
    `,
    cardTitleIcon: css`
      font-size: 15px;
    `,
    cardFoot: css`
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      margin-top: auto;
      padding-top: 12px;
      border-top: 1px solid ${hairline};
      font-size: 12px;
      color: ${token.colorTextSecondary};
    `,
    analysisCard: css`
      height: 100%;
      display: flex;
      flex-direction: column;
      .ant-card-head {
        flex: none;
      }
      .ant-card-body {
        display: flex;
        flex: 1;
        flex-direction: column;
      }
    `,
    footLink: css`
      display: inline-flex;
      align-items: center;
      gap: 4px;
      white-space: nowrap;
    `,
    riskBody: css`
      display: flex;
      align-items: center;
      gap: 24px;
      flex-wrap: wrap;
    `,
    gaugeWrap: css`
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 8px;
      min-width: 132px;
    `,
    gaugeCenter: css`
      display: flex;
      flex-direction: column;
      align-items: center;
      line-height: 1.1;
    `,
    gaugeValue: css`
      font-size: 28px;
      font-weight: 600;
      color: ${token.colorTextHeading};
      font-variant-numeric: tabular-nums;
    `,
    gaugeLabel: css`
      margin-top: 3px;
      font-size: 12px;
      color: ${token.colorTextSecondary};
    `,
    gaugeCaption: css`
      font-size: 12px;
      color: ${token.colorTextTertiary};
    `,
    riskList: css`
      display: flex;
      flex: 1;
      flex-direction: column;
      gap: 12px;
      min-width: 220px;
    `,
    riskRow: css`
      display: flex;
      align-items: center;
      gap: 10px;
    `,
    riskIcon: css`
      display: inline-flex;
      flex: none;
      font-size: 14px;
      line-height: 1;
    `,
    riskLabel: css`
      flex: none;
      width: 36px;
      font-size: 12px;
      color: ${token.colorTextSecondary};
    `,
    riskBar: css`
      flex: 1;
      min-width: 60px;
    `,
    riskCount: css`
      min-width: 26px;
      font-size: 12px;
      font-weight: 600;
      color: ${token.colorTextHeading};
      text-align: right;
      font-variant-numeric: tabular-nums;
    `,
    assetList: css`
      display: flex;
      flex-direction: column;
      gap: 12px;
    `,
    assetRow: css`
      display: flex;
      align-items: center;
      gap: 10px;
    `,
    assetIcon: css`
      display: grid;
      place-items: center;
      width: 24px;
      height: 24px;
      border-radius: 6px;
      font-size: 13px;
      flex: none;
    `,
    assetLabel: css`
      flex: none;
      width: 88px;
      overflow: hidden;
      font-size: 12px;
      color: ${token.colorTextSecondary};
      white-space: nowrap;
      text-overflow: ellipsis;
    `,
    assetCount: css`
      min-width: 26px;
      font-size: 12px;
      font-weight: 600;
      color: ${token.colorTextHeading};
      text-align: right;
      font-variant-numeric: tabular-nums;
    `,
    modelClassList: css`
      display: flex;
      flex-direction: column;
      gap: 8px;
    `,
    modelClassRow: css`
      display: grid;
      grid-template-columns: 84px minmax(0, 1fr) 36px;
      align-items: center;
      gap: 10px;
    `,
    modelClassLabel: css`
      font-size: 12px;
      color: ${token.colorTextSecondary};
      white-space: nowrap;
    `,
    modelClassBar: css`
      margin: 0;
    `,
    modelClassCount: css`
      font-size: 12px;
      font-weight: 600;
      color: ${token.colorTextHeading};
      text-align: right;
      font-variant-numeric: tabular-nums;
    `,
    endpointBody: css`
      display: flex;
      align-items: center;
      gap: 24px;
      flex-wrap: wrap;
    `,
    statusList: css`
      display: flex;
      flex: 1;
      flex-direction: column;
      gap: 10px;
      min-width: 160px;
    `,
    statusRow: css`
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      font-size: 13px;
    `,
    statusCount: css`
      font-weight: 600;
      color: ${token.colorTextHeading};
      font-variant-numeric: tabular-nums;
    `,
    todoRow: css`
      display: flex;
      align-items: center;
      gap: 12px;
      padding: 10px 0;
      color: inherit;
      border-bottom: 1px solid ${token.colorSplit};
      &:last-child {
        border-bottom: 0;
      }
      &:hover {
        color: inherit;
      }
    `,
    todoIcon: css`
      display: grid;
      place-items: center;
      width: 32px;
      height: 32px;
      border-radius: 8px;
      font-size: 15px;
      flex: none;
    `,
    todoMain: css`
      flex: 1;
      min-width: 0;
    `,
    todoLabel: css`
      font-size: 13px;
      font-weight: 500;
      color: ${token.colorText};
    `,
    todoHint: css`
      overflow: hidden;
      font-size: 12px;
      color: ${token.colorTextTertiary};
      white-space: nowrap;
      text-overflow: ellipsis;
    `,
    todoCount: css`
      font-size: 16px;
      font-weight: 600;
      font-variant-numeric: tabular-nums;
    `,
    todoArrow: css`
      color: ${token.colorTextQuaternary};
      flex: none;
    `,
    rowTitle: css`
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
    `,
    rowMeta: css`
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
      font-size: 12px;
      color: ${token.colorTextTertiary};
    `,
    findingRow: css`
      display: flex;
      align-items: center;
      gap: 10px;
      padding: 9px 0;
      border-bottom: 1px solid ${token.colorSplit};
      &:last-child {
        border-bottom: 0;
      }
    `,
    findingIcon: css`
      display: inline-flex;
      flex: none;
      font-size: 16px;
    `,
    findingMain: css`
      flex: 1;
      min-width: 0;
    `,
    mono: css`
      font-family: ${token.fontFamilyCode};
      font-size: 12px;
      overflow-wrap: anywhere;
    `,
    timelineContent: css`
      padding-bottom: 2px;
    `,
    timelineMeta: css`
      margin-top: 2px;
      font-size: 12px;
      color: ${token.colorTextTertiary};
      font-variant-numeric: tabular-nums;
    `,
  };
});

type MetricCardProps = {
  title: string;
  icon: ReactNode;
  color: string;
  value: number | string;
  unit?: string;
  to?: string;
  loading: boolean;
  error?: string;
  footer: ReactNode;
};

function MetricCard({
  title,
  icon,
  color,
  value,
  unit,
  to,
  loading,
  error,
  footer,
}: MetricCardProps) {
  const { styles } = useStyles();
  const body = (
    <Card
      className={`${styles.metricCard} ${styles.metricCardHoverArrow}`}
      variant="outlined"
      styles={{ body: { padding: 18 } }}
    >
      <div className={styles.metricHead}>
        <div className={styles.metricIdentity}>
          <span
            className={styles.metricIcon}
            style={{ color, background: `${color}14` }}
          >
            {icon}
          </span>
          <span className={styles.metricTitle}>{title}</span>
        </div>
        {to ? <ArrowRightOutlined className={styles.metricArrow} /> : null}
      </div>
      <div className={styles.metricValueRow}>
        <Statistic
          value={error ? '—' : value}
          loading={loading}
          styles={{
            content: { fontSize: 30, fontWeight: 600, lineHeight: 1.1 },
          }}
        />
        {unit ? <span className={styles.metricUnit}>{unit}</span> : null}
      </div>
      <div className={styles.metricFoot}>
        {error ? (
          <span className={styles.errorText}>
            <ExclamationCircleFilled /> 数据不可用
          </span>
        ) : loading ? (
          <span className={styles.muted}>
            <SyncOutlined spin /> 正在加载
          </span>
        ) : (
          footer
        )}
      </div>
    </Card>
  );

  if (!to) return body;
  return (
    <Link to={to} className={styles.metricLink}>
      {body}
    </Link>
  );
}

function CardEmpty({
  description,
  action,
}: {
  description: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        flex: 1,
        padding: '20px 0',
      }}
    >
      <Flex vertical align="center" gap={4}>
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description={
            <Typography.Text type="secondary">{description}</Typography.Text>
          }
        />
        {action}
      </Flex>
    </div>
  );
}

function CardLoading() {
  return <Skeleton active paragraph={{ rows: 4 }} title={{ width: '40%' }} />;
}

function FootStat({
  icon,
  color,
  label,
  value,
}: {
  icon: ReactNode;
  color?: string;
  label: string;
  value: ReactNode;
}) {
  const { styles } = useStyles();
  return (
    <span className={styles.footItem}>
      <span style={color ? { color } : undefined}>{icon}</span>
      {label}
      <span className={styles.footValue}>{value}</span>
    </span>
  );
}

export default function OverviewPage() {
  const { token } = theme.useToken();
  const access = useAccess();
  const { styles } = useStyles();
  const resources = useOverview();
  const modelAddress = useModelAddressSummary();

  const endpoints = resources.endpoints.items;
  const assets = resources.assets.items;
  const findings = resources.findings.items;
  const assessments = resources.assessments.items;
  const sessions = resources.sessions.items;
  const actions = resources.actions.items;

  const endpointTotal = endpoints.length;
  const endpointHostnames = new Map(
    endpoints.map((endpoint) => [endpoint.id, endpoint.hostname]),
  );
  const onlineEndpoints = endpoints.filter((e) => e.status === 'online').length;
  const problemEndpoints = endpoints.filter((e) =>
    problemEndpointStates.has(e.status),
  ).length;
  const onlineRate = endpointTotal
    ? Math.round((onlineEndpoints / endpointTotal) * 100)
    : 0;

  const assetTotal = assets.length;
  const assetApproved = assets.filter((a) => a.approved).length;
  const assetPendingApproval = assets.filter(
    (a) => a.observed && !a.approved,
  ).length;

  const severityColors: Record<string, string> = {
    critical: token.colorError,
    high: '#fa541c',
    medium: token.colorWarning,
    low: token.colorInfo,
    info: token.colorTextTertiary,
  };
  const severityRows = severityOrder.map((key) => {
    const count = findings.filter((f) => f.severity === key).length;
    return {
      key,
      label: severityLabel[key],
      color: severityColors[key],
      count,
      percent: findings.length
        ? Math.round((count / findings.length) * 100)
        : 0,
    };
  });
  const criticalFindings =
    severityRows.find((row) => row.key === 'critical')?.count ?? 0;
  const highFindings =
    severityRows.find((row) => row.key === 'high')?.count ?? 0;
  const highRiskFindings = criticalFindings + highFindings;
  const highRiskRate = findings.length
    ? Math.round((highRiskFindings / findings.length) * 100)
    : 0;
  const openFindings = findings.filter((f) => f.state === 'open').length;
  const openHighFindings = findings.filter(
    (f) => f.state === 'open' && ['critical', 'high'].includes(f.severity),
  ).length;

  const runningSessions = sessions.filter(
    (s) => s.status === 'active' || s.status === 'resumed',
  ).length;
  const activeSessions = sessions.filter((s) => s.status === 'active').length;
  const resumedSessions = sessions.filter((s) => s.status === 'resumed').length;

  const runningAssessments = assessments.filter((a) =>
    runningStates.has(a.state),
  ).length;
  const completedAssessments = assessments.filter(
    (a) => a.state === 'completed',
  ).length;
  const problematicAssessments = assessments.filter(
    (a) => a.state === 'failed' || a.state === 'inconclusive',
  ).length;

  const pendingActions = actions.filter((a) =>
    pendingActionStates.has(a.status),
  ).length;
  const succeededActions = actions.filter(
    (a) => a.status === 'succeeded' || a.status === 'recovered',
  ).length;

  const recentFindings = [...findings]
    .sort(
      (a, b) => dayjs(b.created_at).valueOf() - dayjs(a.created_at).valueOf(),
    )
    .slice(0, 5);
  const recentActions = [...actions]
    .sort(
      (a, b) => dayjs(b.created_at).valueOf() - dayjs(a.created_at).valueOf(),
    )
    .slice(0, 5);

  const endpointStatusCounts: Record<string, number> = {};
  for (const endpoint of endpoints) {
    endpointStatusCounts[endpoint.status] =
      (endpointStatusCounts[endpoint.status] ?? 0) + 1;
  }
  const endpointStatusRows = [
    ...Object.entries(endpointStatusMeta)
      .filter(([key]) => (endpointStatusCounts[key] ?? 0) > 0)
      .map(([key, meta]) => ({
        key,
        label: meta.label,
        badge: meta.badge,
        count: endpointStatusCounts[key],
      })),
    ...Object.entries(endpointStatusCounts)
      .filter(([key]) => !(key in endpointStatusMeta))
      .map(([key, count]) => ({
        key,
        label: key,
        badge: 'default' as const,
        count,
      })),
  ];

  const assetCounts: Record<string, number> = {};
  for (const asset of assets) {
    assetCounts[asset.asset_type] = (assetCounts[asset.asset_type] ?? 0) + 1;
  }
  const assetRows = assetTypeOrder
    .map((key) => ({
      key,
      count: assetCounts[key] ?? 0,
      meta: assetTypeMeta[key],
    }))
    .filter((row) => row.count > 0);
  const unknownAssetRows = Object.entries(assetCounts)
    .filter(([key]) => !(key in assetTypeMeta))
    .map(([key, count]) => ({
      key,
      count,
      meta: {
        label: key,
        icon: <AppstoreOutlined />,
        color: token.colorTextTertiary,
      },
    }));

  const actionStatusMeta: Record<
    string,
    { label: string; color: string; icon: ReactNode }
  > = {
    requested: {
      label: '已请求',
      color: token.colorInfo,
      icon: <SendOutlined />,
    },
    authorized: {
      label: '已授权',
      color: token.colorInfo,
      icon: <SafetyCertificateOutlined />,
    },
    sent: { label: '已下发', color: token.colorInfo, icon: <SendOutlined /> },
    acknowledged: {
      label: '已确认',
      color: token.colorSuccess,
      icon: <CheckCircleFilled />,
    },
    executing: {
      label: '执行中',
      color: token.colorPrimary,
      icon: <SyncOutlined />,
    },
    succeeded: {
      label: '已成功',
      color: token.colorSuccess,
      icon: <CheckCircleFilled />,
    },
    recovered: {
      label: '已恢复',
      color: token.colorSuccess,
      icon: <CheckCircleFilled />,
    },
    failed: {
      label: '失败',
      color: token.colorError,
      icon: <CloseCircleFilled />,
    },
    unsupported: {
      label: '不支持',
      color: token.colorError,
      icon: <StopOutlined />,
    },
    rolled_back: {
      label: '已回滚',
      color: token.colorWarning,
      icon: <RollbackOutlined />,
    },
    expired: {
      label: '已过期',
      color: token.colorWarning,
      icon: <ClockCircleOutlined />,
    },
  };

  const todos = [
    {
      key: 'approval',
      count: assetPendingApproval,
      label: '待审批资产',
      hint: '观察到的 AI 资产尚未完成审批',
      icon: <SafetyCertificateOutlined />,
      color: token.colorWarning,
      to: access.canAssets ? '/inventory/assets' : undefined,
    },
    {
      key: 'findings',
      count: openHighFindings,
      label: '未处理高危发现',
      hint: '严重或高危且状态为 open 的检测发现',
      icon: <FireOutlined />,
      color: token.colorError,
      to: access.canFindings ? '/detection/skills' : undefined,
    },
    {
      key: 'actions',
      count: pendingActions,
      label: '待处理响应',
      hint: '等待终端确认或执行的控制动作',
      icon: <ThunderboltOutlined />,
      color: token.colorInfo,
      to: access.canActions ? '/runtime/actions' : undefined,
    },
    {
      key: 'endpoints',
      count: problemEndpoints,
      label: '异常终端',
      hint: '离线、降级或卸载失败的终端',
      icon: <DisconnectOutlined />,
      color: token.colorError,
      to: access.canEndpoints ? '/inventory/endpoints' : undefined,
    },
    {
      key: 'assessments',
      count: problematicAssessments,
      label: '异常评估任务',
      hint: '失败或无法判定，需要重新评估',
      icon: <ExperimentOutlined />,
      color: token.colorWarning,
      to: access.canFindings ? '/detection/skills' : undefined,
    },
  ].filter((item) => item.count > 0);

  const sourceErrors = [
    { label: '终端', error: resources.endpoints.error },
    { label: 'AI 资产', error: resources.assets.error },
    { label: '模型地址', error: modelAddress.error },
    { label: '检测发现', error: resources.findings.error },
    { label: '评估任务', error: resources.assessments.error },
    { label: 'Agent 会话', error: resources.sessions.error },
    { label: '响应动作', error: resources.actions.error },
  ].filter((source) => source.error);

  const refreshingAll =
    resources.endpoints.refreshing ||
    resources.assets.refreshing ||
    modelAddress.refreshing ||
    resources.findings.refreshing ||
    resources.assessments.refreshing ||
    resources.sessions.refreshing ||
    resources.actions.refreshing;

  const updatedAt = [
    resources.endpoints.updatedAt,
    resources.assets.updatedAt,
    modelAddress.updatedAt,
    resources.findings.updatedAt,
    resources.assessments.updatedAt,
    resources.sessions.updatedAt,
    resources.actions.updatedAt,
  ].reduce<dayjs.Dayjs | null>(
    (latest, current) =>
      current && (!latest || current.isAfter(latest)) ? current : latest,
    null,
  );

  const modelClassRows = addressClassRows(modelAddress.summary?.classes ?? []);
  const modelClassColor: Record<string, string> = {
    official: token.colorSuccess,
    official_cloud: token.colorPrimary,
    aggregator: token.colorWarning,
    self_hosted: token.colorTextTertiary,
    mixed: token.colorWarning,
    unofficial: token.colorError,
    unknown: token.colorTextQuaternary,
  };

  const refreshAll = () => {
    void resources.endpoints.refresh();
    void resources.assets.refresh();
    void resources.findings.refresh();
    void resources.assessments.refresh();
    void resources.sessions.refresh();
    void resources.actions.refresh();
    void modelAddress.refresh();
  };

  const cardStyles = {
    header: { padding: '12px 18px', minHeight: 46 },
    body: { padding: 18 },
  };

  return (
    <div className={styles.page}>
      <div className={styles.header}>
        <div className={styles.headerTitle}>
          <span className={styles.titleIcon}>
            <SafetyCertificateOutlined />
          </span>
          <div>
            <h1 className={styles.title}>安全总览</h1>
            <div className={styles.subtitle}>
              AI Agent 资产、风险与运行态势 · 自动刷新 {REFRESH_MS / 1000} 秒
            </div>
          </div>
        </div>
        <div className={styles.meta}>
          <span className={styles.metaItem}>
            <SyncOutlined spin={refreshingAll} /> 实时同步
          </span>
          <span className={styles.metaItem}>
            <ClockCircleOutlined />
            更新于 {updatedAt ? updatedAt.format('HH:mm:ss') : '—'}
          </span>
          <Button
            icon={<ReloadOutlined />}
            loading={refreshingAll}
            onClick={refreshAll}
          >
            立即刷新
          </Button>
        </div>
      </div>

      {sourceErrors.length > 0 ? (
        <Alert
          type="warning"
          showIcon
          title="部分数据源加载失败"
          description={sourceErrors
            .map((source) => `${source.label}：${source.error}`)
            .join('；')}
          action={
            <Button size="small" onClick={refreshAll}>
              重试
            </Button>
          }
        />
      ) : null}

      <Row gutter={[16, 16]}>
        <Col xs={24} sm={12} lg={8} xxl={4}>
          <MetricCard
            title="终端"
            icon={<CloudServerOutlined />}
            color={token.colorPrimary}
            value={endpointTotal}
            unit="台"
            to={access.canEndpoints ? '/inventory/endpoints' : undefined}
            loading={resources.endpoints.loading}
            error={resources.endpoints.error}
            footer={
              <>
                <FootStat
                  icon={<WifiOutlined />}
                  color={token.colorSuccess}
                  label="在线"
                  value={`${onlineEndpoints} / ${endpointTotal}`}
                />
                <FootStat
                  icon={<DisconnectOutlined />}
                  color={token.colorError}
                  label="异常"
                  value={problemEndpoints}
                />
              </>
            }
          />
        </Col>
        <Col xs={24} sm={12} lg={8} xxl={4}>
          <MetricCard
            title="AI 资产"
            icon={<AppstoreOutlined />}
            color="#3155d9"
            value={assetTotal}
            unit="项"
            to={access.canAssets ? '/inventory/assets' : undefined}
            loading={resources.assets.loading}
            error={resources.assets.error}
            footer={
              <>
                <FootStat
                  icon={<CheckCircleFilled />}
                  color={token.colorSuccess}
                  label="已审批"
                  value={assetApproved}
                />
                <FootStat
                  icon={<SafetyCertificateOutlined />}
                  color={token.colorWarning}
                  label="待审批"
                  value={assetPendingApproval}
                />
              </>
            }
          />
        </Col>
        <Col xs={24} sm={12} lg={8} xxl={4}>
          <MetricCard
            title="高风险发现"
            icon={<FireOutlined />}
            color={token.colorError}
            value={highRiskFindings}
            unit="项"
            to={access.canFindings ? '/detection/skills' : undefined}
            loading={resources.findings.loading}
            error={resources.findings.error}
            footer={
              <>
                <FootStat
                  icon={<ExclamationCircleFilled />}
                  color={token.colorWarning}
                  label="未处理"
                  value={openHighFindings}
                />
                <FootStat
                  icon={<CloseCircleFilled />}
                  color={token.colorError}
                  label="严重"
                  value={criticalFindings}
                />
              </>
            }
          />
        </Col>
        <Col xs={24} sm={12} lg={8} xxl={4}>
          <MetricCard
            title="运行中会话"
            icon={<ThunderboltOutlined />}
            color="#722ed1"
            value={runningSessions}
            unit="个"
            to={access.canRuntime ? '/runtime/sessions' : undefined}
            loading={resources.sessions.loading}
            error={resources.sessions.error}
            footer={
              <>
                <FootStat
                  icon={<WifiOutlined />}
                  color={token.colorSuccess}
                  label="活跃"
                  value={activeSessions}
                />
                <FootStat
                  icon={<SyncOutlined />}
                  color={token.colorInfo}
                  label="已恢复"
                  value={resumedSessions}
                />
              </>
            }
          />
        </Col>
        <Col xs={24} sm={12} lg={8} xxl={4}>
          <MetricCard
            title="评估任务"
            icon={<ExperimentOutlined />}
            color="#13c2c2"
            value={assessments.length}
            unit="个"
            to={access.canFindings ? '/detection/skills' : undefined}
            loading={resources.assessments.loading}
            error={resources.assessments.error}
            footer={
              <>
                <FootStat
                  icon={<SyncOutlined />}
                  color={token.colorInfo}
                  label="进行中"
                  value={runningAssessments}
                />
                <FootStat
                  icon={<CheckCircleFilled />}
                  color={token.colorSuccess}
                  label="已完成"
                  value={completedAssessments}
                />
              </>
            }
          />
        </Col>
        <Col xs={24} sm={12} lg={8} xxl={4}>
          <MetricCard
            title="待处理响应"
            icon={<SendOutlined />}
            color={token.colorWarning}
            value={pendingActions}
            unit="项"
            to={access.canActions ? '/runtime/actions' : undefined}
            loading={resources.actions.loading}
            error={resources.actions.error}
            footer={
              <>
                <FootStat
                  icon={<ClockCircleOutlined />}
                  color={token.colorWarning}
                  label="等待处理"
                  value={pendingActions}
                />
                <FootStat
                  icon={<CheckCircleFilled />}
                  color={token.colorSuccess}
                  label="已完成"
                  value={succeededActions}
                />
              </>
            }
          />
        </Col>
      </Row>

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={9}>
          <Card
            title={
              <span className={styles.cardTitle}>
                <FireOutlined
                  className={styles.cardTitleIcon}
                  style={{ color: token.colorError }}
                />
                风险分布
              </span>
            }
            extra={
              access.canFindings ? (
                <Link to="/risk/findings" className={styles.footLink}>
                  全部 <ArrowRightOutlined />
                </Link>
              ) : undefined
            }
            className={styles.analysisCard}
            styles={cardStyles}
            style={{ height: '100%' }}
          >
            {resources.findings.loading ? (
              <CardLoading />
            ) : resources.findings.error ? (
              <CardEmpty description="检测发现加载失败" />
            ) : findings.length === 0 ? (
              <CardEmpty
                description="暂无检测发现，上传 Skill 并创建评估任务后展示"
                action={
                  access.canFindings ? (
                    <Link to="/risk/assessments" className={styles.footLink}>
                      创建评估任务 <ArrowRightOutlined />
                    </Link>
                  ) : undefined
                }
              />
            ) : (
              <>
                <div className={styles.riskBody}>
                  <div className={styles.gaugeWrap}>
                    <Progress
                      type="dashboard"
                      percent={highRiskRate}
                      size={132}
                      gapDegree={70}
                      strokeWidth={8}
                      strokeColor={
                        highRiskFindings > 0
                          ? token.colorError
                          : token.colorSuccess
                      }
                      railColor={token.colorFillQuaternary}
                      format={() => (
                        <div className={styles.gaugeCenter}>
                          <span className={styles.gaugeValue}>
                            {highRiskFindings}
                          </span>
                          <span className={styles.gaugeLabel}>高危及以上</span>
                        </div>
                      )}
                    />
                    <span className={styles.gaugeCaption}>
                      占全部发现 {highRiskRate}%
                    </span>
                  </div>
                  <div className={styles.riskList}>
                    {severityRows.map((row) => (
                      <div key={row.key} className={styles.riskRow}>
                        <span
                          className={styles.riskIcon}
                          style={{ color: row.color }}
                        >
                          {severityIcon[row.key]}
                        </span>
                        <span className={styles.riskLabel}>{row.label}</span>
                        <Progress
                          className={styles.riskBar}
                          percent={row.percent}
                          showInfo={false}
                          size="small"
                          strokeColor={row.color}
                          railColor={token.colorFillQuaternary}
                        />
                        <span className={styles.riskCount}>{row.count}</span>
                      </div>
                    ))}
                  </div>
                </div>
                <div className={styles.cardFoot}>
                  <span>
                    共 {findings.length} 项发现 · {openFindings} 项未处理
                  </span>
                  {access.canFindings ? (
                    <Link to="/risk/findings" className={styles.footLink}>
                      查看风险发现 <ArrowRightOutlined />
                    </Link>
                  ) : null}
                </div>
              </>
            )}
          </Card>
        </Col>

        <Col xs={24} lg={8}>
          <Card
            title={
              <span className={styles.cardTitle}>
                <AppstoreOutlined
                  className={styles.cardTitleIcon}
                  style={{ color: '#3155d9' }}
                />
                资产构成
              </span>
            }
            extra={
              access.canAssets ? (
                <Link to="/inventory/assets" className={styles.footLink}>
                  全部 <ArrowRightOutlined />
                </Link>
              ) : undefined
            }
            className={styles.analysisCard}
            styles={cardStyles}
            style={{ height: '100%' }}
          >
            {resources.assets.loading ? (
              <CardLoading />
            ) : resources.assets.error ? (
              <CardEmpty description="资产数据加载失败" />
            ) : assetTotal === 0 ? (
              <CardEmpty
                description="尚无 AI 资产上报，接入终端后自动发现"
                action={
                  access.canEndpoints ? (
                    <Link to="/inventory/endpoints" className={styles.footLink}>
                      接入终端 <ArrowRightOutlined />
                    </Link>
                  ) : undefined
                }
              />
            ) : (
              <>
                <div className={styles.assetList}>
                  {[...assetRows, ...unknownAssetRows].map(
                    ({ key, count, meta }) => (
                      <div key={key} className={styles.assetRow}>
                        <span
                          className={styles.assetIcon}
                          style={{
                            color: meta.color,
                            background: `${meta.color}14`,
                          }}
                        >
                          {meta.icon}
                        </span>
                        <span className={styles.assetLabel}>{meta.label}</span>
                        <Progress
                          className={styles.riskBar}
                          percent={Math.round((count / assetTotal) * 100)}
                          showInfo={false}
                          size="small"
                          strokeColor={meta.color}
                          railColor={token.colorFillQuaternary}
                        />
                        <span className={styles.assetCount}>{count}</span>
                      </div>
                    ),
                  )}
                </div>
                <div className={styles.cardFoot}>
                  <span>
                    已审批 {assetApproved} · 待审批 {assetPendingApproval}
                  </span>
                  {access.canAssets ? (
                    <Link to="/inventory/assets" className={styles.footLink}>
                      资产清单 <ArrowRightOutlined />
                    </Link>
                  ) : null}
                </div>
              </>
            )}
          </Card>
        </Col>

        <Col xs={24} lg={7}>
          <Card
            title={
              <span className={styles.cardTitle}>
                <CloudServerOutlined
                  className={styles.cardTitleIcon}
                  style={{ color: token.colorPrimary }}
                />
                终端健康
              </span>
            }
            extra={
              access.canEndpoints ? (
                <Link to="/inventory/endpoints" className={styles.footLink}>
                  全部 <ArrowRightOutlined />
                </Link>
              ) : undefined
            }
            className={styles.analysisCard}
            styles={cardStyles}
            style={{ height: '100%' }}
          >
            {resources.endpoints.loading ? (
              <CardLoading />
            ) : resources.endpoints.error ? (
              <CardEmpty description="终端数据加载失败" />
            ) : endpointTotal === 0 ? (
              <CardEmpty
                description="尚未接入终端，安装 Agent 后开始上报"
                action={
                  access.canEndpoints ? (
                    <Link to="/inventory/endpoints" className={styles.footLink}>
                      接入终端 <ArrowRightOutlined />
                    </Link>
                  ) : undefined
                }
              />
            ) : (
              <>
                <div className={styles.endpointBody}>
                  <Progress
                    type="circle"
                    percent={onlineRate}
                    size={118}
                    strokeWidth={8}
                    strokeColor={token.colorSuccess}
                    railColor={token.colorFillQuaternary}
                    format={() => (
                      <div className={styles.gaugeCenter}>
                        <span className={styles.gaugeValue}>{onlineRate}%</span>
                        <span className={styles.gaugeLabel}>在线率</span>
                      </div>
                    )}
                  />
                  <div className={styles.statusList}>
                    {endpointStatusRows.map((row) => (
                      <div key={row.key} className={styles.statusRow}>
                        <Badge status={row.badge} text={row.label} />
                        <span className={styles.statusCount}>{row.count}</span>
                      </div>
                    ))}
                  </div>
                </div>
                <div className={styles.cardFoot}>
                  <span>
                    共 {endpointTotal} 台 · 在线 {onlineEndpoints} 台
                  </span>
                  {access.canEndpoints ? (
                    <Link to="/inventory/endpoints" className={styles.footLink}>
                      终端管理 <ArrowRightOutlined />
                    </Link>
                  ) : null}
                </div>
              </>
            )}
          </Card>
        </Col>
      </Row>

      <Row gutter={[16, 16]}>
        <Col span={24}>
          <Card
            title={
              <span className={styles.cardTitle}>
                <CloudServerOutlined
                  className={styles.cardTitleIcon}
                  style={{ color: token.colorPrimary }}
                />
                模型地址
              </span>
            }
            extra={
              access.canAssets ? (
                <Link to="/inventory/models" className={styles.footLink}>
                  查看 AI 模型 <ArrowRightOutlined />
                </Link>
              ) : undefined
            }
            className={styles.analysisCard}
            styles={cardStyles}
          >
            {modelAddress.loading ? (
              <CardLoading />
            ) : modelAddress.error ? (
              <CardEmpty description="模型地址加载失败" />
            ) : !modelAddress.summary ||
              modelAddress.summary.model_count === 0 ? (
              <CardEmpty description="暂无模型端点上报" />
            ) : (
              <Row gutter={[24, 16]} align="middle">
                <Col xs={24} lg={7}>
                  <Space size={32} wrap>
                    <Statistic
                      title="模型端点"
                      value={modelAddress.summary.model_count}
                    />
                    <Statistic
                      title="使用终端"
                      value={modelAddress.summary.endpoint_count}
                    />
                    <Statistic
                      title="非官方地址模型"
                      value={modelAddress.summary.unofficial_model_count}
                      styles={
                        modelAddress.summary.unofficial_model_count > 0
                          ? { content: { color: token.colorError } }
                          : undefined
                      }
                    />
                  </Space>
                </Col>
                <Col xs={24} lg={17}>
                  <div className={styles.modelClassList}>
                    {modelClassRows.map((row) => (
                      <div key={row.class} className={styles.modelClassRow}>
                        <span className={styles.modelClassLabel}>
                          {row.label}
                        </span>
                        <Progress
                          className={styles.modelClassBar}
                          percent={Math.round(
                            (row.count /
                              (modelAddress.summary?.model_count ?? 1)) *
                              100,
                          )}
                          strokeColor={
                            modelClassColor[row.class] ??
                            token.colorTextTertiary
                          }
                          railColor={token.colorFillQuaternary}
                          showInfo={false}
                          size="small"
                        />
                        <span className={styles.modelClassCount}>
                          {row.count}
                        </span>
                      </div>
                    ))}
                  </div>
                </Col>
              </Row>
            )}
          </Card>
        </Col>
      </Row>

      <Row gutter={[16, 16]}>
        <Col xs={24} xl={8}>
          <Card
            title={
              <span className={styles.cardTitle}>
                <BellOutlined
                  className={styles.cardTitleIcon}
                  style={{ color: token.colorWarning }}
                />
                待处理事项
              </span>
            }
            extra={
              todos.length ? (
                <Tag color="warning" variant="filled">
                  {todos.length} 项
                </Tag>
              ) : undefined
            }
            styles={cardStyles}
            style={{ height: '100%' }}
          >
            {resources.assets.loading ||
            resources.findings.loading ||
            resources.actions.loading ||
            resources.endpoints.loading ||
            resources.assessments.loading ? (
              <CardLoading />
            ) : todos.length === 0 ? (
              <CardEmpty description="当前没有需要处理的待办" />
            ) : (
              <div>
                {todos.map((item) => {
                  const content = (
                    <>
                      <span
                        className={styles.todoIcon}
                        style={{
                          color: item.color,
                          background: `${item.color}14`,
                        }}
                      >
                        {item.icon}
                      </span>
                      <span className={styles.todoMain}>
                        <span className={styles.todoLabel}>{item.label}</span>
                        <div className={styles.todoHint}>{item.hint}</div>
                      </span>
                      <span
                        className={styles.todoCount}
                        style={{ color: item.color }}
                      >
                        {item.count}
                      </span>
                      {item.to ? (
                        <ArrowRightOutlined className={styles.todoArrow} />
                      ) : null}
                    </>
                  );
                  return item.to ? (
                    <Link
                      key={item.key}
                      to={item.to}
                      className={styles.todoRow}
                    >
                      {content}
                    </Link>
                  ) : (
                    <div key={item.key} className={styles.todoRow}>
                      {content}
                    </div>
                  );
                })}
              </div>
            )}
          </Card>
        </Col>

        <Col xs={24} xl={8}>
          <Card
            title={
              <span className={styles.cardTitle}>
                <FileSearchOutlined
                  className={styles.cardTitleIcon}
                  style={{ color: token.colorError }}
                />
                最近检测发现
              </span>
            }
            extra={
              access.canFindings ? (
                <Link to="/risk/findings" className={styles.footLink}>
                  全部 <ArrowRightOutlined />
                </Link>
              ) : undefined
            }
            styles={cardStyles}
            style={{ height: '100%' }}
          >
            {resources.findings.error ? (
              <CardEmpty description="检测发现加载失败" />
            ) : resources.findings.loading ? (
              <CardLoading />
            ) : recentFindings.length === 0 ? (
              <CardEmpty
                description="暂无检测发现"
                action={
                  access.canFindings ? (
                    <Link to="/risk/assessments" className={styles.footLink}>
                      创建评估任务 <ArrowRightOutlined />
                    </Link>
                  ) : undefined
                }
              />
            ) : (
              <Listy
                items={recentFindings}
                rowKey="id"
                itemRender={(finding) => (
                  <div className={styles.findingRow}>
                    <span
                      className={styles.findingIcon}
                      style={{ color: severityColors[finding.severity] }}
                    >
                      {severityIcon[finding.severity] ?? <InfoCircleFilled />}
                    </span>
                    <div className={styles.findingMain}>
                      <div className={styles.rowTitle}>
                        <Tag
                          color={
                            severityTagColor[finding.severity] ?? 'default'
                          }
                        >
                          {severityLabel[finding.severity] ?? finding.severity}
                        </Tag>
                        <Typography.Text ellipsis>
                          {finding.category}
                        </Typography.Text>
                      </div>
                      <div className={styles.rowMeta}>
                        <span className={styles.mono}>
                          {finding.file}
                          {finding.line ? `:${finding.line}` : ''}
                        </span>
                        <span>·</span>
                        <span>{timeAgo(finding.created_at)}</span>
                      </div>
                    </div>
                    {access.canFindings ? (
                      <Link
                        to={`/skills/${finding.asset_id}`}
                        className={styles.footLink}
                      >
                        查看
                      </Link>
                    ) : null}
                  </div>
                )}
              />
            )}
          </Card>
        </Col>

        <Col xs={24} xl={8}>
          <Card
            title={
              <span className={styles.cardTitle}>
                <SendOutlined
                  className={styles.cardTitleIcon}
                  style={{ color: token.colorPrimary }}
                />
                最近响应操作
              </span>
            }
            extra={
              access.canActions ? (
                <Link to="/runtime/actions" className={styles.footLink}>
                  全部 <ArrowRightOutlined />
                </Link>
              ) : undefined
            }
            styles={cardStyles}
            style={{ height: '100%' }}
          >
            {resources.actions.error ? (
              <CardEmpty description="响应动作加载失败" />
            ) : actions.length === 0 && !resources.actions.loading ? (
              <CardEmpty description="暂无响应操作" />
            ) : resources.actions.loading ? (
              <CardLoading />
            ) : (
              <Timeline
                items={recentActions.map((action) => {
                  const meta = actionStatusMeta[action.status] ?? {
                    label: action.status,
                    color: token.colorTextTertiary,
                    icon: <InfoCircleFilled />,
                  };
                  const targetName =
                    action.target_type === 'endpoint'
                      ? endpointHostnames.get(action.target_id)
                      : undefined;
                  return {
                    key: action.id,
                    icon: (
                      <span style={{ color: meta.color, fontSize: 14 }}>
                        {meta.icon}
                      </span>
                    ),
                    content: (
                      <div className={styles.timelineContent}>
                        <div className={styles.rowTitle}>
                          <Typography.Text strong>
                            {actionTypeLabel[action.type] ?? action.type}
                          </Typography.Text>
                          <Tag color={meta.color}>{meta.label}</Tag>
                        </div>
                        <div className={styles.timelineMeta}>
                          {targetTypeLabel[action.target_type] ??
                            action.target_type}{' '}
                          ·{' '}
                          {targetName ? (
                            <Tooltip title={`终端 ID：${action.target_id}`}>
                              <span>{targetName}</span>
                            </Tooltip>
                          ) : (
                            <span className={styles.mono}>
                              {action.target_id}
                            </span>
                          )}
                        </div>
                        <div className={styles.timelineMeta}>
                          {timeAgo(action.created_at)}
                        </div>
                      </div>
                    ),
                  };
                })}
              />
            )}
          </Card>
        </Col>
      </Row>
    </div>
  );
}
