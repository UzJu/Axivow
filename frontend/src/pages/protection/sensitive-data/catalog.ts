import { getIntl } from '@umijs/max';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';

/** 识别分类沿用现有分组；顺序同时用于筛选器和选择器。 */
const CATEGORY_GROUP_SPECS = [
  {
    key: 'secret',
    title: {
      id: 'pages.protection.sensitiveData.group.secret.title',
      defaultMessage: '密钥与私钥',
    },
    hint: {
      id: 'pages.protection.sensitiveData.group.secret.hint',
      defaultMessage: 'PEM 私钥、JWT、连接串与认证头',
    },
  },
  {
    key: 'cloud',
    title: {
      id: 'pages.protection.sensitiveData.group.cloud.title',
      defaultMessage: '云厂商凭据',
    },
    hint: {
      id: 'pages.protection.sensitiveData.group.cloud.hint',
      defaultMessage: 'AWS、GCP、Azure、阿里云、腾讯云与常见 SaaS 令牌',
    },
  },
  {
    key: 'credential',
    title: {
      id: 'pages.protection.sensitiveData.group.credential.title',
      defaultMessage: '口令与账号',
    },
    hint: {
      id: 'pages.protection.sensitiveData.group.credential.hint',
      defaultMessage: 'password、token、api_key 等赋值型凭据',
    },
  },
  {
    key: 'finance',
    title: {
      id: 'pages.protection.sensitiveData.group.finance.title',
      defaultMessage: '金融数据',
    },
    hint: {
      id: 'pages.protection.sensitiveData.group.finance.hint',
      defaultMessage: 'IBAN、SWIFT/BIC 与加密货币钱包地址',
    },
  },
  {
    key: 'pii',
    title: {
      id: 'pages.protection.sensitiveData.group.pii.title',
      defaultMessage: '个人信息',
    },
    hint: {
      id: 'pages.protection.sensitiveData.group.pii.hint',
      defaultMessage: '身份证、银行卡、SSN、护照、邮箱与电话',
    },
  },
  {
    key: 'other',
    title: {
      id: 'pages.protection.sensitiveData.group.other.title',
      defaultMessage: '其他分类',
    },
    hint: {
      id: 'pages.protection.sensitiveData.group.other.hint',
      defaultMessage: '自定义分类',
    },
  },
] as const;

export type CategoryGroupKey = (typeof CATEGORY_GROUP_SPECS)[number]['key'];

export const CATEGORY_GROUPS: {
  key: CategoryGroupKey;
  title: string;
  hint: string;
}[] = CATEGORY_GROUP_SPECS.map((group) => ({
  key: group.key,
  get title() {
    return getIntl().formatMessage(group.title);
  },
  get hint() {
    return getIntl().formatMessage(group.hint);
  },
}));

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
    CATEGORY_GROUPS.find((group) => group.key === key)?.title ??
    getIntl().formatMessage({
      id: 'pages.protection.sensitiveData.group.other.title',
      defaultMessage: '其他分类',
    })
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
  return (
    rule.field ||
    getIntl().formatMessage({
      id: 'pages.protection.sensitiveData.rule.anyField',
      defaultMessage: '任意可见字段',
    })
  );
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
  return getIntl().formatMessage(
    action === 'deny'
      ? {
          id: 'pages.protection.sensitiveData.action.block',
          defaultMessage: '阻断',
        }
      : {
          id: 'pages.protection.sensitiveData.action.redact',
          defaultMessage: '改写',
        },
  );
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
  const intl = getIntl();
  if (rule.action === 'deny') {
    return isSyncEvent(rule.event)
      ? null
      : intl.formatMessage({
          id: 'pages.protection.sensitiveData.blockIssue.notSync',
          defaultMessage:
            '阻断只能用于已验证的同步控制点（UserPromptSubmit、PreToolUse、PermissionRequest）',
        });
  }
  if (!isRedactableEvent(rule.event)) {
    return intl.formatMessage({
      id: 'pages.protection.sensitiveData.blockIssue.redactEvent',
      defaultMessage: '改写仅支持 PreToolUse',
    });
  }
  if (rule.field && !rule.field.startsWith('tool_input')) {
    return intl.formatMessage({
      id: 'pages.protection.sensitiveData.blockIssue.redactField',
      defaultMessage: '改写字段必须以 tool_input 开头',
    });
  }
  return null;
}
