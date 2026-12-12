import { request } from '@umijs/max';
import { mutationHeaders } from './mutations';

export type JudgmentFailureMode = 'observe' | 'closed';
export type RuntimeDataPolicy = 'metadata_only' | 'redacted_excerpt';

export type SessionMemorySummarySettings = {
  /** 语义摘要由 Worker 异步生成；需要先启用会话记忆。 */
  enabled: boolean;
  /** 留空使用系统默认模型或部署配置。 */
  profile_id: string;
  segment_events: number;
  segment_bytes: number;
  max_calls_per_session: number;
  max_input_tokens: number;
  /** 会话停止上报后多久触发最终摘要扫描。 */
  idle_timeout_seconds: number;
};

export type SessionMemorySettings = {
  /** 会话记忆快照：关闭后不采集、不读取，也不提供 /memory API。 */
  enabled: boolean;
  recent_window_events: number;
  relevance_limit: number;
  max_input_tokens: number;
  summary: SessionMemorySummarySettings;
};

export type ContentSourceMode = 'off' | 'keys_only' | 'digest' | 'bounded' | 'claims_only';

export type ContentSources = {
  user_prompt: ContentSourceMode;
  tool_input: ContentSourceMode;
  tool_result: ContentSourceMode;
  memory_excerpt: ContentSourceMode;
  memory_summary: ContentSourceMode;
  rule_observation: ContentSourceMode;
};

export type DetectionPlan = {
  mode: 'shadow' | 'primary';
  fast_enabled: boolean;
  deep_enabled: boolean;
  risk_gating: boolean;
  max_findings: number;
  fast_max_facts: number;
  deep_max_facts: number;
  min_confidence: number;
  semantic_taint: boolean;
  counterfactual: boolean;
  counterfactual_max_flows: number;
  embedding_profile: string;
  metadata_critic: boolean;
  behavior_baseline: boolean;
  /** 模型未发现风险时的置信度阈值；不代表安全。 */
  benign_confidence: number;
  max_model_calls_per_turn: number;
  max_tokens_per_session: number;
  sampling_percent: number;
};

export type ProtectionRoute = {
  async_enabled: boolean;
  shadow_enabled: boolean;
  /** 服务端派生的实际模式：关闭 / 影子 / 正式发布。 */
  mode: 'disabled' | 'shadow' | 'active';
  /** 服务端派生的同步拦截状态：关闭 / 观察 / 拦截。 */
  blocking_state: 'off' | 'observe' | 'block';
  /** 拦截为关闭或观察时的稳定原因码，由前端映射为文案。 */
  blocking_reasons: string[];
  settings_version: number;
  /** 组织是否已授权模型外发。默认未授权。 */
  model_authorized: boolean;
  reasons: string[];
};

export type ProtectionSettingsInput = {
  async_enabled: boolean;
  shadow_enabled: boolean;
  /**
   * 可选：true 启用同步拦截（enabled、关闭影子、primary、语义检测），
   * false 停用同步研判；省略时保留全部旧字段不变。
   */
  blocking_enabled?: boolean;
  settings_version?: number;
};

export type RuntimeJudgmentSettings = {
  /** 同步兜底研判：检测未给出决策时才调用模型。 */
  enabled: boolean;
  /** 异步检测：关闭后停止新检测与复核，并阻止在途任务发布。 */
  async_enabled: boolean;
  /** 影子模式：异步检测开启时可设置；开启时不发正式告警。 */
  shadow_enabled: boolean;
  /** 简化配置版本号，用于并发写入校验。 */
  settings_version?: number;
  /** 服务端派生的实际生效状态，只读。 */
  route?: ProtectionRoute;
  /**
   * GET/PUT 响应额外返回服务端计算的实际正文来源；data_policy 是上界，
   * content_sources 只能收窄。该字段只读，保存前必须剔除。
   */
  effective_content_sources?: ContentSources;
  events: string[];
  timeout_ms: number;
  min_confidence: number;
  failure_mode: JudgmentFailureMode;
  risk_block_threshold: number;
  canary_percent: number;
  shadow: boolean;
  /** 留空使用系统默认模型 Profile。 */
  profile_id: string;
  /** 同步判定专用 Profile；留空沿用 profile_id。 */
  sync_profile_id: string;
  /** metadata_only 不发送正文；redacted_excerpt 才发送脱敏摘录。 */
  data_policy: RuntimeDataPolicy;
  context_profile: 'minimal' | 'balanced' | 'extended';
  content_sources: ContentSources;
  max_events: number;
  max_input_tokens: number;
  session_memory: SessionMemorySettings;
  /** AI 语义全链路检测：家族级 findings、覆盖率门禁与 fast/deep。 */
  semantic_detection_enabled: boolean;
  detection_plan: DetectionPlan;
  /**
   * 按 agent_product 覆盖检测计划；key 为产品代码（如 claude-code、codex）。
   * 每个值都是完整计划快照，不与基础 detection_plan 做零值合并。
   */
  detection_product_plans: Record<string, DetectionPlan>;
  updated_at?: string;
};

/** 常用 Agent 产品候选；产品代码仍允许自定义输入。 */
export const AGENT_PRODUCT_OPTIONS = [
  { label: 'Claude Code', value: 'claude-code' },
  { label: 'Codex', value: 'codex' },
  { label: 'Cursor', value: 'cursor' },
  { label: 'OpenClaw', value: 'openclaw' },
  { label: 'Hermes', value: 'hermes' },
  { label: 'Kilocode', value: 'kilocode' },
  { label: 'Qoder', value: 'qoder' },
  { label: 'WorkBuddy', value: 'workbuddy' },
  { label: 'DeepSeek Harness', value: 'deepseek-harness' },
  { label: 'Antigravity', value: 'antigravity' },
] as const;

/** 用于列表展示的产品名称；未登记的产品直接显示原始代码。 */
export function agentProductLabel(product: string): string {
  const match = AGENT_PRODUCT_OPTIONS.find((option) => option.value === product);
  return match ? match.label : product;
}

/**
 * 控制点不交给用户逐项选择：所有已支持的 Hook 事件默认纳入。
 * 后端会过滤未知事件，Agent 再按产品能力与同步点决定是否实际调用。
 */
export const ALL_JUDGMENT_EVENTS = [
  'UserPromptSubmit',
  'PreToolUse',
  'PermissionRequest',
  'ConfigChange',
  'PostToolBatch',
  'preToolUse',
  'beforeSubmitPrompt',
  'beforeShellExecution',
  'beforeMCPExecution',
  'beforeReadFile',
  'beforeTabFileRead',
  'subagentStart',
  'tool.execute.before',
  'pre_tool_call',
  'TaskStart',
  'before_tool_call',
  'before_agent_run',
] as const;

export const defaultJudgmentSettings: RuntimeJudgmentSettings = {
  enabled: false,
  async_enabled: true,
  shadow_enabled: true,
  settings_version: 1,
  events: [...ALL_JUDGMENT_EVENTS],
  timeout_ms: 3000,
  min_confidence: 0.8,
  failure_mode: 'observe',
  risk_block_threshold: 0,
  canary_percent: 100,
  shadow: false,
  profile_id: '',
  sync_profile_id: '',
  data_policy: 'redacted_excerpt',
  context_profile: 'balanced',
  content_sources: {
    user_prompt: 'bounded',
    tool_input: 'bounded',
    tool_result: 'bounded',
    memory_excerpt: 'bounded',
    memory_summary: 'claims_only',
    rule_observation: 'bounded',
  },
  max_events: 40,
  max_input_tokens: 0,
  semantic_detection_enabled: false,
  detection_plan: {
    mode: 'shadow',
    fast_enabled: true,
    deep_enabled: true,
    risk_gating: true,
    max_findings: 8,
    fast_max_facts: 24,
    deep_max_facts: 80,
    min_confidence: 0.55,
    semantic_taint: true,
    counterfactual: true,
    counterfactual_max_flows: 2,
    embedding_profile: '',
    metadata_critic: false,
    behavior_baseline: true,
    benign_confidence: 0.7,
    max_model_calls_per_turn: 3,
    max_tokens_per_session: 0,
    sampling_percent: 100,
  },
  detection_product_plans: {},
  session_memory: {
    enabled: false,
    recent_window_events: 20,
    relevance_limit: 20,
    max_input_tokens: 12000,
    summary: {
      enabled: false,
      profile_id: '',
      segment_events: 50,
      segment_bytes: 65536,
      max_calls_per_session: 40,
      max_input_tokens: 12000,
      idle_timeout_seconds: 1800,
    },
  },
};

/**
 * 以当前基础 detection_plan 为底，合并编辑值形成完整产品计划快照。
 * 产品覆盖是快照而非增量，因此未被编辑的字段沿用基础计划。
 */
export function buildDetectionPlanSnapshot(
  base: DetectionPlan | undefined,
  values: Partial<DetectionPlan>,
): DetectionPlan {
  return {
    ...(base ?? defaultJudgmentSettings.detection_plan),
    ...values,
  };
}

/**
 * 旧服务端没有 detection_product_plans 时补空对象；每个覆盖补齐默认字段，
 * 避免表单出现 undefined。键统一 trim + 小写，与后端解析规则一致。
 */
function normalizeDetectionProductPlans(
  value: unknown,
): Record<string, DetectionPlan> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  const out: Record<string, DetectionPlan> = {};
  for (const [rawKey, rawPlan] of Object.entries(
    value as Record<string, Partial<DetectionPlan> | null | undefined>,
  )) {
    const key = rawKey.trim().toLowerCase();
    if (!key || !rawPlan || typeof rawPlan !== 'object') continue;
    out[key] = {
      ...defaultJudgmentSettings.detection_plan,
      ...rawPlan,
    };
  }
  return out;
}

/**
 * 兼容旧服务端：新增字段缺失时使用默认值，但不会把未知值猜成启用。
 * 会话记忆与摘要必须整体合并，避免只返回部分嵌套对象时 Form 出现 undefined。
 */
export function normalizeJudgmentSettings(
  value: Partial<RuntimeJudgmentSettings> | null | undefined,
): RuntimeJudgmentSettings {
  const memory = value?.session_memory;
  const summary = memory?.summary;
  return {
    ...defaultJudgmentSettings,
    ...value,    events: value?.events?.length
      ? [...value.events]
      : [...defaultJudgmentSettings.events],
    context_profile: value?.context_profile ?? defaultJudgmentSettings.context_profile,
    content_sources: {
      ...defaultJudgmentSettings.content_sources,
      ...value?.content_sources,
    },
    detection_plan: {
      ...defaultJudgmentSettings.detection_plan,
      ...value?.detection_plan,
    },
    detection_product_plans: normalizeDetectionProductPlans(
      value?.detection_product_plans,
    ),
    session_memory: {
      ...defaultJudgmentSettings.session_memory,
      ...memory,
      summary: {
        ...defaultJudgmentSettings.session_memory.summary,
        ...summary,
      },
    },
  };
}

export function getJudgmentSettings() {
  return request<RuntimeJudgmentSettings>('/api/v1/runtime/judgment-settings', {
    method: 'GET',
  }).then(normalizeJudgmentSettings);
}

/** 运行时检测页只读取和写入两个开关；其余参数由系统或运维层管理。 */
export function getProtectionSettings() {
  return request<RuntimeJudgmentSettings>('/api/v1/runtime/protection-settings', {
    method: 'GET',
  }).then(normalizeJudgmentSettings);
}

export async function saveProtectionSettings(
  input: ProtectionSettingsInput,
): Promise<RuntimeJudgmentSettings> {
  const saved = await request<RuntimeJudgmentSettings>(
    '/api/v1/runtime/protection-settings',
    {
      method: 'PUT',
      headers: await mutationHeaders(),
      data: {
        async_enabled: input.async_enabled,
        shadow_enabled: input.shadow_enabled,
        blocking_enabled: input.blocking_enabled,
        settings_version: input.settings_version,
      },
    },
  );
  return normalizeJudgmentSettings(saved);
}

export async function saveJudgmentSettings(
  value: RuntimeJudgmentSettings,
): Promise<RuntimeJudgmentSettings> {
  // effective_content_sources 是服务端计算的只读字段；后端拒绝未知字段，
  // 必须显式剔除后再 PUT。
  const { effective_content_sources: _effective, ...payload } =
    normalizeJudgmentSettings(value);
  const saved = await request<RuntimeJudgmentSettings>(
    '/api/v1/runtime/judgment-settings',
    {
      method: 'PUT',
      headers: await mutationHeaders(),
      data: payload,
    },
  );
  return normalizeJudgmentSettings(saved);
}
