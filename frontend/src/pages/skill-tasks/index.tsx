import {
  ArrowRightOutlined,
  CheckCircleFilled,
  CodeOutlined,
  DesktopOutlined,
  ExclamationCircleFilled,
  ExperimentOutlined,
  FileSearchOutlined,
  PlusOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  SearchOutlined,
  StopOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import {
  getIntl,
  getLocale,
  history,
  Link,
  useAccess,
  useIntl,
} from '@umijs/max';
import {
  Alert,
  App,
  Button,
  Input,
  Popconfirm,
  Segmented,
  Select,
  Switch,
  Table,
  Tag,
  Tooltip,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import type { ReactNode } from 'react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { productName } from '@/components/AIInventory/model';
import AssessmentCreateDrawer, {
  skillName,
} from '@/components/AssessmentCreateDrawer';
import { PageHeading } from '@/components/SecurityPage';
import type { SkillTask } from '@/services/axivow/assessments';
import {
  cancelAssessment,
  listSkillTasks,
} from '@/services/axivow/assessments';
import {
  categoryName,
  dispositionLabels,
  dispositionState,
  isTerminal,
  severityLabels,
  shortPath,
  versionName,
} from '../skills/detail/presentation';
import styles from './style.less';

const PAGE_SIZE = 20;
const REFRESH_INTERVAL = 5000;

function stateOptions() {
  const intl = getIntl();
  return [
    {
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.all',
        defaultMessage: '全部',
      }),
      value: '',
    },
    {
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.running',
        defaultMessage: '进行中',
      }),
      value: 'running',
    },
    {
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.completed',
        defaultMessage: '已完成',
      }),
      value: 'completed',
    },
    {
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.incomplete',
        defaultMessage: '需关注',
      }),
      value: 'incomplete',
    },
    {
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.failed',
        defaultMessage: '失败',
      }),
      value: 'failed',
    },
    {
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.cancelled',
        defaultMessage: '已取消',
      }),
      value: 'cancelled',
    },
  ];
}

function modeOptions() {
  const intl = getIntl();
  return [
    {
      value: '',
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.allModes',
        defaultMessage: '全部检测方式',
      }),
    },
    {
      value: 'static',
      label: intl.formatMessage({
        id: 'pages.skillTasks.detector.staticCheck',
        defaultMessage: '规则检查',
      }),
    },
    {
      value: 'ai',
      label: intl.formatMessage({
        id: 'pages.skillTasks.detector.rulePlusAi',
        defaultMessage: '规则 + AI 分析',
      }),
    },
  ];
}

function riskOptions() {
  const intl = getIntl();
  return [
    {
      value: '',
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.allRisks',
        defaultMessage: '全部风险',
      }),
    },
    {
      value: 'has_risk',
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.hasRisk',
        defaultMessage: '有风险',
      }),
    },
    {
      value: 'critical',
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.critical',
        defaultMessage: '严重及以上',
      }),
    },
    {
      value: 'high',
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.high',
        defaultMessage: '高危及以上',
      }),
    },
    {
      value: 'medium',
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.medium',
        defaultMessage: '中危及以上',
      }),
    },
    {
      value: 'low',
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.low',
        defaultMessage: '低危及以上',
      }),
    },
  ];
}

function daysOptions() {
  const intl = getIntl();
  return [
    {
      value: 0,
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.allTime',
        defaultMessage: '全部时间',
      }),
    },
    {
      value: 7,
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.last7Days',
        defaultMessage: '最近 7 天',
      }),
    },
    {
      value: 30,
      label: intl.formatMessage({
        id: 'pages.skillTasks.filter.last30Days',
        defaultMessage: '最近 30 天',
      }),
    },
  ];
}

type StateTone = 'running' | 'success' | 'warning' | 'error' | 'muted';

const STATE_TONES: Record<string, StateTone> = {
  queued: 'muted',
  static_running: 'running',
  ai_running: 'running',
  sandbox_pending: 'muted',
  sandbox_running: 'running',
  completed: 'success',
  partial: 'warning',
  inconclusive: 'warning',
  failed: 'error',
  cancelled: 'muted',
};

function stateMeta(state: string): { label: string; tone: StateTone } {
  const intl = getIntl();
  const tone = STATE_TONES[state] ?? 'running';
  const messages: Record<string, { id: string; defaultMessage: string }> = {
    queued: { id: 'pages.skillTasks.state.queued', defaultMessage: '排队中' },
    static_running: {
      id: 'pages.skillTasks.state.staticRunning',
      defaultMessage: '规则检查中',
    },
    ai_running: {
      id: 'pages.skillTasks.state.aiRunning',
      defaultMessage: 'AI 分析中',
    },
    sandbox_pending: {
      id: 'pages.skillTasks.state.sandboxPending',
      defaultMessage: '沙箱排队',
    },
    sandbox_running: {
      id: 'pages.skillTasks.state.sandboxRunning',
      defaultMessage: '沙箱验证中',
    },
    completed: {
      id: 'pages.skillTasks.state.completed',
      defaultMessage: '已完成',
    },
    partial: {
      id: 'pages.skillTasks.state.partial',
      defaultMessage: '部分完成',
    },
    inconclusive: {
      id: 'pages.skillTasks.state.partial',
      defaultMessage: '部分完成',
    },
    failed: { id: 'pages.skillTasks.state.failed', defaultMessage: '失败' },
    cancelled: {
      id: 'pages.skillTasks.state.cancelled',
      defaultMessage: '已取消',
    },
  };
  const message = messages[state];
  return {
    label: message
      ? intl.formatMessage(message)
      : intl.formatMessage({
          id: 'pages.skillTasks.state.processing',
          defaultMessage: '处理中',
        }),
    tone,
  };
}

const TONE_CLASS: Record<StateTone, string> = {
  running: styles.stateRunning,
  success: styles.stateSuccess,
  warning: styles.stateWarning,
  error: styles.stateError,
  muted: styles.stateMuted,
};

const DETECTOR_ICONS: Record<string, { icon: ReactNode; className?: string }> =
  {
    static: { icon: <CodeOutlined /> },
    ai: {
      icon: <ExperimentOutlined />,
      className: styles.chipAi,
    },
    sandbox: {
      icon: <ThunderboltOutlined />,
      className: styles.chipSandbox,
    },
  };

function detectorLabel(detector: string) {
  const intl = getIntl();
  const messages: Record<string, { id: string; defaultMessage: string }> = {
    static: {
      id: 'pages.skillTasks.detector.staticChip',
      defaultMessage: '静态规则',
    },
    ai: {
      id: 'pages.skillTasks.detector.aiChip',
      defaultMessage: 'AI 语义',
    },
    sandbox: {
      id: 'pages.skillTasks.detector.sandbox',
      defaultMessage: '沙箱验证',
    },
  };
  const message = messages[detector];
  return message ? intl.formatMessage(message) : detector;
}

const ORIGIN_COLORS: Record<string, string | undefined> = {
  manual: undefined,
  auto: 'blue',
  backfill: 'purple',
};

const ORIGIN_MESSAGES: Record<
  string,
  {
    label: { id: string; defaultMessage: string };
    hint: { id: string; defaultMessage: string };
  }
> = {
  manual: {
    label: { id: 'pages.skillTasks.origin.manual', defaultMessage: '手动' },
    hint: {
      id: 'pages.skillTasks.origin.manualHint',
      defaultMessage: '人工提交的检测任务',
    },
  },
  auto: {
    label: { id: 'pages.skillTasks.origin.auto', defaultMessage: '自动' },
    hint: {
      id: 'pages.skillTasks.origin.autoHint',
      defaultMessage: '自动检测策略创建的检测任务',
    },
  },
  backfill: {
    label: { id: 'pages.skillTasks.origin.backfill', defaultMessage: '回填' },
    hint: {
      id: 'pages.skillTasks.origin.backfillHint',
      defaultMessage: '存量 Skill 回填创建的检测任务',
    },
  },
};

function originMeta(origin: string) {
  const intl = getIntl();
  const messages = ORIGIN_MESSAGES[origin];
  return {
    label: messages ? intl.formatMessage(messages.label) : origin,
    hint: messages ? intl.formatMessage(messages.hint) : origin,
    color: ORIGIN_COLORS[origin],
  };
}

const DISPOSITION_DOT: Record<string, string> = {
  pending: 'var(--ant-color-info, #2e90fa)',
  quarantined: 'var(--ant-color-warning, #f79009)',
  deleted: 'var(--ant-color-text-tertiary, #98a2b3)',
  failed: 'var(--ant-color-error, #f04438)',
};

const SEVERITY_ORDER = ['critical', 'high', 'medium', 'low', 'info'] as const;
const SEVERITY_COLORS: Record<(typeof SEVERITY_ORDER)[number], string> = {
  critical: 'var(--ant-color-error-text, #b42318)',
  high: 'var(--ant-color-error, #f04438)',
  medium: 'var(--ant-color-warning, #f79009)',
  low: 'var(--ant-color-info, #2e90fa)',
  info: 'var(--ant-color-text-tertiary, #98a2b3)',
};

function relativeTime(iso: string) {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return '—';
  const intl = getIntl();
  const relativeFormat = new Intl.RelativeTimeFormat(intl.locale, {
    numeric: 'auto',
  });
  const diff = then - Date.now();
  const abs = Math.abs(diff);
  if (abs < 60_000)
    return intl.formatMessage({
      id: 'pages.skillTasks.time.justNow',
      defaultMessage: '刚刚',
    });
  if (abs < 3_600_000)
    return relativeFormat.format(Math.round(diff / 60_000), 'minute');
  if (abs < 86_400_000)
    return relativeFormat.format(Math.round(diff / 3_600_000), 'hour');
  if (abs < 7 * 86_400_000)
    return relativeFormat.format(Math.round(diff / 86_400_000), 'day');
  return new Date(then).toLocaleDateString(intl.locale);
}

function durationText(task: SkillTask) {
  const start = new Date(task.created_at).getTime();
  const end = task.completed_at
    ? new Date(task.completed_at).getTime()
    : Date.now();
  if (Number.isNaN(start) || Number.isNaN(end)) return '';
  const intl = getIntl();
  const seconds = Math.max(0, Math.round((end - start) / 1000));
  if (seconds < 60)
    return intl.formatMessage(
      {
        id: 'pages.skillTasks.duration.seconds',
        defaultMessage: '{seconds} 秒',
      },
      { seconds },
    );
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60)
    return intl.formatMessage(
      {
        id: 'pages.skillTasks.duration.minutesSeconds',
        defaultMessage: '{minutes} 分 {seconds} 秒',
      },
      { minutes, seconds: seconds % 60 },
    );
  const hours = Math.floor(minutes / 60);
  return intl.formatMessage(
    {
      id: 'pages.skillTasks.duration.hoursMinutes',
      defaultMessage: '{hours} 小时 {minutes} 分',
    },
    { hours, minutes: minutes % 60 },
  );
}

function stateHint(task: SkillTask) {
  const intl = getIntl();
  if (task.state === 'queued')
    return intl.formatMessage({
      id: 'pages.skillTasks.hint.waiting',
      defaultMessage: '等待检测资源',
    });
  if (task.state === 'cancelled')
    return intl.formatMessage({
      id: 'pages.skillTasks.state.cancelled',
      defaultMessage: '已取消',
    });
  const duration = durationText(task);
  if (!duration) return '—';
  return isTerminal(task.state)
    ? intl.formatMessage(
        {
          id: 'pages.skillTasks.hint.elapsed',
          defaultMessage: '耗时 {duration}',
        },
        { duration },
      )
    : intl.formatMessage(
        {
          id: 'pages.skillTasks.hint.running',
          defaultMessage: '已运行 {duration}',
        },
        { duration },
      );
}

function SkillCell({ task }: { task: SkillTask }) {
  const intl = useIntl();
  const name = skillName(task.asset_name);
  return (
    <div className={styles.skillCell}>
      <span className={styles.skillIcon} aria-hidden="true">
        <SafetyCertificateOutlined />
      </span>
      <div className={styles.skillText}>
        <Link
          className={styles.skillName}
          to={`/detection/skills/tasks/${task.id}`}
        >
          {name}
        </Link>
        <span className={styles.skillMetaRow}>
          {task.content_hash && (
            <Tooltip
              title={
                task.version && task.version !== task.content_hash
                  ? intl.formatMessage(
                      {
                        id: 'pages.skillTasks.versionWithHash',
                        defaultMessage: '版本 {version} · {hash}',
                      },
                      { version: task.version, hash: task.content_hash },
                    )
                  : intl.formatMessage(
                      {
                        id: 'pages.skillTasks.contentHash',
                        defaultMessage: '内容哈希 {hash}',
                      },
                      { hash: task.content_hash },
                    )
              }
            >
              <span className={styles.versionChip}>
                {versionName({
                  version: task.version,
                  content_hash: task.content_hash,
                })}
              </span>
            </Tooltip>
          )}
          {task.origin && (
            <Tooltip title={originMeta(task.origin).hint}>
              <Tag
                color={originMeta(task.origin).color}
                style={{ marginInlineEnd: 0 }}
              >
                {originMeta(task.origin).label}
              </Tag>
            </Tooltip>
          )}
          {(() => {
            const state = dispositionState(task.disposition);
            if (state === 'none' || state === 'restored') return null;
            return (
              <Tooltip title={dispositionLabels[state]}>
                <span
                  role="img"
                  className={styles.dispositionDot}
                  style={{ background: DISPOSITION_DOT[state] }}
                  aria-label={dispositionLabels[state]}
                />
              </Tooltip>
            );
          })()}
        </span>
      </div>
    </div>
  );
}

function shortOS(os: string) {
  return os.replace(/\s*\(.*\)$/, '');
}

function skillDir(path: string) {
  return path.replace(/\/SKILL\.md$/i, '');
}

function SourceCell({ task }: { task: SkillTask }) {
  const intl = useIntl();
  const host =
    task.endpoint_hostname ||
    intl.formatMessage({
      id: 'pages.skillTasks.unknownEndpoint',
      defaultMessage: '未知终端',
    });
  const product = task.agent_product
    ? productName(task.agent_product)
    : intl.formatMessage({
        id: 'pages.skillTasks.unknownAgent',
        defaultMessage: '未知 Agent',
      });
  const extra = Math.max(0, (task.observation_count ?? 0) - 1);
  return (
    <div className={styles.source}>
      <span className={styles.sourceHost}>
        <DesktopOutlined />
        <span className={styles.sourceHostName}>{host}</span>
        {extra > 0 && (
          <Tooltip
            title={intl.formatMessage(
              {
                id: 'pages.skillTasks.multiEndpointTooltip',
                defaultMessage:
                  '该版本在 {count} 台终端被观察到，此处显示最近一次',
              },
              { count: task.observation_count },
            )}
          >
            <span className={styles.sourceMore}>+{extra}</span>
          </Tooltip>
        )}
      </span>
      <span className={styles.sourceMeta}>
        {product}
        {task.endpoint_os ? ` · ${shortOS(task.endpoint_os)}` : ''}
      </span>
      {task.source_path && (
        <Tooltip title={task.source_path}>
          <span className={styles.sourcePath}>
            {shortPath(skillDir(task.source_path))}
          </span>
        </Tooltip>
      )}
    </div>
  );
}

function DetectorChips({ detectors }: { detectors: string[] }) {
  if (!detectors.length) {
    return <span className={styles.riskPending}>—</span>;
  }
  return (
    <div className={styles.detectorChips}>
      {detectors.map((detector) => {
        const iconMeta = DETECTOR_ICONS[detector];
        return (
          <span
            key={detector}
            className={`${styles.chip} ${iconMeta?.className ?? ''}`}
          >
            {iconMeta?.icon}
            {detectorLabel(detector)}
          </span>
        );
      })}
    </div>
  );
}

function StateCell({ task }: { task: SkillTask }) {
  const meta = stateMeta(task.state);
  return (
    <div className={styles.state}>
      <span className={`${styles.statePill} ${TONE_CLASS[meta.tone]}`}>
        <span className={styles.stateDot} />
        {meta.label}
      </span>
      <span className={styles.stateHint}>{stateHint(task)}</span>
    </div>
  );
}

function RiskCell({ task }: { task: SkillTask }) {
  const intl = useIntl();
  if (!isTerminal(task.state)) {
    return (
      <span className={styles.riskPending}>
        {intl.formatMessage({
          id: 'pages.skillTasks.risk.pending',
          defaultMessage: '检测完成后生成',
        })}
      </span>
    );
  }
  if (task.state === 'failed' || task.state === 'cancelled') {
    return (
      <span className={styles.riskPending}>
        {intl.formatMessage({
          id: 'pages.skillTasks.risk.noConclusion',
          defaultMessage: '未生成检测结论',
        })}
      </span>
    );
  }
  const breakdown = SEVERITY_ORDER.map((severity) => ({
    severity,
    label: severityLabels[severity] ?? severity,
    color: SEVERITY_COLORS[severity],
    count: task.risks[severity] ?? 0,
  })).filter((item) => item.count > 0);
  const total = breakdown.reduce((sum, item) => sum + item.count, 0);
  const complete = task.state === 'completed';
  if (total === 0) {
    return complete ? (
      <span className={styles.riskNone}>
        <CheckCircleFilled />{' '}
        {intl.formatMessage({
          id: 'pages.skillTasks.risk.none',
          defaultMessage: '未发现风险',
        })}
      </span>
    ) : (
      <Tooltip
        title={intl.formatMessage({
          id: 'pages.skillTasks.risk.incompleteTooltip',
          defaultMessage: '部分检查未完成，零发现不代表安全',
        })}
      >
        <span className={`${styles.riskNone} ${styles.riskIncomplete}`}>
          <ExclamationCircleFilled />{' '}
          {intl.formatMessage({
            id: 'pages.skillTasks.risk.inconclusive',
            defaultMessage: '结论不完整',
          })}
        </span>
      </Tooltip>
    );
  }
  const description = breakdown
    .map((item) => `${item.label} ${item.count}`)
    .join('，');
  return (
    <div className={styles.risk}>
      <div
        className={styles.riskBar}
        role="img"
        aria-label={intl.formatMessage(
          {
            id: 'pages.skillTasks.risk.distributionAria',
            defaultMessage: '风险分布：{description}',
          },
          { description },
        )}
      >
        {breakdown.map((item) => (
          <span
            key={item.severity}
            className={styles.riskSeg}
            style={{ flexGrow: item.count, background: item.color }}
          />
        ))}
      </div>
      <div className={styles.riskCounts}>
        {breakdown.map((item) => (
          <span key={item.severity} className={styles.riskCount}>
            <span
              className={styles.riskDot}
              style={{ background: item.color }}
            />
            {item.label} {item.count}
          </span>
        ))}
        {!complete && (
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.skillTasks.risk.countIncomplete',
              defaultMessage: '部分检查未完成，风险数量可能不完整',
            })}
          >
            <span className={styles.riskIncomplete}>
              <ExclamationCircleFilled />
            </span>
          </Tooltip>
        )}
      </div>
      {task.top_risks?.length > 0 && (
        <span
          className={styles.riskNames}
          title={task.top_risks
            .map((item) => categoryName(item.category))
            .join('、')}
        >
          {task.top_risks.map((item) => categoryName(item.category)).join('、')}
        </span>
      )}
    </div>
  );
}

function TimeCell({ iso }: { iso: string }) {
  const date = new Date(iso);
  const absolute = Number.isNaN(date.getTime())
    ? '—'
    : date.toLocaleString(getLocale(), { hour12: false });
  return (
    <Tooltip title={absolute}>
      <time className={styles.time} dateTime={iso}>
        {relativeTime(iso)}
      </time>
    </Tooltip>
  );
}

export default function SkillTasksPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  const access = useAccess();
  const [items, setItems] = useState<SkillTask[]>([]);
  const [total, setTotal] = useState(0);
  const [runningCount, setRunningCount] = useState(0);
  const [attentionCount, setAttentionCount] = useState(0);
  const [page, setPage] = useState(1);
  const [query, setQuery] = useState('');
  const [search, setSearch] = useState('');
  const [state, setState] = useState('');
  const [mode, setMode] = useState('');
  const [risk, setRisk] = useState('');
  const [days, setDays] = useState(0);
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);
  const [open, setOpen] = useState(false);
  const requestRef = useRef(0);

  useEffect(() => {
    const timer = setTimeout(() => {
      setSearch(query.trim());
      setPage(1);
    }, 300);
    return () => clearTimeout(timer);
  }, [query]);

  const load = useCallback(
    async (quiet = false) => {
      const request = ++requestRef.current;
      if (!quiet) setLoading(true);
      try {
        const [list, running, attention] = await Promise.allSettled([
          listSkillTasks({
            q: search,
            state,
            mode,
            risk,
            days,
            limit: PAGE_SIZE,
            offset: (page - 1) * PAGE_SIZE,
          }),
          listSkillTasks({
            q: search,
            state: 'running',
            mode,
            risk,
            days,
            limit: PAGE_SIZE,
            offset: 0,
          }),
          listSkillTasks({
            q: search,
            state: 'incomplete',
            mode,
            risk,
            days,
            limit: PAGE_SIZE,
            offset: 0,
          }),
        ]);
        if (request !== requestRef.current) return;
        if (list.status === 'rejected') throw list.reason;
        setItems(list.value.items ?? []);
        setTotal(list.value.total ?? 0);
        if (running.status === 'fulfilled') {
          setRunningCount(running.value.total ?? 0);
        }
        if (attention.status === 'fulfilled') {
          setAttentionCount(attention.value.total ?? 0);
        }
        setLastUpdated(new Date());
        setError('');
      } catch {
        if (request === requestRef.current) {
          setError(
            getIntl().formatMessage({
              id: 'pages.skillTasks.loadFailed',
              defaultMessage: '任务列表加载失败，请重试',
            }),
          );
        }
      } finally {
        if (request === requestRef.current) setLoading(false);
      }
    },
    [search, state, mode, risk, days, page],
  );

  useEffect(() => {
    void load();
  }, [load]);

  const active =
    runningCount > 0 || items.some((item) => !isTerminal(item.state));

  useEffect(() => {
    if (!autoRefresh || !active) return;
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') void load(true);
    }, REFRESH_INTERVAL);
    return () => clearInterval(timer);
  }, [autoRefresh, active, load]);

  useEffect(() => {
    if (!autoRefresh) return;
    const refreshWhenVisible = () => {
      if (document.visibilityState === 'visible') void load(true);
    };
    document.addEventListener('visibilitychange', refreshWhenVisible);
    return () =>
      document.removeEventListener('visibilitychange', refreshWhenVisible);
  }, [autoRefresh, load]);

  const cancel = async (id: string) => {
    try {
      await cancelAssessment(id);
      message.success(
        intl.formatMessage({
          id: 'pages.skillTasks.cancelSubmitted',
          defaultMessage: '已提交取消请求',
        }),
      );
      void load(true);
    } catch {
      message.error(
        intl.formatMessage({
          id: 'pages.skillTasks.cancelFailed',
          defaultMessage: '取消任务失败，请重试',
        }),
      );
    }
  };

  const hasFilters = Boolean(query || search || state || mode || risk || days);
  const resetFilters = () => {
    setQuery('');
    setSearch('');
    setState('');
    setMode('');
    setRisk('');
    setDays(0);
    setPage(1);
    setError('');
  };

  const stateOptionList = stateOptions();
  const modeOptionList = modeOptions();
  const riskOptionList = riskOptions();
  const daysOptionList = daysOptions();

  const emptyNode = (
    <div className={styles.empty}>
      <div className={styles.emptyIcon}>
        <FileSearchOutlined />
      </div>
      <h3>
        {hasFilters
          ? intl.formatMessage({
              id: 'pages.skillTasks.emptyFilteredTitle',
              defaultMessage: '没有符合筛选条件的任务',
            })
          : intl.formatMessage({
              id: 'pages.skillTasks.emptyTitle',
              defaultMessage: '还没有检测任务',
            })}
      </h3>
      <p>
        {hasFilters
          ? intl.formatMessage({
              id: 'pages.skillTasks.emptyFilteredDescription',
              defaultMessage:
                '调整状态、检测方式、风险等级或时间范围，也可以清除全部筛选后重新查看。',
            })
          : intl.formatMessage({
              id: 'pages.skillTasks.emptyDescription',
              defaultMessage:
                '选择一个 Skill 及其内容版本，运行静态规则检查或 AI 语义分析，检测结论会保留文件与行级证据。',
            })}
      </p>
      <div className={styles.emptyActions}>
        {hasFilters ? (
          <Button onClick={resetFilters}>
            {intl.formatMessage({
              id: 'pages.skillTasks.clearFilters',
              defaultMessage: '清除筛选',
            })}
          </Button>
        ) : (
          access.canRunAssessments && (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setOpen(true)}
            >
              {intl.formatMessage({
                id: 'pages.skillTasks.newAssessment',
                defaultMessage: '新建检测',
              })}
            </Button>
          )
        )}
      </div>
    </div>
  );

  const columns: ColumnsType<SkillTask> = [
    {
      title: intl.formatMessage({
        id: 'pages.skillTasks.col.target',
        defaultMessage: '检测对象',
      }),
      key: 'object',
      width: '22%',
      render: (_, task) => <SkillCell task={task} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.skillTasks.col.source',
        defaultMessage: '来源终端',
      }),
      key: 'source',
      width: '22%',
      render: (_, task) => <SourceCell task={task} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.skillTasks.col.mode',
        defaultMessage: '检测方式',
      }),
      key: 'detectors',
      width: '10%',
      render: (_, task) => <DetectorChips detectors={task.detectors ?? []} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.skillTasks.col.state',
        defaultMessage: '状态',
      }),
      key: 'state',
      width: '9%',
      render: (_, task) => <StateCell task={task} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.skillTasks.col.risks',
        defaultMessage: '风险发现',
      }),
      key: 'risks',
      width: '21%',
      render: (_, task) => <RiskCell task={task} />,
    },
    {
      title: intl.formatMessage({
        id: 'pages.skillTasks.col.createdAt',
        defaultMessage: '创建时间',
      }),
      key: 'created',
      width: '8%',
      render: (_, task) => <TimeCell iso={task.created_at} />,
    },
    {
      title: '',
      key: 'actions',
      width: '8%',
      align: 'right',
      render: (_, task) => (
        <div
          className={styles.actions}
          onClick={(event) => event.stopPropagation()}
        >
          <Link
            className={styles.viewLink}
            to={`/detection/skills/tasks/${task.id}`}
          >
            {intl.formatMessage({
              id: 'pages.skillTasks.view',
              defaultMessage: '查看',
            })}{' '}
            <ArrowRightOutlined />
          </Link>
          {!isTerminal(task.state) && access.canRunAssessments && (
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.skillTasks.cancelTaskTooltip',
                defaultMessage: '取消检测任务',
              })}
            >
              <Popconfirm
                title={intl.formatMessage({
                  id: 'pages.skillTasks.cancelConfirmTitle',
                  defaultMessage: '取消此任务？',
                })}
                description={intl.formatMessage({
                  id: 'pages.skillTasks.cancelConfirmDescription',
                  defaultMessage: '已产生的检测结果会保留。',
                })}
                okText={intl.formatMessage({
                  id: 'pages.skillTasks.cancelTask',
                  defaultMessage: '取消任务',
                })}
                cancelText={intl.formatMessage({
                  id: 'pages.skillTasks.back',
                  defaultMessage: '返回',
                })}
                okButtonProps={{ danger: true }}
                onConfirm={() => cancel(task.id)}
              >
                <Button
                  type="text"
                  size="small"
                  danger
                  icon={<StopOutlined />}
                  aria-label={intl.formatMessage({
                    id: 'pages.skillTasks.cancelTaskTooltip',
                    defaultMessage: '取消检测任务',
                  })}
                />
              </Popconfirm>
            </Tooltip>
          )}
        </div>
      ),
    },
  ];

  const updatedAt = lastUpdated
    ? lastUpdated.toLocaleTimeString(intl.locale, { hour12: false })
    : '—';

  return (
    <div className={styles.page}>
      <div style={{ marginBottom: 20 }}>
        <PageHeading
          icon={<FileSearchOutlined />}
          title={intl.formatMessage({
            id: 'pages.skillTasks.title',
            defaultMessage: 'Skill 检测',
          })}
          subtitle={intl.formatMessage({
            id: 'pages.skillTasks.subtitle',
            defaultMessage:
              '对 Skill 归档执行静态规则检查与 AI 语义分析，覆盖危险命令、凭据泄露、敏感路径和指令覆盖；每条结论都附带文件与行级证据。',
          })}
          actions={
            <>
              <Button
                icon={<ReloadOutlined />}
                onClick={() => void load()}
                loading={loading}
              >
                {intl.formatMessage({
                  id: 'pages.skillTasks.refresh',
                  defaultMessage: '刷新',
                })}
              </Button>
              {access.canRunAssessments && (
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  onClick={() => setOpen(true)}
                >
                  {intl.formatMessage({
                    id: 'pages.skillTasks.newAssessment',
                    defaultMessage: '新建检测',
                  })}
                </Button>
              )}
            </>
          }
        />
      </div>

      {error && (
        <Alert
          type="error"
          showIcon
          title={error}
          action={
            <Button size="small" onClick={() => void load()}>
              {intl.formatMessage({
                id: 'pages.skillTasks.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      )}

      <section className={styles.panel}>
        <div className={styles.panelHead}>
          <div>
            <h2 className={styles.panelTitle}>
              {intl.formatMessage({
                id: 'pages.skillTasks.panelTitle',
                defaultMessage: '检测任务',
              })}
            </h2>
            <p className={styles.panelMeta}>
              <span>
                {intl.formatMessage({
                  id: 'pages.skillTasks.totalTasksPrefix',
                  defaultMessage: '共 ',
                })}
                <b>{total}</b>
                {intl.formatMessage({
                  id: 'pages.skillTasks.totalTasksSuffix',
                  defaultMessage: ' 个任务',
                })}
              </span>
              {state !== 'running' && runningCount > 0 && (
                <span className={`${styles.metaItem} ${styles.metaRunning}`}>
                  <span className={styles.metaDot} />
                  {intl.formatMessage(
                    {
                      id: 'pages.skillTasks.runningCount',
                      defaultMessage: '{count} 个进行中',
                    },
                    { count: runningCount },
                  )}
                </span>
              )}
              {state !== 'incomplete' && attentionCount > 0 && (
                <span className={`${styles.metaItem} ${styles.metaWarning}`}>
                  <span className={styles.metaDot} />
                  {intl.formatMessage(
                    {
                      id: 'pages.skillTasks.incompleteCount',
                      defaultMessage: '{count} 个部分完成',
                    },
                    { count: attentionCount },
                  )}
                </span>
              )}
            </p>
          </div>
          <div className={styles.panelTools}>
            <span className={styles.updated}>
              {active && autoRefresh
                ? intl.formatMessage(
                    {
                      id: 'pages.skillTasks.autoRefreshing',
                      defaultMessage: '自动刷新中 · 更新于 {time}',
                    },
                    { time: updatedAt },
                  )
                : intl.formatMessage(
                    {
                      id: 'pages.skillTasks.updatedAt',
                      defaultMessage: '更新于 {time}',
                    },
                    { time: updatedAt },
                  )}
            </span>
            <span className={styles.switchLabel}>
              <Switch
                size="small"
                checked={autoRefresh}
                onChange={setAutoRefresh}
                aria-label={intl.formatMessage({
                  id: 'pages.skillTasks.autoRefresh',
                  defaultMessage: '自动刷新',
                })}
              />
              {intl.formatMessage({
                id: 'pages.skillTasks.autoRefresh',
                defaultMessage: '自动刷新',
              })}
            </span>
          </div>
        </div>

        <div className={styles.toolbar}>
          <Input
            className={styles.search}
            aria-label={intl.formatMessage({
              id: 'pages.skillTasks.searchTasks',
              defaultMessage: '搜索检测任务',
            })}
            value={query}
            allowClear
            prefix={<SearchOutlined />}
            placeholder={intl.formatMessage({
              id: 'pages.skillTasks.searchPlaceholder',
              defaultMessage: '搜索 Skill 名称',
            })}
            onChange={(event) => setQuery(event.target.value)}
            onPressEnter={() => {
              setSearch(query.trim());
              setPage(1);
            }}
          />
          <Segmented
            className={styles.statusSegmented}
            aria-label={intl.formatMessage({
              id: 'pages.skillTasks.taskState',
              defaultMessage: '任务状态',
            })}
            value={state}
            options={stateOptionList}
            onChange={(value) => {
              setState(String(value));
              setPage(1);
            }}
          />
          <span className={styles.statusSelect}>
            <Select
              aria-label={intl.formatMessage({
                id: 'pages.skillTasks.taskState',
                defaultMessage: '任务状态',
              })}
              value={state}
              style={{ width: 132 }}
              options={stateOptionList}
              onChange={(value) => {
                setState(value);
                setPage(1);
              }}
            />
          </span>
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.skillTasks.col.mode',
              defaultMessage: '检测方式',
            })}
            value={mode}
            style={{ width: 150 }}
            onChange={(value) => {
              setMode(value);
              setPage(1);
            }}
            options={modeOptionList}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.skillTasks.filter.riskAria',
              defaultMessage: '风险等级',
            })}
            value={risk}
            style={{ width: 140 }}
            onChange={(value) => {
              setRisk(value);
              setPage(1);
            }}
            options={riskOptionList}
          />
          <Select
            aria-label={intl.formatMessage({
              id: 'pages.skillTasks.createdTime',
              defaultMessage: '创建时间',
            })}
            value={days}
            style={{ width: 130 }}
            onChange={(value) => {
              setDays(value);
              setPage(1);
            }}
            options={daysOptionList}
          />
          <span className={styles.toolbarSpacer} />
          {hasFilters && (
            <Button type="link" className={styles.reset} onClick={resetFilters}>
              {intl.formatMessage({
                id: 'pages.skillTasks.clearFilters',
                defaultMessage: '清除筛选',
              })}
            </Button>
          )}
        </div>

        <Table<SkillTask>
          className={styles.table}
          rowKey="id"
          columns={columns}
          dataSource={items}
          loading={loading}
          tableLayout="fixed"
          scroll={{ x: 1000 }}
          locale={{ emptyText: emptyNode }}
          rowClassName={() => 'skill-task-row'}
          onRow={(task) => ({
            onClick: (event) => {
              const target = event.target as HTMLElement;
              if (target.closest('a, button, .ant-popover')) return;
              history.push(`/detection/skills/tasks/${task.id}`);
            },
          })}
          pagination={{
            current: page,
            pageSize: PAGE_SIZE,
            total,
            showSizeChanger: false,
            hideOnSinglePage: true,
            onChange: setPage,
          }}
        />
      </section>

      <AssessmentCreateDrawer
        open={open}
        onClose={() => setOpen(false)}
        onCreated={(run) => {
          message.success({
            content: (
              <span>
                {intl.formatMessage({
                  id: 'pages.skillTasks.created',
                  defaultMessage: '检测任务已创建',
                })}
                <Link
                  to={`/detection/skills/tasks/${run.id}`}
                  style={{ marginLeft: 8 }}
                >
                  {intl.formatMessage({
                    id: 'pages.skillTasks.viewTask',
                    defaultMessage: '查看任务',
                  })}
                </Link>
              </span>
            ),
            duration: 6,
          });
          if (page === 1) void load(true);
          else setPage(1);
        }}
      />
    </div>
  );
}
