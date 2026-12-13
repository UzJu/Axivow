import { getIntl } from '@umijs/max';
import type {
  DiscoveryScope,
  EndpointAsset,
  EndpointInventory,
  InventoryProduct,
  ProbeEvent,
} from '@/pages/endpoints/service';
import type { Endpoint } from '@/services/ant-design-pro/api';
import type { AssetRiskSummary } from '@/services/axivow/asset-risk';

/** Stable group id for components that carry no explicit agent_product. */
export const UNATTRIBUTED_ID = 'unattributed';
export const UNATTRIBUTED_LABEL = '未归属资产';

// 「异常」端点状态：升级失败需要人工处理；rollback 是 Agent 正在回退的
// 瞬时过程状态，不计入异常（与 upgrading 一致，等 Agent 回报终态）。
const problemEndpointStates = new Set([
  'offline',
  'degraded',
  'uninstall_failed',
  'uninstall_partial',
  'upgrade_failed',
]);

/** Endpoint statuses that summaries count as 「异常」. */
export function isProblemEndpointStatus(status?: string): boolean {
  return status != null && problemEndpointStates.has(status);
}

export const productNames: Record<string, string> = {
  'claude-code': 'Claude Code',
  codex: 'Codex',
  qoder: 'Qoder CLI',
  'qoder-cn': 'Qoder CLI（国内版）',
  antigravity: 'Antigravity',
  cursor: 'Cursor',
  'gemini-cli': 'Gemini CLI',
  openclaw: 'OpenClaw',
  'deepseek-harness': 'DeepSeek Harness',
  hermes: 'Hermes',
  qwen: 'Qwen Code',
  cline: 'Cline',
  kilocode: 'Kilo Code',
  kimi: 'Kimi',
  kiro: 'Kiro',
  junie: 'Junie',
  goose: 'Goose',
  windsurf: 'Windsurf',
  trae: 'Trae',
  roocode: 'Roo Code',
  opencode: 'OpenCode',
  pi: 'Pi',
  workbuddy: 'WorkBuddy',
  mimo: 'MiMo',
  grok: 'Grok CLI',
  mistral: 'Mistral',
  moonshot: 'Moonshot',
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  gemini: 'Gemini',
};
const kindNameMessages: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  agent: { id: 'component.aiInventory.kind.agent', defaultMessage: 'AI Agent' },
  skill: { id: 'component.aiInventory.kind.skill', defaultMessage: 'Skill' },
  mcp_server: { id: 'component.aiInventory.kind.mcpServer', defaultMessage: 'MCP' },
  mcp_tool: {
    id: 'component.aiInventory.kind.mcpTool',
    defaultMessage: 'MCP 工具',
  },
  plugin: { id: 'component.aiInventory.kind.plugin', defaultMessage: '插件' },
  prompt: { id: 'component.aiInventory.kind.prompt', defaultMessage: '指令' },
  hook: { id: 'component.aiInventory.kind.hook', defaultMessage: 'Hook' },
  workspace: {
    id: 'component.aiInventory.kind.workspace',
    defaultMessage: '工作区',
  },
  model_endpoint: {
    id: 'component.aiInventory.kind.modelEndpoint',
    defaultMessage: '模型端点',
  },
  unknown: {
    id: 'component.aiInventory.kind.unknown',
    defaultMessage: '未知类型',
  },
};

export function kindLabel(type: string): string {
  const message = kindNameMessages[type];
  return message ? getIntl().formatMessage(message) : type;
}

export const productName = (id: string) => productNames[id] ?? id;

/** Muted, instrument-panel colors for component composition. */
export const typeColors: Record<string, string> = {
  skill: '#C4633E',
  mcp_server: '#2F6F6A',
  plugin: '#6B5BD2',
  model_endpoint: '#3155D9',
  prompt: '#8A6D3B',
  hook: '#A3446B',
  workspace: '#5C6672',
};

const compositionOrder = [
  'skill',
  'mcp_server',
  'plugin',
  'model_endpoint',
  'prompt',
  'hook',
  'workspace',
];

export type CompositionSegment = {
  type: string;
  label: string;
  count: number;
  color: string;
};

/**
 * Component mix for one product or endpoint. Installations are not components,
 * so `agent` is excluded; unknown types are appended in a neutral color.
 */
export function composition(assets: EndpointAsset[]): CompositionSegment[] {
  const byType = new Map<string, number>();
  for (const asset of uniqueAssets(assets)) {
    if (asset.asset_type === 'agent') continue;
    byType.set(asset.asset_type, (byType.get(asset.asset_type) ?? 0) + 1);
  }
  return compositionFromCounts(byType);
}

/**
 * Same ordering, labels and colors as `composition`, for counts computed by
 * the backend (the organization stats endpoint).
 */
export function compositionFromCounts(
  counts: Map<string, number> | Record<string, number>,
): CompositionSegment[] {
  const byType =
    counts instanceof Map
      ? new Map(counts)
      : new Map(Object.entries(counts));
  byType.delete('agent');
  const ordered = [
    ...compositionOrder.filter((type) => byType.has(type)),
    ...[...byType.keys()].filter((type) => !compositionOrder.includes(type)),
  ];
  return ordered
    .map((type) => ({
      type,
      label: kindLabel(type),
      count: byType.get(type) ?? 0,
      color: typeColors[type] ?? '#9AA3AD',
    }))
    .sort((a, b) => b.count - a.count);
}

const permissionMessages: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  observed: {
    id: 'component.aiInventory.permission.observed',
    defaultMessage: '已观测',
  },
  permission_denied: {
    id: 'component.aiInventory.permission.permissionDenied',
    defaultMessage: '无权限',
  },
  not_found: {
    id: 'component.aiInventory.permission.notFound',
    defaultMessage: '未发现',
  },
  unsupported: {
    id: 'component.aiInventory.permission.unsupported',
    defaultMessage: '不支持',
  },
  removed: {
    id: 'component.aiInventory.permission.removed',
    defaultMessage: '已移除',
  },
};

export const kindNames: Record<string, string> = {
  agent: 'AI Agent',
  skill: 'Skill',
  mcp_server: 'MCP',
  mcp_tool: 'MCP 工具',
  plugin: '插件',
  prompt: '指令',
  hook: 'Hook',
  workspace: '工作区',
  model_endpoint: '模型端点',
  unknown: '未归类',
};

export function permissionLabel(state?: string): string {
  if (!state)
    return getIntl().formatMessage(permissionMessages.observed);
  const message = permissionMessages[state];
  return message ? getIntl().formatMessage(message) : state;
}

const scopeReasonNames: Record<string, string> = {
  invalid_asset_text: '部分资产文本含非法字符',
  uninitialized: '未初始化',
  profile_uninitialized: '配置档案未初始化',
  not_found: '目标路径不存在',
  permission_denied: '无权限读取',
  unreadable: '无法读取',
  invalid_directory: '目录无效',
  entry_limit: '目录条目超出上限',
  invalid_json: 'JSON 配置解析失败',
  cancelled: '扫描已取消',
  profiles_unreadable: '配置档案目录不可读',
};

export function scopeReasonLabel(reason?: string): string {
  const trimmed = reason?.trim() ?? '';
  if (!trimmed) return '';
  return scopeReasonNames[trimmed] ?? trimmed;
}

const scopeMessages: Record<string, { id: string; defaultMessage: string }> = {
  install: { id: 'component.aiInventory.scope.install', defaultMessage: 'CLI 安装' },
  'user-settings': {
    id: 'component.aiInventory.scope.userSettings',
    defaultMessage: '用户设置',
  },
  'user-mcp': {
    id: 'component.aiInventory.scope.userMcp',
    defaultMessage: '用户 MCP',
  },
  'user-skills': {
    id: 'component.aiInventory.scope.userSkills',
    defaultMessage: '用户 Skills',
  },
  'user-plugins': {
    id: 'component.aiInventory.scope.userPlugins',
    defaultMessage: '用户插件',
  },
  'user-prompts': {
    id: 'component.aiInventory.scope.userPrompts',
    defaultMessage: '用户指令',
  },
  'user-hooks': {
    id: 'component.aiInventory.scope.userHooks',
    defaultMessage: '用户 Hook',
  },
  'user-models': {
    id: 'component.aiInventory.scope.userModels',
    defaultMessage: '用户模型',
  },
  'codex-install': {
    id: 'component.aiInventory.scope.codexInstall',
    defaultMessage: 'Codex 安装',
  },
  'codex-user-config': {
    id: 'component.aiInventory.scope.codexUserConfig',
    defaultMessage: 'Codex 配置',
  },
  'codex-user-skills': {
    id: 'component.aiInventory.scope.codexUserSkills',
    defaultMessage: 'Codex Skills',
  },
  'codex-shared-agents': {
    id: 'component.aiInventory.scope.codexSharedAgents',
    defaultMessage: '共享指令',
  },
  'codex-user-agents': {
    id: 'component.aiInventory.scope.codexUserAgents',
    defaultMessage: 'Codex 指令',
  },
  'qoder-install': {
    id: 'component.aiInventory.scope.qoderInstall',
    defaultMessage: 'Qoder CLI 安装',
  },
  'qoder-settings': {
    id: 'component.aiInventory.scope.qoderSettings',
    defaultMessage: 'Qoder CLI 配置',
  },
  'qoder-mcp': {
    id: 'component.aiInventory.scope.qoderMcp',
    defaultMessage: 'Qoder CLI MCP',
  },
  'qoder-plugin': {
    id: 'component.aiInventory.scope.qoderPlugin',
    defaultMessage: 'Qoder CLI 插件',
  },
  'qoder-skill': {
    id: 'component.aiInventory.scope.qoderSkill',
    defaultMessage: 'Qoder CLI Skills',
  },
  'qoder-cn-install': {
    id: 'component.aiInventory.scope.qoderCnInstall',
    defaultMessage: 'Qoder CLI（国内版）安装',
  },
  'qoder-cn-settings': {
    id: 'component.aiInventory.scope.qoderCnSettings',
    defaultMessage: 'Qoder CLI（国内版）配置',
  },
  'qoder-cn-mcp': {
    id: 'component.aiInventory.scope.qoderCnMcp',
    defaultMessage: 'Qoder CLI（国内版）MCP',
  },
  'qoder-cn-plugin': {
    id: 'component.aiInventory.scope.qoderCnPlugin',
    defaultMessage: 'Qoder CLI（国内版）插件',
  },
  'qoder-cn-skill': {
    id: 'component.aiInventory.scope.qoderCnSkill',
    defaultMessage: 'Qoder CLI（国内版）Skills',
  },
  'antigravity-install': {
    id: 'component.aiInventory.scope.antigravityInstall',
    defaultMessage: 'Antigravity 安装',
  },
  'antigravity-config': {
    id: 'component.aiInventory.scope.antigravityConfig',
    defaultMessage: 'Antigravity 配置',
  },
  'antigravity-surface': {
    id: 'component.aiInventory.scope.antigravitySurface',
    defaultMessage: 'Antigravity 运行表面',
  },
  'antigravity-project': {
    id: 'component.aiInventory.scope.antigravityProject',
    defaultMessage: 'Antigravity 项目',
  },
  'antigravity-mcp': {
    id: 'component.aiInventory.scope.antigravityMcp',
    defaultMessage: 'Antigravity MCP',
  },
  'antigravity-skills': {
    id: 'component.aiInventory.scope.antigravitySkills',
    defaultMessage: 'Antigravity Skills',
  },
  'antigravity-plugins': {
    id: 'component.aiInventory.scope.antigravityPlugins',
    defaultMessage: 'Antigravity 插件',
  },
  'antigravity-hooks': {
    id: 'component.aiInventory.scope.antigravityHooks',
    defaultMessage: 'Antigravity Hook',
  },
  'antigravity-models': {
    id: 'component.aiInventory.scope.antigravityModels',
    defaultMessage: 'Antigravity 模型',
  },
  'antigravity-prompts': {
    id: 'component.aiInventory.scope.antigravityPrompts',
    defaultMessage: 'Antigravity 指令',
  },
  'deepseek-harness-install': {
    id: 'component.aiInventory.scope.deepseekHarnessInstall',
    defaultMessage: 'DeepSeek Harness 安装',
  },
  'deepseek-harness-config': {
    id: 'component.aiInventory.scope.deepseekHarnessConfig',
    defaultMessage: 'DeepSeek Harness 配置',
  },
  'deepseek-harness-profiles': {
    id: 'component.aiInventory.scope.deepseekHarnessProfiles',
    defaultMessage: 'DeepSeek Harness 配置档案',
  },
  'deepseek-harness-profile': {
    id: 'component.aiInventory.scope.deepseekHarnessProfiles',
    defaultMessage: 'DeepSeek Harness 配置档案',
  },
  'deepseek-harness-home': {
    id: 'component.aiInventory.scope.deepseekHarnessHome',
    defaultMessage: 'DeepSeek Harness 主目录',
  },
  'deepseek-harness-invalid-asset': {
    id: 'component.aiInventory.scope.deepseekHarnessInvalidAsset',
    defaultMessage: 'DeepSeek Harness 异常资产',
  },
  'deepseek-harness-instructions': {
    id: 'component.aiInventory.scope.deepseekHarnessInstructions',
    defaultMessage: 'DeepSeek Harness 指令',
  },
  'deepseek-harness-runtime': {
    id: 'component.aiInventory.scope.deepseekHarnessRuntime',
    defaultMessage: 'DeepSeek Harness 运行时',
  },
  'deepseek-harness-mcp': {
    id: 'component.aiInventory.scope.deepseekHarnessMcp',
    defaultMessage: 'DeepSeek Harness MCP',
  },
  'deepseek-harness-skills': {
    id: 'component.aiInventory.scope.deepseekHarnessSkills',
    defaultMessage: 'DeepSeek Harness Skills',
  },
  'deepseek-harness-plugins': {
    id: 'component.aiInventory.scope.deepseekHarnessPlugins',
    defaultMessage: 'DeepSeek Harness 插件',
  },
  'deepseek-harness-hooks': {
    id: 'component.aiInventory.scope.deepseekHarnessHooks',
    defaultMessage: 'DeepSeek Harness Hook',
  },
  'deepseek-harness-models': {
    id: 'component.aiInventory.scope.deepseekHarnessModels',
    defaultMessage: 'DeepSeek Harness 模型',
  },
  'deepseek-harness-prompts': {
    id: 'component.aiInventory.scope.deepseekHarnessPrompts',
    defaultMessage: 'DeepSeek Harness 指令',
  },
};

function formatMessageEntry(entry: { id: string; defaultMessage: string }) {
  return getIntl().formatMessage(entry);
}

/** Human label for a source scope such as `user-skills:/Users/kye`. */
export function scopeLabel(scope?: string): string {
  if (!scope) return '—';
  const [prefix] = scope.split(':');
  const message = scopeMessages[prefix];
  if (message) return formatMessageEntry(message);
  if (prefix.startsWith('codex-project-'))
    return formatMessageEntry({
      id: 'component.aiInventory.scope.codexProject',
      defaultMessage: 'Codex 项目',
    });
  if (prefix.startsWith('codex-'))
    return formatMessageEntry({
      id: 'component.aiInventory.scope.codex',
      defaultMessage: 'Codex',
    });
  if (prefix.startsWith('qoder-cn-'))
    return formatMessageEntry({
      id: 'component.aiInventory.scope.qoderCn',
      defaultMessage: 'Qoder CLI（国内版）',
    });
  if (prefix.startsWith('qoder-'))
    return formatMessageEntry({
      id: 'component.aiInventory.scope.qoder',
      defaultMessage: 'Qoder CLI',
    });
  if (prefix.startsWith('antigravity-'))
    return formatMessageEntry({
      id: 'component.aiInventory.scope.antigravity',
      defaultMessage: 'Antigravity',
    });
  if (prefix.startsWith('deepseek-harness-'))
    return formatMessageEntry({
      id: 'component.aiInventory.scope.deepseekHarness',
      defaultMessage: 'DeepSeek Harness',
    });
  if (prefix === 'local-mcp')
    return formatMessageEntry({
      id: 'component.aiInventory.scope.localMcp',
      defaultMessage: '本地 MCP',
    });
  if (prefix.startsWith('project-'))
    return formatMessageEntry({
      id: 'component.aiInventory.scope.project',
      defaultMessage: '项目',
    });
  return prefix;
}

const providerNames: Record<string, string> = {
  anthropic: 'Anthropic',
  openai: 'OpenAI',
  deepseek: 'DeepSeek',
  google: 'Google',
  gemini: 'Google Gemini',
  generativelanguage: 'Google Gemini',
  moonshot: 'Moonshot',
  xai: 'xAI',
  mistral: 'Mistral',
  groq: 'Groq',
  openrouter: 'OpenRouter',
  ollama: 'Ollama',
  lmstudio: 'LM Studio',
  azure: 'Azure OpenAI',
  together: 'Together AI',
  fireworks: 'Fireworks',
  deepinfra: 'DeepInfra',
  cohere: 'Cohere',
  perplexity: 'Perplexity',
  minimax: 'MiniMax',
};

const providerMessages: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  aliyun: {
    id: 'component.aiInventory.provider.aliyun',
    defaultMessage: '阿里云',
  },
  aliyuncs: {
    id: 'component.aiInventory.provider.aliyun',
    defaultMessage: '阿里云',
  },
  dashscope: {
    id: 'component.aiInventory.provider.dashscope',
    defaultMessage: '阿里云百炼',
  },
  zhipu: {
    id: 'component.aiInventory.provider.zhipu',
    defaultMessage: '智谱',
  },
  bigmodel: {
    id: 'component.aiInventory.provider.zhipu',
    defaultMessage: '智谱',
  },
  baidu: {
    id: 'component.aiInventory.provider.baidu',
    defaultMessage: '百度',
  },
  qianfan: {
    id: 'component.aiInventory.provider.qianfan',
    defaultMessage: '百度千帆',
  },
  siliconflow: {
    id: 'component.aiInventory.provider.siliconflow',
    defaultMessage: '硅基流动',
  },
  volcengine: {
    id: 'component.aiInventory.provider.volcengine',
    defaultMessage: '火山引擎',
  },
  ark: {
    id: 'component.aiInventory.provider.ark',
    defaultMessage: '火山方舟',
  },
  hunyuan: {
    id: 'component.aiInventory.provider.hunyuan',
    defaultMessage: '腾讯混元',
  },
  tencent: {
    id: 'component.aiInventory.provider.tencent',
    defaultMessage: '腾讯',
  },
  localhost: {
    id: 'component.aiInventory.provider.localhost',
    defaultMessage: '本地服务',
  },
};

function metaString(meta: Record<string, unknown> | undefined, key: string) {
  const value = meta?.[key];
  return typeof value === 'string' ? value.trim() : '';
}

function hostOf(url: string): string {
  if (!url) return '';
  try {
    return new URL(url).hostname.toLowerCase();
  } catch {
    return '';
  }
}

/** `api.deepseek.com` → `deepseek`; `generativelanguage.googleapis.com` → `google`. */
function providerKeyFromHost(host: string): string {
  // A bare IP names a machine, not a provider. Treating `192.168.1.253` as
  // provider "192" invents an identity from an address.
  if (!host || host.startsWith('[') || /^\d{1,3}(\.\d{1,3}){3}$/.test(host)) {
    return '';
  }
  const parts = host
    .replace(/^www\./, '')
    .split('.')
    .filter(
      (part) => part && !['api', 'com', 'cn', 'org', 'net'].includes(part),
    );
  if (!parts.length) return '';
  if (parts[0] === 'generativelanguage') return 'google';
  if (parts[0] === 'dashscope') return 'dashscope';
  return parts[0];
}

function prettyProvider(value: string): string {
  const key = value.trim().toLowerCase();
  if (!key) return '';
  const message = providerMessages[key];
  if (message) return getIntl().formatMessage(message);
  return providerNames[key] ?? value.trim();
}

/** Resolve the provider behind a model endpoint without inventing one. */
export function endpointProvider(asset: EndpointAsset): string {
  const meta = asset.metadata ?? {};
  const name = metaString(meta, 'name');
  if (name) return prettyProvider(name);
  const provider = metaString(meta, 'provider');
  if (provider && provider !== 'custom') return prettyProvider(provider);
  // Codex declarations name their provider via `model_provider`; resolve it
  // before guessing from an address so the console shows the same provider
  // for a model declaration and its provider entry.
  const modelProvider = metaString(meta, 'model_provider');
  if (modelProvider && modelProvider !== 'custom')
    return prettyProvider(modelProvider);
  const host = hostOf(
    metaString(meta, 'endpoint') || metaString(meta, 'base_url'),
  );
  if (host) {
    // An address is the strongest provider hint; when it names no provider
    // (self-hosted IP, loopback) the environment variable family must not
    // stand in for one.
    const key = providerKeyFromHost(host);
    return key ? prettyProvider(key) : '';
  }
  const env = metaString(meta, 'env_var');
  if (env) {
    const hint = env
      .replace(/_(BASE_URL|API_KEY|ENDPOINT|URL|KEY|TOKEN|HOST)$/i, '')
      .toLowerCase();
    if (hint) return prettyProvider(hint);
  }
  return '';
}

/**
 * Model endpoints are stored under their technical key (env var, provider id
 * or `codex:model`). Show the provider/model a person recognizes instead.
 */
export function assetDisplayName(asset: EndpointAsset): string {
  if (asset.asset_type === 'model_endpoint') {
    const provider = endpointProvider(asset);
    const model = metaString(asset.metadata, 'model');
    if (model && provider) return `${provider} · ${model}`;
    if (model) return model;
    if (provider) return provider;
  }
  if (asset.name && asset.name !== asset.source_key) return asset.name;
  if (asset.asset_type === 'model_endpoint') {
    return endpointProvider(asset) || asset.name;
  }
  return asset.name || asset.source_key;
}

/** Secondary line for a model endpoint: where it points. */
export function assetSubtitle(asset: EndpointAsset): string {
  if (asset.asset_type !== 'model_endpoint') return '';
  return (
    metaString(asset.metadata, 'endpoint') ||
    metaString(asset.metadata, 'base_url') ||
    metaString(asset.metadata, 'env_var')
  );
}

const metadataMessages: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  adapter_version: {
    id: 'component.aiInventory.metadata.adapterVersion',
    defaultMessage: '适配器版本',
  },
  agent_product: {
    id: 'component.aiInventory.metadata.agentProduct',
    defaultMessage: 'AI 产品',
  },
  base_url: {
    id: 'component.aiInventory.metadata.baseUrl',
    defaultMessage: '基础地址',
  },
  command: {
    id: 'component.aiInventory.metadata.command',
    defaultMessage: '启动命令',
  },
  endpoint: {
    id: 'component.aiInventory.metadata.endpoint',
    defaultMessage: '端点地址',
  },
  env_key: {
    id: 'component.aiInventory.metadata.envKey',
    defaultMessage: '凭证变量',
  },
  env_var: {
    id: 'component.aiInventory.metadata.envVar',
    defaultMessage: '环境变量',
  },
  install_path: {
    id: 'component.aiInventory.metadata.installPath',
    defaultMessage: '安装路径',
  },
  kind: { id: 'component.aiInventory.metadata.kind', defaultMessage: '记录类型' },
  model: {
    id: 'component.aiInventory.metadata.model',
    defaultMessage: '模型',
  },
  model_provider: {
    id: 'component.aiInventory.metadata.provider',
    defaultMessage: '提供方',
  },
  name: { id: 'component.aiInventory.metadata.name', defaultMessage: '名称' },
  product_version: {
    id: 'component.aiInventory.metadata.productVersion',
    defaultMessage: '产品版本',
  },
  provider: {
    id: 'component.aiInventory.metadata.provider',
    defaultMessage: '提供方',
  },
  reason: {
    id: 'component.aiInventory.metadata.reason',
    defaultMessage: '说明',
  },
  source: {
    id: 'component.aiInventory.metadata.source',
    defaultMessage: '采集方式',
  },
  surface: {
    id: 'component.aiInventory.metadata.surface',
    defaultMessage: '运行表面',
  },
  version_error: {
    id: 'component.aiInventory.metadata.versionError',
    defaultMessage: '版本错误',
  },
  wire_api: {
    id: 'component.aiInventory.metadata.protocol',
    defaultMessage: '协议',
  },
};

export function metadataLabel(key: string): string {
  const message = metadataMessages[key];
  return message ? getIntl().formatMessage(message) : key;
}

export const countingNote =
  '按 asset_id 去重；同一组件在多台终端只计一次，因此产品行相加可能大于合计。';

/**
 * Resolve an asset's AI Agent product from explicit evidence only.
 *
 * Preferred source is the top-level agent_product field; until every backend
 * version exposes it, fall back to the scrubbed metadata envelope. The legacy
 * `claude:` source keys identify pre-envelope Claude Code installations.
 * Assets without explicit evidence stay unattributed: never infer ownership
 * from host-wide product detection.
 */
export function productOf(asset: EndpointAsset): string | undefined {
  const product = asset.agent_product;
  if (typeof product === 'string' && product.trim()) return product.trim();
  const metadataProduct = asset.metadata?.agent_product;
  if (typeof metadataProduct === 'string' && metadataProduct.trim())
    return metadataProduct.trim();
  if (asset.asset_type === 'agent' && asset.source_key.startsWith('claude:'))
    return 'claude-code';
  return undefined;
}

export function productLabel(product?: string): string {
  return product
    ? productName(product)
    : getIntl().formatMessage({
        id: 'component.aiInventory.unattributed',
        defaultMessage: '未归属资产',
      });
}

export function assetProductVersion(asset: EndpointAsset): string {
  const version = asset.product_version ?? asset.metadata?.product_version;
  return typeof version === 'string' ? version.trim() : '';
}

/** An installation surface needs an observed Agent asset that is not merely a
 * usage trace (e.g. Cline's ~/.cline activity evidence). */
export function isInstallationSurface(asset: EndpointAsset): boolean {
  if (asset.asset_type !== 'agent') return false;
  if (asset.permission_state && asset.permission_state !== 'observed') {
    return false;
  }
  return asset.metadata?.install_evidence !== false;
}

export function installationSurfaceOf(asset: EndpointAsset): string {
  const surface = asset.metadata?.surface;
  return typeof surface === 'string' && surface.trim() ? surface.trim() : '';
}

const surfaceMessages: Record<
  string,
  { id: string; defaultMessage: string }
> = {
  cli: { id: 'component.aiInventory.surface.cli', defaultMessage: 'CLI' },
  desktop: {
    id: 'component.aiInventory.surface.desktop',
    defaultMessage: '桌面',
  },
  'vs-code': {
    id: 'component.aiInventory.surface.vsCode',
    defaultMessage: 'VS Code',
  },
  jetbrains: {
    id: 'component.aiInventory.surface.jetbrains',
    defaultMessage: 'JetBrains',
  },
  gateway: {
    id: 'component.aiInventory.surface.gateway',
    defaultMessage: 'Gateway',
  },
  app: {
    id: 'component.aiInventory.surface.app',
    defaultMessage: '桌面应用',
  },
};

export function installationSurfaceLabel(surface: string): string {
  const message = surfaceMessages[surface];
  if (message) return getIntl().formatMessage(message);
  return (
    surface ||
    getIntl().formatMessage({
      id: 'component.aiInventory.surface.unknown',
      defaultMessage: '未知表面',
    })
  );
}

export function assetVersion(asset: EndpointAsset): string {
  if (asset.version) return asset.version;
  const productVersion = assetProductVersion(asset);
  if (productVersion) return productVersion;
  const version = asset.metadata?.version;
  return typeof version === 'string' ? version : '';
}

/**
 * Type-aware version label. Install assets expose a product version; skills a
 * content version; config-derived assets a configuration version. Returning
 * one blended value made the tables look empty or misleading.
 */
export function assetVersionLabel(asset: EndpointAsset): {
  text: string;
  title: string;
} {
  const intl = getIntl();
  if (asset.asset_type === 'agent') {
    const productVersion = assetProductVersion(asset);
    return {
      text: productVersion || '—',
      title: productVersion
        ? intl.formatMessage({
            id: 'component.aiInventory.version.productVersion',
            defaultMessage: '产品版本',
          })
        : intl.formatMessage({
            id: 'component.aiInventory.version.productVersionMissing',
            defaultMessage: '产品版本未上报',
          }),
    };
  }
  const version = assetVersion(asset);
  if (asset.asset_type === 'skill') {
    return {
      text: version || '—',
      title: version
        ? intl.formatMessage({
            id: 'component.aiInventory.version.contentVersion',
            defaultMessage: '内容版本',
          })
        : intl.formatMessage({
            id: 'component.aiInventory.version.contentVersionMissing',
            defaultMessage: '内容版本未上报',
          }),
    };
  }
  return {
    text: version || '—',
    title: version
      ? intl.formatMessage({
          id: 'component.aiInventory.version.configVersion',
          defaultMessage: '配置版本（来源哈希）',
        })
      : intl.formatMessage({
          id: 'component.aiInventory.version.noContentVersion',
          defaultMessage: '该类型不产生内容版本',
        }),
  };
}

/** Deduplicate assets by asset_id across products and endpoints. */
export function uniqueAssets(assets: EndpointAsset[]): EndpointAsset[] {
  const unique = new Map<string, EndpointAsset>();
  for (const asset of assets) unique.set(asset.asset_id, asset);
  return [...unique.values()];
}

/** Unique, non-empty asset IDs for one risk-summary batch call. */
export function catalogAssetIds(assets: EndpointAsset[]): string[] {
  return [...new Set(assets.map((asset) => asset.asset_id).filter(Boolean))];
}

export type AssetRiskIndex = ReadonlyMap<string, AssetRiskSummary>;

/** Join risk summaries to catalog rows by asset_id. */
export function assetRiskIndex(summaries: AssetRiskSummary[]): AssetRiskIndex {
  return new Map(summaries.map((summary) => [summary.asset_id, summary]));
}

/**
 * Summaries for the assets of one product/endpoint row, de-duplicated by
 * asset_id so evidence from the same asset on several endpoints counts once.
 */
export function assetRisksOf(
  index: AssetRiskIndex,
  assets: EndpointAsset[],
): AssetRiskSummary[] {
  const seen = new Set<string>();
  const result: AssetRiskSummary[] = [];
  for (const asset of assets) {
    if (seen.has(asset.asset_id)) continue;
    seen.add(asset.asset_id);
    const summary = index.get(asset.asset_id);
    if (summary) result.push(summary);
  }
  return result;
}

export function counts(assets: EndpointAsset[]) {
  const values = uniqueAssets(assets);
  const ofType = (type: string) =>
    values.filter((asset) => asset.asset_type === type).length;
  return {
    skill: ofType('skill'),
    mcp: ofType('mcp_server'),
    plugin: ofType('plugin'),
    agent: ofType('agent'),
    total: values.length,
  };
}

/** Unique component count, excluding AI Agent installation surfaces. */
export function componentCount(assets: EndpointAsset[]): number {
  return uniqueAssets(assets.filter((asset) => asset.asset_type !== 'agent'))
    .length;
}

export type AgentGroupKind = 'product' | 'unattributed';
export type AgentGroup = {
  id: string;
  kind: AgentGroupKind;
  assets: EndpointAsset[];
  installations: EndpointAsset[];
  versions: string[];
  coverage: EndpointAsset[];
  /** Backend product summary, preferred over derived values when present. */
  summary?: InventoryProduct;
};

function groupRank(group: AgentGroup) {
  return group.kind === 'product' ? 0 : 1;
}

/** True when a coverage gap means the scan could not read the evidence. */
function isUnreadableGap(asset: EndpointAsset): boolean {
  return (
    asset.permission_state === 'permission_denied' ||
    asset.permission_state === 'unsupported'
  );
}

/**
 * Group one endpoint's observations by explicit agent_product.
 *
 * Only Agent assets with permission_state=observed count as installation
 * surfaces. Assets without agent_product go to a single unattributed group
 * that is not an AI Agent product.
 *
 * Coverage gaps attach to the product they belong to, but only unreadable
 * evidence (permission_denied/unsupported) may create a product group. A
 * not_found gap means the scan checked the surface and found nothing, so it
 * must not resurrect a product the endpoint does not have (Antigravity and
 * DeepSeek Harness emit one per install surface). Product summaries follow the
 * same rule: without observed assets or installation evidence they cannot
 * create a product on their own.
 */
export function groupAgents(
  assets: EndpointAsset[],
  coverage: EndpointAsset[] = [],
  products: InventoryProduct[] = [],
): AgentGroup[] {
  const groups = new Map<string, AgentGroup>();
  const ensure = (requested?: string): AgentGroup => {
    // `local` was an older client-side fallback, never an AI Agent product.
    const product = requested === 'local' ? undefined : requested;
    const id = product ?? UNATTRIBUTED_ID;
    let group = groups.get(id);
    if (!group) {
      group = {
        id,
        kind: product ? 'product' : 'unattributed',
        assets: [],
        installations: [],
        versions: [],
        coverage: [],
      };
      groups.set(id, group);
    }
    return group;
  };
  for (const asset of assets) {
    const group = ensure(productOf(asset));
    group.assets.push(asset);
    if (isInstallationSurface(asset)) group.installations.push(asset);
  }
  for (const item of coverage) {
    const groupId = productOf(item);
    // `local` has no product identity; it joins the unattributed group like any
    // other asset without a reported agent_product.
    const isProduct = !!groupId && groupId !== 'local';
    if (isProduct && !groups.has(groupId) && !isUnreadableGap(item)) continue;
    ensure(groupId).coverage.push(item);
  }
  // The backend summary is authoritative for the product list when present,
  // but it may only add a product backed by assets or installations. A summary
  // whose only evidence is a coverage gap is either already represented by the
  // unreadable coverage above or is a not_found gap and must stay out.
  for (const summary of products) {
    const id = summary?.agent_product?.trim();
    if (!id) continue;
    const group = groups.get(id);
    if (group) {
      group.summary = summary;
      continue;
    }
    if (!(summary.asset_count ?? 0) && !(summary.installations?.length ?? 0)) {
      continue;
    }
    ensure(id).summary = summary;
  }
  for (const group of groups.values()) {
    const summaryVersion = group.summary?.product_version?.trim();
    const derived = [
      ...new Set(
        group.installations
          .map((asset) => assetProductVersion(asset))
          .filter(Boolean),
      ),
    ];
    group.versions = summaryVersion ? [summaryVersion] : derived;
  }
  return [...groups.values()].sort(
    (a, b) => groupRank(a) - groupRank(b) || a.id.localeCompare(b.id),
  );
}

export function productGroups<T extends AgentGroup>(groups: T[]): T[] {
  return groups.filter(
    (group) => group.kind === 'product' && group.id !== 'local',
  );
}

export function unattributedGroup<T extends AgentGroup>(
  groups: T[],
): T | undefined {
  return groups.find((group) => group.kind === 'unattributed');
}

export function groupVersionError(group: AgentGroup): string {
  for (const asset of group.installations) {
    const reason = asset.metadata?.version_error;
    if (typeof reason === 'string' && reason.trim()) return reason.trim();
  }
  return '';
}

export type GroupInstallState =
  | 'installed'
  | 'version-unknown'
  | 'install-unreadable'
  | 'config-only';

/**
 * Install evidence state for one product group. Only an Agent asset with
 * observed install evidence counts as installed; configuration, hook and
 * usage-trace assets alone mean the product was not detected as installed.
 * `install-unreadable` covers products whose Agent install evidence exists but
 * could not be read (permission_denied / unsupported), which is neither
 * "installed" nor "absent". Coverage gaps from other asset types, or a
 * `not_found` Agent scan, are not unreadable evidence and must not change the
 * state implied by the installations.
 */
export function groupInstallState(group: AgentGroup): GroupInstallState {
  if (
    group.installations.length > 0 ||
    (group.summary?.installations?.length ?? 0) > 0
  ) {
    return group.versions.length ? 'installed' : 'version-unknown';
  }
  const unreadable = group.coverage.some(
    (asset) =>
      asset.asset_type === 'agent' &&
      (asset.permission_state === 'permission_denied' ||
        asset.permission_state === 'unsupported'),
  );
  if (unreadable) return 'install-unreadable';
  return 'config-only';
}

/** Unique installation surfaces with their counts, e.g. CLI 1 · 桌面 1. */
export function groupInstallationSurfaces(
  group: AgentGroup,
): { key: string; label: string; count: number }[] {
  const counts = new Map<string, number>();
  const summaryInstallations = group.summary?.installations ?? [];
  if (summaryInstallations.length > 0) {
    const seen = new Set<string>();
    for (const item of summaryInstallations) {
      const key = item.surface?.trim() || 'unknown';
      const path = item.install_path?.trim() ?? '';
      const dedupeKey = `${key}|${path}`;
      if (seen.has(dedupeKey)) continue;
      seen.add(dedupeKey);
      counts.set(key, (counts.get(key) ?? 0) + 1);
    }
  } else {
    for (const asset of group.installations) {
      const key = installationSurfaceOf(asset) || 'unknown';
      counts.set(key, (counts.get(key) ?? 0) + 1);
    }
  }
  return [...counts.entries()]
    .map(([key, count]) => ({
      key,
      label: installationSurfaceLabel(key),
      count,
    }))
    .sort((a, b) => b.count - a.count || a.key.localeCompare(b.key));
}

export type SurfaceVersion = {
  surface: string;
  surfaceLabel: string;
  version: string;
  path: string;
};

/**
 * Per-surface installed versions for one product group (e.g. CLI v1.5.25 and
 * Desktop v44.9.1). Prefers backend `products[].installations` when present,
 * falling back to observed installation assets and then `summary.product_version`.
 */
export function groupSurfaceVersions(group: AgentGroup): SurfaceVersion[] {
  const summaryInstallations = group.summary?.installations ?? [];
  if (summaryInstallations.length > 0) {
    const seen = new Set<string>();
    const result: SurfaceVersion[] = [];
    for (const item of summaryInstallations) {
      const surface = item.surface?.trim() ?? '';
      const version = item.version?.trim() ?? '';
      const path = item.install_path?.trim() ?? '';
      const key = `${surface}|${version}|${path}`;
      if (seen.has(key)) continue;
      seen.add(key);
      result.push({
        surface,
        surfaceLabel: surface ? installationSurfaceLabel(surface) : '安装',
        version,
        path,
      });
    }
    return result;
  }
  if (group.installations.length === 0) {
    const summaryVersion = group.summary?.product_version?.trim();
    return summaryVersion
      ? [
          {
            surface: '',
            surfaceLabel: '安装',
            version: summaryVersion,
            path: '',
          },
        ]
      : [];
  }
  const seen = new Set<string>();
  const result: SurfaceVersion[] = [];
  for (const asset of group.installations) {
    const surface = installationSurfaceOf(asset);
    const version = assetProductVersion(asset);
    const path = asset.source_path?.trim() ?? '';
    const key = `${surface}|${version}|${path}`;
    if (seen.has(key)) continue;
    seen.add(key);
    result.push({
      surface,
      surfaceLabel: surface ? installationSurfaceLabel(surface) : '安装',
      version,
      path,
    });
  }
  return result;
}

export function groupComponentCount(group: AgentGroup): number {
  if (typeof group.summary?.asset_count === 'number') {
    // The backend asset_count covers every identified asset for the product,
    // including agent assets that are not installation surfaces (usage traces,
    // data roots, settings). Only non-agent assets are components.
    const agentIds = new Set(
      group.assets
        .filter((asset) => asset.asset_type === 'agent')
        .map((asset) => asset.asset_id),
    );
    return Math.max(0, group.summary.asset_count - agentIds.size);
  }
  return componentCount(group.assets);
}

export function groupCoverageCount(group: AgentGroup): number {
  return group.summary?.coverage_count ?? group.coverage.length;
}

export type EndpointCoverageState = 'complete' | 'limited' | 'partial' | 'unknown';

/** Per-scope status used by the detail matrix and endpoint aggregation. */
export type ScopeOutcomeState =
  | 'complete'
  | 'partial'
  | 'unsupported'
  | 'not_applicable';

/**
 * Resolves one scope's status. Known limitations are honoured even when the
 * agent also reported complete=false; missing outcome falls back to the complete
 * flag, so old agents keep the conservative "incomplete means gap" behaviour.
 */
export function scopeOutcomeState(scope: DiscoveryScope): ScopeOutcomeState {
  if (scope.outcome === 'unsupported') return 'unsupported';
  if (scope.outcome === 'not_applicable') return 'not_applicable';
  if (scope.outcome === 'partial' || !scope.complete) return 'partial';
  return 'complete';
}

export function endpointCoverageState(
  scopes: DiscoveryScope[] | undefined,
): EndpointCoverageState {
  if (!scopes || scopes.length === 0) return 'unknown';
  const states = scopes.map(scopeOutcomeState);
  if (states.includes('partial')) return 'partial';
  if (states.includes('unsupported')) return 'limited';
  return 'complete';
}

export type EndpointCoverageOverview = {
  incomplete: number;
  total: number;
  firstReason: string;
};

/**
 * Explain a partial coverage state: how many scanned roots are real gaps
 * (outcome partial) and why. Platform limitations (unsupported) and
 * not_applicable scopes are excluded because they are not fixable gaps. The
 * first reported reason is shown verbatim; a gap with no reason still counts
 * and falls back to an explicit placeholder.
 */
export function endpointCoverageOverview(
  scopes: DiscoveryScope[] | undefined,
): EndpointCoverageOverview {
  const all = scopes ?? [];
  const gaps = all.filter((scope) => scopeOutcomeState(scope) === 'partial');
  const firstReason =
    gaps
      .map((scope) => scope.reason?.trim())
      .find((reason): reason is string => Boolean(reason)) ||
    getIntl().formatMessage({
      id: 'component.aiInventory.coverage.noReason',
      defaultMessage: '未报告原因',
    });
  return { incomplete: gaps.length, total: all.length, firstReason };
}

export type EndpointCoverageLimitations = {
  count: number;
  firstReason: string;
};

/** Counts platform limitations. not_applicable scopes are not limitations. */
export function endpointCoverageLimitations(
  scopes: DiscoveryScope[] | undefined,
): EndpointCoverageLimitations {
  const limits = (scopes ?? []).filter(
    (scope) => scopeOutcomeState(scope) === 'unsupported',
  );
  const firstReason =
    limits
      .map((scope) => scope.reason?.trim())
      .find((reason): reason is string => Boolean(reason)) ||
    getIntl().formatMessage({
      id: 'component.aiInventory.coverage.noReason',
      defaultMessage: '未报告原因',
    });
  return { count: limits.length, firstReason };
}

export type CatalogEndpoint = {
  endpoint: Endpoint;
  assets: EndpointAsset[];
  coverage: EndpointAsset[];
  products?: InventoryProduct[];
  scopes?: DiscoveryScope[];
};

export function matchesAssets(
  assets: EndpointAsset[],
  query: string,
  coverage: EndpointAsset[] = [],
) {
  const q = query.trim().toLowerCase();
  return [...assets, ...coverage].some((asset) =>
    [
      asset.name,
      assetDisplayName(asset),
      assetSubtitle(asset),
      asset.source_path,
      asset.source_scope,
      productLabel(productOf(asset)),
    ]
      .join(' ')
      .toLowerCase()
      .includes(q),
  );
}

/** Probe evidence prefers the event's top-level agent_product over normalized fields. */
export function probeProduct(probe: ProbeEvent): string {
  const top = probe.agent_product;
  if (typeof top === 'string' && top.trim()) return top.trim();
  const nested = probe.normalized_fields?.agent_product;
  return typeof nested === 'string' ? nested.trim() : '';
}

export type InventoryDetail = EndpointInventory;
