import { Flex, Tag, Tooltip, Typography } from 'antd';
import type { ReactNode } from 'react';
import type {
  AlertDetectionSource,
  AlertJudgmentSummary,
  RuntimeAlertDetection,
} from '@/services/axivow/alerts';
import { formatAlertTime } from './model';

/**
 * AI 研判的统一展示映射。
 *
 * 判定结论只是模型建议，不覆盖策略阻断，也不代表安全：
 * - 未研判 / 不可判定 / 预算跳过：灰色，不能当成已通过；
 * - failed 或 undetermined+error_code：研判失败，必须展示失败原因；
 * - benign 只表达“模型未发现风险”，Tooltip 必须说明不代表安全；
 * - shadow 追加“影子”标签，stale 追加“研判早于最近命中”警示。
 */
export type JudgmentTone = 'muted' | 'success' | 'warning' | 'danger';

export type JudgmentDisplay = {
  tone: JudgmentTone;
  /** antd Tag color；muted 使用 default。 */
  color: string;
  label: string;
  /** 面向用户的解释；禁止出现“安全/已防护”等表述。 */
  note: string;
  /** 是否存在可展示的模型结论（succeeded 且 verdict 可识别）。 */
  hasVerdict: boolean;
  shadow: boolean;
  stale: boolean;
  errorCode?: string;
  failed: boolean;
};

const untriedDisplay: JudgmentDisplay = {
  tone: 'muted',
  color: 'default',
  label: '未研判',
  note: '该告警尚未生成 AI 研判；未研判不代表没有风险。',
  hasVerdict: false,
  shadow: false,
  stale: false,
  failed: false,
};

const verdictMeta: Record<
  string,
  { label: string; color: string; tone: JudgmentTone; note: string }
> = {
  benign: {
    label: '模型未发现风险',
    color: 'green',
    tone: 'success',
    note: '模型未发现风险，这不代表安全；仍需结合检测结论与执行证据复核。',
  },
  suspicious: {
    label: '可疑',
    color: 'orange',
    tone: 'warning',
    note: '模型认为行为可疑；该结论是建议，不替代策略决定。',
  },
  malicious: {
    label: '恶意',
    color: 'red',
    tone: 'danger',
    note: '模型判定为恶意；该结论是建议，不替代策略决定。',
  },
  undetermined: {
    label: '不可判定',
    color: 'default',
    tone: 'muted',
    note: '模型无法给出确定结论；不可判定不代表没有风险。',
  },
};

const recommendedActionLabels: Record<string, string> = {
  allow: '建议允许',
  review: '建议复核',
  block: '建议阻断',
};

/**
 * 平台上下文覆盖状态的中文展示。未知值原样保留，不推断为完整或安全；
 * 只有 complete 才能表达“覆盖完整”。
 */
export const coverageStateMeta: Record<
  string,
  { label: string; color: string }
> = {
  complete: { label: '完整', color: 'green' },
  partial: { label: '部分缺失', color: 'orange' },
  not_collected: { label: '未采集', color: 'default' },
  not_supported: { label: '产品不支持', color: 'purple' },
};

export function coverageStateLabel(state?: string): string {
  if (!state) return '未上报';
  return coverageStateMeta[state]?.label ?? state;
}

export function coverageStateColor(state?: string): string {
  if (!state) return 'default';
  return coverageStateMeta[state]?.color ?? 'default';
}

export function recommendedActionLabel(action?: string): string {
  if (!action) return '未提供';
  return recommendedActionLabels[action] ?? action;
}

export function formatConfidence(value: number): string {
  return Number.isFinite(value) ? value.toFixed(2) : '—';
}

function hasFailure(judgment: AlertJudgmentSummary): boolean {
  return (
    judgment.status === 'failed' ||
    (judgment.status === 'undetermined' && Boolean(judgment.error_code))
  );
}

/** 把后端摘要映射为统一状态；undefined/null 一律“未研判”。 */
export function judgmentDisplay(
  judgment?: AlertJudgmentSummary | null,
): JudgmentDisplay {
  if (!judgment) return untriedDisplay;
  const shadow = judgment.shadow === true;
  const stale = judgment.stale === true;
  const errorCode = judgment.error_code?.trim() || undefined;

  if (hasFailure(judgment)) {
    const failedByStatus = judgment.status === 'failed';
    return {
      tone: failedByStatus ? 'danger' : 'warning',
      color: failedByStatus ? 'red' : 'orange',
      label: '研判失败',
      note: errorCode
        ? `研判失败（${errorCode}）；失败结果不能作为安全或风险结论。`
        : '研判失败；失败结果不能作为安全或风险结论。',
      hasVerdict: false,
      shadow,
      stale,
      errorCode,
      failed: true,
    };
  }

  if (judgment.status === 'skipped_budget') {
    return {
      tone: 'muted',
      color: 'default',
      label: '预算跳过',
      note: '研判预算不足，本次未执行；跳过不代表没有风险。',
      hasVerdict: false,
      shadow,
      stale,
      errorCode,
      failed: false,
    };
  }

  if (judgment.status === 'undetermined') {
    return {
      tone: 'muted',
      color: 'default',
      label: '不可判定',
      note: '模型无法给出确定结论；不可判定不代表没有风险。',
      hasVerdict: false,
      shadow,
      stale,
      errorCode,
      failed: false,
    };
  }

  const verdict = verdictMeta[judgment.verdict ?? 'undetermined'];
  const recognizedVerdict =
    judgment.verdict === 'benign' ||
    judgment.verdict === 'suspicious' ||
    judgment.verdict === 'malicious';
  return {
    tone: verdict.tone,
    color: verdict.color,
    label: verdict.label,
    note: verdict.note,
    hasVerdict: judgment.status === 'succeeded' && recognizedVerdict,
    shadow,
    stale,
    errorCode,
    failed: false,
  };
}

function clip(value: string, limit = 160): string {
  return value.length > limit ? `${value.slice(0, limit)}…` : value;
}

/** 列表与抽屉共用的 Tooltip 内容：建议、理由、时间、失败原因与时效。 */
export function judgmentTooltip(
  judgment?: AlertJudgmentSummary | null,
): ReactNode {
  const display = judgmentDisplay(judgment);
  if (!judgment) return display.note;
  // AlertJudgmentSummary 契约不承诺 rationale；若后端后续附带则展示，
  // 否则理由需从 /runtime/alerts/{id}/judgments 的完整结果读取。
  const forwardRationale = (judgment as unknown as { rationale?: unknown })
    .rationale;
  const rationale =
    typeof forwardRationale === 'string' ? forwardRationale.trim() : '';
  return (
    <Flex vertical gap={2}>
      <Typography.Text strong>{display.label}</Typography.Text>
      <Typography.Text>
        建议处置：{recommendedActionLabel(judgment.recommended_action)}
      </Typography.Text>
      {rationale ? (
        <Typography.Text>理由：{clip(rationale)}</Typography.Text>
      ) : null}
      <Typography.Text>
        风险分 {judgment.risk_score}/100 · 置信度{' '}
        {formatConfidence(judgment.confidence)}
      </Typography.Text>
      <Typography.Text>
        研判时间：{formatAlertTime(judgment.created_at)}
      </Typography.Text>
      {display.errorCode ? (
        <Typography.Text>失败原因：{display.errorCode}</Typography.Text>
      ) : null}
      {judgment.stale ? (
        <Typography.Text>
          该研判早于最近一次命中，结论可能已过期。
        </Typography.Text>
      ) : null}
      <Typography.Text>{display.note}</Typography.Text>
    </Flex>
  );
}

/**
 * 统一研判标签：主标签 + 影子/时效标记 + 可选风险分与置信度。
 * 列表和抽屉标题共用，避免两处文案漂移。
 */
export function JudgmentTag({
  judgment,
  showScore = true,
  showFlags = true,
  showShadow = true,
  showErrorCode = true,
  compact = false,
  className,
}: {
  judgment?: AlertJudgmentSummary | null;
  showScore?: boolean;
  showFlags?: boolean;
  showShadow?: boolean;
  showErrorCode?: boolean;
  compact?: boolean;
  className?: string;
}) {
  const display = judgmentDisplay(judgment);
  const content = (
    <span
      className={className}
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        gap: 4,
        flexWrap: 'wrap',
      }}
    >
      <Tag color={display.color}>{display.label}</Tag>
      {showFlags && showShadow && display.shadow ? (
        <Tag color="purple">影子</Tag>
      ) : null}
      {showFlags && display.stale ? (
        <Tag color="gold">研判早于最近命中</Tag>
      ) : null}
      {showErrorCode && display.errorCode ? (
        <Typography.Text
          code
          style={{
            maxWidth: 96,
            overflow: 'hidden',
            display: 'inline-block',
            fontSize: 12,
            textOverflow: 'ellipsis',
            verticalAlign: 'bottom',
            whiteSpace: 'nowrap',
          }}
          title={display.errorCode}
        >
          {display.errorCode}
        </Typography.Text>
      ) : null}
      {showScore && display.hasVerdict && judgment ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {compact
            ? `风险 ${judgment.risk_score}`
            : `风险 ${judgment.risk_score} · 置信 ${formatConfidence(judgment.confidence)}`}
        </Typography.Text>
      ) : null}
    </span>
  );
  return <Tooltip title={judgmentTooltip(judgment)}>{content}</Tooltip>;
}

const detectionSourceColors: Record<AlertDetectionSource, string> = {
  ai: 'purple',
  unknown: 'default',
};

/** 只渲染后端返回的检测来源；前端不再维护来源、类别或理由的映射。 */
export function DetectionSourceTag({
  detection,
}: {
  detection?: RuntimeAlertDetection;
}) {
  if (!detection) {
    return <Tag color="default">—</Tag>;
  }
  return (
    <span style={{ display: 'inline-flex', gap: 4, alignItems: 'center' }}>
      <Tooltip title={detection.source_note}>
        <Tag color={detectionSourceColors[detection.source] ?? 'default'}>
          {detection.source_label}
        </Tag>
      </Tooltip>
      {detection.shadow ? <Tag color="gold">影子</Tag> : null}
    </span>
  );
}
