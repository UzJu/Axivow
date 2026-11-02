import {
  LockOutlined,
  SearchOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { Link, useModel } from '@umijs/max';
import type { TablePaginationConfig, TableProps } from 'antd';
import {
  Alert,
  App,
  Button,
  Descriptions,
  Drawer,
  Empty,
  Flex,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Spin,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  formatAlertTime,
  resultMeta,
  severityMeta,
} from '@/pages/runtime/alerts/model';
import type { RuntimeAlert } from '@/services/axivow/alerts';
import { listRuntimeAlerts } from '@/services/axivow/alerts';
import type {
  BuiltinRule,
  BuiltinRuleCapability,
  ProductSupportStatus,
  ProtectionMode,
  RuleDetectionMethod,
  RuleMode,
  RuleParams,
  RuntimeProtectionConfig,
  RuntimeRule,
  RuntimeRuleDetection,
} from '@/services/axivow/runtime-protection';
import {
  builtinRuleBlockDisabledReason,
  builtinRuleCapability,
  builtinRuleOverrides,
  builtinRuleParamErrors,
  builtinRuleParamSchema,
  builtinRuleParams,
  builtinRuleValidationIssues,
  effectiveBuiltinRuleMode,
  effectiveRuleMode,
  getRuntimeProtection,
  normalizeBuiltinRuleParams,
  publishRuntimeProtection,
  saveRuntimeProtection,
} from '@/services/axivow/runtime-protection';
import './style.less';

const categoryLabels: Record<string, string> = {
  command: '命令',
  path: '路径',
  egress: '出口',
  injection: '注入',
  mcp: 'MCP',
  model: '模型',
  session: '会话',
  resource: '资源',
};

type BuiltinStatusFilter = 'all' | 'enabled' | 'disabled' | 'block';

const productLabels: Record<string, string> = {
  'claude-code': 'Claude Code',
  codex: 'Codex',
  cursor: 'Cursor',
  kilocode: 'Kilo Code',
  cline: 'Cline',
  hermes: 'Hermes',
  openclaw: 'OpenClaw',
  qoder: 'Qoder',
  workbuddy: 'WorkBuddy',
};

/** 产品能力状态色彩；unknown/unsupported 绝不能用“拦截”色。 */
const productStatusMeta: Record<
  ProductSupportStatus,
  { label: string; color?: string }
> = {
  block: { label: '可拦截', color: 'red' },
  observe: { label: '仅观察', color: 'gold' },
  unknown: { label: '未验证', color: 'blue' },
  unsupported: { label: '不支持' },
};

function productLabel(product: string): string {
  return productLabels[product] ?? product;
}

const paramFieldMeta: Record<
  string,
  { label: string; placeholder?: string; help?: string }
> = {
  allowedServers: {
    label: '允许的 MCP Server',
    placeholder: '例如 github、internal-*',
    help: '支持精确匹配与 * 后缀通配；留空则只观察。',
  },
  allowedTools: {
    label: '允许的 MCP 工具',
    placeholder: '例如 github_search',
    help: '匹配 mcp__<server>__<tool> 中的工具名。',
  },
  allowedModels: {
    label: '允许的模型',
    placeholder: '例如 claude-sonnet-*',
    help: '支持 * 前缀/后缀通配；PreModelSwitch 未验证，仅观察。',
  },
  ttlSeconds: {
    label: '污点 TTL（秒）',
    help: '默认 1800，范围 60–86400。',
  },
  maxEventsPerMinute: {
    label: '每分钟事件上限',
    help: '默认 120，范围 1–10000。',
  },
  threshold: {
    label: '命中阈值（0–1）',
    help: '默认 0.6，范围 0–1。',
  },
  maxDepth: {
    label: '委派深度上限',
    help: '默认 3，范围 1–10；超过或形成父子环时仅记录。',
  },
  maxTokens: {
    label: 'Token 上限',
    help: '默认 1,000,000，范围 1,000–100,000,000。',
  },
  maxCostUsd: {
    label: '成本上限（USD）',
    help: '默认 5，范围 0.01–1000。',
  },
};

function tagList(params: RuleParams, key: string): string[] {
  const value = params[key];
  return Array.isArray(value)
    ? value.filter((item): item is string => typeof item === 'string')
    : [];
}

function numberParam(params: RuleParams, key: string): number | null {
  const value = params[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : null;
}

function builtinRuleParamSummary(rule: BuiltinRule): string {
  const params = builtinRuleParams(rule);
  switch (rule.id) {
    case 'rt.mcp.tool_policy': {
      const servers = tagList(params, 'allowedServers').length;
      const tools = tagList(params, 'allowedTools').length;
      return servers + tools === 0
        ? '未配置 allowlist'
        : `servers ${servers} · tools ${tools}`;
    }
    case 'rt.model.switch_allowlist': {
      const models = tagList(params, 'allowedModels').length;
      return models === 0 ? '未配置 allowlist' : `models ${models}`;
    }
    case 'rt.session.taint':
      return `TTL ${numberParam(params, 'ttlSeconds') ?? '—'} 秒`;
    case 'rt.resource.abuse':
      return `${numberParam(params, 'maxEventsPerMinute') ?? '—'} 次/分`;
    case 'rt.injection.classifier':
      return `阈值 ${numberParam(params, 'threshold') ?? '—'}`;
    case 'rt.session.delegation':
      return `深度上限 ${numberParam(params, 'maxDepth') ?? '—'}`;
    case 'rt.model.usage_budget': {
      const tokens = numberParam(params, 'maxTokens');
      const cost = numberParam(params, 'maxCostUsd');
      return `${tokens === null ? '—' : tokens.toLocaleString('en-US')} tokens · $${cost === null ? '—' : cost}`;
    }
    default:
      return '';
  }
}

function paramsFingerprint(params?: RuleParams): string {
  if (!params) return '';
  return Object.keys(params)
    .sort()
    .map((key) => `${key}=${JSON.stringify(params[key])}`)
    .join('&');
}

function errorText(err: unknown, fallback: string) {
  return err instanceof Error && err.message ? err.message : fallback;
}

function modeLabel(mode: ProtectionMode) {
  return mode === 'block' ? '拦截' : '观察';
}

const DEFAULT_RUNTIME_PAGE_SIZE = 10;
const RUNTIME_PAGE_SIZE_OPTIONS = [10, 20, 50];

/**
 * 三个规则表共用的分页：默认 10 条/页，可切 10/20/50 并显示总数。
 * `filterKey` 变化（筛选条件变化）时回到第 1 页；总数缩小导致当前页越界时
 * 同样回到第 1 页。页大小选择器带 aria-label，分页项由 antd 提供 tabIndex
 * 与 Enter 键支持。
 */
function useTablePagination(
  total: number,
  filterKey: string,
  pageSizeAriaLabel: string,
): TablePaginationConfig {
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_RUNTIME_PAGE_SIZE);
  useEffect(() => {
    setPage(1);
  }, [filterKey]);
  useEffect(() => {
    const maxPage = Math.max(1, Math.ceil(total / pageSize));
    if (page > maxPage) setPage(1);
  }, [page, pageSize, total]);
  return {
    current: page,
    pageSize,
    total,
    showSizeChanger: { 'aria-label': pageSizeAriaLabel },
    pageSizeOptions: RUNTIME_PAGE_SIZE_OPTIONS,
    showTotal: (count) => `共 ${count} 条`,
    onChange: (nextPage, nextPageSize) => {
      if (nextPageSize !== pageSize) {
        setPageSize(nextPageSize);
        setPage(1);
        return;
      }
      setPage(nextPage);
    },
    onShowSizeChange: (_current, nextPageSize) => {
      setPageSize(nextPageSize);
      setPage(1);
    },
  };
}

/** 逐产品能力：未上报、未验证与不支持都明确展示，不写成已拦截。 */
function ProductSupportSection({ rule }: { rule: BuiltinRule }) {
  const support = rule.product_support;
  if (support === undefined) {
    return (
      <Alert
        type="warning"
        showIcon
        title="服务端未上报产品能力"
        description="无法确认各产品是否可拦截；未验证与不支持不按已拦截处理。"
      />
    );
  }
  if (support.length === 0) {
    return (
      <Alert
        type="warning"
        showIcon
        title="没有适用产品"
        description="当前没有注册产品具备该规则所需的事件或控制点。"
      />
    );
  }
  const blockMode = effectiveBuiltinRuleMode(rule) === 'block';
  const hasNonBlock = support.some((item) => item.status !== 'block');
  return (
    <Flex vertical gap={6}>
      <Typography.Text strong>产品能力</Typography.Text>
      {support.map((item) => (
        <Flex key={item.product} align="center" gap={8} wrap>
          <Tag color={productStatusMeta[item.status].color}>
            {productStatusMeta[item.status].label}
          </Tag>
          <Typography.Text>{productLabel(item.product)}</Typography.Text>
          {item.control_points.length ? (
            <Space size={4} wrap>
              {item.control_points.map((point) => (
                <Typography.Text key={point} code>
                  {point}
                </Typography.Text>
              ))}
            </Space>
          ) : null}
          {item.reason ? (
            <Typography.Text
              type="secondary"
              className="runtime-protection__hint"
            >
              {item.reason}
            </Typography.Text>
          ) : null}
        </Flex>
      ))}
      {blockMode && hasNonBlock ? (
        <Typography.Text type="secondary" className="runtime-protection__hint">
          当前为拦截模式：仅“可拦截”产品会阻断，其余产品只观察或不适用。
        </Typography.Text>
      ) : null}
    </Flex>
  );
}

const detectionMethodMeta: Record<
  RuleDetectionMethod,
  { label: string; color?: string }
> = {
  deterministic: { label: '确定性', color: 'green' },
  heuristic: { label: '启发式', color: 'gold' },
};

/** 检测逻辑：完全按 Backend 上报展示；缺失时明确标注未上报，不推断。 */
function DetectionSection({ detection }: { detection?: RuntimeRuleDetection }) {
  if (!detection) {
    return (
      <Alert
        type="warning"
        showIcon
        title="未上报检测逻辑"
        description="服务端未返回该规则的检测方法、信号与限制；页面不做推断。"
      />
    );
  }
  const method = detectionMethodMeta[detection.method];
  return (
    <Flex vertical gap={10}>
      <Flex align="center" gap={8} wrap>
        <Typography.Text strong>检测逻辑</Typography.Text>
        <Tag color={method.color}>{method.label}</Tag>
        <Typography.Text type="secondary" code>
          {detection.method}
        </Typography.Text>
      </Flex>
      <div>
        <Typography.Text strong>检测信号</Typography.Text>
        {detection.signals.length > 0 ? (
          <ul className="runtime-protection__detail-list">
            {detection.signals.map((signal) => (
              <li key={signal}>{signal}</li>
            ))}
          </ul>
        ) : (
          <Typography.Text
            type="secondary"
            className="runtime-protection__hint"
          >
            未上报检测信号
          </Typography.Text>
        )}
      </div>
      <div>
        <Typography.Text strong>已知限制</Typography.Text>
        {detection.limitations.length > 0 ? (
          <ul className="runtime-protection__detail-list">
            {detection.limitations.map((limitation) => (
              <li key={limitation}>{limitation}</li>
            ))}
          </ul>
        ) : (
          <Typography.Text
            type="secondary"
            className="runtime-protection__hint"
          >
            未上报已知限制
          </Typography.Text>
        )}
      </div>
    </Flex>
  );
}

/** 详情页的参数摘要：只读展示当前生效值，不提供编辑。 */
function builtinParamEntries(rule: BuiltinRule) {
  const schema = builtinRuleParamSchema(rule.id);
  if (!schema) return [];
  const params = builtinRuleParams(rule);
  return schema.fields.map((field) => {
    const meta = paramFieldMeta[field.key] ?? { label: field.key };
    if (field.kind === 'tags') {
      const values = tagList(params, field.key);
      return {
        key: field.key,
        label: meta.label,
        value: values.length > 0 ? values.join('、') : '未配置',
      };
    }
    const value = numberParam(params, field.key);
    return {
      key: field.key,
      label: meta.label,
      value: value === null ? '—' : String(value),
    };
  });
}

function RuleRecentAlerts({ ruleId }: { ruleId: string }) {
  const [items, setItems] = useState<RuntimeAlert[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    listRuntimeAlerts({ protection_id: ruleId, limit: 5, offset: 0 })
      .then((page) => {
        if (cancelled) return;
        setItems(page.items ?? []);
        setTotal(page.total ?? 0);
      })
      .catch(() => {
        if (!cancelled) setError('最近告警加载失败');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [ruleId]);

  return (
    <Flex vertical gap={8}>
      <Space size={8} wrap>
        <Typography.Text strong>最近告警</Typography.Text>
        <Tag>{loading ? '加载中' : `${total} 条`}</Tag>
      </Space>
      {error ? (
        <Alert type="warning" showIcon title={error} />
      ) : loading ? (
        <Typography.Text type="secondary">
          正在读取该规则的告警…
        </Typography.Text>
      ) : items.length === 0 ? (
        <Typography.Text type="secondary">
          尚无该规则的运行时告警。规则命中并上报后才产生告警；没有告警不代表规则未生效。
        </Typography.Text>
      ) : (
        <Flex vertical gap={6}>
          {items.map((alert) => {
            const severity = severityMeta(alert.severity);
            const result = resultMeta(alert);
            return (
              <Flex
                key={alert.alert_id}
                align="center"
                gap={8}
                wrap="wrap"
                style={{
                  padding: '6px 8px',
                  background: 'var(--ant-color-fill-quaternary)',
                  borderRadius: 6,
                }}
              >
                <Tag color={severity.color}>{severity.label}</Tag>
                <Tag color={result.color}>{result.label}</Tag>
                <Typography.Text type="secondary">
                  {formatAlertTime(alert.last_seen)}
                </Typography.Text>
                <Typography.Text ellipsis style={{ flex: 1, minWidth: 120 }}>
                  {alert.reason || '未上报命中原因'}
                </Typography.Text>
              </Flex>
            );
          })}
        </Flex>
      )}
      {items.length > 0 ? (
        <Typography.Text type="secondary">
          原因为检测器上报的原始英文依据；规则中文说明见本抽屉底部。
        </Typography.Text>
      ) : null}
      <Link to={`/runtime/alerts?protection_id=${encodeURIComponent(ruleId)}`}>
        查看该规则的全部告警
      </Link>
    </Flex>
  );
}

function BuiltinRuleDetail({ rule }: { rule: BuiltinRule }) {
  const effective = effectiveBuiltinRuleMode(rule);
  const followsDefault = rule.mode !== 'observe' && rule.mode !== 'block';
  const paramEntries = builtinParamEntries(rule);
  return (
    <Flex vertical gap={14}>
      <Descriptions
        size="small"
        column={2}
        bordered
        items={[
          {
            key: 'id',
            label: '规则 ID',
            span: 2,
            children: <Typography.Text code>{rule.id}</Typography.Text>,
          },
          {
            key: 'category',
            label: '类别',
            children:
              categoryLabels[rule.category] ?? (rule.category || '未知'),
          },
          {
            key: 'severity',
            label: '严重度',
            children: rule.severity ? (
              <Tag color={severityMeta(rule.severity).color}>
                {severityMeta(rule.severity).label}
              </Tag>
            ) : (
              '未上报'
            ),
          },
          {
            key: 'default-mode',
            label: '默认模式',
            children: (
              <Tag color={rule.default_mode === 'block' ? 'red' : 'gold'}>
                {modeLabel(rule.default_mode)}
              </Tag>
            ),
          },
          {
            key: 'mode',
            label: '当前模式',
            children: (
              <Tag color={effective === 'block' ? 'red' : 'gold'}>
                {followsDefault
                  ? `跟随默认 · ${modeLabel(effective)}`
                  : `覆盖为 ${modeLabel(effective)}`}
              </Tag>
            ),
          },
          {
            key: 'control-points',
            label: '控制点',
            span: 2,
            children: rule.control_points.length ? (
              <Space size={4} wrap>
                {rule.control_points.map((point) => (
                  <Tag key={point}>{point}</Tag>
                ))}
              </Space>
            ) : (
              <Typography.Text type="secondary">未声明</Typography.Text>
            ),
          },
          {
            key: 'params',
            label: '参数摘要',
            span: 2,
            children:
              paramEntries.length > 0 ? (
                <Flex vertical gap={2}>
                  {paramEntries.map((entry) => (
                    <Typography.Text key={entry.key}>
                      {entry.label}：{entry.value}
                    </Typography.Text>
                  ))}
                </Flex>
              ) : (
                <Typography.Text type="secondary">无参数</Typography.Text>
              ),
          },
        ]}
      />
      <DetectionSection detection={rule.detection} />
      <RuleRecentAlerts ruleId={rule.id} />
      <ProductSupportSection rule={rule} />
      {rule.description ? (
        <Typography.Paragraph type="secondary" style={{ margin: 0 }}>
          {rule.description}
        </Typography.Paragraph>
      ) : null}
    </Flex>
  );
}

function DlpRuleDetail({
  rule,
  policyMode,
}: {
  rule: RuntimeRule;
  policyMode: ProtectionMode;
}) {
  const effective = effectiveRuleMode(rule, policyMode);
  const hasOverride = rule.mode === 'observe' || rule.mode === 'block';
  return (
    <Flex vertical gap={14}>
      <Descriptions
        size="small"
        column={2}
        bordered
        items={[
          {
            key: 'id',
            label: '规则 ID',
            span: 2,
            children: <Typography.Text code>{rule.id}</Typography.Text>,
          },
          { key: 'priority', label: '优先级', children: `P${rule.priority}` },
          {
            key: 'action',
            label: '动作',
            children: (
              <Tag color={rule.action === 'deny' ? 'red' : 'orange'}>
                {rule.action === 'deny' ? '拒绝' : '改写'}
              </Tag>
            ),
          },
          {
            key: 'event',
            label: '事件',
            children: <Typography.Text code>{rule.event}</Typography.Text>,
          },
          {
            key: 'field',
            label: '字段',
            children: (
              <Typography.Text code>
                {rule.field || '任意可见字段'}
              </Typography.Text>
            ),
          },
          {
            key: 'detector',
            label: '检测器',
            span: 2,
            children: <Typography.Text code>{rule.detector}</Typography.Text>,
          },
          {
            key: 'mode',
            label: '有效模式',
            span: 2,
            children: (
              <Tag color={effective === 'block' ? 'red' : 'gold'}>
                {hasOverride
                  ? `${modeLabel(effective)}（规则覆盖）`
                  : `跟随全局 · ${modeLabel(effective)}`}
              </Tag>
            ),
          },
        ]}
      />
      <Alert
        type="warning"
        showIcon
        title="未上报检测逻辑"
        description="本页未收到该 DLP 规则的检测逻辑元数据；检测由关联的敏感信息检测器执行，这里不做推断。"
      />
    </Flex>
  );
}

/**
 * 运行时防护目录：内置规则与 DLP 规则的运行时模式、参数和启用状态。
 * 观察模式只记录 would_*，不改变运行时行为。
 */
export default function RuntimeProtectionPage() {
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canDraft = permissions.includes('policies:draft');
  const canPublishObserve = permissions.includes('policies:publish_observe');
  const canPublishBlock = permissions.includes('policies:publish_block');

  const [config, setConfig] = useState<RuntimeProtectionConfig | null>(null);
  const [rules, setRules] = useState<RuntimeRule[]>([]);
  const [builtinRules, setBuiltinRules] = useState<BuiltinRule[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
  const [draftParams, setDraftParams] = useState<RuleParams>({});
  const [search, setSearch] = useState('');
  const [categoryFilter, setCategoryFilter] = useState('all');
  const [statusFilter, setStatusFilter] = useState<BuiltinStatusFilter>('all');
  const [productFilter, setProductFilter] = useState('all');
  const [pendingBlockIds, setPendingBlockIds] = useState<string[]>([]);
  const [confirmPublishOpen, setConfirmPublishOpen] = useState(false);
  const [detailTarget, setDetailTarget] = useState<
    { kind: 'builtin'; id: string } | { kind: 'dlp'; id: string } | null
  >(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await getRuntimeProtection();
      setConfig(data);
      setRules(data.rules ?? []);
      setBuiltinRules(data.builtin_rules ?? []);
      setError('');
    } catch (err) {
      setError(errorText(err, '加载运行时防护配置失败'));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const policyMode: ProtectionMode = config?.mode ?? 'observe';
  const builtinCatalogMissing = config?.builtin_rules === undefined;
  const implementedRules = useMemo(
    () => builtinRules.filter((rule) => rule.implemented),
    [builtinRules],
  );
  const unimplementedRules = useMemo(
    () => builtinRules.filter((rule) => !rule.implemented),
    [builtinRules],
  );
  const sortedRules = useMemo(
    () => [...rules].sort((a, b) => a.priority - b.priority),
    [rules],
  );
  const validationIssues = useMemo(
    () => builtinRuleValidationIssues(builtinRules),
    [builtinRules],
  );

  const changeCount = useMemo(() => {
    if (!config) return 0;
    let count = 0;
    const originalDLP = new Map(
      config.rules.map((rule) => [rule.id, rule.mode ?? '']),
    );
    for (const rule of rules) {
      if ((originalDLP.get(rule.id) ?? '') !== (rule.mode ?? '')) count += 1;
    }
    const originalBuiltin = new Map(
      (config.builtin_rules ?? []).map((rule) => [rule.id, rule]),
    );
    for (const rule of builtinRules) {
      const original = originalBuiltin.get(rule.id);
      if (
        !original ||
        original.enabled !== rule.enabled ||
        (original.mode ?? '') !== (rule.mode ?? '') ||
        paramsFingerprint(original.params) !== paramsFingerprint(rule.params)
      ) {
        count += 1;
      }
    }
    return count;
  }, [config, rules, builtinRules]);

  const capabilityCounts = useMemo(() => {
    const counts: Record<BuiltinRuleCapability, number> = {
      block: 0,
      observe: 0,
      unknown: 0,
    };
    for (const rule of implementedRules) {
      counts[builtinRuleCapability(rule)] += 1;
    }
    return counts;
  }, [implementedRules]);
  const productSupportReported = implementedRules.some(
    (rule) => rule.product_support !== undefined,
  );

  const categoryOptions = useMemo(() => {
    const categories = Array.from(
      new Set(implementedRules.map((rule) => rule.category)),
    );
    return [
      { value: 'all', label: '全部类别' },
      ...categories.map((category) => ({
        value: category,
        label: categoryLabels[category] ?? category,
      })),
    ];
  }, [implementedRules]);

  const productOptions = useMemo(() => {
    const products: string[] = [];
    for (const rule of implementedRules) {
      for (const item of rule.product_support ?? []) {
        if (!products.includes(item.product)) products.push(item.product);
      }
    }
    return [
      { value: 'all', label: '全部产品' },
      ...products.map((product) => ({
        value: product,
        label: productLabel(product),
      })),
    ];
  }, [implementedRules]);

  const filteredRules = useMemo(() => {
    const keyword = search.trim().toLowerCase();
    return implementedRules.filter((rule) => {
      if (categoryFilter !== 'all' && rule.category !== categoryFilter) {
        return false;
      }
      if (productFilter !== 'all') {
        const support = rule.product_support?.find(
          (item) => item.product === productFilter,
        );
        // unsupported 表示该产品不适用，不能计入已保护或可观察。
        if (!support || support.status === 'unsupported') return false;
      }
      if (statusFilter === 'enabled' && !rule.enabled) return false;
      if (statusFilter === 'disabled' && rule.enabled) return false;
      if (
        statusFilter === 'block' &&
        effectiveBuiltinRuleMode(rule) !== 'block'
      ) {
        return false;
      }
      if (keyword) {
        const haystack =
          `${rule.title} ${rule.id} ${rule.description}`.toLowerCase();
        if (!haystack.includes(keyword)) return false;
      }
      return true;
    });
  }, [implementedRules, categoryFilter, productFilter, statusFilter, search]);

  const builtinFilterKey = `${search}|${categoryFilter}|${statusFilter}|${productFilter}`;
  const builtinPagination = useTablePagination(
    filteredRules.length,
    builtinFilterKey,
    '内置规则每页条数',
  );
  const dlpPagination = useTablePagination(
    sortedRules.length,
    '',
    'DLP 规则每页条数',
  );
  const plannedPagination = useTablePagination(
    unimplementedRules.length,
    '',
    '未实现规则每页条数',
  );

  const editingRule = editingRuleId
    ? (builtinRules.find((rule) => rule.id === editingRuleId) ?? null)
    : null;
  const editingSchema = editingRule
    ? builtinRuleParamSchema(editingRule.id)
    : undefined;
  const editingHasFields = (editingSchema?.fields.length ?? 0) > 0;
  const draftErrors = editingRule
    ? builtinRuleParamErrors({ ...editingRule, params: draftParams })
    : {};

  const hasEffectiveBlock =
    rules.some((rule) => effectiveRuleMode(rule, policyMode) === 'block') ||
    builtinRules.some(
      (rule) =>
        rule.implemented &&
        rule.enabled &&
        effectiveBuiltinRuleMode(rule) === 'block',
    );
  const missingBlockPermission = hasEffectiveBlock && !canPublishBlock;
  const publishPermissionMissing =
    policyMode === 'block' ? !canPublishBlock : !canPublishObserve;

  const addedBlockRuleIds = useMemo(() => {
    if (!config) return [];
    const current = new Set<string>([
      ...rules
        .filter((rule) => effectiveRuleMode(rule, policyMode) === 'block')
        .map((rule) => rule.id),
      ...implementedRules
        .filter(
          (rule) => rule.enabled && effectiveBuiltinRuleMode(rule) === 'block',
        )
        .map((rule) => rule.id),
    ]);
    const original = new Set<string>([
      ...config.rules
        .filter((rule) => effectiveRuleMode(rule, policyMode) === 'block')
        .map((rule) => rule.id),
      ...(config.builtin_rules ?? [])
        .filter(
          (rule) =>
            rule.implemented &&
            rule.enabled &&
            effectiveBuiltinRuleMode(rule) === 'block',
        )
        .map((rule) => rule.id),
    ]);
    return Array.from(current).filter((id) => !original.has(id));
  }, [config, rules, implementedRules, policyMode]);

  const saveDisabled =
    !canDraft || changeCount === 0 || validationIssues.length > 0;
  const publishDisabled =
    saveDisabled || publishPermissionMissing || missingBlockPermission;
  const saveDisabledReason = !canDraft
    ? '缺少 policies:draft 权限'
    : validationIssues.length > 0
      ? '存在参数校验错误'
      : changeCount === 0
        ? '没有未保存的修改'
        : '';
  const publishDisabledReason = saveDisabledReason
    ? saveDisabledReason
    : missingBlockPermission || publishPermissionMissing
      ? '缺少对应的发布权限'
      : '';

  const updateRuleMode = (id: string, mode: RuleMode) => {
    setRules((prev) =>
      prev.map((rule) => (rule.id === id ? { ...rule, mode } : rule)),
    );
  };

  const updateBuiltinRule = (
    id: string,
    patch: Partial<Pick<BuiltinRule, 'enabled' | 'mode' | 'params'>>,
  ) => {
    setBuiltinRules((prev) =>
      prev.map((rule) => {
        if (rule.id !== id) return rule;
        const next = { ...rule, ...patch };
        // 与规则默认等价的模式保存时会折叠为空，页面同样按“跟随默认”处理。
        if (patch.mode !== undefined) {
          next.mode = patch.mode === rule.default_mode ? '' : patch.mode;
        }
        return next;
      }),
    );
  };

  const openRuleConfig = (rule: BuiltinRule) => {
    setEditingRuleId(rule.id);
    setDraftParams({ ...builtinRuleParams(rule) });
  };

  const closeRuleConfig = () => {
    setEditingRuleId(null);
    setDraftParams({});
  };

  const applyRuleConfig = () => {
    if (!editingRule || Object.keys(draftErrors).length > 0) return;
    const params = normalizeBuiltinRuleParams(editingRule.id, draftParams);
    if (paramsFingerprint(params) !== paramsFingerprint(editingRule.params)) {
      updateBuiltinRule(editingRule.id, { params });
    }
    closeRuleConfig();
  };

  const saveBody = () => ({
    mode: policyMode,
    detectors: config?.detectors ?? [],
    rules,
    builtinRules: builtinRuleOverrides(builtinRules),
  });

  const saveDraft = async () => {
    if (!config || saveDisabled) return;
    setBusy(true);
    try {
      const result = await saveRuntimeProtection(saveBody());
      await load();
      message.success(
        `已保存草稿版本 ${result.revision}（${result.hash.slice(0, 8)}）`,
      );
    } catch (err) {
      message.error(`保存草稿失败：${errorText(err, '未知错误')}`);
    } finally {
      setBusy(false);
    }
  };

  const doPublish = async () => {
    if (!config) return;
    setBusy(true);
    try {
      await saveRuntimeProtection(saveBody());
      await publishRuntimeProtection(policyMode);
      await load();
      message.success(
        policyMode === 'block' ? '已发布拦截策略' : '已发布观察策略',
      );
    } catch (err) {
      message.error(`发布失败：${errorText(err, '未知错误')}`);
    } finally {
      setBusy(false);
    }
  };

  const publish = () => {
    if (!config || publishDisabled) return;
    if (addedBlockRuleIds.length > 0) {
      setPendingBlockIds(addedBlockRuleIds);
      setConfirmPublishOpen(true);
      return;
    }
    void doPublish();
  };

  const confirmPublish = () => {
    setConfirmPublishOpen(false);
    void doPublish();
  };

  if (error && !config) {
    return (
      <Alert
        type="error"
        showIcon
        title="加载运行时防护配置失败"
        description={error}
        action={<Button onClick={load}>重试</Button>}
      />
    );
  }

  if (!config) {
    return (
      <Spin spinning={loading}>
        <div className="runtime-protection__loading" />
      </Spin>
    );
  }

  const detailBuiltin =
    detailTarget?.kind === 'builtin'
      ? (builtinRules.find((rule) => rule.id === detailTarget.id) ?? null)
      : null;
  const detailDlp =
    detailTarget?.kind === 'dlp'
      ? (sortedRules.find((rule) => rule.id === detailTarget.id) ?? null)
      : null;
  const detailOpen =
    detailTarget !== null && (detailBuiltin !== null || detailDlp !== null);
  const detailTitle = detailBuiltin
    ? `${detailBuiltin.title} · 详情`
    : detailDlp
      ? `DLP 规则 ${detailDlp.id} · 详情`
      : '规则详情';
  const closeDetail = () => setDetailTarget(null);

  const effectiveModeTag = (rule: RuntimeRule) => {
    const effective = effectiveRuleMode(rule, policyMode);
    const followsGlobal = rule.mode !== 'observe' && rule.mode !== 'block';
    if (effective === 'block') {
      return (
        <Tag color="red">{followsGlobal ? '跟随全局 · 拦截' : '拦截'}</Tag>
      );
    }
    return (
      <Tag color="gold">
        {followsGlobal ? '跟随全局 · 观察' : '观察（不阻断）'}
      </Tag>
    );
  };

  const dlpColumns: TableProps<RuntimeRule>['columns'] = [
    {
      title: '规则',
      dataIndex: 'id',
      width: 210,
      render: (_, rule) => (
        <Space size={6}>
          <Typography.Text code>{rule.id}</Typography.Text>
          <Tag>P{rule.priority}</Tag>
        </Space>
      ),
    },
    {
      title: '事件',
      dataIndex: 'event',
      width: 150,
      render: (_, rule) => <Typography.Text code>{rule.event}</Typography.Text>,
    },
    {
      title: '字段',
      dataIndex: 'field',
      width: 150,
      render: (_, rule) => (
        <Typography.Text code>{rule.field || '任意可见字段'}</Typography.Text>
      ),
    },
    {
      title: '检测器',
      dataIndex: 'detector',
      width: 170,
      render: (_, rule) => (
        <Typography.Text code>{rule.detector}</Typography.Text>
      ),
    },
    {
      title: '动作',
      dataIndex: 'action',
      width: 120,
      render: (_, rule) => (
        <Tag color={rule.action === 'deny' ? 'red' : 'orange'}>
          {rule.action === 'deny' ? '拒绝' : '改写'}
        </Tag>
      ),
    },
    {
      title: '有效模式',
      key: 'effective-mode',
      width: 150,
      render: (_, rule) => effectiveModeTag(rule),
    },
    {
      title: '模式',
      key: 'mode',
      width: 150,
      render: (_, rule) => (
        <Select
          size="small"
          style={{ width: 130 }}
          value={rule.mode ?? ''}
          disabled={!canDraft}
          aria-label={`规则 ${rule.id} 执行模式`}
          onChange={(value) => updateRuleMode(rule.id, value as RuleMode)}
          options={[
            { value: '', label: '跟随全局' },
            { value: 'observe', label: '观察' },
            {
              value: 'block',
              label: '拦截',
              disabled: !canPublishBlock,
            },
          ]}
        />
      ),
    },
    {
      title: '操作',
      key: 'detail',
      width: 80,
      render: (_, rule) => (
        <Button
          size="small"
          type="link"
          aria-label={`查看 DLP 规则 ${rule.id} 详情`}
          onClick={() => setDetailTarget({ kind: 'dlp', id: rule.id })}
        >
          详情
        </Button>
      ),
    },
  ];

  const builtinColumns: TableProps<BuiltinRule>['columns'] = [
    {
      title: '规则',
      key: 'rule',
      width: 280,
      render: (_, rule) => (
        <Flex vertical gap={0}>
          <Typography.Text strong>{rule.title}</Typography.Text>
          <Typography.Text type="secondary" code>
            {rule.id}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: '类别',
      dataIndex: 'category',
      width: 90,
      render: (_, rule) => (
        <Tag>{categoryLabels[rule.category] ?? rule.category ?? '未知'}</Tag>
      ),
    },
    {
      title: '控制点',
      dataIndex: 'control_points',
      width: 180,
      render: (_, rule) =>
        rule.control_points.length ? (
          <Space size={4} wrap>
            {rule.control_points.map((point) => (
              <Tag key={point}>{point}</Tag>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">未声明</Typography.Text>
        ),
    },
    {
      title: '产品能力',
      key: 'products',
      width: 280,
      render: (_, rule) => {
        const support = rule.product_support;
        return (
          <Flex vertical gap={2} align="flex-start">
            {support === undefined ? (
              <Typography.Text type="secondary">未上报</Typography.Text>
            ) : support.length === 0 ? (
              <Typography.Text type="secondary">无适用产品</Typography.Text>
            ) : (
              <Space size={4} wrap>
                {Object.entries(productStatusMeta).map(([status, meta]) => {
                  const count = support.filter(
                    (item) => item.status === status,
                  ).length;
                  return count ? (
                    <Tag key={status} color={meta.color}>
                      {meta.label} {count}
                    </Tag>
                  ) : null;
                })}
                <Button
                  type="link"
                  size="small"
                  onClick={() =>
                    setDetailTarget({ kind: 'builtin', id: rule.id })
                  }
                >
                  查看 {support.length} 个产品
                </Button>
              </Space>
            )}
          </Flex>
        );
      },
    },
    {
      title: '当前模式',
      key: 'mode',
      width: 190,
      render: (_, rule) => {
        const disabledReason = builtinRuleBlockDisabledReason(rule);
        return (
          <Flex vertical gap={2}>
            <Select
              size="small"
              style={{ width: 140 }}
              value={rule.mode}
              disabled={!canDraft || !rule.configurable}
              aria-label={`内置规则 ${rule.id} 执行模式`}
              onChange={(value) =>
                updateBuiltinRule(rule.id, { mode: value as RuleMode })
              }
              options={[
                {
                  value: '',
                  label: `跟随默认（${modeLabel(rule.default_mode)}）`,
                },
                { value: 'observe', label: '观察' },
                {
                  value: 'block',
                  label: '拦截',
                  disabled: !canPublishBlock || disabledReason !== null,
                },
              ]}
            />
            {disabledReason ? (
              <Typography.Text
                type="secondary"
                className="runtime-protection__hint"
              >
                {disabledReason}
              </Typography.Text>
            ) : null}
          </Flex>
        );
      },
    },
    {
      title: '启用',
      key: 'enabled',
      width: 70,
      render: (_, rule) => (
        <Switch
          size="small"
          checked={rule.enabled}
          disabled={!canDraft || !rule.configurable}
          aria-label={`内置规则 ${rule.id} 启用`}
          onChange={(checked) =>
            updateBuiltinRule(rule.id, { enabled: checked })
          }
        />
      ),
    },
    {
      title: '参数',
      key: 'params',
      width: 200,
      render: (_, rule) => {
        const schema = builtinRuleParamSchema(rule.id);
        if (!schema) {
          return <Typography.Text type="secondary">—</Typography.Text>;
        }
        if (schema.fields.length === 0) {
          return (
            <Flex vertical gap={2}>
              <Typography.Text type="secondary">无参数</Typography.Text>
              {schema.hint ? (
                <Typography.Text
                  type="secondary"
                  className="runtime-protection__hint"
                >
                  {schema.hint}
                </Typography.Text>
              ) : null}
            </Flex>
          );
        }
        return (
          <Flex vertical gap={2} align="flex-start">
            <Typography.Text type="secondary">
              {builtinRuleParamSummary(rule)}
            </Typography.Text>
            {schema.hint ? (
              <Typography.Text
                type="secondary"
                className="runtime-protection__hint"
              >
                {schema.hint}
              </Typography.Text>
            ) : null}
            <Button
              size="small"
              type="link"
              icon={<SettingOutlined />}
              disabled={!canDraft || !rule.configurable}
              aria-label={`配置内置规则 ${rule.id} 参数`}
              onClick={() => openRuleConfig(rule)}
            >
              配置
            </Button>
          </Flex>
        );
      },
    },
    {
      title: '状态',
      key: 'status',
      width: 130,
      render: (_, rule) => {
        const blockUnsupported = builtinRuleParamSchema(
          rule.id,
        )?.blockUnsupported;
        return (
          <Space size={4} wrap>
            {rule.configurable ? (
              <Tag color="green">可配置</Tag>
            ) : (
              <Tag>只读</Tag>
            )}
            {blockUnsupported ? (
              <Tooltip title={blockUnsupported.reason}>
                <Tag color="gold">仅观察</Tag>
              </Tooltip>
            ) : null}
          </Space>
        );
      },
    },
    {
      title: '操作',
      key: 'detail',
      width: 80,
      render: (_, rule) => (
        <Button
          size="small"
          type="link"
          aria-label={`查看内置规则 ${rule.id} 详情`}
          onClick={() => setDetailTarget({ kind: 'builtin', id: rule.id })}
        >
          详情
        </Button>
      ),
    },
  ];

  const plannedColumns: TableProps<BuiltinRule>['columns'] = [
    {
      title: '规则',
      key: 'rule',
      render: (_, rule) => (
        <Flex vertical gap={0}>
          <Typography.Text>{rule.title}</Typography.Text>
          <Typography.Text type="secondary" code>
            {rule.id}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      title: '类别',
      dataIndex: 'category',
      width: 100,
      render: (_, rule) => (
        <Tag>{categoryLabels[rule.category] ?? rule.category ?? '未知'}</Tag>
      ),
    },
    {
      title: '控制点',
      dataIndex: 'control_points',
      width: 200,
      render: (_, rule) =>
        rule.control_points.length ? (
          <Space size={4} wrap>
            {rule.control_points.map((point) => (
              <Tag key={point}>{point}</Tag>
            ))}
          </Space>
        ) : (
          <Typography.Text type="secondary">未声明</Typography.Text>
        ),
    },
    {
      title: '默认模式',
      dataIndex: 'default_mode',
      width: 100,
      render: (_, rule) => (
        <Tag color={rule.default_mode === 'block' ? 'red' : 'gold'}>
          {modeLabel(rule.default_mode)}
        </Tag>
      ),
    },
    {
      title: '状态',
      key: 'status',
      width: 120,
      render: () => <Tag>未实现（只读）</Tag>,
    },
    {
      title: '操作',
      key: 'detail',
      width: 80,
      render: (_, rule) => (
        <Button
          size="small"
          type="link"
          aria-label={`查看未实现规则 ${rule.id} 详情`}
          onClick={() => setDetailTarget({ kind: 'builtin', id: rule.id })}
        >
          详情
        </Button>
      ),
    },
  ];

  const stats = [
    { label: '已实现规则', value: implementedRules.length },
    { label: '至少一个产品可 block', value: capabilityCounts.block },
    { label: '仅观察', value: capabilityCounts.observe },
    { label: '未知/不支持', value: capabilityCounts.unknown },
  ];

  const builtinTab = (
    <Flex vertical gap={12}>
      <div
        className="runtime-protection__locked"
        role="note"
        aria-label="Axivow 自保护始终拦截，不可编辑"
      >
        <LockOutlined aria-hidden="true" />
        <strong>Axivow 自保护（Hook / 设置 / 服务）</strong>
        <Tag color="red">始终拦截（锁定）</Tag>
      </div>

      {builtinCatalogMissing ? (
        <Alert
          type="warning"
          showIcon
          title="服务端未返回内置规则目录"
          description="请升级 Backend 后重新加载。"
        />
      ) : (
        <>
          <Flex wrap gap={8} align="center">
            <Input
              allowClear
              prefix={<SearchOutlined />}
              placeholder="搜索规则标题或 ID"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              style={{ width: 240 }}
              aria-label="搜索内置规则"
            />
            <Select
              value={categoryFilter}
              onChange={setCategoryFilter}
              options={categoryOptions}
              style={{ width: 140 }}
              aria-label="按类别筛选"
            />
            <Select
              value={productFilter}
              onChange={setProductFilter}
              options={productOptions}
              style={{ width: 150 }}
              aria-label="按产品筛选"
            />
            <Select<BuiltinStatusFilter>
              value={statusFilter}
              onChange={setStatusFilter}
              style={{ width: 140 }}
              aria-label="按状态筛选"
              options={[
                { value: 'all', label: '全部状态' },
                { value: 'enabled', label: '已启用' },
                { value: 'disabled', label: '已停用' },
                { value: 'block', label: '拦截模式' },
              ]}
            />
            {!productSupportReported ? (
              <Typography.Text type="secondary">产品能力未上报</Typography.Text>
            ) : null}
            <Typography.Text type="secondary">
              {filteredRules.length} / {implementedRules.length}
            </Typography.Text>
          </Flex>
          <Table<BuiltinRule>
            rowKey="id"
            size="small"
            columns={builtinColumns}
            dataSource={filteredRules}
            pagination={builtinPagination}
            scroll={{ x: 1500 }}
            locale={{
              emptyText: (
                <Empty
                  image={Empty.PRESENTED_IMAGE_SIMPLE}
                  description="没有匹配的规则"
                />
              ),
            }}
          />
        </>
      )}
    </Flex>
  );

  const dlpTab = (
    <Flex vertical gap={8}>
      <Table<RuntimeRule>
        rowKey="id"
        size="small"
        columns={dlpColumns}
        dataSource={sortedRules}
        pagination={dlpPagination}
        scroll={{ x: 1160 }}
        locale={{
          emptyText: (
            <Empty
              image={Empty.PRESENTED_IMAGE_SIMPLE}
              description="暂无 DLP 规则"
            >
              <Link to="/protection/sensitive-data">
                <Button size="small" type="primary">
                  前往创建
                </Button>
              </Link>
            </Empty>
          ),
        }}
      />
    </Flex>
  );

  const plannedTab = (
    <Table<BuiltinRule>
      rowKey="id"
      size="small"
      columns={plannedColumns}
      dataSource={unimplementedRules}
      pagination={plannedPagination}
      scroll={{ x: 880 }}
    />
  );

  const tabItems = [
    {
      key: 'builtin',
      label: `内置规则 (${implementedRules.length})`,
      children: builtinTab,
    },
    {
      key: 'dlp',
      label: `DLP 规则 (${sortedRules.length})`,
      children: dlpTab,
    },
    ...(unimplementedRules.length > 0
      ? [
          {
            key: 'planned',
            label: `未实现 (${unimplementedRules.length})`,
            children: plannedTab,
          },
        ]
      : []),
  ];

  return (
    <Spin spinning={loading}>
      <div className="runtime-protection">
        {error ? (
          <Alert
            type="error"
            showIcon
            title={error}
            action={
              <Button size="small" onClick={load}>
                重试
              </Button>
            }
          />
        ) : null}

        <header className="runtime-protection__header">
          <div className="runtime-protection__heading">
            <h1>运行时防护</h1>
            <p>内置规则与 DLP 的运行时模式。</p>
          </div>
          <Space wrap>
            <Link to="/protection/sensitive-data">
              <Button>管理检测器</Button>
            </Link>
            <Tooltip title={saveDisabledReason}>
              <span>
                <Button
                  onClick={saveDraft}
                  loading={busy}
                  disabled={saveDisabled}
                >
                  保存草稿{changeCount > 0 ? ` (${changeCount})` : ''}
                </Button>
              </span>
            </Tooltip>
            <Tooltip title={publishDisabledReason}>
              <span>
                <Button
                  type="primary"
                  onClick={publish}
                  loading={busy}
                  disabled={publishDisabled}
                >
                  发布{changeCount > 0 ? ` (${changeCount})` : ''}
                </Button>
              </span>
            </Tooltip>
          </Space>
        </header>

        <Flex
          wrap
          gap={12}
          align="center"
          className="runtime-protection__statusline"
        >
          <Tag color={policyMode === 'block' ? 'red' : 'gold'}>
            全局 {modeLabel(policyMode)}
          </Tag>
          <Typography.Text type="secondary">
            版本 {config.current_revision}
          </Typography.Text>
          <Typography.Text type={changeCount > 0 ? undefined : 'secondary'}>
            {changeCount > 0 ? `未保存 ${changeCount} 项` : '与已保存版本一致'}
          </Typography.Text>
          {!canDraft ? (
            <Typography.Text type="secondary">只读</Typography.Text>
          ) : null}
        </Flex>

        <Flex wrap gap={12} role="group" aria-label="运行时规则统计">
          {stats.map((stat) => (
            <div className="runtime-protection__stat" key={stat.label}>
              <span>{stat.label}</span>
              <strong>{stat.value}</strong>
            </div>
          ))}
        </Flex>

        {validationIssues.length > 0 ? (
          <Alert
            type="error"
            showIcon
            title="参数校验未通过，保存与发布已暂停"
            description={
              <ul className="runtime-protection__param-errors">
                {validationIssues.map((issue) => (
                  <li key={`${issue.ruleId}:${issue.field}`}>
                    {issue.ruleId}：{issue.message}
                  </li>
                ))}
              </ul>
            }
          />
        ) : null}

        <Tabs size="small" items={tabItems} />

        <Drawer
          open={detailOpen}
          size={560}
          title={detailTitle}
          onClose={closeDetail}
          destroyOnHidden
          footer={<Button onClick={closeDetail}>关闭</Button>}
        >
          {detailBuiltin ? <BuiltinRuleDetail rule={detailBuiltin} /> : null}
          {detailDlp ? (
            <DlpRuleDetail rule={detailDlp} policyMode={policyMode} />
          ) : null}
        </Drawer>

        <Modal
          open={editingRule !== null}
          title={
            editingRule
              ? `${editingRule.title} · ${editingHasFields ? '参数' : '详情'}`
              : '详情'
          }
          onCancel={closeRuleConfig}
          onOk={editingHasFields ? applyRuleConfig : closeRuleConfig}
          okText={editingHasFields ? '应用' : '关闭'}
          cancelText="取消"
          okButtonProps={{
            disabled: editingHasFields && Object.keys(draftErrors).length > 0,
          }}
          footer={
            editingHasFields ? undefined : (
              <Button onClick={closeRuleConfig}>关闭</Button>
            )
          }
          destroyOnHidden
        >
          {editingRule ? (
            <Flex vertical gap={14} style={{ width: '100%' }}>
              <ProductSupportSection rule={editingRule} />
              {editingHasFields &&
              editingRule.id === 'rt.injection.classifier' ? (
                <Alert type="info" showIcon title="启发式分类器，非神经网络" />
              ) : null}
              {editingSchema?.hint ? (
                <Alert type="info" showIcon title={editingSchema.hint} />
              ) : null}
              {editingHasFields
                ? editingSchema?.fields.map((field) => {
                    const meta = paramFieldMeta[field.key] ?? {
                      label: field.key,
                    };
                    const fieldError = draftErrors[field.key];
                    return (
                      <div key={field.key}>
                        <div className="runtime-protection__param-label">
                          {meta.label}
                        </div>
                        {field.kind === 'tags' ? (
                          <Select
                            mode="tags"
                            style={{ width: '100%' }}
                            value={tagList(draftParams, field.key)}
                            placeholder={meta.placeholder}
                            tokenSeparators={[',']}
                            status={fieldError ? 'error' : undefined}
                            aria-label={meta.label}
                            onChange={(value) =>
                              setDraftParams((prev) => ({
                                ...prev,
                                [field.key]: value as string[],
                              }))
                            }
                          />
                        ) : (
                          <InputNumber
                            style={{ width: '100%' }}
                            value={
                              typeof draftParams[field.key] === 'number'
                                ? (draftParams[field.key] as number)
                                : null
                            }
                            step={field.integer ? 1 : 0.05}
                            precision={field.integer ? 0 : undefined}
                            status={fieldError ? 'error' : undefined}
                            aria-label={meta.label}
                            onChange={(value) =>
                              setDraftParams((prev) => ({
                                ...prev,
                                [field.key]:
                                  typeof value === 'number' &&
                                  Number.isFinite(value)
                                    ? value
                                    : null,
                              }))
                            }
                          />
                        )}
                        <Typography.Text
                          type={fieldError ? 'danger' : 'secondary'}
                          className="runtime-protection__hint"
                        >
                          {fieldError ?? meta.help ?? ''}
                        </Typography.Text>
                      </div>
                    );
                  })
                : null}
              {draftErrors.block ? (
                <Alert type="warning" showIcon title={draftErrors.block} />
              ) : null}
            </Flex>
          ) : null}
        </Modal>

        <Modal
          open={confirmPublishOpen}
          title="确认发布新增拦截"
          okText="确认发布"
          cancelText="取消"
          onCancel={() => setConfirmPublishOpen(false)}
          onOk={confirmPublish}
          confirmLoading={busy}
        >
          <Typography.Paragraph>以下规则将新增为拦截：</Typography.Paragraph>
          <ul className="runtime-protection__confirm-list">
            {pendingBlockIds.map((id) => (
              <li key={id}>
                <Typography.Text code>{id}</Typography.Text>
              </li>
            ))}
          </ul>
        </Modal>
      </div>
    </Spin>
  );
}
