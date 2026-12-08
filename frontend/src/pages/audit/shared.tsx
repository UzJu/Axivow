import {
  CheckCircleFilled,
  CloseCircleFilled,
  ExclamationCircleFilled,
  InfoCircleFilled,
  MinusCircleFilled,
  SyncOutlined,
} from '@ant-design/icons';
import { getIntl } from '@umijs/max';
import { Tag, Tooltip } from 'antd';
import dayjs from 'dayjs';
import type { ReactNode } from 'react';

/** 审计页共享的展示与错误处理工具，避免各面板重复实现。 */

export type StatusTone =
  | 'success'
  | 'warning'
  | 'error'
  | 'processing'
  | 'info'
  | 'default';

const statusIcons: Record<StatusTone, ReactNode> = {
  success: <CheckCircleFilled />,
  warning: <ExclamationCircleFilled />,
  error: <CloseCircleFilled />,
  processing: <SyncOutlined />,
  info: <InfoCircleFilled />,
  default: <MinusCircleFilled />,
};

/** 状态标签始终带图标，不能只靠颜色表达状态。 */
export function StatusTag({
  status,
  label,
  color,
  icon,
}: {
  status: StatusTone | string;
  label: ReactNode;
  color?: string;
  icon?: ReactNode;
}) {
  const tone = (status in statusIcons ? status : 'default') as StatusTone;
  const tagColor =
    color ?? (tone === 'default' ? undefined : tone === 'info' ? 'blue' : tone);
  return (
    <Tag
      color={tagColor}
      icon={icon ?? statusIcons[tone]}
      style={{ marginInlineEnd: 0 }}
    >
      {label}
    </Tag>
  );
}

export type ApiErrorInfo = {
  status?: number;
  code?: string;
  message: string;
};

/** 从 axios 错误里提取后端 {code, message}，不把响应体当可信 HTML。 */
export function apiErrorOf(error: unknown, fallback: string): ApiErrorInfo {
  const response = (
    error as {
      response?: {
        status?: number;
        data?: { code?: string; message?: string };
      };
    }
  )?.response;
  return {
    status: response?.status,
    code: response?.data?.code,
    message: response?.data?.message || fallback,
  };
}

export function messageOf(error: unknown, fallback: string) {
  return apiErrorOf(error, fallback).message;
}

export function formatDateTime(value?: string | null, empty = '—') {
  if (!value) return empty;
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed.format('YYYY-MM-DD HH:mm:ss') : empty;
}

const reasonLabels: Record<string, { id: string; defaultMessage: string }> = {
  seq_gap: { id: 'pages.audit.reasonSeqGap', defaultMessage: '序号不连续' },
  prev_hash_mismatch: {
    id: 'pages.audit.reasonPrevHashMismatch',
    defaultMessage: '前序哈希不匹配',
  },
  hash_mismatch: {
    id: 'pages.audit.reasonHashMismatch',
    defaultMessage: '事件哈希不匹配',
  },
  canonical_invalid: {
    id: 'pages.audit.reasonCanonicalInvalid',
    defaultMessage: '事件无法规范化',
  },
  missing_predecessor: {
    id: 'pages.audit.reasonMissingPredecessor',
    defaultMessage: '缺少前驱事件',
  },
  checkpoint_missing: {
    id: 'pages.audit.reasonCheckpointMissing',
    defaultMessage: 'Checkpoint 不存在',
  },
  checkpoint_signature_invalid: {
    id: 'pages.audit.reasonCheckpointSignatureInvalid',
    defaultMessage: 'Checkpoint 签名无效',
  },
  checkpoint_key_mismatch: {
    id: 'pages.audit.reasonCheckpointKeyMismatch',
    defaultMessage: '签名密钥不匹配',
  },
  checkpoint_pruned: {
    id: 'pages.audit.reasonCheckpointPruned',
    defaultMessage: 'Checkpoint 所在事件已按保留策略清理',
  },
  verifier_unavailable: {
    id: 'pages.audit.reasonVerifierUnavailable',
    defaultMessage: '部署未配置验签密钥',
  },
};

export function reasonLabel(reason?: string) {
  if (!reason) return '—';
  const message = reasonLabels[reason];
  return message ? getIntl().formatMessage(message) : reason;
}

export function shortHash(value?: string | null) {
  if (!value) return '—';
  return value.length > 12 ? `${value.slice(0, 10)}…` : value;
}

/** 哈希只显示截断值，完整值放在 Tooltip 中，避免撑破表格。 */
export function HashText({
  value,
  empty = '—',
}: {
  value?: string | null;
  empty?: string;
}) {
  if (!value) return <span className="audit-time">{empty}</span>;
  return (
    <Tooltip title={value}>
      <code className="audit-hash">{shortHash(value)}</code>
    </Tooltip>
  );
}

/** 时间统一按秒展示，悬停给出完整时间戳。 */
export function TimeText({
  value,
  empty = '—',
}: {
  value?: string | null;
  empty?: string;
}) {
  if (!value) return <span className="audit-time">{empty}</span>;
  const parsed = dayjs(value);
  if (!parsed.isValid()) return <span className="audit-time">{empty}</span>;
  return (
    <Tooltip title={parsed.format('YYYY-MM-DD HH:mm:ss.SSS')}>
      <span className="audit-time">{parsed.format('YYYY-MM-DD HH:mm:ss')}</span>
    </Tooltip>
  );
}

/** 触发浏览器下载；调用方负责创建 Blob。 */
export function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  link.rel = 'noopener';
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}

export function downloadFilename(prefix: string, extension: string) {
  return `${prefix}-${dayjs().format('YYYYMMDD-HHmmss')}.${extension}`;
}
