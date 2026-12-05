import { productName } from '@/components/AIInventory/model';
import type {
  EgressPolicyDoc,
  EgressRule,
  ModelAddressEgress,
  ModelAddressEntry,
} from './service';

/** AI Agent products offered as egress-rule scope. Backend accepts any
 * identifier; this list only covers products the console already labels. */
export const agentProductIDs = [
  'claude-code',
  'codex',
  'cursor',
  'cline',
  'kilocode',
  'openclaw',
  'qoder',
  'qoder-cn',
  'hermes',
  'deepseek-harness',
  'workbuddy',
  'gemini-cli',
  'windsurf',
] as const;

export const productOptions = agentProductIDs.map((value) => ({
  value,
  label: productName(value),
}));

export function productLabelOf(product: string) {
  return productName(product);
}

export const statusMeta: Record<string, { label: string; color: string }> = {
  draft: { label: '草稿', color: 'default' },
  validated: { label: '已校验', color: 'blue' },
  observe_published: { label: '已发布 · 观察', color: 'blue' },
  block_published: { label: '已发布 · 阻断', color: 'red' },
  rolled_back: { label: '已回滚', color: 'orange' },
};

export const actionMeta: Record<
  string,
  { label: string; color: string; icon: 'stop' | 'check' | 'eye' }
> = {
  block: { label: '阻断', color: 'red', icon: 'stop' },
  allow: { label: '允许', color: 'green', icon: 'check' },
  observe: { label: '观察', color: 'blue', icon: 'eye' },
};

export const defaultActionOptions = [
  { value: 'allow', label: '允许' },
  { value: 'block', label: '阻断（白名单语义）' },
];

export const anyActionOptions = [
  { value: 'allow', label: '允许' },
  { value: 'block', label: '阻断' },
  { value: 'observe', label: '观察' },
];

export const failModeOptions = [
  { value: 'hold', label: '保留规则（故障关闭）' },
  { value: 'revert', label: '撤销规则（故障放行）' },
];

export const layerNames = ['config', 'dns', 'ip_rules', 'proxy'] as const;
export type LayerName = (typeof layerNames)[number];

export const layerMeta: Record<
  LayerName,
  { label: string; hint: string; limitation: string }
> = {
  config: {
    label: '托管配置',
    hint: '从受控产品的配置中移除地址',
    limitation: '只对可被托管配置识别的产品生效',
  },
  dns: {
    label: 'DNS',
    hint: 'hosts 与本地解析器黑洞',
    limitation: 'hosts 无法表达通配主机，需要本地解析器接管',
  },
  ip_rules: {
    label: 'IP 规则',
    hint: '按解析结果写入防火墙规则',
    limitation: '通配主机和未解析域名无法展开为 IP 规则',
  },
  proxy: {
    label: '本地代理',
    hint: '按连接与进程拒绝请求',
    limitation: '只有本地代理能归因到进程，其他层会跳过进程限定规则',
  },
};

export const layerModeOptions = [
  { value: 'enforce', label: '强制执行' },
  { value: 'off', label: '关闭' },
];

export const observedLabels: Record<string, string> = {
  allowed: '探测可访问',
  blocked_by_resolver: '解析器确认阻断',
  blocked_by_proxy: '代理确认阻断',
  removed_from_config: '配置已移除地址',
  not_enforced_unknown: '未能确认执行结果',
};

export const deliveryStateLabels: Record<string, string> = {
  delivered: '已下发',
  withheld: '未下发',
  not_applicable: '不适用',
};

export const layerStateLabels: Record<string, string> = {
  applied: '已应用',
  partial: '部分应用',
  failed: '应用失败',
  unsupported: '不支持',
  off: '未启用',
  reverted: '已撤销',
};

export function normalizeHost(value: string) {
  return value.trim().toLowerCase().replace(/\.$/, '');
}

/**
 * Mirrors the endpoint matcher: exact host equality, or a single leading `*.`
 * wildcard that covers subdomains only. `*.example.com` does not match the
 * apex `example.com`.
 */
export function hostMatches(pattern: string, host: string) {
  const value = normalizeHost(pattern);
  const target = normalizeHost(host);
  if (!value || !target) return false;
  if (value === target) return true;
  if (value.startsWith('*.')) {
    const suffix = value.slice(2);
    return target.endsWith(`.${suffix}`);
  }
  return false;
}

/** Backend normalization fills empty ports with 80 and 443, not "all ports". */
export function effectivePorts(rule: EgressRule) {
  if (rule.ports && rule.ports.length > 0) return rule.ports;
  return [80, 443];
}

export function ruleMatchesAddress(rule: EgressRule, entry: ModelAddressEntry) {
  if (!(rule.hosts ?? []).some((pattern) => hostMatches(pattern, entry.host))) {
    return false;
  }
  return effectivePorts(rule).includes(entry.port);
}

export function ruleCoversObservedProducts(
  rule: EgressRule,
  products: string[] = [],
) {
  if (!rule.products || rule.products.length === 0) return true;
  if (products.length === 0) return true;
  return products.some((product) => rule.products?.includes(product));
}

export type RuleDraftState = 'saved' | 'added' | 'modified';

function sortedList(values?: Array<string | number>) {
  return [...(values ?? [])]
    .map((value) => String(value).trim().toLowerCase())
    .filter(Boolean)
    .sort();
}

/** Canonical rule shape for comparisons; empty ports equal the 80/443 default. */
export function ruleSignature(rule: EgressRule) {
  return JSON.stringify({
    id: rule.id.trim(),
    action: rule.action,
    hosts: sortedList(rule.hosts),
    ports: [...effectivePorts(rule)].sort((a, b) => a - b),
    address_classes: sortedList(rule.address_classes),
    products: sortedList(rule.products),
    endpoints: sortedList(rule.endpoints),
    processes: sortedList(rule.processes),
    reason: (rule.reason ?? '').trim(),
  });
}

export function ruleDraftState(
  rule: EgressRule,
  baselineRules: EgressRule[],
): RuleDraftState {
  const baseline = baselineRules.find((candidate) => candidate.id === rule.id);
  if (!baseline) return 'added';
  return ruleSignature(rule) === ruleSignature(baseline) ? 'saved' : 'modified';
}

export type AddressRuleInfo = {
  state: 'none' | 'block' | 'allow' | 'observe';
  draft: boolean;
  rules: EgressRule[];
  coversObservedProduct: boolean;
};

/**
 * What the draft policy says about one address. This is policy coverage, not
 * enforcement: delivery and execution are reported separately.
 */
export function addressRuleInfo(
  rules: EgressRule[],
  baselineRules: EgressRule[],
  entry: ModelAddressEntry,
): AddressRuleInfo {
  const matching = rules.filter((rule) => ruleMatchesAddress(rule, entry));
  if (matching.length === 0) {
    return {
      state: 'none',
      draft: false,
      rules: [],
      coversObservedProduct: true,
    };
  }
  const state = matching.some((rule) => rule.action === 'block')
    ? 'block'
    : matching.some((rule) => rule.action === 'observe')
      ? 'observe'
      : 'allow';
  return {
    state,
    draft: matching.some(
      (rule) => ruleDraftState(rule, baselineRules) !== 'saved',
    ),
    rules: matching,
    coversObservedProduct: matching.some((rule) =>
      ruleCoversObservedProducts(rule, entry.products),
    ),
  };
}

export type StatusInfo = {
  key: string;
  label: string;
  color: string;
  detail: string;
};

const WITHHELD_HINT =
  '未下发通常表示终端未声明 policy:egress:v1，或执行层尚未完成验证；以终端回执为准。';

/** Delivery is about whether the endpoint received the policy, not whether it blocked. */
export function deliveryStatus(egress?: ModelAddressEgress): StatusInfo {
  if (!egress || egress.endpoint_count <= 0) {
    return {
      key: 'unreported',
      label: '状态未上报',
      color: 'default',
      detail:
        '端点尚未上报该地址的出口证据。未上报不等于未下发，也不等于可访问。',
    };
  }
  const total = egress.endpoint_count;
  const withheld = egress.withheld ?? 0;
  const delivered = Math.max(0, total - withheld);
  if (withheld === total) {
    return {
      key: 'withheld',
      label: '未下发',
      color: 'default',
      detail: `${withheld}/${total} 台终端未下发。${WITHHELD_HINT}`,
    };
  }
  if (withheld > 0) {
    return {
      key: 'partial',
      label: '部分下发',
      color: 'warning',
      detail: `已下发 ${delivered}/${total} 台，${withheld} 台未下发。${WITHHELD_HINT}`,
    };
  }
  return {
    key: 'delivered',
    label: '已下发',
    color: 'processing',
    detail: `${delivered}/${total} 台已上报策略下发。已下发不等于已阻断，执行结果见右列。`,
  };
}

/** Execution only uses applied/partial layer evidence; a probe alone is not a block. */
export function executionStatus(egress?: ModelAddressEgress): StatusInfo {
  if (!egress || egress.endpoint_count <= 0) {
    return {
      key: 'none',
      label: '暂无执行证据',
      color: 'default',
      detail: '尚未收到终端执行层上报，不能判定为已阻断或已放行。',
    };
  }
  const total = egress.endpoint_count;
  const blocked = egress.blocked ?? 0;
  const unenforced = egress.unenforced ?? 0;
  const observe = egress.observe ?? 0;
  const allowed = egress.allowed ?? 0;
  const observed = observedEvidence(egress);
  if (blocked > 0) {
    const partial = blocked < total;
    return {
      key: partial ? 'partial-block' : 'blocked',
      label: partial ? '部分终端已阻断' : '已观测到阻断',
      color: partial ? 'warning' : 'success',
      detail: [`${blocked}/${total} 台终端上报已应用阻断层。`, observed]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (unenforced > 0) {
    return {
      key: 'unenforced',
      label: '未生效',
      color: 'error',
      detail: [`${unenforced} 台终端要求阻断，但没有上报已应用层。`, observed]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (observe > 0) {
    return {
      key: 'observe',
      label: '仅观察',
      color: 'processing',
      detail: [`${observe} 台终端处于观察模式，只记录不阻断。`, observed]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (allowed > 0 && (egress.withheld ?? 0) < total) {
    return {
      key: 'allowed',
      label: '已观测到放行',
      color: 'default',
      detail: [`${allowed} 台终端上报允许访问。`, observed]
        .filter(Boolean)
        .join('\n'),
    };
  }
  return {
    key: 'none',
    label: '暂无执行证据',
    color: 'default',
    detail: ['策略尚未下发，或终端未上报执行层结果。', WITHHELD_HINT, observed]
      .filter(Boolean)
      .join('\n'),
  };
}

export function observedEvidence(egress?: ModelAddressEgress) {
  if (!egress?.observed_state) return '';
  const label = observedLabels[egress.observed_state] ?? egress.observed_state;
  const at = formatTimestamp(egress.observed_at);
  return at ? `最近观测：${label} · ${at}` : `最近观测：${label}`;
}

export function formatTimestamp(value?: string) {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(
    date.getDate(),
  )} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function policyHasBlock(policy?: EgressPolicyDoc | null) {
  if (!policy) return false;
  return (
    policy.default_action === 'block' ||
    policy.unknown_class_action === 'block' ||
    policy.rules.some((rule) => rule.action === 'block')
  );
}

export function policySignature(policy?: EgressPolicyDoc | null) {
  if (!policy) return '';
  return JSON.stringify({
    default_action: policy.default_action,
    unknown_class_action: policy.unknown_class_action,
    enforcement: {
      config: policy.enforcement.config,
      dns: policy.enforcement.dns,
      ip_rules: policy.enforcement.ip_rules,
      proxy: policy.enforcement.proxy,
      fail_mode: policy.enforcement.fail_mode,
    },
    rules: [...policy.rules].map(ruleSignature).sort(),
  });
}

/** Legacy layer observe has no behavior difference; fold it to off like the API. */
export function normalizeLayerModes(policy: EgressPolicyDoc): EgressPolicyDoc {
  const enforcement = { ...policy.enforcement };
  for (const layer of layerNames) {
    if (enforcement[layer] === 'observe') enforcement[layer] = 'off';
  }
  return { ...policy, enforcement };
}

export type RuleDiff = {
  added: EgressRule[];
  modified: Array<{ before: EgressRule; after: EgressRule }>;
  removed: EgressRule[];
};

export function diffPolicies(
  origin: EgressPolicyDoc | null | undefined,
  current: EgressPolicyDoc | null | undefined,
): RuleDiff {
  const before = origin?.rules ?? [];
  const after = current?.rules ?? [];
  const beforeByID = new Map(before.map((rule) => [rule.id, rule]));
  const afterByID = new Map(after.map((rule) => [rule.id, rule]));
  const added = after.filter((rule) => !beforeByID.has(rule.id));
  const removed = before.filter((rule) => !afterByID.has(rule.id));
  const modified: RuleDiff['modified'] = [];
  for (const rule of after) {
    const previous = beforeByID.get(rule.id);
    if (!previous) continue;
    if (ruleSignature(previous) !== ruleSignature(rule)) {
      modified.push({ before: previous, after: rule });
    }
  }
  return { added, modified, removed };
}

export function ruleSource(
  rule: EgressRule,
): 'collected' | 'manual' | 'legacy' {
  const reason = rule.reason ?? '';
  if (reason.includes('从已采集地址添加')) return 'collected';
  if (reason.includes('手动添加')) return 'manual';
  return 'legacy';
}

export function ruleScopeText(rule: EgressRule) {
  const endpoints =
    rule.endpoints && rule.endpoints.length > 0
      ? `指定 ${rule.endpoints.length} 台终端`
      : '全部终端';
  const products =
    rule.products && rule.products.length > 0
      ? rule.products.map(productLabelOf).join('、')
      : '全部产品';
  return { endpoints, products };
}

export function rulePortsText(rule: EgressRule) {
  const ports = rule.ports ?? [];
  return ports.length > 0 ? ports.join(', ') : '80, 443（默认）';
}

/** Overlap of two host patterns under the endpoint's wildcard semantics. */
export function hostPatternsOverlap(left: string, right: string) {
  const a = normalizeHost(left);
  const b = normalizeHost(right);
  if (!a || !b) return false;
  if (a === b) return true;
  const aWild = a.startsWith('*.');
  const bWild = b.startsWith('*.');
  if (aWild && !bWild) return b.endsWith(`.${a.slice(2)}`);
  if (bWild && !aWild) return a.endsWith(`.${b.slice(2)}`);
  if (aWild && bWild) {
    const sa = a.slice(2);
    const sb = b.slice(2);
    return sa === sb || sa.endsWith(`.${sb}`) || sb.endsWith(`.${sa}`);
  }
  return false;
}

/** Existing rules whose host and port ranges intersect a candidate rule. */
export function overlappingRules(
  candidate: Partial<EgressRule>,
  rules: EgressRule[],
  excludeID?: string,
) {
  const hosts = candidate.hosts ?? [];
  const ports = effectivePorts({
    id: candidate.id ?? '',
    action: candidate.action ?? '',
    hosts,
    ports: candidate.ports ?? [],
  });
  return rules.filter((rule) => {
    if (rule.id === excludeID) return false;
    const hostOverlap = (rule.hosts ?? []).some((existingHost) =>
      hosts.some((candidateHost) =>
        hostPatternsOverlap(candidateHost, existingHost),
      ),
    );
    if (!hostOverlap) return false;
    return effectivePorts(rule).some((port) => ports.includes(port));
  });
}

/** Extract host:port from a canonical model address or metadata URL. */
export function addressAuthority(raw?: string) {
  if (!raw) return null;
  try {
    const url = new URL(raw);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
    const host = normalizeHost(url.hostname.replace(/^\[|\]$/g, ''));
    if (!host) return null;
    const port = url.port
      ? Number(url.port)
      : url.protocol === 'https:'
        ? 443
        : 80;
    return { host, port };
  } catch {
    return null;
  }
}

/** Mirror the backend's metadata address keys for observation filtering. */
export function observationAuthority(metadata?: Record<string, unknown>) {
  if (!metadata) return null;
  for (const key of ['endpoint', 'base_url', 'base_url_host']) {
    const value = metadata[key];
    if (typeof value !== 'string') continue;
    const authority = addressAuthority(value);
    if (authority) return authority;
  }
  return null;
}

export function looksLikeEnvVar(value: string) {
  return /^[A-Z][A-Z0-9_]{2,}$/.test(value);
}

/** Collection evidence shown under an address: env var or model sample. */
export function collectionSource(entry: ModelAddressEntry) {
  const envVars = entry.models.filter(looksLikeEnvVar);
  if (envVars.length > 0) {
    return { label: '采集来源', value: envVars.join('、') };
  }
  if (entry.models.length > 0) {
    return { label: '采集来源', value: entry.models.join('、') };
  }
  return { label: '采集来源', value: entry.address };
}

export function endpointStatusLabel(status?: string) {
  const labels: Record<string, string> = {
    online: '在线',
    offline: '离线',
    revoked: '已吊销',
    pending: '待注册',
  };
  return (status && labels[status]) || status || '状态未知';
}

export function productNamesText(products?: string[]) {
  if (!products || products.length === 0) return '未上报';
  return products.map(productLabelOf).join('、');
}
