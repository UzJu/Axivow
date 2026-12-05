import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';

/** 识别分类沿用现有分组；顺序同时用于筛选器和选择器。 */
export const CATEGORY_GROUPS = [
  {
    key: 'secret',
    title: '密钥与私钥',
    hint: 'PEM 私钥、JWT、连接串与认证头',
  },
  {
    key: 'cloud',
    title: '云厂商凭据',
    hint: 'AWS、GCP、Azure、阿里云、腾讯云与常见 SaaS 令牌',
  },
  {
    key: 'credential',
    title: '口令与账号',
    hint: 'password、token、api_key 等赋值型凭据',
  },
  {
    key: 'finance',
    title: '金融数据',
    hint: 'IBAN、SWIFT/BIC 与加密货币钱包地址',
  },
  {
    key: 'pii',
    title: '个人信息',
    hint: '身份证、银行卡、SSN、护照、邮箱与电话',
  },
  { key: 'other', title: '其他分类', hint: '自定义分类' },
] as const;

export type CategoryGroupKey = (typeof CATEGORY_GROUPS)[number]['key'];

export function groupKeyOf(category: string): CategoryGroupKey {
  if (category.startsWith('secret.')) return 'secret';
  if (category.startsWith('cloud.')) return 'cloud';
  if (category.startsWith('credential.')) return 'credential';
  if (category.startsWith('finance.')) return 'finance';
  if (category.startsWith('pii.')) return 'pii';
  return 'other';
}

export function groupTitleOf(category: string): string {
  const key = groupKeyOf(category);
  return (
    CATEGORY_GROUPS.find((group) => group.key === key)?.title ?? '其他分类'
  );
}

/**
 * 运行规则的事件目录。当前策略未限定产品作用域（scope.products 为空），
 * 因此这里只列出 Claude Code 目录：只有 UserPromptSubmit、PreToolUse、
 * PermissionRequest 是跨产品验证过的同步控制点，只有 PreToolUse 能改写
 * tool_input；其余事件在 Block 下只能记录。
 */
export type EventSpec = {
  value: string;
  sync: boolean;
  redactable: boolean;
  fields: string[];
};

export const EVENT_SPECS: EventSpec[] = [
  {
    value: 'UserPromptSubmit',
    sync: true,
    redactable: false,
    fields: ['prompt'],
  },
  {
    value: 'PreToolUse',
    sync: true,
    redactable: true,
    fields: [
      'tool_input',
      'tool_input.command',
      'tool_input.file_path',
      'tool_input.url',
      'tool_name',
    ],
  },
  {
    value: 'PermissionRequest',
    sync: true,
    redactable: false,
    fields: ['tool_input', 'reason'],
  },
  {
    value: 'PostToolUse',
    sync: false,
    redactable: false,
    fields: ['tool_input', 'tool_response'],
  },
  {
    value: 'PostToolUseFailure',
    sync: false,
    redactable: false,
    fields: ['tool_input', 'error'],
  },
  {
    value: 'UserPromptExpansion',
    sync: false,
    redactable: false,
    fields: ['prompt'],
  },
  { value: 'SessionStart', sync: false, redactable: false, fields: ['source'] },
  { value: 'SessionEnd', sync: false, redactable: false, fields: ['reason'] },
  {
    value: 'Stop',
    sync: false,
    redactable: false,
    fields: ['last_assistant_message'],
  },
  {
    value: 'SubagentStop',
    sync: false,
    redactable: false,
    fields: ['last_assistant_message'],
  },
  {
    value: 'Notification',
    sync: false,
    redactable: false,
    fields: ['message'],
  },
  { value: 'PreCompact', sync: false, redactable: false, fields: ['trigger'] },
  { value: 'ConfigChange', sync: false, redactable: false, fields: ['source'] },
  {
    value: 'FileChanged',
    sync: false,
    redactable: false,
    fields: ['file_path'],
  },
  { value: 'CwdChanged', sync: false, redactable: false, fields: ['cwd'] },
  { value: 'Elicitation', sync: false, redactable: false, fields: ['message'] },
];

export function eventSpecOf(event: string): EventSpec | undefined {
  return EVENT_SPECS.find((spec) => spec.value === event);
}

export function isSyncEvent(event: string): boolean {
  return eventSpecOf(event)?.sync === true;
}

export function isRedactableEvent(event: string): boolean {
  return eventSpecOf(event)?.redactable === true;
}

export function fieldOptionsFor(event: string): string[] {
  return eventSpecOf(event)?.fields ?? [];
}

export function ruleFieldLabel(rule: SensitiveRule): string {
  return rule.field || '任意可见字段';
}

export function detectorNameOf(
  detectors: SensitiveDetector[],
  category: string,
): string {
  return (
    detectors.find((detector) => detector.category === category)?.name ??
    category
  );
}

export function ruleActionLabel(action: SensitiveRule['action']): string {
  return action === 'deny' ? '阻断' : '改写';
}

export function ruleActionTone(action: SensitiveRule['action']): string {
  return action === 'deny' ? 'red' : 'orange';
}

/**
 * 按后端 ValidateRuleEvents 的规则返回 Block 下的不可执行原因。规则级
 * mode 优先；effective observe 不要求同步控制点。
 */
export function blockIssueOf(
  rule: Pick<SensitiveRule, 'mode' | 'action' | 'event' | 'field'>,
  policyMode: 'observe' | 'block',
): string | null {
  const effectiveMode = rule.mode || policyMode;
  if (effectiveMode !== 'block') return null;
  if (rule.action === 'deny') {
    return isSyncEvent(rule.event)
      ? null
      : '阻断只能用于已验证的同步控制点（UserPromptSubmit、PreToolUse、PermissionRequest）';
  }
  if (!isRedactableEvent(rule.event)) {
    return '改写仅支持 PreToolUse';
  }
  if (rule.field && !rule.field.startsWith('tool_input')) {
    return '改写字段必须以 tool_input 开头';
  }
  return null;
}
