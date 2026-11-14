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
import { history, Link, useAccess } from '@umijs/max';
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

const STATE_OPTIONS = [
  { label: '全部', value: '' },
  { label: '进行中', value: 'running' },
  { label: '已完成', value: 'completed' },
  { label: '需关注', value: 'incomplete' },
  { label: '失败', value: 'failed' },
  { label: '已取消', value: 'cancelled' },
];

const MODE_OPTIONS = [
  { value: '', label: '全部检测方式' },
  { value: 'static', label: '规则检查' },
  { value: 'ai', label: '规则 + AI 分析' },
];

const DAYS_OPTIONS = [
  { value: 0, label: '全部时间' },
  { value: 7, label: '最近 7 天' },
  { value: 30, label: '最近 30 天' },
];

type StateTone = 'running' | 'success' | 'warning' | 'error' | 'muted';

const STATE_META: Record<string, { label: string; tone: StateTone }> = {
  queued: { label: '排队中', tone: 'muted' },
  static_running: { label: '规则检查中', tone: 'running' },
  ai_running: { label: 'AI 分析中', tone: 'running' },
  sandbox_pending: { label: '沙箱排队', tone: 'muted' },
  sandbox_running: { label: '沙箱验证中', tone: 'running' },
  completed: { label: '已完成', tone: 'success' },
  partial: { label: '部分完成', tone: 'warning' },
  inconclusive: { label: '部分完成', tone: 'warning' },
  failed: { label: '失败', tone: 'error' },
  cancelled: { label: '已取消', tone: 'muted' },
};

const TONE_CLASS: Record<StateTone, string> = {
  running: styles.stateRunning,
  success: styles.stateSuccess,
  warning: styles.stateWarning,
  error: styles.stateError,
  muted: styles.stateMuted,
};

const DETECTOR_META: Record<
  string,
  { label: string; icon: ReactNode; className?: string }
> = {
  static: { label: '静态规则', icon: <CodeOutlined /> },
  ai: {
    label: 'AI 语义',
    icon: <ExperimentOutlined />,
    className: styles.chipAi,
  },
  sandbox: {
    label: '沙箱验证',
    icon: <ThunderboltOutlined />,
    className: styles.chipSandbox,
  },
};

const ORIGIN_META: Record<
  string,
  { label: string; hint: string; color?: string }
> = {
  manual: { label: '手动', hint: '人工提交的检测任务' },
  auto: { label: '自动', hint: '自动检测策略创建的检测任务', color: 'blue' },
  backfill: {
    label: '回填',
    hint: '存量 Skill 回填创建的检测任务',
    color: 'purple',
  },
};

const DISPOSITION_DOT: Record<string, string> = {
  pending: '#2e90fa',
  quarantined: '#f79009',
  deleted: '#98a2b3',
  failed: '#f04438',
};

const SEVERITY_ORDER = ['critical', 'high', 'medium', 'low', 'info'] as const;
const SEVERITY_COLORS: Record<(typeof SEVERITY_ORDER)[number], string> = {
  critical: '#b42318',
  high: '#f04438',
  medium: '#f79009',
  low: '#2e90fa',
  info: '#98a2b3',
};

const relativeFormat = new Intl.RelativeTimeFormat('zh-CN', {
  numeric: 'auto',
});

function relativeTime(iso: string) {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return '—';
  const diff = then - Date.now();
  const abs = Math.abs(diff);
  if (abs < 60_000) return '刚刚';
  if (abs < 3_600_000)
    return relativeFormat.format(Math.round(diff / 60_000), 'minute');
  if (abs < 86_400_000)
    return relativeFormat.format(Math.round(diff / 3_600_000), 'hour');
  if (abs < 7 * 86_400_000)
    return relativeFormat.format(Math.round(diff / 86_400_000), 'day');
  return new Date(then).toLocaleDateString('zh-CN');
}

function durationText(task: SkillTask) {
  const start = new Date(task.created_at).getTime();
  const end = task.completed_at
    ? new Date(task.completed_at).getTime()
    : Date.now();
  if (Number.isNaN(start) || Number.isNaN(end)) return '';
  const seconds = Math.max(0, Math.round((end - start) / 1000));
  if (seconds < 60) return `${seconds} 秒`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} 分 ${seconds % 60} 秒`;
  const hours = Math.floor(minutes / 60);
  return `${hours} 小时 ${minutes % 60} 分`;
}

function stateHint(task: SkillTask) {
  if (task.state === 'queued') return '等待检测资源';
  if (task.state === 'cancelled') return '已取消';
  const duration = durationText(task);
  if (!duration) return '—';
  return isTerminal(task.state) ? `耗时 ${duration}` : `已运行 ${duration}`;
}

function SkillCell({ task }: { task: SkillTask }) {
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
                  ? `版本 ${task.version} · ${task.content_hash}`
                  : `内容哈希 ${task.content_hash}`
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
            <Tooltip title={ORIGIN_META[task.origin]?.hint ?? task.origin}>
              <Tag
                color={ORIGIN_META[task.origin]?.color}
                style={{ marginInlineEnd: 0 }}
              >
                {ORIGIN_META[task.origin]?.label ?? task.origin}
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
  const host = task.endpoint_hostname || '未知终端';
  const product = task.agent_product
    ? productName(task.agent_product)
    : '未知 Agent';
  const extra = Math.max(0, (task.observation_count ?? 0) - 1);
  return (
    <div className={styles.source}>
      <span className={styles.sourceHost}>
        <DesktopOutlined />
        <span className={styles.sourceHostName}>{host}</span>
        {extra > 0 && (
          <Tooltip
            title={`该版本在 ${task.observation_count} 台终端被观察到，此处显示最近一次`}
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
        const meta = DETECTOR_META[detector];
        return (
          <span
            key={detector}
            className={`${styles.chip} ${meta?.className ?? ''}`}
          >
            {meta?.icon}
            {meta?.label ?? detector}
          </span>
        );
      })}
    </div>
  );
}

function StateCell({ task }: { task: SkillTask }) {
  const meta = STATE_META[task.state] ?? {
    label: '处理中',
    tone: 'running' as StateTone,
  };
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
  if (!isTerminal(task.state)) {
    return <span className={styles.riskPending}>检测完成后生成</span>;
  }
  if (task.state === 'failed' || task.state === 'cancelled') {
    return <span className={styles.riskPending}>未生成检测结论</span>;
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
        <CheckCircleFilled /> 未发现风险
      </span>
    ) : (
      <Tooltip title="部分检查未完成，零发现不代表安全">
        <span className={`${styles.riskNone} ${styles.riskIncomplete}`}>
          <ExclamationCircleFilled /> 结论不完整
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
        aria-label={`风险分布：${description}`}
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
          <Tooltip title="部分检查未完成，风险数量可能不完整">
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
    : date.toLocaleString('zh-CN', { hour12: false });
  return (
    <Tooltip title={absolute}>
      <time className={styles.time} dateTime={iso}>
        {relativeTime(iso)}
      </time>
    </Tooltip>
  );
}

export default function SkillTasksPage() {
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
            days,
            offset: (page - 1) * PAGE_SIZE,
          }),
          listSkillTasks({
            q: search,
            state: 'running',
            mode,
            days,
            offset: 0,
          }),
          listSkillTasks({
            q: search,
            state: 'incomplete',
            mode,
            days,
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
          setError('任务列表加载失败，请重试');
        }
      } finally {
        if (request === requestRef.current) setLoading(false);
      }
    },
    [search, state, mode, days, page],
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
      message.success('已提交取消请求');
      void load(true);
    } catch {
      message.error('取消任务失败，请重试');
    }
  };

  const hasFilters = Boolean(query || search || state || mode || days);
  const resetFilters = () => {
    setQuery('');
    setSearch('');
    setState('');
    setMode('');
    setDays(0);
    setPage(1);
    setError('');
  };

  const emptyNode = (
    <div className={styles.empty}>
      <div className={styles.emptyIcon}>
        <FileSearchOutlined />
      </div>
      <h3>{hasFilters ? '没有符合筛选条件的任务' : '还没有检测任务'}</h3>
      <p>
        {hasFilters
          ? '调整状态、检测方式或时间范围，也可以清除全部筛选后重新查看。'
          : '选择一个 Skill 及其内容版本，运行静态规则检查或 AI 语义分析，检测结论会保留文件与行级证据。'}
      </p>
      <div className={styles.emptyActions}>
        {hasFilters ? (
          <Button onClick={resetFilters}>清除筛选</Button>
        ) : (
          access.canRunAssessments && (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => setOpen(true)}
            >
              新建检测
            </Button>
          )
        )}
      </div>
    </div>
  );

  const columns: ColumnsType<SkillTask> = [
    {
      title: '检测对象',
      key: 'object',
      width: '22%',
      render: (_, task) => <SkillCell task={task} />,
    },
    {
      title: '来源终端',
      key: 'source',
      width: '22%',
      render: (_, task) => <SourceCell task={task} />,
    },
    {
      title: '检测方式',
      key: 'detectors',
      width: '10%',
      render: (_, task) => <DetectorChips detectors={task.detectors ?? []} />,
    },
    {
      title: '状态',
      key: 'state',
      width: '9%',
      render: (_, task) => <StateCell task={task} />,
    },
    {
      title: '风险发现',
      key: 'risks',
      width: '21%',
      render: (_, task) => <RiskCell task={task} />,
    },
    {
      title: '创建时间',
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
            查看 <ArrowRightOutlined />
          </Link>
          {!isTerminal(task.state) && access.canRunAssessments && (
            <Tooltip title="取消检测任务">
              <Popconfirm
                title="取消此任务？"
                description="已产生的检测结果会保留。"
                okText="取消任务"
                cancelText="返回"
                okButtonProps={{ danger: true }}
                onConfirm={() => cancel(task.id)}
              >
                <Button
                  type="text"
                  size="small"
                  danger
                  icon={<StopOutlined />}
                  aria-label="取消检测任务"
                />
              </Popconfirm>
            </Tooltip>
          )}
        </div>
      ),
    },
  ];

  const updatedAt = lastUpdated
    ? lastUpdated.toLocaleTimeString('zh-CN', { hour12: false })
    : '—';

  return (
    <div className={styles.page}>
      <div style={{ marginBottom: 20 }}>
        <PageHeading
          icon={<FileSearchOutlined />}
          title="Skill 检测"
          subtitle="对 Skill 归档执行静态规则检查与 AI 语义分析，覆盖危险命令、凭据泄露、敏感路径和指令覆盖；每条结论都附带文件与行级证据。"
          actions={
            <>
              <Button
                icon={<ReloadOutlined />}
                onClick={() => void load()}
                loading={loading}
              >
                刷新
              </Button>
              {access.canRunAssessments && (
                <Button
                  type="primary"
                  icon={<PlusOutlined />}
                  onClick={() => setOpen(true)}
                >
                  新建检测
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
              重试
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      )}

      <section className={styles.panel}>
        <div className={styles.panelHead}>
          <div>
            <h2 className={styles.panelTitle}>检测任务</h2>
            <p className={styles.panelMeta}>
              <span>
                共 <b>{total}</b> 个任务
              </span>
              {state !== 'running' && runningCount > 0 && (
                <span className={`${styles.metaItem} ${styles.metaRunning}`}>
                  <span className={styles.metaDot} />
                  {runningCount} 个进行中
                </span>
              )}
              {state !== 'incomplete' && attentionCount > 0 && (
                <span className={`${styles.metaItem} ${styles.metaWarning}`}>
                  <span className={styles.metaDot} />
                  {attentionCount} 个部分完成
                </span>
              )}
            </p>
          </div>
          <div className={styles.panelTools}>
            <span className={styles.updated}>
              {active && autoRefresh
                ? `自动刷新中 · 更新于 ${updatedAt}`
                : `更新于 ${updatedAt}`}
            </span>
            <span className={styles.switchLabel}>
              <Switch
                size="small"
                checked={autoRefresh}
                onChange={setAutoRefresh}
                aria-label="自动刷新"
              />
              自动刷新
            </span>
          </div>
        </div>

        <div className={styles.toolbar}>
          <Input
            className={styles.search}
            aria-label="搜索检测任务"
            value={query}
            allowClear
            prefix={<SearchOutlined />}
            placeholder="搜索 Skill 名称"
            onChange={(event) => setQuery(event.target.value)}
            onPressEnter={() => {
              setSearch(query.trim());
              setPage(1);
            }}
          />
          <Segmented
            className={styles.statusSegmented}
            aria-label="任务状态"
            value={state}
            options={STATE_OPTIONS}
            onChange={(value) => {
              setState(String(value));
              setPage(1);
            }}
          />
          <span className={styles.statusSelect}>
            <Select
              aria-label="任务状态"
              value={state}
              style={{ width: 132 }}
              options={STATE_OPTIONS}
              onChange={(value) => {
                setState(value);
                setPage(1);
              }}
            />
          </span>
          <Select
            aria-label="检测方式"
            value={mode}
            style={{ width: 150 }}
            onChange={(value) => {
              setMode(value);
              setPage(1);
            }}
            options={MODE_OPTIONS}
          />
          <Select
            aria-label="创建时间"
            value={days}
            style={{ width: 130 }}
            onChange={(value) => {
              setDays(value);
              setPage(1);
            }}
            options={DAYS_OPTIONS}
          />
          <span className={styles.toolbarSpacer} />
          {hasFilters && (
            <Button type="link" className={styles.reset} onClick={resetFilters}>
              清除筛选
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
                检测任务已创建
                <Link
                  to={`/detection/skills/tasks/${run.id}`}
                  style={{ marginLeft: 8 }}
                >
                  查看任务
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
