import { getIntl } from '@umijs/max';

export type Severity = 'critical' | 'high' | 'medium' | 'low';
export type SeverityTone = 'danger' | 'warn' | 'info' | 'other';

/**
 * 分类的默认分级。平台策略尚未下发 severity 字段时按此表与分类前缀推导；
 * 策略支持 severity 后应以服务端值为准。
 */
const categorySeverity: Record<string, Severity> = {
  'secret.private_key': 'critical',
  'cloud.aws_secret_key': 'critical',
  'cloud.azure_storage_key': 'critical',
  'cloud.stripe_key': 'critical',
  'secret.connection_string': 'critical',
  'pii.cn_id': 'high',
  'pii.credit_card': 'high',
  'pii.us_ssn': 'high',
  'pii.passport': 'high',
  'pii.email': 'medium',
  'pii.phone': 'medium',
};

export const severityLabel: Record<Severity, string> = {
  get critical() {
    return getIntl().formatMessage({
      id: 'utils.severity.critical',
      defaultMessage: '严重',
    });
  },
  get high() {
    return getIntl().formatMessage({
      id: 'utils.severity.high',
      defaultMessage: '高',
    });
  },
  get medium() {
    return getIntl().formatMessage({
      id: 'utils.severity.medium',
      defaultMessage: '中',
    });
  },
  get low() {
    return getIntl().formatMessage({
      id: 'utils.severity.low',
      defaultMessage: '低',
    });
  },
};

const severityRank: Record<Severity, number> = {
  critical: 4,
  high: 3,
  medium: 2,
  low: 1,
};

export function severityOf(category?: string): Severity {
  if (!category) return 'medium';
  const known = categorySeverity[category];
  if (known) return known;
  if (category.startsWith('pii.')) return 'medium';
  if (
    category.startsWith('secret.') ||
    category.startsWith('cloud.') ||
    category.startsWith('credential.') ||
    category.startsWith('finance.')
  ) {
    return 'high';
  }
  return 'medium';
}

export function severityTone(severity: Severity): SeverityTone {
  if (severity === 'critical') return 'danger';
  if (severity === 'high') return 'warn';
  if (severity === 'medium') return 'info';
  return 'other';
}

/** 事件级别取命中分类中的最高级别；无分类时按未知处理。 */
export function eventSeverity(categories: string[]): Severity {
  return categories
    .map(severityOf)
    .reduce<Severity>(
      (max, current) =>
        severityRank[current] > severityRank[max] ? current : max,
      'low',
    );
}
