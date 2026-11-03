import { request } from '@umijs/max';
import type { SensitiveRule } from '@/services/ant-design-pro/api';
import { mutationHeaders } from './mutations';

/**
 * 运行时防护目录契约：
 * - M2（09-runtime-catalog-m2-contract.md）：DLP 规则级 mode，空值继承策略全局模式。
 * - M3（10-runtime-rulepack-m3-contract.md）：builtin_rules 目录与覆盖。
 * `observe` 只记录 would_*，不等于已拦截。这里只做前端类型与归一化，
 * 不修改自动生成的 api.ts。
 */
export type RuleMode = '' | 'observe' | 'block';
export type ProtectionMode = 'observe' | 'block';

export type RuntimeRule = SensitiveRule & {
  /** 旧服务端可能不返回该字段，此时按空值（继承全局）处理。 */
  mode?: RuleMode;
};

export type RuleParams = Record<string, unknown>;

/**
 * 单条内置规则的参数契约（M3b 契约 §2）。字段类型、范围和默认值必须与
 * Backend/Agent 保持一致；页面只编辑这里声明的字段。
 */
export type BuiltinRuleParamField =
  | { key: string; kind: 'tags' }
  | {
      key: string;
      kind: 'number';
      min: number;
      max: number;
      integer: boolean;
      default: number;
    };

export type BuiltinRuleParamSchema = {
  fields: BuiltinRuleParamField[];
  /** 设置为 block 前，这些 allowlist 至少要有一个非空。 */
  allowlistKeys?: string[];
  /** 规则没有已验证的同步控制点，永远不能拦截。 */
  blockUnsupported?: { reason: string };
  /** 页面提示：规则性质与默认行为，不参与参数校验。 */
  hint?: string;
};

/**
 * 产品能力状态（能力模型契约 §3）：
 * - block：至少一个 canonical 控制点在该产品已实机验证为同步点；
 * - observe：事件可见，但只能记录 would_*，不能阻断；
 * - unknown：事件存在但未实机验证，不得显示为可拦截；
 * - unsupported：该产品缺少规则所需事件/控制点。
 */
export type ProductSupportStatus =
  | 'block'
  | 'observe'
  | 'unknown'
  | 'unsupported';

/** 单条规则在单个产品上的能力声明；未验证/不支持不得显示为已拦截。 */
export type ProductSupport = {
  product: string;
  status: ProductSupportStatus;
  control_points: string[];
  reason: string;
};

const PRODUCT_SUPPORT_STATUSES: readonly ProductSupportStatus[] = [
  'block',
  'observe',
  'unknown',
  'unsupported',
];

/**
 * AI 兜底同步覆盖状态（GET /runtime-protection 的 judgment_coverage.sync_status）。
 * 覆盖只表示 AI 可能在该控制点提供建议，不代表已检出或已排除风险。
 */
export type JudgmentSyncStatus =
  | 'covered'
  | 'shadow'
  | 'partial'
  | 'uncovered'
  | 'disabled'
  | 'not_applicable'
  | 'unknown';

export const JUDGMENT_SYNC_STATUSES: readonly JudgmentSyncStatus[] = [
  'covered',
  'shadow',
  'partial',
  'uncovered',
  'disabled',
  'not_applicable',
  'unknown',
];

/** 异步 AI 研判的服务端状态；旧 Backend 不返回时按 unknown（未上报）处理。 */
export type JudgmentAsyncStatus = 'available' | 'disabled' | 'unknown';

/** 单条规则在单个产品上的 AI 兜底覆盖。status 保留后端原文，未知值不猜测。 */
export type JudgmentProductCoverage = {
  product: string;
  status: string;
  control_points: string[];
  matched_events: string[];
  reason?: string;
};

/** 实际研判次数统计；缺失表示未上报，不能伪造为 0。 */
export type JudgmentStats = {
  total: number;
  succeeded: number;
  failed: number;
  undetermined: number;
  skipped: number;
  last_judged_at?: string;
};

/**
 * 单条内置规则的 AI 兜底覆盖。旧 Backend 不返回时为 undefined，页面必须显示
 * “未上报”，不能推断为“未覆盖”。products/stats 缺失同样保留为 undefined。
 */
export type JudgmentCoverage = {
  sync_status: JudgmentSyncStatus;
  async_status: JudgmentAsyncStatus;
  decision_points: string[];
  matched_events: string[];
  products?: JudgmentProductCoverage[];
  stats?: JudgmentStats;
};

/** 顶层 judgment：Agent 命中后异步 AI 研判的服务端状态摘要。 */
export type RuntimeJudgmentSummary = {
  sync_enabled: boolean;
  async_enabled?: boolean;
  async_available?: boolean;
  shadow: boolean;
  events: string[];
  updated_at?: string;
  async_status: JudgmentAsyncStatus;
};

/** 检测方法：确定性规则匹配或启发式加权打分。 */
export type RuleDetectionMethod = 'deterministic' | 'heuristic';

/**
 * 规则检测逻辑（16-runtime-rule-detail 契约）。只用于展示，不参与执行；
 * 旧 Backend 不返回该字段，此时页面显示“未上报检测逻辑”，不得推断。
 */
export type RuntimeRuleDetection = {
  method: RuleDetectionMethod;
  signals: string[];
  limitations: string[];
};

const RULE_DETECTION_METHODS: readonly RuleDetectionMethod[] = [
  'deterministic',
  'heuristic',
];

/** 后端统一维护的规则原理与攻击说明；只展示，不参与策略执行。 */
export type RuntimeRuleGuidance = {
  objective: string;
  attack_principle: string;
  attack_methods: { title: string; description: string }[];
  defense_mechanism: string;
  examples: { title: string; content: string }[];
};

/**
 * 内置运行时规则（M3 契约 §5）。后端在 GET /runtime-protection 的
 * builtin_rules[] 中返回目录与当前覆盖；`mode` 为空表示跟随规则默认。
 * `params` 是 M3b 加入的规则参数（GET 返回当前值；缺省时按契约默认值展示）。
 * `product_support` 是逐产品能力；旧 Backend 不返回时为 undefined，此时
 * 不能推断任何产品可拦截。`detection` 是检测逻辑元数据；旧 Backend 不返回
 * 时为 undefined，页面显示“未上报检测逻辑”。
 */
export type BuiltinRule = {
  id: string;
  category: string;
  title: string;
  description: string;
  control_points: string[];
  default_mode: ProtectionMode;
  severity: string;
  implemented: boolean;
  configurable: boolean;
  enabled: boolean;
  mode: RuleMode;
  source: string;
  params?: RuleParams;
  product_support?: ProductSupport[];
  detection?: RuntimeRuleDetection;
  guidance?: RuntimeRuleGuidance;
  /** AI 兜底覆盖；缺失表示服务端未上报，不能推断为未覆盖。 */
  judgment_coverage?: JudgmentCoverage;
};

/**
 * PUT /runtime-protection 的 builtin_rules[] 覆盖项；未列出的规则回到默认值。
 * `params` 只在配置与默认值不同时提交。
 */
export type BuiltinRuleOverride = {
  id: string;
  enabled: boolean;
  mode: RuleMode;
  params?: RuleParams;
};

const BUILTIN_RULE_PARAM_SCHEMAS: Record<string, BuiltinRuleParamSchema> = {
  'rt.mcp.tool_policy': {
    fields: [
      { key: 'allowedServers', kind: 'tags' },
      { key: 'allowedTools', kind: 'tags' },
    ],
    allowlistKeys: ['allowedServers', 'allowedTools'],
  },
  'rt.model.switch_allowlist': {
    fields: [{ key: 'allowedModels', kind: 'tags' }],
    allowlistKeys: ['allowedModels'],
    // Backend 拒绝该规则的 block：PreModelSwitch 未被验证为同步控制点。
    blockUnsupported: { reason: 'PreModelSwitch 未验证，仅观察' },
  },
  'rt.session.taint': {
    fields: [
      {
        key: 'ttlSeconds',
        kind: 'number',
        min: 60,
        max: 86400,
        integer: true,
        default: 1800,
      },
    ],
  },
  'rt.resource.abuse': {
    fields: [
      {
        key: 'maxEventsPerMinute',
        kind: 'number',
        min: 1,
        max: 10000,
        integer: true,
        default: 120,
      },
    ],
  },
  'rt.injection.classifier': {
    fields: [
      {
        key: 'threshold',
        kind: 'number',
        min: 0,
        max: 1,
        integer: false,
        default: 0.6,
      },
    ],
  },
  // M5c：会话目标漂移无参数；只读意图关键词判定，命中默认 observe。
  'rt.session.goal_drift': {
    fields: [],
    hint: '启发式检测，仅观察优先',
  },
  // M5c：ModsAgentSpawn 不是同步控制点，Backend 拒绝 block。
  'rt.session.delegation': {
    fields: [
      {
        key: 'maxDepth',
        kind: 'number',
        min: 1,
        max: 10,
        integer: true,
        default: 3,
      },
    ],
    blockUnsupported: { reason: '仅观察：ModsAgentSpawn 非同步控制点' },
  },
  // M5c：用量事件非同步，超限只记录，由后续控制点处理。
  'rt.model.usage_budget': {
    fields: [
      {
        key: 'maxTokens',
        kind: 'number',
        min: 1000,
        max: 100000000,
        integer: true,
        default: 1000000,
      },
      {
        key: 'maxCostUsd',
        kind: 'number',
        min: 0.01,
        max: 1000,
        integer: false,
        default: 5,
      },
    ],
    hint: '默认观察；用量事件非同步，不能直接拦截',
  },
};

/** 返回规则的参数契约；没有参数能力的规则返回 undefined。 */
export function builtinRuleParamSchema(
  ruleId: string,
): BuiltinRuleParamSchema | undefined {
  return BUILTIN_RULE_PARAM_SCHEMAS[ruleId];
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/**
 * 归一化 product_support：未知状态一律降级为 unknown，未验证能力不得显示为
 * 可拦截；重复产品或空产品名丢弃。非数组表示旧 Backend 未上报，返回
 * undefined，保留“未上报”与“明确无产品”的区别。
 */
export function normalizeProductSupport(
  raw: unknown,
): ProductSupport[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out: ProductSupport[] = [];
  const seen = new Set<string>();
  for (const item of raw) {
    if (!isPlainObject(item)) continue;
    const product = typeof item.product === 'string' ? item.product.trim() : '';
    if (!product || seen.has(product)) continue;
    seen.add(product);
    const status = PRODUCT_SUPPORT_STATUSES.includes(
      item.status as ProductSupportStatus,
    )
      ? (item.status as ProductSupportStatus)
      : 'unknown';
    out.push({
      product,
      status,
      control_points: Array.isArray(item.control_points)
        ? item.control_points.filter(
            (point): point is string => typeof point === 'string',
          )
        : [],
      reason: typeof item.reason === 'string' ? item.reason : '',
    });
  }
  return out;
}

/**
 * 归一化 AI 研判同步状态：只接受契约内的取值，未知值一律按 unknown（未上报）
 * 处理，不猜测为已覆盖或未覆盖。
 */
export function normalizeJudgmentSyncStatus(
  value: unknown,
): JudgmentSyncStatus {
  return JUDGMENT_SYNC_STATUSES.includes(value as JudgmentSyncStatus)
    ? (value as JudgmentSyncStatus)
    : 'unknown';
}

/** 异步研判状态只接受 available / disabled，其余（含缺失）按 unknown 处理。 */
export function normalizeJudgmentAsyncStatus(
  value: unknown,
): JudgmentAsyncStatus {
  return value === 'available' || value === 'disabled' ? value : 'unknown';
}

function nonNegativeNumber(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0
    ? value
    : undefined;
}

/** 研判统计：total 缺失或非法时整段按未上报处理，不伪造 0。 */
function normalizeJudgmentStats(raw: unknown): JudgmentStats | undefined {
  if (!isPlainObject(raw)) return undefined;
  const total = nonNegativeNumber(raw.total);
  if (total === undefined) return undefined;
  const lastJudgedAt =
    typeof raw.last_judged_at === 'string' && raw.last_judged_at.trim()
      ? raw.last_judged_at.trim()
      : undefined;
  return {
    total,
    succeeded: nonNegativeNumber(raw.succeeded) ?? 0,
    failed: nonNegativeNumber(raw.failed) ?? 0,
    undetermined: nonNegativeNumber(raw.undetermined) ?? 0,
    skipped: nonNegativeNumber(raw.skipped) ?? 0,
    ...(lastJudgedAt ? { last_judged_at: lastJudgedAt } : {}),
  };
}

/** 逐产品 AI 覆盖：未声明的数组按未上报处理；未知状态保留原文。 */
function normalizeJudgmentProducts(
  raw: unknown,
): JudgmentProductCoverage[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out: JudgmentProductCoverage[] = [];
  const seen = new Set<string>();
  for (const item of raw) {
    if (!isPlainObject(item)) continue;
    const product = typeof item.product === 'string' ? item.product.trim() : '';
    if (!product || seen.has(product)) continue;
    seen.add(product);
    const status =
      typeof item.status === 'string' && item.status.trim()
        ? item.status.trim()
        : 'unknown';
    const reason =
      typeof item.reason === 'string' && item.reason.trim()
        ? item.reason.trim()
        : undefined;
    out.push({
      product,
      status,
      control_points: normalizeTagValues(item.control_points),
      matched_events: normalizeTagValues(item.matched_events),
      ...(reason ? { reason } : {}),
    });
  }
  return out;
}

/** 非对象（旧 Backend 或畸形数据）返回 undefined，页面显示“未上报”。 */
export function normalizeJudgmentCoverage(
  raw: unknown,
): JudgmentCoverage | undefined {
  if (!isPlainObject(raw)) return undefined;
  const products = normalizeJudgmentProducts(raw.products);
  const stats = normalizeJudgmentStats(raw.stats);
  return {
    sync_status: normalizeJudgmentSyncStatus(raw.sync_status),
    async_status: normalizeJudgmentAsyncStatus(raw.async_status),
    decision_points: normalizeTagValues(raw.decision_points),
    matched_events: normalizeTagValues(raw.matched_events),
    ...(products ? { products } : {}),
    ...(stats ? { stats } : {}),
  };
}

/** 顶层 judgment：非对象或未返回时为 undefined，不能推断异步研判已启用。 */
export function normalizeRuntimeJudgment(
  raw: unknown,
): RuntimeJudgmentSummary | undefined {
  if (!isPlainObject(raw)) return undefined;
  const updatedAt =
    typeof raw.updated_at === 'string' && raw.updated_at.trim()
      ? raw.updated_at.trim()
      : undefined;
  return {
    sync_enabled: raw.sync_enabled === true,
    async_enabled: raw.async_enabled === true,
    async_available: raw.async_available === true,
    shadow: raw.shadow === true,
    events: normalizeTagValues(raw.events),
    async_status: normalizeJudgmentAsyncStatus(raw.async_status),
    ...(updatedAt ? { updated_at: updatedAt } : {}),
  };
}

/**
 * 归一化检测逻辑：只接受契约声明的 deterministic / heuristic 两种方法，
 * 缺失或未知方法返回 undefined，页面按“未上报检测逻辑”展示，不猜测。
 * signals / limitations 去空白、去空项、去重；非数组按未上报处理。
 */
export function normalizeRuleDetection(
  raw: unknown,
): RuntimeRuleDetection | undefined {
  if (!isPlainObject(raw)) return undefined;
  if (!RULE_DETECTION_METHODS.includes(raw.method as RuleDetectionMethod)) {
    return undefined;
  }
  const normalizeList = (value: unknown): string[] => {
    if (!Array.isArray(value)) return [];
    const out: string[] = [];
    for (const item of value) {
      if (typeof item !== 'string') continue;
      const trimmed = item.trim();
      if (!trimmed || out.includes(trimmed)) continue;
      out.push(trimmed);
    }
    return out;
  };
  return {
    method: raw.method as RuleDetectionMethod,
    signals: normalizeList(raw.signals),
    limitations: normalizeList(raw.limitations),
  };
}

/** 旧服务端缺失或畸形的说明不补造；仅接收纯文本结构。 */
export function normalizeRuleGuidance(
  raw: unknown,
): RuntimeRuleGuidance | undefined {
  if (!isPlainObject(raw)) return undefined;
  const text = (value: unknown) =>
    typeof value === 'string' ? value.trim() : '';
  const entries = (value: unknown) =>
    Array.isArray(value) ? value.filter(isPlainObject) : [];
  const result: RuntimeRuleGuidance = {
    objective: text(raw.objective),
    attack_principle: text(raw.attack_principle),
    attack_methods: entries(raw.attack_methods)
      .map((item) => ({
        title: text(item.title),
        description: text(item.description),
      }))
      .filter((item) => item.title && item.description),
    defense_mechanism: text(raw.defense_mechanism),
    examples: entries(raw.examples)
      .map((item) => ({
        title: text(item.title),
        content: text(item.content),
      }))
      .filter((item) => item.title && item.content),
  };
  return result.objective ||
    result.attack_principle ||
    result.defense_mechanism ||
    result.attack_methods.length ||
    result.examples.length
    ? result
    : undefined;
}

/** 标签输入归一化：去空白、去空项、去重，保留通配符原文。 */
function normalizeTagValues(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  for (const item of value) {
    if (typeof item !== 'string') continue;
    const trimmed = item.trim();
    if (!trimmed || out.includes(trimmed)) continue;
    out.push(trimmed);
  }
  return out;
}

function normalizeNumberValue(
  value: unknown,
  field: Extract<BuiltinRuleParamField, { kind: 'number' }>,
): number {
  const num = typeof value === 'number' ? value : Number.NaN;
  if (
    !Number.isFinite(num) ||
    num < field.min ||
    num > field.max ||
    (field.integer && !Number.isInteger(num))
  ) {
    return field.default;
  }
  return num;
}

/** 契约默认参数：MCP/model 为空 allowlist，taint 1800s，resource 120/min，classifier 0.6。 */
export function defaultBuiltinRuleParams(
  ruleId: string,
): RuleParams | undefined {
  const schema = builtinRuleParamSchema(ruleId);
  if (!schema) return undefined;
  const params: RuleParams = {};
  for (const field of schema.fields) {
    params[field.key] = field.kind === 'tags' ? [] : field.default;
  }
  return params;
}

/** 用契约默认值补齐已知字段并丢弃非法值；没有参数契约的规则返回 undefined。 */
export function normalizeBuiltinRuleParams(
  ruleId: string,
  raw: unknown,
): RuleParams | undefined {
  const schema = builtinRuleParamSchema(ruleId);
  if (!schema) return undefined;
  const source = isPlainObject(raw) ? raw : {};
  const params: RuleParams = {};
  for (const field of schema.fields) {
    params[field.key] =
      field.kind === 'tags'
        ? normalizeTagValues(source[field.key])
        : normalizeNumberValue(source[field.key], field);
  }
  return params;
}

/** 展示与编辑用的参数：已知规则始终带默认值。 */
export function builtinRuleParams(
  rule: Pick<BuiltinRule, 'id' | 'params'>,
): RuleParams {
  return (
    normalizeBuiltinRuleParams(rule.id, rule.params) ??
    (isPlainObject(rule.params) ? { ...rule.params } : {})
  );
}

function paramsDifferFromDefaults(ruleId: string, params: RuleParams): boolean {
  const schema = builtinRuleParamSchema(ruleId);
  if (!schema) return Object.keys(params).length > 0;
  const defaults = defaultBuiltinRuleParams(ruleId) ?? {};
  return schema.fields.some((field) => {
    if (field.kind === 'tags') {
      const left = normalizeTagValues(params[field.key]).slice().sort();
      const right = normalizeTagValues(defaults[field.key]).slice().sort();
      return (
        left.length !== right.length ||
        left.some((value, index) => value !== right[index])
      );
    }
    return (
      normalizeNumberValue(params[field.key], field) !== defaults[field.key]
    );
  });
}

export type BuiltinRuleParamErrors = Record<string, string>;

/**
 * 规则是否有至少一个产品可在已验证同步点拦截。`false` 表示服务端明确声明
 * 所有产品均不可 block；`undefined` 表示旧 Backend 未上报，不能据此禁用。
 */
export function productSupportCanBlock(
  rule: Pick<BuiltinRule, 'product_support'>,
): boolean | undefined {
  if (rule.product_support === undefined) return undefined;
  return rule.product_support.some((item) => item.status === 'block');
}

/**
 * 校验单条规则参数：字段类型/范围 + block 前置条件。错误以字段名为键，
 * block 前置条件使用 `block` 键，便于页面统一展示。
 */
export function builtinRuleParamErrors(
  rule: Pick<
    BuiltinRule,
    'id' | 'enabled' | 'mode' | 'default_mode' | 'params' | 'product_support'
  >,
): BuiltinRuleParamErrors {
  const schema = builtinRuleParamSchema(rule.id);
  const source = isPlainObject(rule.params) ? rule.params : {};
  const errors: BuiltinRuleParamErrors = {};
  for (const field of schema?.fields ?? []) {
    const value = source[field.key];
    if (field.kind === 'tags') {
      if (!Array.isArray(value)) {
        errors[field.key] = '格式无效：应为标签列表';
        continue;
      }
      const hasEmpty = value.some(
        (item) => typeof item !== 'string' || item.trim() === '',
      );
      if (hasEmpty) errors[field.key] = '不能包含空标签';
      continue;
    }
    if (typeof value !== 'number' || !Number.isFinite(value)) {
      errors[field.key] = '请输入数字';
      continue;
    }
    if (value < field.min || value > field.max) {
      errors[field.key] = `取值范围 ${field.min}–${field.max}`;
      continue;
    }
    if (field.integer && !Number.isInteger(value)) {
      errors[field.key] = '请输入整数';
    }
  }
  const effectiveMode =
    rule.mode === 'observe' || rule.mode === 'block'
      ? rule.mode
      : rule.default_mode;
  if (rule.enabled && effectiveMode === 'block') {
    if (schema?.blockUnsupported) {
      errors.block = `${schema.blockUnsupported.reason}，不能设置为拦截`;
    } else if (productSupportCanBlock(rule) === false) {
      errors.block = '没有产品在已验证同步点支持拦截，不能设置为拦截';
    } else if (
      schema?.allowlistKeys &&
      schema.allowlistKeys.every(
        (key) => normalizeTagValues(source[key]).length === 0,
      )
    ) {
      errors.block = `设置为拦截前，至少填写一项 ${schema.allowlistKeys.join(' / ')}`;
    }
  }
  return errors;
}

/** 空 allowlist 时 MCP/model 只能观察；block 选项需禁用。 */
export function builtinRuleAllowlistEmpty(
  rule: Pick<BuiltinRule, 'id' | 'params'>,
): boolean {
  const allowlistKeys = builtinRuleParamSchema(rule.id)?.allowlistKeys;
  if (!allowlistKeys) return false;
  const params = builtinRuleParams(rule);
  return allowlistKeys.every(
    (key) => normalizeTagValues(params[key]).length === 0,
  );
}

/** 规则是否有已验证的同步控制点；false 时 Backend 会拒绝 block。 */
export function builtinRuleBlockUnverified(
  rule: Pick<BuiltinRule, 'id'>,
): boolean {
  return builtinRuleParamSchema(rule.id)?.blockUnsupported !== undefined;
}

/** block 不可用原因；null 表示可以拦截（仍需发布权限）。 */
export function builtinRuleBlockDisabledReason(
  rule: Pick<BuiltinRule, 'id' | 'params' | 'product_support'>,
): string | null {
  const schema = builtinRuleParamSchema(rule.id);
  if (schema?.blockUnsupported) return schema.blockUnsupported.reason;
  // 服务端逐产品能力明确无 block：不得把观察/未验证产品显示为可拦截。
  if (productSupportCanBlock(rule) === false) {
    return '没有产品在已验证同步点支持拦截';
  }
  if (schema?.allowlistKeys && builtinRuleAllowlistEmpty(rule)) {
    return '未配置 allowlist，只能观察';
  }
  return null;
}

export type BuiltinRuleCapability = 'block' | 'observe' | 'unknown';

/**
 * 规则能力分类，用于页面统计：
 * - block：至少一个产品可拦截，且参数前置条件允许 block；
 * - observe：不可拦截，但至少一个产品可观察；
 * - unknown：所有产品均未验证或不支持。
 * 旧 Backend 未上报 product_support 时退回规则自身的前置条件判断。
 */
export function builtinRuleCapability(
  rule: Pick<BuiltinRule, 'id' | 'params' | 'product_support'>,
): BuiltinRuleCapability {
  const support = rule.product_support;
  if (support === undefined) {
    return builtinRuleBlockDisabledReason(rule) === null ? 'block' : 'observe';
  }
  const canObserve = support.some(
    (item) => item.status === 'observe' || item.status === 'block',
  );
  if (!canObserve) return 'unknown';
  return builtinRuleBlockDisabledReason(rule) === null ? 'block' : 'observe';
}

export type BuiltinRuleValidationIssue = {
  ruleId: string;
  field: string;
  message: string;
};

/** 汇总所有已实现、可配置规则的参数错误；未实现/只读项不参与保存。 */
export function builtinRuleValidationIssues(
  rules: BuiltinRule[],
): BuiltinRuleValidationIssue[] {
  const issues: BuiltinRuleValidationIssue[] = [];
  for (const rule of rules) {
    if (!rule.implemented || !rule.configurable) continue;
    for (const [field, message] of Object.entries(
      builtinRuleParamErrors(rule),
    )) {
      issues.push({ ruleId: rule.id, field, message });
    }
  }
  return issues;
}

/**
 * 运行时防护策略（GET /api/v1/runtime-protection）。与敏感信息防护各自拥有
 * 独立的 policy、revision、status 和 mode；这里只有内置规则目录与作用范围，
 * 不包含 detectors/rules。
 */
export type RuntimeProtectionConfig = {
  policy_id: string;
  policy_name: string;
  mode: ProtectionMode;
  status: string;
  current_revision: number;
  scope?: { products?: string[] };
  /** 旧 Backend 不返回该字段；undefined 表示无法读取内置规则目录。 */
  builtin_rules?: BuiltinRule[];
  /** 顶层异步研判摘要；旧 Backend 不返回时为 undefined，页面显示“未上报”。 */
  judgment?: RuntimeJudgmentSummary;
};

export type RuntimeProtectionSaveResult = {
  policy_id: string;
  revision: number;
  hash: string;
  yaml: string;
};

export type RuntimeProtectionPublishResult = {
  status: string;
};

/** 只接受契约允许的三种取值，未知值一律按“继承全局”处理。 */
export function normalizeRuleMode(value: unknown): RuleMode {
  return value === 'observe' || value === 'block' ? value : '';
}

function normalizeBuiltinRule(raw: unknown): BuiltinRule | null {
  if (!raw || typeof raw !== 'object') return null;
  const item = raw as Record<string, unknown>;
  if (typeof item.id !== 'string' || item.id === '') return null;
  const implemented = item.implemented === true;
  const source = typeof item.source === 'string' ? item.source : '';
  const defaultMode: ProtectionMode =
    item.default_mode === 'block' ? 'block' : 'observe';
  const sentMode = normalizeRuleMode(item.mode);
  // source=default 表示没有策略覆盖；source=policy 且模式与默认等价时，
  // 后端保存时会丢弃该覆盖，这里同样折算为“跟随默认”。
  const mode =
    source === 'default' || sentMode === '' || sentMode === defaultMode
      ? ''
      : sentMode;
  const rawParams = isPlainObject(item.params) ? item.params : undefined;
  // 已知参数的规则始终补齐默认值；未知规则原样保留后端参数，避免覆盖时丢失。
  const params =
    normalizeBuiltinRuleParams(item.id, rawParams) ??
    (rawParams ? { ...rawParams } : undefined);
  const productSupport = normalizeProductSupport(item.product_support);
  const detection = normalizeRuleDetection(item.detection);
  const guidance = normalizeRuleGuidance(item.guidance);
  const judgmentCoverage = normalizeJudgmentCoverage(item.judgment_coverage);
  return {
    id: item.id,
    category: typeof item.category === 'string' ? item.category : '',
    title: typeof item.title === 'string' ? item.title : item.id,
    description: typeof item.description === 'string' ? item.description : '',
    control_points: Array.isArray(item.control_points)
      ? item.control_points.filter(
          (point): point is string => typeof point === 'string',
        )
      : [],
    default_mode: defaultMode,
    severity: typeof item.severity === 'string' ? item.severity : '',
    implemented,
    configurable:
      item.configurable === undefined
        ? implemented
        : item.configurable === true,
    enabled: item.enabled === undefined ? true : item.enabled === true,
    mode,
    source,
    params,
    ...(productSupport ? { product_support: productSupport } : {}),
    ...(detection ? { detection } : {}),
    ...(guidance ? { guidance } : {}),
    ...(judgmentCoverage ? { judgment_coverage: judgmentCoverage } : {}),
  };
}

/** 非数组（旧 Backend）返回 undefined，保留“目录不可用”与“目录为空”的区别。 */
export function normalizeBuiltinRules(raw: unknown): BuiltinRule[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  return raw
    .map(normalizeBuiltinRule)
    .filter((rule): rule is BuiltinRule => rule !== null);
}

/** 内置规则的有效模式：显式覆盖优先，否则取规则默认；不继承策略全局模式。 */
export function effectiveBuiltinRuleMode(
  rule: Pick<BuiltinRule, 'mode' | 'default_mode'>,
): ProtectionMode {
  return rule.mode === 'observe' || rule.mode === 'block'
    ? rule.mode
    : rule.default_mode;
}

/**
 * 生成 PUT 的 builtin_rules[] 覆盖列表。`builtin_rules` 是全量覆盖：
 * 未列出的规则回到默认值，因此只提交与默认不同的已实现规则；
 * 未实现/不可配置规则永不提交开启或 block。参数与默认值不同时随覆盖项
 * 一起提交（即使启用状态和模式都跟随默认）。
 */
export function builtinRuleOverrides(
  rules: BuiltinRule[],
): BuiltinRuleOverride[] {
  const overrides: BuiltinRuleOverride[] = [];
  for (const rule of rules) {
    if (!rule.implemented || !rule.configurable) continue;
    const mode = normalizeRuleMode(rule.mode);
    const modeDiffers = mode !== '' && mode !== rule.default_mode;
    const rawParams = isPlainObject(rule.params) ? rule.params : {};
    const paramsDiffers = paramsDifferFromDefaults(rule.id, rawParams);
    if (!rule.enabled || modeDiffers || paramsDiffers) {
      const override: BuiltinRuleOverride = {
        id: rule.id,
        enabled: rule.enabled,
        mode,
      };
      if (paramsDiffers) {
        override.params = normalizeBuiltinRuleParams(rule.id, rawParams) ?? {
          ...rawParams,
        };
      }
      overrides.push(override);
    }
  }
  return overrides;
}

/** 有效模式：规则显式设置优先，否则继承策略全局模式。 */
export function effectiveRuleMode(
  rule: Pick<RuntimeRule, 'mode'>,
  policyMode: ProtectionMode,
): ProtectionMode {
  return rule.mode === 'observe' || rule.mode === 'block'
    ? rule.mode
    : policyMode;
}

function normalizeScope(raw: unknown): { products: string[] } | undefined {
  if (!isPlainObject(raw)) return undefined;
  return { products: normalizeTagValues(raw.products) };
}

/**
 * 归一化 GET /api/v1/runtime-protection。只保留运行时防护自己的字段：
 * 即使过渡期 Backend 仍返回 detectors/rules，也不进入运行时模块。
 */
export function normalizeRuntimeProtectionConfig(
  raw: unknown,
): RuntimeProtectionConfig {
  const data = isPlainObject(raw) ? raw : {};
  const config: RuntimeProtectionConfig = {
    policy_id: typeof data.policy_id === 'string' ? data.policy_id : '',
    policy_name: typeof data.policy_name === 'string' ? data.policy_name : '',
    mode: data.mode === 'block' ? 'block' : 'observe',
    status: typeof data.status === 'string' ? data.status : '',
    current_revision:
      typeof data.current_revision === 'number' &&
      Number.isFinite(data.current_revision)
        ? data.current_revision
        : 0,
  };
  const scope = normalizeScope(data.scope);
  if (scope) config.scope = scope;
  const builtinRules = normalizeBuiltinRules(data.builtin_rules);
  if (builtinRules) {
    config.builtin_rules = builtinRules;
  }
  const judgment = normalizeRuntimeJudgment(data.judgment);
  if (judgment) {
    config.judgment = judgment;
  }
  return config;
}

/**
 * GET /api/v1/runtime-protection。运行时防护只读取内置规则目录，
 * 不再从 /sensitive-protection 借用 detectors/rules。
 */
export async function getRuntimeProtection(): Promise<RuntimeProtectionConfig> {
  const data = await request<unknown>('/api/v1/runtime-protection', {
    method: 'GET',
  });
  return normalizeRuntimeProtectionConfig(data);
}

/**
 * PUT /api/v1/runtime-protection：保存运行时防护草稿版本。
 * 只提交 mode、scope 和 builtin_rules；检测器与 DLP 规则属于敏感信息防护，
 * 两个模块不会互相清空。builtin_rules 为全量覆盖（空数组表示全部回默认）。
 */
export async function saveRuntimeProtection(config: {
  mode: ProtectionMode;
  scope?: { products?: string[] };
  builtinRules: BuiltinRuleOverride[];
}): Promise<RuntimeProtectionSaveResult> {
  const body: {
    mode: ProtectionMode;
    scope?: { products?: string[] };
    builtin_rules: BuiltinRuleOverride[];
  } = {
    mode: config.mode,
    builtin_rules: config.builtinRules,
  };
  if (config.scope) body.scope = config.scope;
  return request<RuntimeProtectionSaveResult>('/api/v1/runtime-protection', {
    method: 'PUT',
    data: body,
    headers: await mutationHeaders(),
  });
}

/** POST /api/v1/runtime-protection/publish：只发布运行时防护策略。 */
export async function publishRuntimeProtection(
  mode: ProtectionMode,
): Promise<RuntimeProtectionPublishResult> {
  return request<RuntimeProtectionPublishResult>(
    '/api/v1/runtime-protection/publish',
    {
      method: 'POST',
      data: { mode },
      headers: await mutationHeaders(),
    },
  );
}
