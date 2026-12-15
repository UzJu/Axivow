import { getIntl } from '@umijs/max';
import { productName } from '@/components/AIInventory/model';
import type {
  EgressDeliveryReadiness,
  EgressPolicyDoc,
  EgressRule,
  ModelAddressEgress,
  ModelAddressEntry,
} from './service';

type MessageDescriptor = { id: string; defaultMessage: string };

/** 把描述符映射转换为按当前语言惰性求值的标签对象。 */
function lazyLabels(
  messages: Record<string, MessageDescriptor>,
): Record<string, string> {
  return Object.defineProperties(
    {},
    Object.fromEntries(
      Object.entries(messages).map(([key, descriptor]) => [
        key,
        { enumerable: true, get: () => getIntl().formatMessage(descriptor) },
      ]),
    ),
  ) as Record<string, string>;
}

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
  'antigravity',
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
  draft: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.status.draft',
        defaultMessage: '草稿',
      });
    },
    color: 'default',
  },
  validated: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.status.validated',
        defaultMessage: '已校验',
      });
    },
    color: 'blue',
  },
  observe_published: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.status.observePublished',
        defaultMessage: '已发布 · 观察',
      });
    },
    color: 'blue',
  },
  block_published: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.status.blockPublished',
        defaultMessage: '已发布 · 阻断',
      });
    },
    color: 'red',
  },
  rolled_back: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.status.rolledBack',
        defaultMessage: '已回滚',
      });
    },
    color: 'orange',
  },
};

export const actionMeta: Record<
  string,
  { label: string; color: string; icon: 'stop' | 'check' | 'eye' }
> = {
  block: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.block',
        defaultMessage: '阻断',
      });
    },
    color: 'red',
    icon: 'stop',
  },
  allow: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.allow',
        defaultMessage: '允许',
      });
    },
    color: 'green',
    icon: 'check',
  },
  observe: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.observe',
        defaultMessage: '观察',
      });
    },
    color: 'blue',
    icon: 'eye',
  },
};

export const defaultActionOptions = [
  {
    value: 'allow',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.allow',
        defaultMessage: '允许',
      });
    },
  },
  {
    value: 'block',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.blockAllowlist',
        defaultMessage: '阻断（白名单语义）',
      });
    },
  },
];

export const anyActionOptions = [
  {
    value: 'allow',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.allow',
        defaultMessage: '允许',
      });
    },
  },
  {
    value: 'block',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.block',
        defaultMessage: '阻断',
      });
    },
  },
  {
    value: 'observe',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.action.observe',
        defaultMessage: '观察',
      });
    },
  },
];

export const failModeOptions = [
  {
    value: 'hold',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.failMode.hold',
        defaultMessage: '保留规则（故障关闭）',
      });
    },
  },
  {
    value: 'revert',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.failMode.revert',
        defaultMessage: '撤销规则（故障放行）',
      });
    },
  },
];

export const layerNames = ['config', 'dns', 'ip_rules', 'proxy'] as const;
export type LayerName = (typeof layerNames)[number];

export const layerMeta: Record<
  LayerName,
  { label: string; hint: string; limitation: string }
> = {
  config: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.config',
        defaultMessage: '托管配置',
      });
    },
    get hint() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.configHint',
        defaultMessage: '从受控产品的配置中移除地址',
      });
    },
    get limitation() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.configLimitation',
        defaultMessage: '只对可被托管配置识别的产品生效',
      });
    },
  },
  dns: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.dns',
        defaultMessage: 'DNS',
      });
    },
    get hint() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.dnsHint',
        defaultMessage: 'hosts 与本地解析器黑洞',
      });
    },
    get limitation() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.dnsLimitation',
        defaultMessage: 'hosts 无法表达通配主机，需要本地解析器接管',
      });
    },
  },
  ip_rules: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.ipRules',
        defaultMessage: 'IP 规则',
      });
    },
    get hint() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.ipRulesHint',
        defaultMessage: '按解析结果写入防火墙规则',
      });
    },
    get limitation() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.ipRulesLimitation',
        defaultMessage: '通配主机和未解析域名无法展开为 IP 规则',
      });
    },
  },
  proxy: {
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.proxy',
        defaultMessage: '本地代理',
      });
    },
    get hint() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.proxyHint',
        defaultMessage: '按连接与进程拒绝请求',
      });
    },
    get limitation() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layer.proxyLimitation',
        defaultMessage: '只有本地代理能归因到进程，其他层会跳过进程限定规则',
      });
    },
  },
};

export const layerModeOptions = [
  {
    value: 'enforce',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layerMode.enforce',
        defaultMessage: '强制执行',
      });
    },
  },
  {
    value: 'off',
    get label() {
      return getIntl().formatMessage({
        id: 'pages.protection.modelAccess.layerMode.off',
        defaultMessage: '关闭',
      });
    },
  },
];

export const observedLabels = lazyLabels({
  allowed: {
    id: 'pages.protection.modelAccess.observed.allowed',
    defaultMessage: '探测可访问',
  },
  blocked_by_resolver: {
    id: 'pages.protection.modelAccess.observed.blockedByResolver',
    defaultMessage: '解析器确认阻断',
  },
  blocked_by_proxy: {
    id: 'pages.protection.modelAccess.observed.blockedByProxy',
    defaultMessage: '代理确认阻断',
  },
  removed_from_config: {
    id: 'pages.protection.modelAccess.observed.removedFromConfig',
    defaultMessage: '配置已移除地址',
  },
  not_enforced_unknown: {
    id: 'pages.protection.modelAccess.observed.notEnforcedUnknown',
    defaultMessage: '未能确认执行结果',
  },
});

export const deliveryStateLabels = lazyLabels({
  delivered: {
    id: 'pages.protection.modelAccess.deliveryState.delivered',
    defaultMessage: '已下发',
  },
  withheld: {
    id: 'pages.protection.modelAccess.deliveryState.withheld',
    defaultMessage: '未下发',
  },
  not_applicable: {
    id: 'pages.protection.modelAccess.deliveryState.notApplicable',
    defaultMessage: '不适用',
  },
});

export const layerStateLabels = lazyLabels({
  applied: {
    id: 'pages.protection.modelAccess.layerState.applied',
    defaultMessage: '已应用',
  },
  partial: {
    id: 'pages.protection.modelAccess.layerState.partial',
    defaultMessage: '部分应用',
  },
  failed: {
    id: 'pages.protection.modelAccess.layerState.failed',
    defaultMessage: '应用失败',
  },
  unsupported: {
    id: 'pages.protection.modelAccess.layerState.unsupported',
    defaultMessage: '不支持',
  },
  off: {
    id: 'pages.protection.modelAccess.layerState.off',
    defaultMessage: '未启用',
  },
  reverted: {
    id: 'pages.protection.modelAccess.layerState.reverted',
    defaultMessage: '已撤销',
  },
});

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
  /** Short visible note under the tag; detail stays in the tooltip. */
  note?: string;
};

const WITHHELD_HINT = () =>
  getIntl().formatMessage({
    id: 'pages.protection.modelAccess.withheldHint',
    defaultMessage:
      '未下发表示投递层没有把出口规则发给这些终端；只有声明 policy:egress:v1=supported 的终端会收到。',
  });

/** Context the page knows beyond one address's own evidence aggregate. */
export type DeliveryContext = {
  /** Publish time of the current published revision. */
  publishedAt?: string;
  readiness?: EgressDeliveryReadiness;
};

/** True when the newest evidence for this address predates the published revision. */
export function evidencePredatesPublish(
  egress: ModelAddressEgress | undefined,
  publishedAt?: string,
) {
  if (!egress?.observed_at || !publishedAt) return false;
  const observed = Date.parse(egress.observed_at);
  const published = Date.parse(publishedAt);
  if (Number.isNaN(observed) || Number.isNaN(published)) return false;
  return observed < published;
}

function readinessDetail(readiness: EgressDeliveryReadiness) {
  const intl = getIntl();
  if (readiness.total === 0) return '';
  if (readiness.supported === 0) {
    return intl.formatMessage(
      {
        id: 'pages.protection.modelAccess.readiness.none',
        defaultMessage:
          '组织内 {total} 台终端均未声明 policy:egress:v1=supported（待验证 {pending} 台、不支持 {unsupported} 台），出口策略会被投递层扣留；终端升级到支持出口控制的 Agent 版本并重新上报能力后会自动下发，不需要手动改配置。',
      },
      {
        total: readiness.total,
        pending: readiness.pending_review,
        unsupported: readiness.unsupported,
      },
    );
  }
  return intl.formatMessage(
    {
      id: 'pages.protection.modelAccess.readiness.partial',
      defaultMessage:
        '组织内 {total} 台终端中 {supported} 台声明可接收出口策略，其余终端会被扣留。',
    },
    { total: readiness.total, supported: readiness.supported },
  );
}

function staleDetail(egress: ModelAddressEgress, publishedAt?: string) {
  if (!evidencePredatesPublish(egress, publishedAt)) return '';
  return getIntl().formatMessage(
    {
      id: 'pages.protection.modelAccess.staleDetail',
      defaultMessage:
        '最近证据来自 {time}，早于当前已发布修订；展示的是发布前的终端状态，新回执到达后会更新。',
    },
    { time: formatTimestamp(egress.observed_at) },
  );
}

/** Delivery is about whether the endpoint received the policy, not whether it blocked. */
export function deliveryStatus(
  egress?: ModelAddressEgress,
  context: DeliveryContext = {},
): StatusInfo {
  const intl = getIntl();
  if (!egress || egress.endpoint_count <= 0) {
    return {
      key: 'unreported',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.delivery.unreported',
        defaultMessage: '状态未上报',
      }),
      color: 'default',
      detail: intl.formatMessage({
        id: 'pages.protection.modelAccess.delivery.unreportedDetail',
        defaultMessage:
          '端点尚未上报该地址的出口证据。未上报不等于未下发，也不等于可访问。',
      }),
    };
  }
  const total = egress.endpoint_count;
  const withheld = egress.withheld ?? 0;
  const delivered = Math.max(0, total - withheld);
  const stale = evidencePredatesPublish(egress, context.publishedAt);
  const staleNote = stale
    ? intl.formatMessage({
        id: 'pages.protection.modelAccess.delivery.staleNote',
        defaultMessage: '证据早于当前发布',
      })
    : '';
  const readinessNote =
    context.readiness &&
    context.readiness.total > 0 &&
    context.readiness.supported === 0
      ? intl.formatMessage({
          id: 'pages.protection.modelAccess.delivery.noEgressCapability',
          defaultMessage: '终端未声明出口能力',
        })
      : '';
  if (withheld === total) {
    return {
      key: 'withheld',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.deliveryState.withheld',
        defaultMessage: '未下发',
      }),
      color: 'default',
      note: readinessNote || staleNote || undefined,
      detail: [
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.delivery.withheldDetail',
            defaultMessage: '{withheld}/{total} 台终端未下发。{hint}',
          },
          { withheld, total, hint: WITHHELD_HINT() },
        ),
        context.readiness ? readinessDetail(context.readiness) : '',
        staleDetail(egress, context.publishedAt),
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (withheld > 0) {
    return {
      key: 'partial',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.delivery.partial',
        defaultMessage: '部分下发',
      }),
      color: 'warning',
      note: staleNote || undefined,
      detail: [
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.delivery.partialDetail',
            defaultMessage:
              '已下发 {delivered}/{total} 台，{withheld} 台未下发。{hint}',
          },
          { delivered, total, withheld, hint: WITHHELD_HINT() },
        ),
        context.readiness ? readinessDetail(context.readiness) : '',
        staleDetail(egress, context.publishedAt),
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  return {
    key: 'delivered',
    label: intl.formatMessage({
      id: 'pages.protection.modelAccess.deliveryState.delivered',
      defaultMessage: '已下发',
    }),
    color: 'processing',
    note: staleNote || undefined,
    detail: [
      intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.delivery.deliveredDetail',
          defaultMessage:
            '{delivered}/{total} 台已上报策略下发。已下发不等于已阻断，执行结果见右列。',
        },
        { delivered, total },
      ),
      staleDetail(egress, context.publishedAt),
    ]
      .filter(Boolean)
      .join('\n'),
  };
}

/** Execution only uses applied/partial layer evidence; a probe alone is not a block. */
export function executionStatus(egress?: ModelAddressEgress): StatusInfo {
  const intl = getIntl();
  if (!egress || egress.endpoint_count <= 0) {
    return {
      key: 'none',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.noEvidence',
        defaultMessage: '暂无执行证据',
      }),
      color: 'default',
      detail: intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.noEvidenceDetail',
        defaultMessage: '尚未收到终端执行层上报，不能判定为已阻断或已放行。',
      }),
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
      label: partial
        ? intl.formatMessage({
            id: 'pages.protection.modelAccess.execution.partialBlocked',
            defaultMessage: '部分终端已阻断',
          })
        : intl.formatMessage({
            id: 'pages.protection.modelAccess.execution.blocked',
            defaultMessage: '已观测到阻断',
          }),
      color: partial ? 'warning' : 'success',
      detail: [
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.execution.blockedDetail',
            defaultMessage: '{blocked}/{total} 台终端上报已应用阻断层。',
          },
          { blocked, total },
        ),
        observed,
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (unenforced > 0) {
    return {
      key: 'unenforced',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.unenforced',
        defaultMessage: '未生效',
      }),
      color: 'error',
      detail: [
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.execution.unenforcedDetail',
            defaultMessage: '{count} 台终端要求阻断，但没有上报已应用层。',
          },
          { count: unenforced },
        ),
        observed,
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (observe > 0) {
    return {
      key: 'observe',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.observeOnly',
        defaultMessage: '仅观察',
      }),
      color: 'processing',
      detail: [
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.execution.observeDetail',
            defaultMessage: '{count} 台终端处于观察模式，只记录不阻断。',
          },
          { count: observe },
        ),
        observed,
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  if (allowed > 0 && (egress.withheld ?? 0) < total) {
    return {
      key: 'allowed',
      label: intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.allowed',
        defaultMessage: '已观测到放行',
      }),
      color: 'default',
      detail: [
        intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.execution.allowedDetail',
            defaultMessage: '{count} 台终端上报允许访问。',
          },
          { count: allowed },
        ),
        observed,
      ]
        .filter(Boolean)
        .join('\n'),
    };
  }
  return {
    key: 'none',
    label: intl.formatMessage({
      id: 'pages.protection.modelAccess.execution.noEvidence',
      defaultMessage: '暂无执行证据',
    }),
    color: 'default',
    detail: [
      intl.formatMessage({
        id: 'pages.protection.modelAccess.execution.pendingDetail',
        defaultMessage: '策略尚未下发，或终端未上报执行层结果。',
      }),
      WITHHELD_HINT(),
      observed,
    ]
      .filter(Boolean)
      .join('\n'),
  };
}

export function observedEvidence(egress?: ModelAddressEgress) {
  const intl = getIntl();
  if (!egress?.observed_state) return '';
  const label = observedLabels[egress.observed_state] ?? egress.observed_state;
  const at = formatTimestamp(egress.observed_at);
  return at
    ? intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.observedEvidence.withTime',
          defaultMessage: '最近观测：{label} · {time}',
        },
        { label, time: at },
      )
    : intl.formatMessage(
        {
          id: 'pages.protection.modelAccess.observedEvidence',
          defaultMessage: '最近观测：{label}',
        },
        { label },
      );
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
    notice: { blocked: (policy.notice?.blocked ?? '').trim() },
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

/** Built-in endpoint notification; mirrors the Agent's default template. */
export const DEFAULT_BLOCKED_NOTICE =
  '请求已被 Axivow 模型访问策略拦截：{address}（{rule}）。如需放行请在 Axivow 控制台调整策略。';

/**
 * Render a notice template the way the endpoint does. Empty input falls back
 * to the built-in text; {rule} becomes "规则 <id>" or "默认动作".
 */
export function renderNoticeTemplate(
  template: string | undefined,
  sample: { host: string; port: number; rule: string },
) {
  const text = (template ?? '').trim() || DEFAULT_BLOCKED_NOTICE;
  const rule = sample.rule.trim() ? `规则 ${sample.rule.trim()}` : '默认动作';
  return text
    .replace(/\{address\}/g, `${sample.host}:${sample.port}`)
    .replace(/\{host\}/g, sample.host)
    .replace(/\{port\}/g, String(sample.port))
    .replace(/\{rule\}/g, rule);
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
  const intl = getIntl();
  const endpoints =
    rule.endpoints && rule.endpoints.length > 0
      ? intl.formatMessage(
          {
            id: 'pages.protection.modelAccess.scope.endpoints',
            defaultMessage: '指定 {count} 台终端',
          },
          { count: rule.endpoints.length },
        )
      : intl.formatMessage({
          id: 'pages.protection.modelAccess.scope.allEndpoints',
          defaultMessage: '全部终端',
        });
  const products =
    rule.products && rule.products.length > 0
      ? rule.products.map(productLabelOf).join('、')
      : intl.formatMessage({
          id: 'pages.protection.modelAccess.scope.allProducts',
          defaultMessage: '全部产品',
        });
  return { endpoints, products };
}

export function rulePortsText(rule: EgressRule) {
  const ports = rule.ports ?? [];
  return ports.length > 0
    ? ports.join(', ')
    : getIntl().formatMessage({
        id: 'pages.protection.modelAccess.scope.defaultPorts',
        defaultMessage: '80, 443（默认）',
      });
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
  const intl = getIntl();
  const label = intl.formatMessage({
    id: 'pages.protection.modelAccess.collectionSource',
    defaultMessage: '采集来源',
  });
  const envVars = entry.models.filter(looksLikeEnvVar);
  if (envVars.length > 0) {
    return { label, value: envVars.join('、') };
  }
  if (entry.models.length > 0) {
    return { label, value: entry.models.join('、') };
  }
  return { label, value: entry.address };
}

export function endpointStatusLabel(status?: string) {
  const intl = getIntl();
  const labels: Record<string, string> = {
    online: intl.formatMessage({
      id: 'pages.protection.modelAccess.endpointStatus.online',
      defaultMessage: '在线',
    }),
    offline: intl.formatMessage({
      id: 'pages.protection.modelAccess.endpointStatus.offline',
      defaultMessage: '离线',
    }),
    revoked: intl.formatMessage({
      id: 'pages.protection.modelAccess.endpointStatus.revoked',
      defaultMessage: '已吊销',
    }),
    pending: intl.formatMessage({
      id: 'pages.protection.modelAccess.endpointStatus.pending',
      defaultMessage: '待注册',
    }),
  };
  return (
    (status && labels[status]) ||
    status ||
    intl.formatMessage({
      id: 'pages.protection.modelAccess.endpointStatus.unknown',
      defaultMessage: '状态未知',
    })
  );
}

export function productNamesText(products?: string[]) {
  if (!products || products.length === 0) {
    return getIntl().formatMessage({
      id: 'pages.protection.modelAccess.notReported',
      defaultMessage: '未上报',
    });
  }
  return products.map(productLabelOf).join('、');
}
